package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestRunPrintsUsageAndVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	if err := run(nil, nil, &out, &errOut); err != nil || !strings.Contains(out.String(), "infraglass serve") {
		t.Fatalf("usage: %v %q", err, out.String())
	}
	out.Reset()
	if err := run([]string{"version"}, nil, &out, &errOut); err != nil || !strings.HasPrefix(out.String(), "infraglass ") {
		t.Fatalf("version: %v %q", err, out.String())
	}
}

// TestHelpNamesArguments: Go's flag package prints a word in backticks as the argument name, so a
// quoted command in a description turned -state into "-state terraform show -json".
func TestHelpNamesArguments(t *testing.T) {
	for cmd, want := range map[string][]string{
		"serve":  {"Usage: infraglass serve [flags]", "-state file", "-plan file", "-dir directory", "-follow path"},
		"export": {"Usage: infraglass export [flags]", "-o file", "-run path"},
		"check":  {"Usage: infraglass check [flags]", "-fail-on gates", "-json file"},
		"demo":   {"Usage: infraglass demo [flags]", "-allow-host host"},
	} {
		var out, errOut bytes.Buffer
		if err := run([]string{cmd, "-h"}, nil, &out, &errOut); err != nil {
			t.Fatalf("%s -h: %v", cmd, err)
		}
		help := errOut.String()
		for _, w := range want {
			if !strings.Contains(help, w) {
				t.Errorf("%s -h doesn't show %q", cmd, w)
			}
		}
		if strings.Contains(help, "-state terraform") || strings.Contains(help, "-dir terraform") {
			t.Errorf("%s -h prints a command as an argument name", cmd)
		}
	}
}

func TestRunRejectsBadInput(t *testing.T) {
	cases := [][]string{
		{"nope"},
		{"serve", "--state", "a.json", "--plan", "b.json"},
		{"serve", "--plan", "b.json", "--plan-file", "tfplan"},
		{"serve", "extra"},
		{"serve", "--addr", "0.0.0.0", "--state", "../../testdata/fixtures/state.json"},
		{"serve", "--addr", "not-an-ip", "--state", "../../testdata/fixtures/state.json"},
		{"record", "a", "b"},
	}
	for _, args := range cases {
		var out, errOut bytes.Buffer
		err := run(args, strings.NewReader(""), &out, &errOut)
		if _, ok := errors.AsType[usageError](err); !ok {
			t.Errorf("%v: err = %v, want a usage error", args, err)
		}
	}
}

func TestRecordCommandSavesTheStream(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "fixtures", "apply_create.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "run.jsonl")
	var out, errOut bytes.Buffer
	if err := run([]string{"record", path}, bytes.NewReader(data), &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Apply complete!") || !strings.Contains(errOut.String(), path) {
		t.Errorf("stdout %q, stderr %q", out.String(), errOut.String())
	}

	failed, err := os.ReadFile(filepath.Join("..", "..", "testdata", "fixtures", "apply_errored.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"record", filepath.Join(t.TempDir(), "f.jsonl")}, bytes.NewReader(failed), &out, &errOut); err == nil {
		t.Error("a failed apply recorded without an error exit")
	}
}

func fixturePath(name string) string {
	return filepath.Join("..", "..", "testdata", "fixtures", name)
}

func TestExportHTMLWithRun(t *testing.T) {
	out := filepath.Join(t.TempDir(), "report.html")
	var stdout, stderr bytes.Buffer
	err := run([]string{"export", "--plan", fixturePath("plan_change.json"), "--run", fixturePath("apply_change.jsonl"), "-o", out}, nil, &stdout, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	html := string(page)
	if !strings.Contains(html, `id="infraglass-data"`) || !strings.Contains(html, `"static":"report"`) || !strings.Contains(html, `"live":true`) {
		t.Errorf("report lacks its data")
	}
	if !strings.Contains(stderr.String(), "8 resources, 1 runs") {
		t.Errorf("stderr = %q", stderr.String())
	}
	if info, _ := os.Stat(out); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("report mode = %v", info.Mode().Perm())
	}
}

func TestExportMarkdownToStdout(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run([]string{"export", "--state", fixturePath("state.json"), "--format", "markdown"}, nil, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stdout.String(), "## Terraform state") {
		t.Errorf("stdout = %q", stdout.String())
	}
}

func TestExportRejectsBadInput(t *testing.T) {
	for _, args := range [][]string{
		{"export", "--state", fixturePath("state.json"), "--format", "pdf"},
		{"export", "--state", "a", "--plan", "b"},
	} {
		var out, errOut bytes.Buffer
		if _, ok := errors.AsType[usageError](run(args, nil, &out, &errOut)); !ok {
			t.Errorf("%v accepted", args)
		}
	}
	var out, errOut bytes.Buffer
	if err := run([]string{"export", "--state", fixturePath("state.json"), "--run", "missing.jsonl"}, nil, &out, &errOut); err == nil {
		t.Error("a missing --run file was accepted")
	}
}

func TestEnvironmentFillsUnsetFlags(t *testing.T) {
	env := map[string]string{"INFRAGLASS_ADDR": "0.0.0.0", "INFRAGLASS_PORT": "9000", "INFRAGLASS_ALLOW_REMOTE": "true"}
	old := lookupEnv
	lookupEnv = func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	defer func() { lookupEnv = old }()

	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	var f serveFlags
	addServerFlags(fs, &f)
	if _, err := parseFlags(fs, []string{"--port", "7000"}); err != nil {
		t.Fatal(err)
	}
	if f.addr != "0.0.0.0" || !f.allowRemote || f.port != 7000 {
		t.Errorf("flags = %+v (the command line must win over the environment)", f)
	}

	env["INFRAGLASS_PORT"] = "not-a-number"
	fs = flag.NewFlagSet("t", flag.ContinueOnError)
	addServerFlags(fs, &f)
	if _, err := parseFlags(fs, nil); err == nil || !strings.Contains(err.Error(), "INFRAGLASS_PORT") {
		t.Errorf("err = %v", err)
	}
}

func TestHealthcheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	var errOut bytes.Buffer
	if err := run([]string{"healthcheck", "--port", strconv.Itoa(port)}, nil, nil, &errOut); err != nil {
		t.Errorf("healthy server reported unhealthy: %v", err)
	}
	srv.Close()
	if err := run([]string{"healthcheck", "--port", strconv.Itoa(port)}, nil, nil, &errOut); err == nil {
		t.Error("a stopped server reported healthy")
	}
}

