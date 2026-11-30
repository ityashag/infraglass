package inventory

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/ityashag/infraglass/internal/policy"
)

// ErrNotTerraformJSON means the input is neither `terraform show -json` state nor plan output.
var ErrNotTerraformJSON = errors.New("not Terraform JSON: expected the output of `terraform show -json`")

// Load reads the output of `terraform show -json` (state) or `terraform show -json <planfile>`
// (plan) and builds a snapshot. The format version is checked by terraform-json: a major version
// it does not know is refused instead of being misread.
func Load(data []byte, opts Options) (*Snapshot, error) {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotTerraformJSON, err)
	}
	if _, ok := probe["format_version"]; !ok {
		return nil, ErrNotTerraformJSON
	}
	_, isPlan := probe["resource_changes"]
	if _, ok := probe["planned_values"]; ok {
		isPlan = true
	}
	if isPlan {
		var plan tfjson.Plan
		if err := decode(data, &plan); err != nil {
			return nil, fmt.Errorf("reading plan JSON: %w", err)
		}
		snap := FromPlan(&plan, opts)
		if errored, _ := strconv.ParseBool(string(probe["errored"])); errored {
			snap.Notes = append(snap.Notes, "Terraform reported errors while planning, so this plan can't be applied.")
		}
		return snap, nil
	}
	var state tfjson.State
	if err := decode(data, &state); err != nil {
		return nil, fmt.Errorf("reading state JSON: %w", err)
	}
	return FromState(&state, opts), nil
}

func decode(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	return d.Decode(v)
}

// FromState builds a snapshot of current state.
func FromState(state *tfjson.State, opts Options) *Snapshot {
	snap := &Snapshot{
		Source:           SourceState,
		Label:            opts.Label,
		FormatVersion:    state.FormatVersion,
		TerraformVersion: state.TerraformVersion,
		LoadedAt:         opts.now(),
	}
	deps := map[string][]string{}
	if state.Values != nil && state.Values.RootModule != nil {
		walkStateModule(state.Values.RootModule, func(r *tfjson.StateResource) {
			res := fromStateResource(r)
			snap.Resources = append(snap.Resources, res)
			deps[res.Address] = r.DependsOn
		})
	} else {
		snap.Notes = append(snap.Notes, "The state is empty: nothing has been applied yet.")
	}
	snap.Checks = checksFrom(state.Checks, func(s string) string { return s })
	b := newBuilder(snap)
	for addr, list := range deps {
		for _, dep := range list {
			b.linkConfig(addr, dep, EdgeDependsOn)
		}
	}
	b.finish(opts)
	return snap
}

// FromPlan builds a snapshot of what a saved plan will do.
func FromPlan(plan *tfjson.Plan, opts Options) *Snapshot {
	snap := &Snapshot{
		Source:           SourcePlan,
		Label:            opts.Label,
		FormatVersion:    plan.FormatVersion,
		TerraformVersion: plan.TerraformVersion,
		LoadedAt:         opts.now(),
	}
	seen := map[string]bool{}
	for _, rc := range plan.ResourceChanges {
		res := fromResourceChange(rc)
		snap.Resources = append(snap.Resources, res)
		seen[res.Address] = true
	}
	// Data sources that were read during planning appear only in the prior state.
	deps := map[string][]string{}
	if plan.PriorState != nil && plan.PriorState.Values != nil && plan.PriorState.Values.RootModule != nil {
		walkStateModule(plan.PriorState.Values.RootModule, func(r *tfjson.StateResource) {
			if seen[r.Address] {
				deps[r.Address] = r.DependsOn
				return
			}
			if r.Mode == tfjson.DataResourceMode {
				res := fromStateResource(r)
				res.Action = ActionRead
				snap.Resources = append(snap.Resources, res)
				seen[res.Address] = true
			}
		})
	}
	snap.Drift = driftFrom(plan.ResourceDrift)
	snap.Checks = checksFrom(plan.Checks, func(s string) string { return s })
	if plan.Complete != nil && !*plan.Complete {
		snap.Notes = append(snap.Notes, "This plan is incomplete: some changes were deferred to a later plan.")
	}
	b := newBuilder(snap)
	b.priorHigh = priorHighFindings(plan.PriorState, opts)
	for addr, list := range deps {
		for _, dep := range list {
			b.linkConfig(addr, dep, EdgeDependsOn)
		}
	}
	if plan.Config != nil && plan.Config.RootModule != nil {
		b.linkConfiguration(plan.Config.RootModule)
	}
	b.finish(opts)
	return snap
}

// priorHighFindings lists the high findings ("address rule") the state already had before the
// plan, so an update is only blamed for the risks it brings in.
func priorHighFindings(prior *tfjson.State, opts Options) map[string]bool {
	out := map[string]bool{}
	if prior == nil || prior.Values == nil || prior.Values.RootModule == nil {
		return out
	}
	for _, r := range FromState(prior, Options{ShowAccountIDs: opts.ShowAccountIDs, Now: opts.Now}).Resources {
		for _, f := range r.Findings {
			if f.Severity == policy.SeverityHigh {
				out[r.Address+" "+f.Rule] = true
			}
		}
	}
	return out
}

func walkStateModule(m *tfjson.StateModule, f func(*tfjson.StateResource)) {
	for _, r := range m.Resources {
		f(r)
	}
	for _, child := range m.ChildModules {
		walkStateModule(child, f)
	}
}

