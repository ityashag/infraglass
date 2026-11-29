package inventory

import (
	"encoding/json"
	"strings"
	"testing"
)

func changesOf(t *testing.T, s *Snapshot, addr string) []Change {
	t.Helper()
	r := byAddress(s)[addr]
	if r == nil {
		t.Fatalf("missing %s", addr)
	}
	return r.Changes
}

func findChange(cs []Change, path string) *Change {
	for i := range cs {
		if cs[i].Path == path {
			return &cs[i]
		}
	}
	return nil
}

func TestPlanUpdateListsChangedAttributes(t *testing.T) {
	snap := loadFixture(t, "plan_change.json", Options{})

	cs := changesOf(t, snap, "terraform_data.network")
	c := findChange(cs, "input.id")
	if c == nil || c.Kind != ChangeUpdate || c.Before != "net-0a1b2c3d4e5f" || c.After != "net-9f8e7d6c5b4a" {
		t.Fatalf("input.id change = %+v (all: %+v)", c, cs)
	}
	out := findChange(cs, "output")
	if out == nil || out.After != UnknownPlaceholder || out.Kind != ChangeUpdate {
		t.Errorf("output should change to unknown: %+v", out)
	}
	if out != nil {
		if m, ok := out.Before.(map[string]any); !ok || m["id"] != "net-0a1b2c3d4e5f" {
			t.Errorf("output's before should be the whole object: %+v", out.Before)
		}
	}
	if findChange(cs, "output.id") != nil || findChange(cs, "output.cidr") != nil {
		t.Errorf("children of a value that became unknown are listed separately: %+v", cs)
	}
	if findChange(cs, "input.cidr") != nil {
		t.Errorf("an unchanged attribute is listed")
	}
}

func TestPlanReplaceMarksForcingAttribute(t *testing.T) {
	snap := loadFixture(t, "plan_change.json", Options{})
	cs := changesOf(t, snap, "terraform_data.function[0]")
	c := findChange(cs, "triggers_replace[0]")
	if c == nil || !c.ForcesReplacement || c.Before != "v1" || c.After != "v2" {
		t.Fatalf("triggers_replace[0] = %+v (all: %+v)", c, cs)
	}
	for _, ch := range cs {
		if strings.HasPrefix(ch.Path, "input") && ch.ForcesReplacement {
			t.Errorf("%s wrongly marked as forcing replacement", ch.Path)
		}
	}
}

func TestPlanCreateAndDeleteHaveNoChangeList(t *testing.T) {
	snap := loadFixture(t, "plan_change.json", Options{})
	for _, addr := range []string{"module.logs.terraform_data.group", "module.logs_removed.terraform_data.group", "terraform_data.role"} {
		if cs := changesOf(t, snap, addr); len(cs) != 0 {
			t.Errorf("%s has changes %+v", addr, cs)
		}
	}
}

func TestDiffShowsChangedSecretsMasked(t *testing.T) {
	before := map[string]any{"password": "old", "tags": map[string]any{"a": "1"}, "rules": []any{}, "same": "x"}
	after := map[string]any{"password": "new", "tags": map[string]any{"a": "1", "b": "2"}, "rules": []any{"r1"}, "same": "x"}
	shownBefore := map[string]any{"password": SensitivePlaceholder, "tags": map[string]any{"a": "1"}, "rules": []any{}, "same": "x"}
	shownAfter := map[string]any{"password": SensitivePlaceholder, "tags": map[string]any{"a": "1", "b": "2"}, "rules": []any{"r1"}, "same": "x"}
	cs, truncated := diffValues(before, after, shownBefore, shownAfter, nil)
	if truncated != 0 {
		t.Fatalf("truncated %d", truncated)
	}
	pw := findChange(cs, "password")
	if pw == nil || pw.Before != SensitivePlaceholder || pw.After != SensitivePlaceholder {
		t.Errorf("a changed secret must show as a masked change: %+v", pw)
	}
	if c := findChange(cs, "tags.b"); c == nil || c.Kind != ChangeAdd || c.After != "2" {
		t.Errorf("tags.b = %+v", c)
	}
	// An empty list that gains items shows as one change of the whole list.
	if c := findChange(cs, "rules"); c == nil || c.Kind != ChangeUpdate || len(c.After.([]any)) != 1 {
		t.Errorf("rules = %+v", c)
	}
	if findChange(cs, "same") != nil || findChange(cs, "tags.a") != nil {
		t.Errorf("unchanged values listed: %+v", cs)
	}
	data, _ := json.Marshal(cs)
	if strings.Contains(string(data), "old") || strings.Contains(string(data), "new") {
		t.Errorf("secret values leaked: %s", data)
	}
}

func TestDiffIsCapped(t *testing.T) {
	before, after := map[string]any{}, map[string]any{}
	for i := range maxChanges + 25 {
		k := "k" + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + "_" + itoa3(i)
		before[k] = "a"
		after[k] = "b"
	}
	cs, truncated := diffValues(before, after, before, after, nil)
	if len(cs) != maxChanges || truncated != 25 {
		t.Errorf("kept %d, truncated %d", len(cs), truncated)
	}
}

func itoa3(i int) string {
	return string(rune('0'+i/100%10)) + string(rune('0'+i/10%10)) + string(rune('0'+i%10))
}

func TestReplacePathSet(t *testing.T) {
	got := replacePathSet([]any{[]any{"triggers_replace"}, []any{"rule", int64(0), "port"}, "bad"})
	if len(got) != 2 || got[0] != "triggers_replace" || got[1] != "rule[0].port" {
		t.Errorf("replacePathSet = %v", got)
	}
	if !forcedBy("rule[0].port", got) || !forcedBy("triggers_replace[1]", got) || forcedBy("rules", got) {
		t.Errorf("forcedBy wrong")
	}
}

func TestDiffMasksAccountIDs(t *testing.T) {
	snap, err := Load([]byte(`{"format_version":"1.2","resource_changes":[{"address":"a.b","mode":"managed","type":"a","name":"b","change":{"actions":["update"],
	"before":{"role":"arn:aws:iam::123456789012:role/old"},"after":{"role":"arn:aws:iam::123456789012:role/new"},"after_unknown":{}}}]}`), Options{Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(snap.Resources[0].Changes)
	if strings.Contains(string(data), "123456789012") || !strings.Contains(string(data), "role/new") {
		t.Errorf("changes = %s", data)
	}
}

func TestDiffBetweenSnapshots(t *testing.T) {
	create := loadFixture(t, "plan_create.json", Options{})
	state := loadFixture(t, "state.json", Options{})
	d := Diff(create, state)
	if len(d.Added) != 0 || len(d.Removed) != 0 || len(d.Changed) == 0 {
		t.Fatalf("diff = %+v", d)
	}
	// Planned values become known after the apply: the outputs and ids change from unknown.
	found := false
	for _, c := range d.Changed {
		if c.Address == "terraform_data.network" {
			for _, ch := range c.Changes {
				if ch.Path == "id" && ch.Before == UnknownPlaceholder {
					found = true
				}
			}
		}
	}
	if !found {
		t.Errorf("terraform_data.network's id should go from unknown to known: %+v", d.Changed)
	}
	same := Diff(state, state)
	if len(same.Changed)+len(same.Added)+len(same.Removed) != 0 || same.Same != len(state.Resources) {
		t.Errorf("a state differs from itself: %+v", same)
	}
	change := loadFixture(t, "plan_change.json", Options{})
	d = Diff(state, change)
	if strings.Join(d.Added, ",") != "module.logs_removed.terraform_data.group" {
		t.Errorf("added = %v", d.Added)
	}
}