const secretStream = `{"type":"version","ui":"1.3","terraform":"1.17.2"}
{"type":"apply_start","hook":{"resource":{"addr":"terraform_data.network"},"action":"create"}}
{"@message":"terraform_data.network (local-exec): SYNTHETIC-PROVISIONER-OUTPUT api_key=AKIAIOSFODNN7EXAMPLE","type":"provision_progress","hook":{"resource":{"addr":"terraform_data.network"},"provisioner":"local-exec","output":"SYNTHETIC-PROVISIONER-OUTPUT api_key=AKIAIOSFODNN7EXAMPLE"}}
{"type":"apply_complete","hook":{"resource":{"addr":"terraform_data.network"},"action":"create","id_key":"id","id_value":"x"}}
{"type":"apply_start","hook":{"resource":{"addr":"terraform_data.service"},"action":"create"}}
{"@level":"error","@message":"Error: SYNTHETIC-DIAGNOSTIC-SUMMARY for terraform_data.service","type":"diagnostic","diagnostic":{"severity":"error","summary":"SYNTHETIC-DIAGNOSTIC-SUMMARY for terraform_data.service","detail":"SYNTHETIC-DIAGNOSTIC-DETAIL","address":"terraform_data.service"}}
{"type":"change_summary","changes":{"add":1,"operation":"apply"}}
`

func TestExportLeavesRunOutputOutUnlessAsked(t *testing.T) {
	dir := t.TempDir()
	stream := filepath.Join(dir, "run.jsonl")
	if err := os.WriteFile(stream, []byte(secretStream), 0o600); err != nil {
		t.Fatal(err)
	}
	export := func(extra ...string) string {
		out := filepath.Join(dir, "r.html")
		var o, e bytes.Buffer
		args := append([]string{"export", "--state", fixturePath("state.json"), "--run", stream, "-o", out}, extra...)
		if err := run(args, nil, &o, &e); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(out)
		return string(b)
	}
	for _, format := range []string{"html", "markdown", "json"} {
		out := export("--format", format)
		for _, leak := range []string{"SYNTHETIC-PROVISIONER-OUTPUT", "AKIAIOSFODNN7EXAMPLE", "SYNTHETIC-DIAGNOSTIC-SUMMARY", "SYNTHETIC-DIAGNOSTIC-DETAIL"} {
			if strings.Contains(out, leak) {
				t.Errorf("default %s export kept %s", format, leak)
			}
		}
	}
	if html := export(); !strings.Contains(html, `"output_omitted":true`) || !strings.Contains(html, `"phase":"errored"`) {
		t.Errorf("default export lost what failed, or doesn't say what it left out")
	}
	html := export("--include-run-output")
	for _, kept := range []string{"SYNTHETIC-PROVISIONER-OUTPUT", "SYNTHETIC-DIAGNOSTIC-SUMMARY", "SYNTHETIC-DIAGNOSTIC-DETAIL"} {
		if !strings.Contains(html, kept) {
			t.Errorf("--include-run-output dropped %s", kept)
		}
	}
	if strings.Contains(html, "AKIAIOSFODNN7EXAMPLE") {
		t.Errorf("a key survived even with --include-run-output")
	}
}