func fromStateResource(r *tfjson.StateResource) *Resource {
	var sens any
	if len(r.SensitiveValues) > 0 {
		_ = json.Unmarshal(r.SensitiveValues, &sens)
	}
	raw := normalise(r.AttributeValues)
	addr := r.Address
	if r.DeposedKey != "" {
		addr += " (deposed " + r.DeposedKey + ")"
	}
	shown := applySensitive(raw, sens)
	return &Resource{
		Address:    addr,
		Module:     moduleOf(r.Address),
		Mode:       string(r.Mode),
		Type:       r.Type,
		Name:       r.Name,
		Index:      r.Index,
		Provider:   r.ProviderName,
		Tainted:    r.Tainted,
		Deposed:    r.DeposedKey,
		Values:     shown,
		raw:        asMap(shown),
		configAddr: ConfigAddress(r.Address),
	}
}

func fromResourceChange(rc *tfjson.ResourceChange) *Resource {
	addr := rc.Address
	if rc.DeposedKey != "" {
		addr += " (deposed " + rc.DeposedKey + ")"
	}
	res := &Resource{
		Address:      addr,
		Module:       rc.ModuleAddress,
		Mode:         string(rc.Mode),
		Type:         rc.Type,
		Name:         rc.Name,
		Index:        rc.Index,
		Provider:     rc.ProviderName,
		Deposed:      rc.DeposedKey,
		ActionReason: string(rc.ActionReason),
		configAddr:   ConfigAddress(rc.Address),
	}
	if rc.Change == nil {
		return res
	}
	res.Action = actionOf(rc.Change.Actions)
	if res.Action == ActionDelete || res.Action == ActionForget {
		before := normalise(rc.Change.Before)
		res.Values = applySensitive(before, normalise(rc.Change.BeforeSensitive))
		res.raw = asMap(res.Values)
		return res
	}
	after := normalise(rc.Change.After)
	shown := applySensitive(after, normalise(rc.Change.AfterSensitive))
	res.raw = asMap(shown)
	res.Values = applyUnknown(shown, normalise(rc.Change.AfterUnknown))
	if res.Action == ActionUpdate || res.Action == ActionReplace {
		before := normalise(rc.Change.Before)
		shownBefore := hideSecrets(applySensitive(before, normalise(rc.Change.BeforeSensitive)), 0)
		res.Changes, res.ChangesTruncated = diffValues(before, after, shownBefore, hideSecrets(res.Values, 0), asSlice(normalise(rc.Change.ReplacePaths)))
	}
	return res
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func actionOf(a tfjson.Actions) string {
	has := map[tfjson.Action]bool{}
	for _, x := range a {
		has[x] = true
	}
	switch {
	case has[tfjson.ActionCreate] && has[tfjson.ActionDelete]:
		return ActionReplace
	case has[tfjson.ActionCreate]:
		return ActionCreate
	case has[tfjson.ActionDelete]:
		return ActionDelete
	case has[tfjson.ActionUpdate]:
		return ActionUpdate
	case has[tfjson.ActionRead]:
		return ActionRead
	case has[tfjson.ActionForget]:
		return ActionForget
	default:
		return ActionNoOp
	}
}

// normalise turns json.Number into float64 or int64-safe values the page can show, and leaves
// everything else as is.
func normalise(v any) any {
	switch t := v.(type) {
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i
		}
		if f, err := t.Float64(); err == nil {
			return f
		}
		return t.String()
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, item := range t {
			out[k] = normalise(item)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = normalise(item)
		}
		return out
	}
	return v
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// ConfigAddress strips instance keys: module.a["x"].aws_s3_bucket.b[0] becomes
// module.a.aws_s3_bucket.b. Keys are parsed, so a "]" inside a quoted key is handled.
func ConfigAddress(addr string) string {
	var b strings.Builder
	inKey, inQuote, escaped := false, false, false
	for _, r := range addr {
		switch {
		case inQuote:
			switch {
			case escaped:
				escaped = false
			case r == '\\':
				escaped = true
			case r == '"':
				inQuote = false
			}
		case inKey:
			switch r {
			case '"':
				inQuote = true
			case ']':
				inKey = false
			}
		case r == '[':
			inKey = true
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// moduleOf returns the module part of a resource address, with its instance keys
// ("" for the root module).
func moduleOf(addr string) string {
	segs := splitAddress(addr)
	n := 0
	for n+1 < len(segs) && segs[n] == "module" {
		n += 2
	}
	return strings.Join(segs[:n], ".")
}

// splitAddress splits an address on the dots that are outside instance keys.
func splitAddress(addr string) []string {
	var segs []string
	var cur strings.Builder
	inKey, inQuote, escaped := false, false, false
	for _, r := range addr {
		switch {
		case inQuote:
			switch {
			case escaped:
				escaped = false
			case r == '\\':
				escaped = true
			case r == '"':
				inQuote = false
			}
		case inKey:
			switch r {
			case '"':
				inQuote = true
			case ']':
				inKey = false
			}
		case r == '[':
			inKey = true
		case r == '.':
			segs = append(segs, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteRune(r)
	}
	return append(segs, cur.String())
}

// ConsolePrefix starts every AWS console link. The server redirects only to URLs with it.
const ConsolePrefix = "https://console.aws.amazon.com/go/view?arn="

// consoleURL builds a best-effort AWS console link from an ARN, using the console's
// open-by-ARN redirect (commercial partition only).
func consoleURL(arn string) string {
	if !strings.HasPrefix(arn, "arn:aws:") {
		return ""
	}
	return ConsolePrefix + url.QueryEscape(arn)
}

// sortResources orders resources by module, then address, so output is stable.
func sortResources(rs []*Resource) {
	sort.SliceStable(rs, func(i, j int) bool {
		if rs[i].Module != rs[j].Module {
			return rs[i].Module < rs[j].Module
		}
		return rs[i].Address < rs[j].Address
	})
}
