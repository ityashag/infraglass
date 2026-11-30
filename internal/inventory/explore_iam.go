package inventory

import (
	"slices"
	"sort"
	"strings"

	"github.com/ityashag/infraglass/internal/policy"
)

// IAM is a central view of identities and access: roles with their trust, policies, users and
// reach, and every resource that carries a resource-based policy.
//
// Everything here is "observed": read from policy text in the state. NotEvaluated says what
// that doesn't cover, so it is never mistaken for effective permissions.
type IAM struct {
	Roles            []*IAMRole        `json:"roles"`
	ResourcePolicies []*ResourcePolicy `json:"resource_policies"`
	NotEvaluated     []string          `json:"not_evaluated"`
}

// IAMRole is one role.
type IAMRole struct {
	Address string `json:"address"`
	Name    string `json:"name,omitempty"`
	ARN     string `json:"arn,omitempty"`
	// TrustedBy lists who can assume the role, from its trust policy.
	TrustedBy []Principal `json:"trusted_by"`
	// Policies are the role's inline and attached policies.
	Policies []RolePolicy `json:"policies"`
	// UsedBy lists resources that run as the role (Lambda functions, instance profiles, tasks).
	UsedBy []string `json:"used_by"`
	// CanAccess lists resources its evaluated policies name, with the actions.
	CanAccess []Access `json:"can_access"`
	// Findings collects the findings of the policies that apply to the role.
	Findings     []policy.Finding `json:"findings,omitempty"`
	Boundary     string           `json:"permissions_boundary,omitempty"`
	NotEvaluated []string         `json:"not_evaluated,omitempty"`
}

// Principal is someone a policy names.
type Principal struct {
	Kind    string `json:"kind"` // AWS, Service, Federated, CanonicalUser, *
	Value   string `json:"value"`
	Address string `json:"address,omitempty"`
}

// RolePolicy is a policy that applies to a role.
type RolePolicy struct {
	Kind      string `json:"kind"` // inline, attached
	Address   string `json:"address,omitempty"`
	ARN       string `json:"arn,omitempty"`
	Evaluated bool   `json:"evaluated"`
	Note      string `json:"note,omitempty"`
}

// Access is a resource a role can reach, and how.
type Access struct {
	Address string `json:"address"`
	Actions string `json:"actions"`
	Via     string `json:"via"`
}

// ResourcePolicy is a resource-based policy: who can reach the resource that holds it.
type ResourcePolicy struct {
	Address    string           `json:"address"`
	Type       string           `json:"type"`
	Path       string           `json:"path"`
	Principals []Principal      `json:"principals"`
	Public     bool             `json:"public"`
	Findings   []policy.Finding `json:"findings,omitempty"`
}

// broadManagedPolicies are AWS-managed policies worth flagging by name.
var broadManagedPolicies = map[string]string{
	"AdministratorAccess":      "AWS-managed AdministratorAccess (every action on every resource) is attached",
	"PowerUserAccess":          "AWS-managed PowerUserAccess (everything except IAM) is attached",
	"IAMFullAccess":            "AWS-managed IAMFullAccess (can grant itself anything) is attached",
	"AmazonS3FullAccess":       "AWS-managed AmazonS3FullAccess (every bucket) is attached",
	"AmazonDynamoDBFullAccess": "AWS-managed AmazonDynamoDBFullAccess (every table) is attached",
}

// runsAsKeys are attributes that name the role a resource runs as.
var runsAsKeys = []string{"role", "role_arn", "execution_role_arn", "task_role_arn", "iam_role_arn", "service_role", "service_role_arn", "iam_instance_profile"}

// iamIndex holds the lookups the IAM explorer needs.
type iamIndex struct {
	s           *Snapshot
	byAddr      map[string]*Resource
	roleByKey   map[string]*IAMRole
	policyByARN map[string]*Resource
}

func buildIAM(s *Snapshot) *IAM {
	out := &IAM{Roles: []*IAMRole{}, ResourcePolicies: []*ResourcePolicy{}, NotEvaluated: []string{
		"Service control policies, session policies and resource control policies aren't in Terraform state, so they aren't evaluated.",
		"Conditions are shown but not evaluated, and Deny statements aren't subtracted from access links.",
	}}
	ix := &iamIndex{s: s, byAddr: map[string]*Resource{}, roleByKey: map[string]*IAMRole{}, policyByARN: map[string]*Resource{}}
	for _, r := range s.Resources {
		ix.byAddr[r.Address] = r
		v := valuesOf(r)
		switch r.Type {
		case "aws_iam_role":
			role := ix.newRole(r, v)
			out.Roles = append(out.Roles, role)
			for _, k := range []string{role.Name, role.ARN, str(v, "id"), "addr:" + r.Address} {
				if k != "" {
					ix.roleByKey[k] = role
				}
			}
		case "aws_iam_policy":
			if arn := str(v, "arn"); arn != "" {
				ix.policyByARN[arn] = r
			}
		}
	}
	for _, r := range s.Resources {
		ix.linkToRole(r)
	}
	for _, role := range out.Roles {
		ix.completeRole(role)
	}
	out.ResourcePolicies = resourcePolicies(s)
	if len(out.Roles) == 0 && len(out.ResourcePolicies) == 0 {
		return nil
	}
	return out
}

