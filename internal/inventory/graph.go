package inventory

import (
	"slices"
	"sort"
	"strings"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/ityashag/infraglass/internal/policy"
)

// maxEdges caps the graph so a huge count/for_each fan-out can't exhaust memory.
const maxEdges = 50000

// minIDLength is the shortest "id" attribute used to link resources by value. Shorter IDs
// (such as "default" or "1") are too likely to collide.
const minIDLength = 8

type builder struct {
	snap      *Snapshot
	priorHigh map[string]bool // for a plan: high findings the prior state already had
	byAddr    map[string]*Resource
	byConfig  map[string][]*Resource
	edges     map[[2]string]*Edge
	capped    bool
}

func newBuilder(snap *Snapshot) *builder {
	b := &builder{
		snap:     snap,
		byAddr:   map[string]*Resource{},
		byConfig: map[string][]*Resource{},
		edges:    map[[2]string]*Edge{},
	}
	for _, r := range snap.Resources {
		b.byAddr[r.Address] = r
		b.byConfig[r.configAddr] = append(b.byConfig[r.configAddr], r)
	}
	return b
}

func (b *builder) add(from, to, kind, label string) {
	if from == to {
		return
	}
	key := [2]string{from, to}
	e, ok := b.edges[key]
	if !ok {
		if len(b.edges) >= maxEdges {
			b.capped = true
			return
		}
		e = &Edge{From: from, To: to}
		b.edges[key] = e
	}
	if slices.Contains(e.Kinds, kind) {
		return
	}
	e.Kinds = append(e.Kinds, kind)
	if label != "" && e.Label == "" {
		e.Label = label
	}
}

// linkConfig links every instance at address from to every instance of the configuration
// address dep.
func (b *builder) linkConfig(from, dep, kind string) {
	targets := b.byConfig[ConfigAddress(dep)]
	if len(targets) == 0 {
		// Some Terraform versions record module-relative addresses.
		if r := b.byAddr[from]; r != nil && r.Module != "" {
			targets = b.byConfig[ConfigAddress(r.Module)+"."+ConfigAddress(dep)]
		}
	}
	for _, t := range targets {
		b.add(from, t.Address, kind, "")
	}
}

// linkConfiguration adds reference edges from the plan's configuration: each resource's
// expressions, count, for_each and depends_on, following module inputs and outputs.
func (b *builder) linkConfiguration(root *tfjson.ConfigModule) {
	idx := &configIndex{modules: map[string]*tfjson.ConfigModule{}, calls: map[string]*tfjson.ModuleCall{}}
	idx.collect(root, "")
	for path, mod := range idx.modules {
		for _, cr := range mod.Resources {
			b.recordAttrRefs(idx, path, cr)
			from := joinModule(path, cr.Address)
			refs := expressionRefs(cr.Expressions)
			refs = append(refs, exprRefs(cr.CountExpression)...)
			refs = append(refs, exprRefs(cr.ForEachExpression)...)
			refs = mostSpecific(refs)
			targets := map[string]bool{}
			for _, ref := range refs {
				for _, t := range idx.resolve(path, ref, 0) {
					targets[t] = true
				}
			}
			for _, dep := range cr.DependsOn {
				for _, t := range idx.resolve(path, dep, 0) {
					targets[t] = true
				}
			}
			for _, src := range b.byConfig[from] {
				for t := range targets {
					for _, dst := range b.byConfig[t] {
						b.add(src.Address, dst.Address, EdgeReference, "")
					}
				}
			}
		}
	}
}

type configIndex struct {
	modules map[string]*tfjson.ConfigModule // module path ("" for root) to module
	calls   map[string]*tfjson.ModuleCall   // module path to the call that created it
}

func (c *configIndex) collect(m *tfjson.ConfigModule, path string) {
	c.modules[path] = m
	for name, call := range m.ModuleCalls {
		child := joinModule(path, "module."+name)
		c.calls[child] = call
		if call.Module != nil {
			c.collect(call.Module, child)
		}
	}
}

