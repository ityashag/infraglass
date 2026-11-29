package main

import (
	"bytes"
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
