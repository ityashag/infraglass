// Package policy finds IAM-style policy documents inside resource attributes, normalises their
// statements and flags risky ones. It works on any attribute whose value is a JSON document with
// a "Statement" key, so it needs no per-resource-type code: IAM role trust and inline policies,
// bucket policies, KMS key policies, log resource policies and policy-document data sources all
// look the same.
package policy

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Document is one policy found at Path inside a resource's attributes.
type Document struct {
	Path       string      `json:"path"`
	Kind       string      `json:"kind"` // "trust" for assume-role policies, "resource" when statements name principals, "restricting" for endpoint and organization policies, else "identity"
	Version    string      `json:"version,omitempty"`
	Statements []Statement `json:"statements"`
	// NotEvaluated lists the parts of this document Infraglass did not evaluate, so a partial
	// picture is never mistaken for effective permissions.
	NotEvaluated []string `json:"not_evaluated,omitempty"`
}

// Statement is a normalised policy statement: every list field is a list, even when the
// document used a single string.
type Statement struct {
	Sid          string              `json:"sid,omitempty"`
	Effect       string              `json:"effect"`
	Actions      []string            `json:"actions,omitempty"`
	NotActions   []string            `json:"not_actions,omitempty"`
	Resources    []string            `json:"resources,omitempty"`
	NotResources []string            `json:"not_resources,omitempty"`
	Principals   map[string][]string `json:"principals,omitempty"`
	NotPrincipal map[string][]string `json:"not_principals,omitempty"`
	Condition    any                 `json:"condition,omitempty"`
}

// KindRestricting marks a policy that limits access instead of granting it, such as a VPC
// endpoint policy. It gets no findings and draws no links.
const KindRestricting = "restricting"

// Severity of a finding.
const (
	SeverityHigh   = "high"
	SeverityMedium = "medium"
	SeverityLow    = "low"
)

// Finding is a risky pattern in one statement.
type Finding struct {
	Severity  string `json:"severity"`
	Rule      string `json:"rule"`
	Message   string `json:"message"`
	Path      string `json:"path"`
	Statement int    `json:"statement"`
	Sid       string `json:"sid,omitempty"`
}

// maxDepth bounds the attribute walk, so a pathological value can't recurse without limit.
const maxDepth = 32

// Extract walks values and returns every policy document it finds, in a stable order.
func Extract(values any) []Document {
	var docs []Document
	walk(values, "", 0, func(path, s string) {
		if doc, ok := Parse(s); ok {
			doc.Path = path
			if strings.HasSuffix(path, "assume_role_policy") {
				doc.Kind = "trust"
			}
			docs = append(docs, doc)
		}
	})
	sort.SliceStable(docs, func(i, j int) bool { return docs[i].Path < docs[j].Path })
	return docs
}

// Parse reads s as a policy document. It reports false for anything that isn't a JSON object
// with a Statement list or object.
func Parse(s string) (Document, bool) {
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != '{' || !strings.Contains(s, "Statement") {
		return Document{}, false
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return Document{}, false
	}
	stmts, ok := raw["Statement"]
	if !ok {
		return Document{}, false
	}
	var list []any
	switch v := stmts.(type) {
	case []any:
		list = v
	case map[string]any:
		list = []any{v}
	default:
		return Document{}, false
	}
	doc := Document{Kind: "identity"}
	if v, ok := raw["Version"].(string); ok {
		doc.Version = v
	}
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		st := Statement{
			Sid:          str(m["Sid"]),
			Effect:       str(m["Effect"]),
			Actions:      strs(m["Action"]),
			NotActions:   strs(m["NotAction"]),
			Resources:    strs(m["Resource"]),
			NotResources: strs(m["NotResource"]),
			Principals:   principals(m["Principal"]),
			NotPrincipal: principals(m["NotPrincipal"]),
			Condition:    m["Condition"],
		}
		if len(st.Principals) > 0 && doc.Kind == "identity" {
			doc.Kind = "resource"
		}
		doc.Statements = append(doc.Statements, st)
	}
	if len(doc.Statements) == 0 {
		return Document{}, false
	}
	doc.NotEvaluated = notEvaluated(doc.Statements)
	return doc, true
}

