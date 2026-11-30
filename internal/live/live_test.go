package live

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "fixtures", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func replay(t *testing.T, name string) *Run {
	t.Helper()
	run := NewRun("test", nil)
	sc := bufio.NewScanner(bytes.NewReader(fixture(t, name)))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		run.Apply(sc.Bytes())
	}
	return run
}

func TestCreateApplySucceeds(t *testing.T) {
	run := replay(t, "apply_create.jsonl")

	if run.Status != StatusSucceeded || run.Operation != "apply" {
		t.Fatalf("status = %q, operation = %q", run.Status, run.Operation)
	}
	if run.TerraformVersion == "" || !strings.HasPrefix(run.UIVersion, "1.") {
		t.Errorf("versions = %q / %q", run.TerraformVersion, run.UIVersion)
	}
	if run.Summary == nil || run.Summary.Add != 7 {
		t.Errorf("summary = %+v", run.Summary)
	}
	if len(run.Resources) != 7 {
		t.Errorf("tracked %d resources, want 7", len(run.Resources))
	}
	for addr, st := range run.Resources {
		if st.Phase != PhaseComplete {
			t.Errorf("%s phase = %q, want complete", addr, st.Phase)
		}
		if st.Action != "create" {
			t.Errorf("%s action = %q", addr, st.Action)
		}
		if st.IDValue == "" {
			t.Errorf("%s has no ID", addr)
		}
	}
	fn := run.Resources["terraform_data.function[0]"]
	if fn.Started == nil || fn.Ended == nil || fn.Ended.Before(*fn.Started) {
		t.Errorf("function[0] times = %v .. %v", fn.Started, fn.Ended)
	}
	if len(run.Log) == 0 || run.Skipped != 0 {
		t.Errorf("log = %d lines, skipped = %d", len(run.Log), run.Skipped)
	}
}

func TestChangeApplyTracksReplaceAndDelete(t *testing.T) {
	run := replay(t, "apply_change.jsonl")

	if run.Status != StatusSucceeded {
		t.Fatalf("status = %q", run.Status)
	}
	cases := map[string]string{
		"terraform_data.function[0]":               "replace",
		"terraform_data.network":                   "update",
		"module.logs.terraform_data.group":         "delete",
		"module.logs_removed.terraform_data.group": "create",
	}
	for addr, action := range cases {
		st := run.Resources[addr]
		if st == nil {
			t.Errorf("missing %s", addr)
			continue
		}
		if st.Action != action || st.Phase != PhaseComplete {
			t.Errorf("%s = %s/%s, want %s/complete", addr, st.Action, st.Phase, action)
		}
	}
}

func TestReplaceIsApplyingBetweenItsTwoHalves(t *testing.T) {
	run := NewRun("r", nil)
	lines := []string{
		`{"type":"version","ui":"1.3","terraform":"1.17.2"}`,
		`{"type":"planned_change","change":{"resource":{"addr":"a.b"},"action":"replace"}}`,
		`{"type":"apply_start","hook":{"resource":{"addr":"a.b"},"action":"delete"}}`,
		`{"type":"apply_complete","hook":{"resource":{"addr":"a.b"},"action":"delete"}}`,
	}
	for _, l := range lines {
		run.Apply([]byte(l))
	}
	if st := run.Resources["a.b"]; st.Phase != PhaseApplying {
		t.Fatalf("after the delete half, phase = %q, want applying", st.Phase)
	}
	run.Apply([]byte(`{"type":"apply_start","hook":{"resource":{"addr":"a.b"},"action":"create"}}`))
	run.Apply([]byte(`{"type":"apply_complete","hook":{"resource":{"addr":"a.b"},"action":"create","id_key":"id","id_value":"x"}}`))
	if st := run.Resources["a.b"]; st.Phase != PhaseComplete {
		t.Errorf("after the create half, phase = %q, want complete", st.Phase)
	}
}

func TestErroredApplyFails(t *testing.T) {
	run := replay(t, "apply_errored.jsonl")

	if run.Status != StatusFailed {
		t.Fatalf("status = %q, want failed", run.Status)
	}
	st := run.Resources["terraform_data.broken"]
	if st == nil || st.Phase != PhaseErrored || len(st.Errors) == 0 {
		t.Fatalf("broken = %+v", st)
	}
	if len(run.Diagnostics) == 0 || run.Diagnostics[0].Severity != "error" {
		t.Errorf("diagnostics = %+v", run.Diagnostics)
	}
}

func TestUnsupportedMajorVersionStops(t *testing.T) {
	run := NewRun("r", nil)
	run.Apply([]byte(`{"type":"version","ui":"2.0","terraform":"9.0.0"}`))
	run.Apply([]byte(`{"type":"apply_start","hook":{"resource":{"addr":"a.b"},"action":"create"}}`))
	if run.Status != StatusUnsupported || len(run.Resources) != 0 {
		t.Errorf("status = %q, resources = %d", run.Status, len(run.Resources))
	}
}

