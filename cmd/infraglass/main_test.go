package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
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