// newRole reads a role's trust policy, inline policy blocks and managed policy ARNs.
func (ix *iamIndex) newRole(r *Resource, v map[string]any) *IAMRole {
	role := &IAMRole{
		Address: r.Address, Name: str(v, "name"), ARN: str(v, "arn"), TrustedBy: []Principal{},
		Policies: []RolePolicy{}, UsedBy: []string{}, CanAccess: []Access{}, Boundary: str(v, "permissions_boundary"),
	}
	for _, d := range r.Policies {
		switch d.Kind {
		case "trust":
			for _, st := range d.Statements {
				if strings.EqualFold(st.Effect, "Allow") {
					role.TrustedBy = append(role.TrustedBy, principalsOf(st.Principals, ix.s)...)
				}
			}
		case "identity":
			role.Policies = append(role.Policies, RolePolicy{Kind: "inline", Address: r.Address, Evaluated: true, Note: d.Path})
			role.Findings = append(role.Findings, policy.Analyze(d)...)
		}
	}
	for _, arn := range strs(v, "managed_policy_arns") {
		role.Policies = append(role.Policies, RolePolicy{Kind: "attached", ARN: arn})
	}
	return role
}

// linkToRole attaches inline policies, policy attachments and instance profiles to their roles.
func (ix *iamIndex) linkToRole(r *Resource) {
	v := valuesOf(r)
	switch r.Type {
	case "aws_iam_role_policy":
		if role := ix.roleOf(r, "role"); role != nil && len(r.Policies) > 0 {
			role.Policies = append(role.Policies, RolePolicy{Kind: "inline", Address: r.Address, Evaluated: true})
			for _, d := range r.Policies {
				role.Findings = append(role.Findings, policy.Analyze(d)...)
			}
		}
	case "aws_iam_role_policy_attachment":
		if role := ix.roleOf(r, "role"); role != nil {
			role.attach(str(v, "policy_arn"), r.Address)
		}
	case "aws_iam_policy_attachment":
		for _, name := range strs(v, "roles") {
			if role := ix.roleByKey[name]; role != nil {
				role.attach(str(v, "policy_arn"), r.Address)
			}
		}
	case "aws_iam_instance_profile":
		role := ix.roleOf(r, "role")
		name := str(v, "name")
		if role == nil || name == "" {
			return
		}
		role.UsedBy = appendUnique(role.UsedBy, r.Address)
		for _, other := range ix.s.Resources {
			if str(valuesOf(other), "iam_instance_profile") == name {
				role.UsedBy = appendUnique(role.UsedBy, other.Address)
			}
		}
	}
}

// roleOf is the role r's attribute names: by value, or in a plan where the value isn't known
// yet, by the configuration's reference.
func (ix *iamIndex) roleOf(r *Resource, attr string) *IAMRole {
	v := valuesOf(r)
	if role := ix.roleByKey[str(v, attr)]; role != nil {
		return role
	}
	if unknown(v, attr) {
		for _, a := range r.refs[attr] {
			if role := ix.roleByKey["addr:"+a]; role != nil {
				return role
			}
		}
	}
	return nil
}

// attach records an attachment resource. A refreshed role already lists the ARN in
// managed_policy_arns; the attachment fills in that entry instead of adding a second one.
func (role *IAMRole) attach(arn, addr string) {
	for i, p := range role.Policies {
		if p.Kind == "attached" && p.ARN == arn && p.Address == "" {
			role.Policies[i].Address = addr
			return
		}
	}
	role.Policies = append(role.Policies, RolePolicy{Kind: "attached", ARN: arn, Address: addr})
}

// broadManagedFinding is the finding for attaching a broad AWS-managed policy, if arn is one.
func broadManagedFinding(arn string) (policy.Finding, bool) {
	if !strings.Contains(arn, ":iam::aws:policy/") {
		return policy.Finding{}, false
	}
	name := arn[strings.LastIndex(arn, "/")+1:]
	msg, ok := broadManagedPolicies[name]
	return policy.Finding{Severity: policy.SeverityHigh, Rule: "broad-managed-policy", Message: msg, Path: "attached " + name}, ok
}

// policyAttachmentTypes attach a managed policy to a role, user or group.
var policyAttachmentTypes = map[string]bool{
	"aws_iam_role_policy_attachment":  true,
	"aws_iam_user_policy_attachment":  true,
	"aws_iam_group_policy_attachment": true,
	"aws_iam_policy_attachment":       true,
}

