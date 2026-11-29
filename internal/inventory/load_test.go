package inventory

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var fixedNow = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }

func loadFixture(t *testing.T, name string, opts Options) *Snapshot {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "fixtures", name))
	if err != nil {
		t.Fatal(err)
	}
	opts.Now = fixedNow
	snap, err := Load(data, opts)
	if err != nil {
		t.Fatalf("Load(%s): %v", name, err)
	}
	return snap
}

func byAddress(s *Snapshot) map[string]*Resource {
	out := map[string]*Resource{}
	for _, r := range s.Resources {
		out[r.Address] = r
	}
	return out
}

func edgeKinds(s *Snapshot, from, to string) []string {
	for _, e := range s.Edges {
		if e.From == from && e.To == to {
			return e.Kinds
		}
	}
	return nil
}

func TestLoadStateFindsEveryResourceAndModule(t *testing.T) {
	snap := loadFixture(t, "state.json", Options{Label: "state.json"})

	if snap.Source != SourceState || snap.Label != "state.json" || snap.TerraformVersion == "" {
		t.Fatalf("unexpected header: %+v", snap)
	}
	got := byAddress(snap)
	for _, addr := range []string{
		"terraform_data.network", "terraform_data.role", "terraform_data.table", "terraform_data.policy",
		"terraform_data.function[0]", "terraform_data.function[1]", "module.logs.terraform_data.group",
	} {
		if got[addr] == nil {
			t.Errorf("missing %s", addr)
		}
	}
	if m := got["module.logs.terraform_data.group"].Module; m != "module.logs" {
		t.Errorf("module = %q, want module.logs", m)
	}
	if snap.Summary.Resources != 7 || snap.Summary.Modules != 1 {
		t.Errorf("summary = %+v", snap.Summary)
	}
	if !snap.LoadedAt.Equal(fixedNow()) {
		t.Errorf("LoadedAt = %v", snap.LoadedAt)
	}
}

func TestLoadStateLinksRecordedDependencies(t *testing.T) {
	snap := loadFixture(t, "state.json", Options{})

	kinds := edgeKinds(snap, "terraform_data.function[0]", "terraform_data.role")
	if !contains(kinds, EdgeDependsOn) {
		t.Errorf("function[0] -> role kinds = %v, want depends_on", kinds)
	}
	if kinds := edgeKinds(snap, "terraform_data.policy", "terraform_data.table"); !contains(kinds, EdgeDependsOn) {
		t.Errorf("policy -> table kinds = %v, want depends_on", kinds)
	}
}

func TestLoadStateHidesSensitiveValues(t *testing.T) {
	snap := loadFixture(t, "state.json", Options{})

	fn := byAddress(snap)["terraform_data.function[0]"]
	raw, _ := json.Marshal(fn.Values)
	if strings.Contains(string(raw), "not-a-real-password") {
		t.Fatalf("sensitive value leaked: %s", raw)
	}
	input := fn.Values.(map[string]any)["input"].(map[string]any)
	if input["password"] != SensitivePlaceholder {
		t.Errorf("password = %v, want %q", input["password"], SensitivePlaceholder)
	}
}

func TestLoadMasksAccountIDsByDefault(t *testing.T) {
	snap := loadFixture(t, "state.json", Options{})
	raw, _ := json.Marshal(snap.Resources)
	if strings.Contains(string(raw), "123456789012") {
		t.Fatalf("account ID shown although masking is on")
	}
	if !strings.Contains(string(raw), "••••••••9012") {
		t.Errorf("masked account ID not found")
	}

	if url := snap.ConsoleURL("terraform_data.role"); !strings.Contains(url, "123456789012") {
		t.Errorf("console link %q should keep the real ARN for the redirect", url)
	}

	shown := loadFixture(t, "state.json", Options{ShowAccountIDs: true})
	raw, _ = json.Marshal(shown.Resources)
	if !strings.Contains(string(raw), "123456789012") {
		t.Errorf("account ID hidden although ShowAccountIDs is set")
	}
}

func TestLoadStateFindsPoliciesAndGrantEdges(t *testing.T) {
	snap := loadFixture(t, "state.json", Options{})
	got := byAddress(snap)

	role := got["terraform_data.role"]
	if len(role.Policies) == 0 || role.Policies[0].Kind != "trust" {
		t.Fatalf("role policies = %+v, want a trust policy", role.Policies)
	}
	pol := got["terraform_data.policy"]
	if len(pol.Policies) == 0 {
		t.Fatalf("policy resource has no parsed policy")
	}
	// The policy is attached to the role (its "role" input), and it grants access to the table.
	if kinds := edgeKinds(snap, "terraform_data.role", "terraform_data.table"); !contains(kinds, EdgeGrants) {
		t.Errorf("role -> table kinds = %v, want grants", kinds)
	}
}