// resolve turns a reference made in module path into the configuration addresses of the
// resources it ultimately points at.
func (c *configIndex) resolve(path, ref string, depth int) []string {
	if depth > 16 {
		return nil
	}
	segs := strings.Split(ConfigAddress(ref), ".")
	switch segs[0] {
	case "var":
		call := c.calls[path]
		if call == nil || len(segs) < 2 {
			return nil
		}
		parent := parentModule(path)
		var out []string
		for _, r := range mostSpecific(exprRefs(call.Expressions[segs[1]])) {
			out = append(out, c.resolve(parent, r, depth+1)...)
		}
		return out
	case "module":
		if len(segs) < 2 {
			return nil
		}
		child := joinModule(path, "module."+segs[1])
		mod := c.modules[child]
		if mod == nil {
			return nil
		}
		if len(segs) < 3 {
			// A reference to the whole module: every resource directly in it.
			var out []string
			for _, r := range mod.Resources {
				out = append(out, joinModule(child, r.Address))
			}
			return out
		}
		out := mod.Outputs[segs[2]]
		if out == nil {
			return nil
		}
		var res []string
		for _, r := range mostSpecific(exprRefs(out.Expression)) {
			res = append(res, c.resolve(child, r, depth+1)...)
		}
		return res
	case "data":
		if len(segs) < 3 {
			return nil
		}
		return []string{joinModule(path, strings.Join(segs[:3], "."))}
	case "local", "each", "count", "path", "self", "terraform", "action":
		return nil
	default:
		if len(segs) < 2 {
			return nil
		}
		return []string{joinModule(path, segs[0]+"."+segs[1])}
	}
}

func expressionRefs(exprs map[string]*tfjson.Expression) []string {
	var out []string
	for _, e := range exprs {
		out = append(out, exprRefs(e)...)
	}
	return out
}

func exprRefs(e *tfjson.Expression) []string {
	if e == nil || e.ExpressionData == nil {
		return nil
	}
	out := append([]string(nil), e.References...)
	for _, block := range e.NestedBlocks {
		out = append(out, expressionRefs(block)...)
	}
	return out
}

func joinModule(path, addr string) string {
	if path == "" {
		return addr
	}
	return path + "." + addr
}

func parentModule(path string) string {
	segs := strings.Split(path, ".")
	if len(segs) <= 2 {
		return ""
	}
	return strings.Join(segs[:len(segs)-2], ".")
}