// notEvaluated names the statement features the access graph doesn't model.
func notEvaluated(stmts []Statement) []string {
	var out []string
	for i, st := range stmts {
		n := i + 1
		if len(st.NotPrincipal) > 0 {
			out = append(out, fmt.Sprintf("statement %d: NotPrincipal (everyone except the listed principals) is not drawn as access links", n))
		}
		if len(st.NotResources) > 0 {
			out = append(out, fmt.Sprintf("statement %d: NotResource (every resource except those listed) is not drawn as access links", n))
		}
		if len(st.NotActions) > 0 {
			out = append(out, fmt.Sprintf("statement %d: NotAction is flagged but not expanded into actions", n))
		}
		if st.Condition != nil {
			out = append(out, fmt.Sprintf("statement %d: conditions are shown but not evaluated; links ignore them", n))
		}
		if strings.EqualFold(st.Effect, "Deny") {
			out = append(out, fmt.Sprintf("statement %d: Deny is shown but not subtracted from other statements' links", n))
		}
	}
	return out
}

// Analyze returns the findings for one document.
func Analyze(doc Document) []Finding { return AnalyzeOwned(doc, "") }

// AnalyzeOwned is Analyze for a policy on a resource in the given AWS account. A resource-policy
// statement whose only principal is that same account (its root or its ID) delegates access to
// the account's own IAM policies, as AWS's default key policy does, so it isn't flagged. The
// same statement naming another account still is.
func AnalyzeOwned(doc Document, account string) []Finding {
	var out []Finding
	add := func(i int, st Statement, sev, rule, msg string) {
		out = append(out, Finding{Severity: sev, Rule: rule, Message: msg, Path: doc.Path, Statement: i, Sid: st.Sid})
	}
	for i, st := range doc.Statements {
		if !strings.EqualFold(st.Effect, "Allow") || onlyAccount(st.Principals, account) {
			continue
		}
		allActions := contains(st.Actions, "*") || contains(st.Actions, "*:*")
		if allActions {
			add(i, st, SeverityHigh, "all-actions", "Allows every action")
		}
		if len(st.NotActions) > 0 {
			add(i, st, SeverityMedium, "not-action", "Allows everything except the listed actions (NotAction)")
		}
		if !allActions {
			for _, a := range st.Actions {
				if svc, ok := strings.CutSuffix(a, ":*"); ok && svc != "" {
					add(i, st, SeverityLow, "service-wildcard", fmt.Sprintf("Allows every %s action", svc))
				}
			}
		}
		// In a resource-policy statement (one that names principals, as key and bucket policies
		// do) "*" means the resource itself, so only identity statements are flagged for it.
		// Describe and List actions (ec2:Describe*, s3:ListAllMyBuckets) can only be granted on "*".
		if doc.Kind != "trust" && len(st.Principals) == 0 && slices.Contains(st.Resources, "*") && len(st.Actions) > 0 && !onlyMetadataReads(st.Actions) {
			add(i, st, SeverityMedium, "all-resources", "Applies to every resource")
		}
		if hasPassRole(st.Actions) && contains(st.Resources, "*") {
			add(i, st, SeverityHigh, "pass-any-role", "Can pass any role (iam:PassRole on *)")
		}
		if isPublic(st.Principals) && st.Condition == nil {
			add(i, st, SeverityHigh, "public-principal", "Open to anyone (Principal *) with no condition")
		}
	}
	return out
}

// onlyMetadataReads reports whether every action describes or lists, which AWS only allows on
// every resource. Get actions aren't included: s3:GetObject on "*" reads every bucket.
func onlyMetadataReads(actions []string) bool {
	for _, a := range actions {
		_, name, ok := strings.Cut(a, ":")
		if !ok || (!strings.HasPrefix(name, "Describe") && !strings.HasPrefix(name, "List")) {
			return false
		}
	}
	return len(actions) > 0
}