func TestExportTightensAnExistingReport(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions")
	}
	out := filepath.Join(t.TempDir(), "report.html")
	if err := os.WriteFile(out, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(out, 0o644); err != nil {
		t.Fatal(err)
	}
	var o, e bytes.Buffer
	if err := run([]string{"export", "--state", fixturePath("state.json"), "-o", out}, nil, &o, &e); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(out)
	if info.Mode().Perm() != 0o600 {
		t.Errorf("overwritten report mode = %v, want 0600", info.Mode().Perm())
	}
	if matches, _ := filepath.Glob(filepath.Join(filepath.Dir(out), ".report.html.*")); len(matches) != 0 {
		t.Errorf("temporary files left behind: %v", matches)
	}
}

func TestCheckWritesReportsAndFailsGates(t *testing.T) {
	dir := t.TempDir()
	jsonPath, mdPath := filepath.Join(dir, "r.json"), filepath.Join(dir, "r.md")
	var out, errOut bytes.Buffer
	err := run([]string{"check", "--plan", fixturePath("plan_change.json"), "--fail-on", "delete", "--json", jsonPath, "--markdown", mdPath}, nil, &out, &errOut)
	if !errors.Is(err, errGateFailed) {
		t.Fatalf("err = %v, want the gate to fail", err)
	}
	if !strings.Contains(out.String(), "gates FAILED: delete") {
		t.Errorf("summary = %q", out.String())
	}
	var rep map[string]any
	data, _ := os.ReadFile(jsonPath)
	if err := json.Unmarshal(data, &rep); err != nil || rep["schema"] != "infraglass.report/v1" {
		t.Fatalf("json report = %s (%v)", data, err)
	}
	if gate, _ := rep["gate"].(map[string]any); gate == nil || gate["passed"] != false {
		t.Errorf("gate in report = %v", rep["gate"])
	}
	md, _ := os.ReadFile(mdPath)
	if !strings.Contains(string(md), "Gates failed") {
		t.Errorf("markdown lacks the gate result")
	}

	out.Reset()
	if err := run([]string{"check", "--plan", fixturePath("plan_change.json"), "--fail-on", "drift,failed-check"}, nil, &out, &errOut); err != nil {
		t.Errorf("clean plan failed: %v", err)
	}
	if _, ok := errors.AsType[usageError](run([]string{"check", "--state", fixturePath("state.json"), "--fail-on", "bogus"}, nil, &out, &errOut)); !ok {
		t.Errorf("an unknown gate wasn't a usage error")
	}
}

func TestExportJSONToStdout(t *testing.T) {
	var out, errOut bytes.Buffer
	if err := run([]string{"export", "--state", fixturePath("state.json"), "--format", "json"}, nil, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"schema": "infraglass.report/v1"`) {
		t.Errorf("stdout = %.200s", out.String())
	}
}

func TestCompare(t *testing.T) {
	var out, errOut bytes.Buffer
	if err := run([]string{"compare", fixturePath("state.json"), fixturePath("plan_change.json")}, nil, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "1 added") || !strings.Contains(out.String(), "+ module.logs_removed.terraform_data.group") {
		t.Errorf("text = %s", out.String())
	}
	out.Reset()
	if err := run([]string{"compare", "--format", "json", fixturePath("state.json"), fixturePath("state.json")}, nil, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"schema": "infraglass.compare/v1"`) || !strings.Contains(out.String(), `"unchanged": 7`) {
		t.Errorf("json = %.300s", out.String())
	}
	out.Reset()
	if err := run([]string{"compare", "--format", "markdown", fixturePath("state.json"), fixturePath("plan_change.json")}, nil, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "| + | `module.logs_removed.terraform_data.group`") {
		t.Errorf("markdown = %s", out.String())
	}
	if _, ok := errors.AsType[usageError](run([]string{"compare", "only-one.json"}, nil, &out, &errOut)); !ok {
		t.Error("one file was accepted")
	}
}
