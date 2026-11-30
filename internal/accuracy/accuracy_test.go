package accuracy

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ityashag/infraglass/internal/inventory"
	"github.com/ityashag/infraglass/internal/live"
	"github.com/ityashag/infraglass/internal/report"
)

var update = flag.Bool("update", false, "rewrite docs/accuracy.md from the current results")

var fixtureDir = filepath.Join("..", "..", "testdata", "fixtures", "aws")

func fixedNow() time.Time { return time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC) }

func loadSnapshot(t *testing.T, name string) *inventory.Snapshot {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fixtureDir, name))
	if err != nil {
		t.Fatal(err)
	}
	s, err := inventory.Load(data, inventory.Options{Label: name, Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func loadRun(t *testing.T, name string) *live.Run {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fixtureDir, name))
	if err != nil {
		t.Fatal(err)
	}
	run := live.NewRun(name, nil)
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		run.Apply(sc.Bytes())
	}
	return run
}

func expected(t *testing.T, name string) *Expected {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fixtureDir, "expected", name))
	if err != nil {
		t.Fatal(err)
	}
	e, err := ParseExpected(string(data))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return e
}

// results runs Infraglass on every AWS fixture and compares it with the hand-written lists.
func results(t *testing.T) []Result {
	t.Helper()
	var out []Result
	for _, name := range []string{"state.json", "plan_create.json", "plan_change.json", "plan_drift.json"} {
		facts := SnapshotFacts(loadSnapshot(t, name))
		out = append(out, Compare(name, expected(t, strings.TrimSuffix(name, ".json")+".txt"), facts))
	}
	outcome := report.Compare(loadSnapshot(t, "plan_change.json"), loadRun(t, "apply_change.jsonl"))
	out = append(out, Compare("apply_change.jsonl", expected(t, "apply_change.txt"), OutcomeFacts(outcome)))
	return out
}

func TestAWSFixturesMatchTheExpectedFacts(t *testing.T) {
	for _, r := range results(t) {
		for _, f := range r.Unexplained() {
			kind := "missed"
			if !contains(r.Missed, f) {
				kind = "false alarm"
			}
			t.Errorf("%s: %s: %s", r.Fixture, kind, f)
		}
		for _, f := range r.Stale {
			t.Errorf("%s: update the expected list, this is no longer true: %s", r.Fixture, f)
		}
	}
}

func meta(t *testing.T) Meta {
	t.Helper()
	m := Meta{About: map[string]string{
		"state.json":         "the stack after it was created",
		"plan_create.json":   "everything new, before any ID exists",
		"plan_change.json":   "a table replaced, an instance resized, a queue deleted, a policy widened",
		"plan_drift.json":    "RDP opened and a tag added outside Terraform",
		"apply_change.jsonl": "the change applied, failing part-way through the table replace",
	}}
	var tf struct {
		V string `json:"terraform_version"`
	}
	data, err := os.ReadFile(filepath.Join(fixtureDir, "state.json"))
	if err == nil {
		err = json.Unmarshal(data, &tf)
	}
	if err != nil {
		t.Fatal(err)
	}
	m.Terraform = tf.V
	lock, err := os.ReadFile(filepath.Join("..", "..", "testdata", "terraform", "aws", ".terraform.lock.hcl"))
	if err != nil {
		t.Fatal(err)
	}
	if sub := regexp.MustCompile(`(?s)hashicorp/aws" \{\s*version\s*=\s*"([^"]+)"`).FindSubmatch(lock); sub != nil {
		m.Provider = string(sub[1])
	}
	script, err := os.ReadFile(filepath.Join("..", "..", "scripts", "gen-aws-fixtures.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if sub := regexp.MustCompile(`localstack/localstack:([0-9.]+)`).FindSubmatch(script); sub != nil {
		m.LocalStack = string(sub[1])
	}
	if m.Provider == "" || m.LocalStack == "" {
		t.Fatalf("couldn't read the provider or LocalStack version: %+v", m)
	}
	return m
}

func TestAccuracyPageIsCurrent(t *testing.T) {
	page := Render(meta(t), results(t))
	path := filepath.Join("..", "..", "docs", "accuracy.md")
	if *update {
		if err := os.WriteFile(path, []byte(page), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != page {
		t.Errorf("docs/accuracy.md is out of date: run go test ./internal/accuracy -update")
	}
}