// completeRole resolves attachments, what runs as the role and what it can reach.
func (ix *iamIndex) completeRole(role *IAMRole) {
	resolveAttached(role, ix.policyByARN, ix.s)
	if role.Boundary != "" {
		role.NotEvaluated = append(role.NotEvaluated, "A permissions boundary is set, so effective permissions are narrower than the policies listed; the boundary isn't evaluated.")
	}
	for _, r := range ix.s.Resources {
		if r.Type == "aws_iam_instance_profile" || strings.HasPrefix(r.Type, "aws_iam_role") {
			continue
		}
		v := valuesOf(r)
		for _, k := range runsAsKeys {
			if val := str(v, k); val != "" && (val == role.ARN || val == role.Name) {
				role.UsedBy = appendUnique(role.UsedBy, r.Address)
			}
			if unknown(v, k) && slices.Contains(r.refs[k], role.Address) {
				role.UsedBy = appendUnique(role.UsedBy, r.Address)
			}
		}
	}
	sort.Strings(role.UsedBy)
	role.CanAccess = ix.reach(role)
	sortFindings(role.Findings)
}

// reach lists grant edges from the role, its inline policy resources and attached in-state
// policies.
func (ix *iamIndex) reach(role *IAMRole) []Access {
	sources := map[string]string{role.Address: "inline policy"}
	for _, p := range role.Policies {
		if p.Kind == "inline" && p.Address != role.Address {
			sources[p.Address] = "inline policy " + p.Address
		}
		if pr := ix.policyByARN[p.ARN]; p.Kind == "attached" && p.Evaluated && pr != nil {
			sources[pr.Address] = "attached policy " + pr.Address
		}
	}
	out := []Access{}
	seen := map[string]bool{}
	for _, e := range ix.s.Edges {
		via, ok := sources[e.From]
		if !ok || !hasKind(e, EdgeGrants) || seen[e.To] || e.To == role.Address {
			continue
		}
		seen[e.To] = true
		out = append(out, Access{Address: e.To, Actions: e.Label, Via: via})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
}

// resourcePolicies lists every resource-based policy, public ones first.
func resourcePolicies(s *Snapshot) []*ResourcePolicy {
	out := []*ResourcePolicy{}
	for _, r := range s.Resources {
		if r.Mode == "data" {
			continue
		}
		for _, d := range r.Policies {
			if d.Kind != "resource" {
				continue
			}
			// The same findings as on the resource, for this document, so the two views agree.
			var findings []policy.Finding
			for _, f := range r.Findings {
				if f.Path == d.Path {
					findings = append(findings, f)
				}
			}
			rp := &ResourcePolicy{Address: r.Address, Type: r.Type, Path: d.Path, Principals: []Principal{}, Findings: findings}
			for _, st := range d.Statements {
				if !strings.EqualFold(st.Effect, "Allow") {
					continue
				}
				for _, p := range principalsOf(st.Principals, s) {
					rp.Public = rp.Public || p.Value == "*"
					rp.Principals = appendPrincipal(rp.Principals, p)
				}
			}
			out = append(out, rp)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Public != out[j].Public {
			return out[i].Public
		}
		return out[i].Address < out[j].Address
	})
	return out
}

// resolveAttached marks attached policies that are in the state (and so evaluated) and notes
// the ones that aren't.
func resolveAttached(role *IAMRole, policyByARN map[string]*Resource, s *Snapshot) {
	for i, p := range role.Policies {
		if p.Kind != "attached" {
			continue
		}
		if pr := policyByARN[p.ARN]; pr != nil {
			role.Policies[i].Evaluated = true
			role.Policies[i].Note = "in this state: " + pr.Address
			for _, d := range pr.Policies {
				role.Findings = append(role.Findings, policy.Analyze(d)...)
			}
			continue
		}
		name := p.ARN[strings.LastIndex(p.ARN, "/")+1:]
		if strings.Contains(p.ARN, ":iam::aws:policy/") {
			role.Policies[i].Note = "AWS-managed policy: its document isn't in the state, so it isn't evaluated"
			if f, ok := broadManagedFinding(p.ARN); ok {
				role.Findings = append(role.Findings, f)
			}
		} else {
			role.Policies[i].Note = "customer-managed policy outside this state: not evaluated"
		}
		role.NotEvaluated = append(role.NotEvaluated, "Attached policy "+name+" isn't evaluated (its document isn't in this state).")
	}
}

func principalsOf(m map[string][]string, s *Snapshot) []Principal {
	var out []Principal
	kinds := make([]string, 0, len(m))
	for k := range m {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, kind := range kinds {
		for _, v := range m[kind] {
			p := Principal{Kind: kind, Value: v}
			if strings.HasPrefix(v, "arn:") {
				pat := policy.CompilePattern(v)
				for _, r := range s.Resources {
					if a := str(valuesOf(r), "arn"); a != "" && pat.Match(a) {
						p.Address = r.Address
						break
					}
				}
			}
			out = append(out, p)
		}
	}
	return out
}

func appendPrincipal(list []Principal, p Principal) []Principal {
	for _, x := range list {
		if x.Kind == p.Kind && x.Value == p.Value {
			return list
		}
	}
	return append(list, p)
}

func hasKind(e *Edge, kind string) bool {
	return slices.Contains(e.Kinds, kind)
}

func sortFindings(fs []policy.Finding) {
	rank := map[string]int{policy.SeverityHigh: 0, policy.SeverityMedium: 1, policy.SeverityLow: 2}
	sort.SliceStable(fs, func(i, j int) bool { return rank[fs[i].Severity] < rank[fs[j].Severity] })
}