// identities returns the ARNs and long IDs that name r: its top-level arn and id, and an arn one
// level down (as in terraform_data's input and output).
func identities(r *Resource) []string {
	var out []string
	// A table's stream has its own ARN; a policy or mapping that names it is about the table.
	for _, k := range []string{"arn", "stream_arn", "latest_stream_arn"} {
		if s, ok := r.raw[k].(string); ok && s != "" {
			out = append(out, s)
		}
	}
	if s, ok := r.raw["id"].(string); ok && len(s) >= minIDLength {
		out = append(out, s)
	}
	for _, v := range r.raw {
		if m, ok := v.(map[string]any); ok {
			if s, ok := m["arn"].(string); ok && s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func arnsOf(r *Resource) []string {
	var out []string
	for _, id := range identities(r) {
		if strings.HasPrefix(id, "arn:") {
			out = append(out, id)
		}
	}
	return out
}

// linkValues adds an edge wherever a resource's attribute equals another resource's identity
// (or is that ARN with a ":*" or "/*" suffix). Identities shared by two resources are ignored.
func (b *builder) linkValues() {
	owner := map[string]string{}
	ambiguous := map[string]bool{}
	for _, r := range b.snap.Resources {
		for _, id := range identities(r) {
			if prev, ok := owner[id]; ok && prev != r.Address {
				ambiguous[id] = true
			}
			owner[id] = r.Address
		}
	}
	for _, r := range b.snap.Resources {
		own := map[string]bool{}
		for _, id := range identities(r) {
			own[id] = true
		}
		walkStrings(r.raw, 0, func(s string) {
			if own[s] || len(s) < minIDLength {
				return
			}
			for _, cand := range []string{s, strings.TrimSuffix(s, ":*"), strings.TrimSuffix(s, "/*")} {
				if to, ok := owner[cand]; ok && !ambiguous[cand] {
					b.add(r.Address, to, EdgeValue, "")
					return
				}
			}
		})
	}
}

// linkPolicies extracts policy documents, records findings and adds grant edges.
func (b *builder) linkPolicies() {
	home := b.homeAccount()
	var all []arnRef
	for _, r := range b.snap.Resources {
		for _, a := range arnsOf(r) {
			all = append(all, arnRef{a, r.Address})
		}
	}
	for _, r := range b.snap.Resources {
		docs := policy.Extract(r.raw)
		if mirrored := mirroredPolicyPaths(r, b.snap.Resources); len(mirrored) > 0 {
			kept := docs[:0]
			for _, d := range docs {
				if !mirrored[d.Path] {
					kept = append(kept, d)
				}
			}
			docs = kept
		}
		if len(docs) == 0 {
			continue
		}
		r.Policies = docs
		// A data source's document (aws_iam_policy_document) is an input: its risk shows
		// wherever it's attached, so it gets no findings or links of its own. An endpoint
		// policy only narrows what can pass through the endpoint; it grants nothing.
		if r.Mode == "data" {
			continue
		}
		if restrictingPolicyTypes[r.Type] {
			for i := range r.Policies {
				r.Policies[i].Kind = policy.KindRestricting
			}
			continue
		}
		grantee := b.granteeOf(r)
		account := accountOf(r.raw)
		if account == "" {
			account = home
		}
		for _, doc := range docs {
			r.Findings = append(r.Findings, policy.AnalyzeOwned(doc, account)...)
			for _, st := range doc.Statements {
				if !strings.EqualFold(st.Effect, "Allow") {
					continue
				}
				label := st.ActionSummary()
				if doc.Kind == "identity" {
					for _, t := range b.matchResources(st.Resources, all, grantee) {
						b.add(grantee, t, EdgeGrants, label)
					}
					continue
				}
				// Resource and trust policies: the principals can reach the resources the statement
				// names (a bucket policy's bucket), or the policy's own resource when it names none.
				targets := b.matchResources(st.Resources, all, "")
				if len(targets) == 0 {
					targets = []string{r.Address}
				}
				for _, vals := range st.Principals {
					for _, pv := range vals {
						if pv == "*" {
							continue
						}
						for _, principal := range b.matchResources([]string{pv}, all, "") {
							for _, t := range targets {
								b.add(principal, t, EdgeGrants, label)
							}
						}
					}
				}
			}
		}
	}
}

type arnRef struct {
	arn  string
	addr string
}

// matchResources returns the resources whose ARN a pattern covers, skipping "*" and exclude.
func (b *builder) matchResources(patterns []string, all []arnRef, exclude string) []string {
	seen := map[string]bool{}
	var out []string
	for _, pat := range patterns {
		if pat == "*" {
			continue
		}
		p := policy.CompilePattern(pat)
		for _, a := range all {
			if a.addr != exclude && !seen[a.addr] && coversARN(p, a.arn) {
				seen[a.addr] = true
				out = append(out, a.addr)
			}
		}
	}
	return out
}

// coversARN reports whether a pattern names the resource or something inside it, such as the
// streams of a log group ("<arn>:*") or the objects of a bucket ("<arn>/*").
func coversARN(p policy.Pattern, arn string) bool {
	return p.Match(arn) || p.Match(arn+":\x00") || p.Match(arn+"/\x00")
}

// granteeOf is the resource whose permissions a policy defines: the role named by a "role"
// attribute (aws_iam_role_policy and similar), otherwise the resource itself.
func (b *builder) granteeOf(r *Resource) string {
	var roleRef string
	if s, ok := r.raw["role"].(string); ok {
		roleRef = s
	}
	for _, v := range r.raw {
		if roleRef != "" {
			break
		}
		if m, ok := v.(map[string]any); ok {
			if s, ok := m["role"].(string); ok {
				roleRef = s
			}
		}
	}
	if roleRef == "" {
		return r.Address
	}
	for _, cand := range b.snap.Resources {
		if cand == r {
			continue
		}
		if slices.Contains(identities(cand), roleRef) {
			return cand.Address
		}
		if cand.Type == "aws_iam_role" {
			if n, _ := cand.raw["name"].(string); n == roleRef {
				return cand.Address
			}
			if n, _ := cand.raw["id"].(string); n == roleRef {
				return cand.Address
			}
		}
	}
	return r.Address
}

func walkStrings(v any, depth int, f func(string)) {
	if depth > maxDepth {
		return
	}
	switch t := v.(type) {
	case string:
		f(t)
	case map[string]any:
		for _, item := range t {
			walkStrings(item, depth+1, f)
		}
	case []any:
		for _, item := range t {
			walkStrings(item, depth+1, f)
		}
	}
}

// finish adds value and grant edges, masks values and fills in the summary.
func (b *builder) finish(opts Options) {
	b.linkValues()
	b.linkPolicies()

	mask := func(s string) string { return s }
	if !opts.ShowAccountIDs {
		mask = MaskAccountID
	}
	for _, r := range b.snap.Resources {
		if arns := arnsOf(r); len(arns) > 0 {
			r.consoleURL = consoleURL(arns[0])
			r.HasConsole = r.consoleURL != ""
		}
		r.Values = mapStrings(hideSecrets(r.Values, 0), mask, 0)
		for i, d := range r.Policies {
			r.Policies[i] = d.Mask(mask)
		}
		for i := range r.Changes {
			r.Changes[i].Before = mapStrings(r.Changes[i].Before, mask, 0)
			r.Changes[i].After = mapStrings(r.Changes[i].After, mask, 0)
		}
	}

	b.snap.Edges = make([]*Edge, 0, len(b.edges))
	for _, e := range b.edges {
		sort.Strings(e.Kinds)
		e.Label = mask(e.Label)
		b.snap.Edges = append(b.snap.Edges, e)
	}
	sort.Slice(b.snap.Edges, func(i, j int) bool {
		if b.snap.Edges[i].From != b.snap.Edges[j].From {
			return b.snap.Edges[i].From < b.snap.Edges[j].From
		}
		return b.snap.Edges[i].To < b.snap.Edges[j].To
	})
	if b.capped {
		b.snap.Notes = append(b.snap.Notes, "The graph has more links than can be shown; some were left out.")
	}
	for i := range b.snap.Drift {
		for j := range b.snap.Drift[i].Changes {
			c := &b.snap.Drift[i].Changes[j]
			c.Before, c.After = mapStrings(c.Before, mask, 0), mapStrings(c.After, mask, 0)
		}
	}
	for i := range b.snap.Checks {
		for j, p := range b.snap.Checks[i].Problems {
			b.snap.Checks[i].Problems[j] = mask(p)
		}
	}
	b.explore()
	b.analyse(mask)
	if b.snap.Risks == nil {
		b.snap.Risks = []Risk{}
	}
	if b.snap.Resources == nil {
		b.snap.Resources = []*Resource{} // serialise as [], never null
	}
	sortResources(b.snap.Resources)
	b.snap.Summary = summarise(b.snap)
}

func summarise(s *Snapshot) Summary {
	sum := Summary{
		Actions:  map[string]int{},
		Types:    map[string]int{},
		Findings: map[string]int{},
		Edges:    map[string]int{},
		Risks:    map[string]int{},
		Checks:   map[string]int{},
	}
	for _, r := range s.Risks {
		sum.Risks[r.Severity]++
	}
	for _, c := range s.Checks {
		sum.Checks[c.Status]++
	}
	sum.Drifted = len(s.Drift)
	modules := map[string]bool{}
	for _, r := range s.Resources {
		if r.Mode == string(tfjson.DataResourceMode) {
			sum.DataSources++
		} else {
			sum.Resources++
		}
		if r.Module != "" {
			modules[ConfigAddress(r.Module)] = true
		}
		if r.Action != "" {
			sum.Actions[r.Action]++
		}
		sum.Types[r.Type]++
		for _, f := range r.Findings {
			sum.Findings[f.Severity]++
		}
	}
	for _, e := range s.Edges {
		for _, k := range e.Kinds {
			sum.Edges[k]++
		}
	}
	sum.Modules = len(modules)
	return sum
}

// explore builds the explorer views and attaches their findings to the resources they are about,
// so they also count in the summary, the risks and the CI gates.
func (b *builder) explore() {
	s := b.snap
	s.Insights.Network = buildNetwork(s.Resources)
	s.Insights.IAM = buildIAM(s)
	s.Insights.DynamoDB = buildDynamo(s)
	if n := s.Insights.Network; n != nil {
		for _, sg := range n.SecurityGroups {
			if r := b.byAddr[sg.Address]; r != nil {
				r.Findings = append(r.Findings, sg.Findings...)
			}
		}
	}
	// A broad AWS-managed policy is flagged where it's attached: on the attachment resource, or
	// on the role when the role lists it itself and no attachment resource does.
	for _, r := range s.Resources {
		if r.Mode == "managed" && policyAttachmentTypes[r.Type] {
			if f, ok := broadManagedFinding(str(r.raw, "policy_arn")); ok {
				r.Findings = append(r.Findings, f)
			}
		}
	}
	if iam := s.Insights.IAM; iam != nil {
		for _, role := range iam.Roles {
			r := b.byAddr[role.Address]
			for _, p := range role.Policies {
				if f, ok := broadManagedFinding(p.ARN); ok && r != nil && p.Kind == "attached" && p.Address == "" {
					r.Findings = append(r.Findings, f)
				}
			}
		}
	}
	for _, t := range s.Insights.DynamoDB {
		if r := b.byAddr[t.Address]; r != nil {
			r.Findings = append(r.Findings, t.Findings...)
		}
	}
}

// restrictingPolicyTypes hold policies that limit access rather than grant it.
var restrictingPolicyTypes = map[string]bool{
	"aws_vpc_endpoint":         true,
	"aws_vpc_endpoint_policy":  true,
	"aws_organizations_policy": true,
}

// accountOf is the AWS account in a resource's own ARN, or "".
func accountOf(values map[string]any) string {
	arn, _ := values["arn"].(string)
	parts := strings.SplitN(arn, ":", 6)
	if len(parts) == 6 && parts[0] == "arn" && len(parts[4]) == 12 {
		return parts[4]
	}
	return ""
}

// homeAccount is the account the configuration runs in, from an aws_caller_identity data
// source, for resources whose own ARN isn't known yet (in a plan, before they exist).
func (b *builder) homeAccount() string { return homeAccountOf(b.snap) }

func homeAccountOf(s *Snapshot) string {
	for _, r := range s.Resources {
		if r.Mode == "data" && r.Type == "aws_caller_identity" {
			if id := str(r.raw, "account_id"); len(id) == 12 {
				return id
			}
		}
	}
	return ""
}