// onlyAccount reports whether every principal is the given account's root or ID.
func onlyAccount(principals map[string][]string, account string) bool {
	if account == "" || len(principals) != 1 || len(principals["AWS"]) == 0 {
		return false
	}
	for _, p := range principals["AWS"] {
		if p != account && p != "arn:aws:iam::"+account+":root" {
			return false
		}
	}
	return true
}

// Pattern is a compiled ARN pattern from a Resource or Principal entry.
type Pattern struct {
	Text string
	re   *regexp.Regexp
}

var policyVariable = regexp.MustCompile(`\$\{[^}]*\}`)

// CompilePattern turns an IAM ARN pattern into a matcher: * matches any run of characters,
// ? one character, and policy variables such as ${aws:username} match like *.
func CompilePattern(text string) Pattern {
	t := policyVariable.ReplaceAllString(text, "\x00")
	var b strings.Builder
	b.WriteString("^")
	for _, r := range t {
		switch r {
		case '*', '\x00':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	b.WriteString("$")
	return Pattern{Text: text, re: regexp.MustCompile(b.String())}
}

// Match reports whether arn matches the pattern.
func (p Pattern) Match(arn string) bool { return p.re.MatchString(arn) }

// Mask returns a copy of the document with every string passed through f.
func (d Document) Mask(f func(string) string) Document {
	out := d
	out.Statements = make([]Statement, len(d.Statements))
	for i, st := range d.Statements {
		st.Actions = mapStrs(st.Actions, f)
		st.NotActions = mapStrs(st.NotActions, f)
		st.Resources = mapStrs(st.Resources, f)
		st.NotResources = mapStrs(st.NotResources, f)
		st.Principals = mapPrincipals(st.Principals, f)
		st.NotPrincipal = mapPrincipals(st.NotPrincipal, f)
		st.Condition = mapAny(st.Condition, f)
		out.Statements[i] = st
	}
	return out
}

// ActionSummary is a short label for a statement's actions, for edge labels.
func (st Statement) ActionSummary() string {
	acts := st.Actions
	if len(acts) == 0 && len(st.NotActions) > 0 {
		return "NotAction"
	}
	if len(acts) <= 2 {
		return strings.Join(acts, ", ")
	}
	return fmt.Sprintf("%s, %s +%d", acts[0], acts[1], len(acts)-2)
}

func walk(v any, path string, depth int, f func(path, s string)) {
	if depth > maxDepth {
		return
	}
	switch t := v.(type) {
	case string:
		f(path, t)
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			walk(t[k], join(path, k), depth+1, f)
		}
	case []any:
		for i, item := range t {
			walk(item, fmt.Sprintf("%s[%d]", path, i), depth+1, f)
		}
	}
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func strs(v any) []string {
	switch t := v.(type) {
	case string:
		return []string{t}
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func principals(v any) map[string][]string {
	switch t := v.(type) {
	case nil:
		return nil
	case string:
		return map[string][]string{"*": {t}}
	case map[string]any:
		out := make(map[string][]string, len(t))
		for k, item := range t {
			out[k] = strs(item)
		}
		return out
	}
	return nil
}

func isPublic(p map[string][]string) bool {
	for kind, vals := range p {
		if kind == "*" || kind == "AWS" {
			if contains(vals, "*") {
				return true
			}
		}
	}
	return false
}

func hasPassRole(actions []string) bool {
	for _, a := range actions {
		l := strings.ToLower(a)
		if l == "iam:passrole" || l == "iam:pass*" || l == "iam:*" {
			return true
		}
	}
	return false
}

func contains(list []string, s string) bool {
	return slices.Contains(list, s)
}

func mapStrs(in []string, f func(string) string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = f(s)
	}
	return out
}

func mapPrincipals(in map[string][]string, f func(string) string) map[string][]string {
	if in == nil {
		return nil
	}
	out := make(map[string][]string, len(in))
	for k, v := range in {
		out[k] = mapStrs(v, f)
	}
	return out
}

func mapAny(v any, f func(string) string) any {
	switch t := v.(type) {
	case string:
		return f(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, item := range t {
			out[k] = mapAny(item, f)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = mapAny(item, f)
		}
		return out
	}
	return v
}
