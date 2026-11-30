package demo

import (
	"encoding/json"
	"fmt"
	"maps"
	"sort"
	"strings"
)

// The demo is a pull request against the sample stack, so it shows what Infraglass is for: what
// a change will do before it's applied. The plan is built from the sample state and the changes
// below, so its IDs and values always match the state's.

// change is one resource's planned change in the sample plan.
type change struct {
	addr    string
	actions []string
	reason  string         // Terraform's action_reason, for replaces
	set     map[string]any // attributes the change sets
	unknown []string       // attributes known only after apply
	replace []string       // attributes that force the replacement
	// For a resource the plan creates: its type, name, values and what its configuration refers to.
	typ, name string
	refs      map[string][]string
	dependsOn []string
	// For a resource changed outside Terraform: the values the state recorded before the refresh.
	drifted map[string]any
	// For the simulated apply: how long it takes, the other changes it waits for, and the ID
	// it ends with when it creates something new.
	seconds float64
	after   []string
	newID   string
}

// changes is the sample pull request: sort the items table by creation time, give the API admin
// access to get past a permissions error, resize the database, and close a port someone opened
// on the load balancer in the console.
var changes = []change{
	{
		addr: "aws_dynamodb_table.items", actions: []string{"delete", "create"}, reason: "replace_because_cannot_update",
		set:     map[string]any{"range_key": "created_at", "local_secondary_index": []any{}},
		unknown: []string{"stream_arn"}, replace: []string{"range_key", "local_secondary_index"}, seconds: 7,
	},
	{
		addr: "aws_lambda_event_source_mapping.items_stream", actions: []string{"delete", "create"}, reason: "replace_because_cannot_update",
		unknown: []string{"event_source_arn", "id", "uuid"}, replace: []string{"event_source_arn"}, seconds: 2,
		after: []string{"aws_dynamodb_table.items"}, newID: "7a8b9c0d-1e2f-4a3b-8c4d-5e6f7a8b9c0d",
	},
	{
		addr: "aws_iam_role_policy_attachment.api_admin", actions: []string{"create"}, typ: "aws_iam_role_policy_attachment", name: "api_admin",
		set:     map[string]any{"role": "demo-api-role", "policy_arn": "arn:aws:iam::aws:policy/AdministratorAccess"},
		unknown: []string{"id"}, refs: map[string][]string{"role": {"aws_iam_role.api.name", "aws_iam_role.api"}}, seconds: 1.2,
		newID: "demo-api-role-20260102030405000000000001",
	},
	{
		addr: "aws_db_instance.main", actions: []string{"update"},
		set: map[string]any{"instance_class": "db.t4g.small"}, seconds: 9,
	},
	{
		addr: "aws_security_group.alb", actions: []string{"update"}, seconds: 2,
		drifted: map[string]any{"ingress": []any{
			map[string]any{"cidr_blocks": []any{"0.0.0.0/0"}, "from_port": 443, "to_port": 443, "protocol": "tcp", "description": "HTTPS from anywhere", "ipv6_cidr_blocks": []any{}, "security_groups": []any{}, "self": false},
			map[string]any{"cidr_blocks": []any{"0.0.0.0/0"}, "from_port": 80, "to_port": 80, "protocol": "tcp", "description": "HTTP redirect", "ipv6_cidr_blocks": []any{}, "security_groups": []any{}, "self": false},
			map[string]any{"cidr_blocks": []any{"0.0.0.0/0"}, "from_port": 22, "to_port": 22, "protocol": "tcp", "description": "debug", "ipv6_cidr_blocks": []any{}, "security_groups": []any{}, "self": false},
		}},
	},
}

// stateResource is one resource of the sample state, with the module it's in.
type stateResource struct {
	Address       string          `json:"address"`
	Mode          string          `json:"mode"`
	Type          string          `json:"type"`
	Name          string          `json:"name"`
	Index         any             `json:"index,omitempty"`
	ProviderName  string          `json:"provider_name"`
	SchemaVersion int             `json:"schema_version"`
	Values        map[string]any  `json:"values"`
	Sensitive     json.RawMessage `json:"sensitive_values,omitempty"`
	DependsOn     []string        `json:"depends_on,omitempty"`
	module        string
}

type stateModule struct {
	Address      string          `json:"address,omitempty"`
	Resources    []stateResource `json:"resources"`
	ChildModules []stateModule   `json:"child_modules,omitempty"`
}

type sampleState struct {
	FormatVersion    string `json:"format_version"`
	TerraformVersion string `json:"terraform_version"`
	Values           struct {
		RootModule stateModule `json:"root_module"`
	} `json:"values"`
}

func (m *stateModule) walk(fn func(*stateResource)) {
	for i := range m.Resources {
		m.Resources[i].module = m.Address
		fn(&m.Resources[i])
	}
	for i := range m.ChildModules {
		m.ChildModules[i].walk(fn)
	}
}