func TestLoadCreatePlan(t *testing.T) {
	snap := loadFixture(t, "plan_create.json", Options{})

	if snap.Source != SourcePlan {
		t.Fatalf("source = %q", snap.Source)
	}
	if n := snap.Summary.Actions[ActionCreate]; n != 7 {
		t.Errorf("creates = %d, want 7", n)
	}
	fn := byAddress(snap)["terraform_data.function[1]"]
	vals := fn.Values.(map[string]any)
	if vals["output"] != UnknownPlaceholder {
		t.Errorf("output = %v, want %q", vals["output"], UnknownPlaceholder)
	}
	// Reference edges come from the configuration, including the module output.
	if kinds := edgeKinds(snap, "terraform_data.function[1]", "terraform_data.network"); !contains(kinds, EdgeReference) {
		t.Errorf("function[1] -> network kinds = %v, want reference", kinds)
	}
	if kinds := edgeKinds(snap, "terraform_data.policy", "terraform_data.table"); !contains(kinds, EdgeReference) {
		t.Errorf("policy -> table kinds = %v, want reference", kinds)
	}
}

func TestLoadChangePlanActions(t *testing.T) {
	snap := loadFixture(t, "plan_change.json", Options{})
	got := byAddress(snap)

	cases := map[string]string{
		"terraform_data.function[0]":               ActionReplace,
		"terraform_data.network":                   ActionUpdate,
		"terraform_data.role":                      ActionNoOp,
		"module.logs.terraform_data.group":         ActionDelete,
		"module.logs_removed.terraform_data.group": ActionCreate,
	}
	for addr, want := range cases {
		r := got[addr]
		if r == nil {
			t.Errorf("missing %s", addr)
			continue
		}
		if r.Action != want {
			t.Errorf("%s action = %q, want %q", addr, r.Action, want)
		}
	}
	if got["terraform_data.function[0]"].ActionReason == "" {
		t.Errorf("replace has no action reason")
	}
	// A deleted resource shows its last known values.
	if got["module.logs.terraform_data.group"].Values == nil {
		t.Errorf("deleted resource has no values")
	}
}

func TestLoadRejectsOtherJSON(t *testing.T) {
	for name, input := range map[string]string{
		"not json":       "nope",
		"no version":     `{"values":{}}`,
		"future version": `{"format_version":"2.0","values":{}}`,
		"future plan":    `{"format_version":"9.1","resource_changes":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Load([]byte(input), Options{}); err == nil {
				t.Fatalf("Load accepted %q", input)
			}
		})
	}
	_, err := Load([]byte(`{"values":{}}`), Options{})
	if !errors.Is(err, ErrNotTerraformJSON) {
		t.Errorf("err = %v, want ErrNotTerraformJSON", err)
	}
}

func TestLoadEmptyState(t *testing.T) {
	snap, err := Load([]byte(`{"format_version":"1.0"}`), Options{Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Resources) != 0 || len(snap.Notes) == 0 {
		t.Errorf("empty state = %+v", snap)
	}
	data, _ := json.Marshal(snap)
	if !strings.Contains(string(data), `"resources":[]`) || !strings.Contains(string(data), `"edges":[]`) {
		t.Errorf("empty lists must serialise as []: %s", data)
	}
}

func TestConfigAddressAndModule(t *testing.T) {
	cases := []struct{ addr, cfg, module string }{
		{"aws_s3_bucket.b", "aws_s3_bucket.b", ""},
		{"aws_s3_bucket.b[0]", "aws_s3_bucket.b", ""},
		{`module.a["x.y]"].aws_s3_bucket.b["k"]`, "module.a.aws_s3_bucket.b", `module.a["x.y]"]`},
		{"module.a[0].module.b.data.aws_iam_policy_document.d", "module.a.module.b.data.aws_iam_policy_document.d", "module.a[0].module.b"},
	}
	for _, c := range cases {
		if got := ConfigAddress(c.addr); got != c.cfg {
			t.Errorf("ConfigAddress(%q) = %q, want %q", c.addr, got, c.cfg)
		}
		if got := moduleOf(c.addr); got != c.module {
			t.Errorf("moduleOf(%q) = %q, want %q", c.addr, got, c.module)
		}
	}
}

func TestMaskAccountID(t *testing.T) {
	cases := map[string]string{
		"arn:aws:iam::123456789012:role/x":                            "arn:aws:iam::••••••••9012:role/x",
		"arn:aws:s3:::bucket-123456789012":                            "arn:aws:s3:::bucket-123456789012",
		"arn:aws-us-gov:lambda:us-gov-west-1:123456789012:function:f": "arn:aws-us-gov:lambda:us-gov-west-1:••••••••9012:function:f",
		"123456789012":            "••••••••9012",
		"plain text 123456789012": "plain text 123456789012",
	}
	for in, want := range cases {
		if got := MaskAccountID(in); got != want {
			t.Errorf("MaskAccountID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHideSecretsCatchesUnmarkedCredentials(t *testing.T) {
	in := map[string]any{
		"db_password": "hunter2",
		"token":       "",
		"name":        "ok",
		"nested":      []any{map[string]any{"client_secret": "x", "secret_arn": "arn:aws:secretsmanager:..."}},
	}
	out := hideSecrets(in, 0).(map[string]any)
	if out["db_password"] != HiddenPlaceholder || out["name"] != "ok" || out["token"] != "" {
		t.Errorf("hideSecrets = %v", out)
	}
	nested := out["nested"].([]any)[0].(map[string]any)
	if nested["client_secret"] != HiddenPlaceholder {
		t.Errorf("nested client_secret = %v", nested["client_secret"])
	}
	if nested["secret_arn"] == HiddenPlaceholder {
		t.Errorf("an ARN reference to a secret should stay visible")
	}
}

func contains(list []string, s string) bool {
	return slices.Contains(list, s)
}