func TestPlanStreamIsPlanned(t *testing.T) {
	run := NewRun("r", nil)
	run.Apply([]byte(`{"type":"version","ui":"1.3"}`))
	run.Apply([]byte(`{"type":"planned_change","change":{"resource":{"addr":"a.b"},"action":"create"}}`))
	run.Apply([]byte(`{"type":"change_summary","changes":{"add":1,"operation":"plan"}}`))
	if run.Status != StatusPlanned || run.Resources["a.b"].Phase != PhasePending {
		t.Errorf("status = %q, phase = %q", run.Status, run.Resources["a.b"].Phase)
	}
}

func TestNonJSONLinesAreSkipped(t *testing.T) {
	run := NewRun("r", nil)
	run.Apply([]byte("Error: unknown flag"))
	run.Apply([]byte(`{"no_type":true}`))
	run.Apply([]byte("   "))
	if run.Skipped != 2 || run.Messages != 0 {
		t.Errorf("skipped = %d, messages = %d", run.Skipped, run.Messages)
	}
}

func TestMaskIsAppliedToKeptText(t *testing.T) {
	run := NewRun("r", func(s string) string { return strings.ReplaceAll(s, "123456789012", "X") })
	run.Apply([]byte(`{"type":"version","ui":"1.3"}`))
	run.Apply([]byte(`{"@message":"a.b: Creation complete [id=arn:aws:iam::123456789012:role/r]","type":"apply_complete","hook":{"resource":{"addr":"a.b"},"action":"create","id_key":"arn","id_value":"arn:aws:iam::123456789012:role/r"}}`))
	data := run.Clone()
	if strings.Contains(data.Resources["a.b"].IDValue, "123456789012") || strings.Contains(data.Log[0].Text, "123456789012") {
		t.Errorf("unmasked text kept: %+v / %+v", data.Resources["a.b"], data.Log)
	}
}

func TestLogIsBounded(t *testing.T) {
	run := NewRun("r", nil)
	run.Apply([]byte(`{"type":"version","ui":"1.3"}`))
	for range maxLogLines + 50 {
		run.Apply([]byte(`{"@message":"x","type":"log"}`))
	}
	if len(run.Log) != maxLogLines {
		t.Errorf("log has %d lines, want %d", len(run.Log), maxLogLines)
	}
}