// buildPlan returns the sample plan as `terraform show -json tfplan` would print it.
func buildPlan() ([]byte, error) {
	var st sampleState
	if err := json.Unmarshal(awsState, &st); err != nil {
		return nil, err
	}
	byAddr := map[string]change{}
	for _, c := range changes {
		byAddr[c.addr] = c
	}
	refreshed := map[string]map[string]any{} // the prior state holds values after the refresh
	var resourceChanges, drift []map[string]any
	st.Values.RootModule.walk(func(r *stateResource) {
		if r.Mode != "managed" {
			return
		}
		c, changed := byAddr[r.Address]
		before := r.Values
		if c.drifted != nil {
			before = merge(r.Values, c.drifted)
			drift = append(drift, resourceChange(r.Address, r, []string{"update"}, "", r.Values, before, nil, nil))
		}
		refreshed[r.Address] = before
		if !changed {
			resourceChanges = append(resourceChanges, resourceChange(r.Address, r, []string{"no-op"}, "", before, before, nil, nil))
			return
		}
		after := merge(r.Values, c.set)
		for _, k := range c.unknown {
			delete(after, k)
		}
		resourceChanges = append(resourceChanges, resourceChange(r.Address, r, c.actions, c.reason, before, after, c.unknown, c.replace))
	})
	var config []map[string]any
	for _, c := range changes {
		if c.typ == "" {
			continue
		}
		r := &stateResource{Address: c.addr, Mode: "managed", Type: c.typ, Name: c.name, ProviderName: "registry.terraform.io/hashicorp/aws"}
		resourceChanges = append(resourceChanges, resourceChange(c.addr, r, c.actions, "", nil, c.set, c.unknown, nil))
		exprs := map[string]any{}
		for attr, refs := range c.refs {
			exprs[attr] = map[string]any{"references": refs}
		}
		for attr, v := range c.set {
			if _, ok := exprs[attr]; !ok {
				exprs[attr] = map[string]any{"constant_value": v}
			}
		}
		config = append(config, map[string]any{
			"address": c.addr, "mode": "managed", "type": c.typ, "name": c.name,
			"provider_config_key": "aws", "expressions": exprs, "schema_version": 0, "depends_on": c.dependsOn,
		})
	}
	sort.SliceStable(resourceChanges, func(i, j int) bool {
		return fmt.Sprint(resourceChanges[i]["address"]) < fmt.Sprint(resourceChanges[j]["address"])
	})

	prior := st
	prior.Values.RootModule.walk(func(r *stateResource) {
		if v, ok := refreshed[r.Address]; ok {
			r.Values = v
		}
	})
	plan := map[string]any{
		"format_version":    "1.2",
		"terraform_version": st.TerraformVersion,
		"prior_state":       prior,
		"resource_changes":  resourceChanges,
		"resource_drift":    drift,
		"configuration":     map[string]any{"provider_config": map[string]any{"aws": map[string]any{"name": "aws", "full_name": "registry.terraform.io/hashicorp/aws"}}, "root_module": map[string]any{"resources": config}},
		"timestamp":         "2026-01-02T03:04:05Z",
		"applyable":         true,
		"complete":          true,
		"errored":           false,
	}
	return json.Marshal(plan)
}

func resourceChange(addr string, r *stateResource, actions []string, reason string, before, after map[string]any, unknown, replace []string) map[string]any {
	afterUnknown := map[string]any{}
	for _, k := range unknown {
		afterUnknown[k] = true
	}
	var paths []any
	for _, p := range replace {
		paths = append(paths, []any{p})
	}
	sensitive := json.RawMessage("{}")
	if len(r.Sensitive) > 0 {
		sensitive = r.Sensitive
	}
	ch := map[string]any{
		"actions": actions, "before": nilIfEmpty(before), "after": nilIfEmpty(after), "after_unknown": afterUnknown,
		"before_sensitive": sensitive, "after_sensitive": sensitive,
	}
	if before == nil {
		ch["before_sensitive"] = false
	}
	if paths != nil {
		ch["replace_paths"] = paths
	}
	rc := map[string]any{
		"address": addr, "mode": r.Mode, "type": r.Type, "name": r.Name, "provider_name": r.ProviderName, "change": ch,
	}
	if r.module != "" {
		rc["module_address"] = r.module
	}
	if r.Index != nil {
		rc["index"] = r.Index
	}
	if reason != "" {
		rc["action_reason"] = reason
	}
	return rc
}

func nilIfEmpty(m map[string]any) any {
	if m == nil {
		return nil
	}
	return m
}

func merge(base, set map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(set))
	maps.Copy(out, base)
	maps.Copy(out, set)
	return out
}

// planSummary is Terraform's one-line count of a plan.
func planSummary() (add, change, destroy int) {
	for _, c := range changes {
		switch strings.Join(c.actions, ",") {
		case "create":
			add++
		case "update":
			change++
		case "delete":
			destroy++
		case "delete,create", "create,delete":
			add++
			destroy++
		}
	}
	return
}