func TestWatcherFollowsGrowingAndTruncatedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "run.jsonl")
	w := NewWatcher(path, time.Millisecond, nil)

	w.Poll() // the file doesn't exist yet
	if runs, _ := w.Runs(); len(runs) != 0 {
		t.Fatalf("runs before the file exists = %d", len(runs))
	}

	data := fixture(t, "apply_create.jsonl")
	half := bytes.IndexByte(data[len(data)/2:], '\n') + len(data)/2 + 1
	// Write the first half plus a partial line.
	if err := os.WriteFile(path, data[:half+10], 0o600); err != nil {
		t.Fatal(err)
	}
	w.Poll()
	run := w.Latest()
	if run == nil || run.Status != StatusRunning {
		t.Fatalf("after half the stream, run = %+v", run)
	}

	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(data[half+10:]); err != nil {
		t.Fatal(err)
	}
	f.Close()
	w.Poll()
	if run := w.Latest(); run.Status != StatusSucceeded || run.Skipped != 0 {
		t.Fatalf("after the full stream, status = %q, skipped = %d", run.Status, run.Skipped)
	}

	// Rewriting the file with another stream replaces the run.
	if err := os.WriteFile(path, fixture(t, "apply_errored.jsonl"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.Poll()
	runs, _ := w.Runs()
	if len(runs) != 1 || runs[0].Status != StatusFailed {
		t.Fatalf("after rewrite, runs = %d, status = %q", len(runs), runs[0].Status)
	}
}

func TestWatcherSplitsRunsAndReadsDirectories(t *testing.T) {
	dir := t.TempDir()
	both := append(fixture(t, "apply_create.jsonl"), fixture(t, "apply_change.jsonl")...)
	if err := os.WriteFile(filepath.Join(dir, "2026-01-01T00-00-00Z.jsonl"), both, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "2026-01-02T00-00-00Z.jsonl"), fixture(t, "apply_errored.jsonl"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ignored"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := NewWatcher(dir, time.Millisecond, nil)
	w.Poll()
	runs, version := w.Runs()
	if len(runs) != 3 || version == 0 {
		t.Fatalf("runs = %d, version = %d", len(runs), version)
	}
	if runs[0].Status != StatusSucceeded || runs[1].Status != StatusSucceeded || runs[2].Status != StatusFailed {
		t.Errorf("statuses = %s, %s, %s", runs[0].Status, runs[1].Status, runs[2].Status)
	}
	if runs[1].ID == runs[0].ID {
		t.Errorf("two runs in one file share an ID")
	}
	if got := w.RunByID(runs[2].ID); got == nil || got.Status != StatusFailed {
		t.Errorf("RunByID = %+v", got)
	}

	// Nothing changed: the version stays.
	ch, v := w.Changed()
	w.Poll()
	select {
	case <-ch:
		t.Errorf("Changed fired without a change")
	default:
	}
	if _, v2 := w.Runs(); v2 != v {
		t.Errorf("version moved from %d to %d", v, v2)
	}
}

func TestApplyAfterPlanSummaryIsRunningAgain(t *testing.T) {
	run := NewRun("r", nil)
	run.Apply([]byte(`{"type":"version","ui":"1.3"}`))
	run.Apply([]byte(`{"type":"change_summary","changes":{"add":1,"operation":"plan"}}`))
	run.Apply([]byte(`{"type":"apply_start","hook":{"resource":{"addr":"a.b"},"action":"create"}}`))
	if run.Status != StatusRunning {
		t.Errorf("status = %q, want running", run.Status)
	}
}

func TestProvisionerOutputIsKeptApartAndRedactedForSharing(t *testing.T) {
	run := NewRun("r", nil)
	for _, l := range []string{
		`{"type":"version","ui":"1.3"}`,
		`{"type":"apply_start","hook":{"resource":{"addr":"a.b"},"action":"create"}}`,
		`{"@message":"a.b (local-exec): SYNTHETIC-OUTPUT-1 db_password=hunter2","type":"provision_progress","hook":{"resource":{"addr":"a.b"},"provisioner":"local-exec","output":"SYNTHETIC-OUTPUT-1 db_password=hunter2"}}`,
		`{"@level":"error","@message":"Error: SYNTHETIC-SUMMARY-3 in a.b","type":"diagnostic","diagnostic":{"severity":"error","summary":"SYNTHETIC-SUMMARY-3 in a.b","detail":"SYNTHETIC-DETAIL-2","address":"a.b"}}`,
	} {
		run.Apply([]byte(l))
	}
	st := run.Resources["a.b"]
	if len(st.Output) != 1 || len(st.Messages) != 0 {
		t.Fatalf("output = %v, messages = %v", st.Output, st.Messages)
	}
	if strings.Contains(st.Output[0], "hunter2") {
		t.Errorf("a secret-shaped value was kept: %q", st.Output[0])
	}
	shared := run.Redacted()
	data, _ := json.Marshal(shared)
	for _, leak := range []string{"SYNTHETIC-OUTPUT-1", "SYNTHETIC-DETAIL-2", "SYNTHETIC-SUMMARY-3", "hunter2"} {
		if strings.Contains(string(data), leak) {
			t.Errorf("redacted run still contains %q", leak)
		}
	}
	d := shared.Diagnostics[0]
	if !shared.OutputOmitted || shared.Status != StatusFailed || d.Severity != "error" || d.Address != "a.b" || d.Summary != OmittedText {
		t.Errorf("redaction removed too much, or too little: %+v", shared)
	}
	if st := shared.Resources["a.b"]; st.Phase != PhaseErrored || len(st.Errors) != 1 || st.Errors[0] != OmittedText {
		t.Errorf("the shared resource should still say it failed, without the text: %+v", st)
	}
	if !strings.Contains(string(mustJSON(t, run)), "SYNTHETIC-SUMMARY-3") {
		t.Errorf("the local run lost its diagnostic summary")
	}
	if run.Resources["a.b"].Output == nil {
		t.Errorf("Redacted changed the original run")
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Terraform refreshes every existing resource before it plans; only the ones it then changes
// are part of the run.
func TestRefreshedResourcesTheRunDoesntChangeAreUnchanged(t *testing.T) {
	run := NewRun("r", nil)
	for _, l := range []string{
		`{"type":"version","ui":"1.3"}`,
		`{"type":"refresh_start","hook":{"resource":{"addr":"a.kept"}}}`,
		`{"type":"refresh_complete","hook":{"resource":{"addr":"a.kept"}}}`,
		`{"type":"refresh_start","hook":{"resource":{"addr":"a.changed"}}}`,
		`{"type":"refresh_complete","hook":{"resource":{"addr":"a.changed"}}}`,
		`{"type":"planned_change","change":{"resource":{"addr":"a.changed"},"action":"update"}}`,
		`{"type":"apply_start","hook":{"resource":{"addr":"a.changed"},"action":"update"}}`,
		`{"type":"apply_complete","hook":{"resource":{"addr":"a.changed"},"action":"update","id_key":"id","id_value":"x"}}`,
		`{"type":"change_summary","changes":{"change":1,"operation":"apply"}}`,
	} {
		run.Apply([]byte(l))
	}
	if got := run.Resources["a.kept"].Phase; got != PhaseUnchanged {
		t.Errorf("refreshed-only resource phase = %q, want %q", got, PhaseUnchanged)
	}
	if got := run.Resources["a.changed"].Phase; got != PhaseComplete {
		t.Errorf("changed resource phase = %q, want complete", got)
	}
	if p := run.Progress(); p[PhaseComplete] != 1 || len(p) != 1 {
		t.Errorf("progress = %v, want only the changed resource, complete", p)
	}
}
