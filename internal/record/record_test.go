package record

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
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

func TestCopySavesTheStreamAndPrintsMessages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs", "a.jsonl")
	in := fixture(t, "apply_create.jsonl")
	var out, errOut bytes.Buffer

	res, err := Copy(bytes.NewReader(in), path, &out, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	saved, _ := os.ReadFile(path)
	if !bytes.Equal(saved, in) {
		t.Errorf("saved stream differs from the input")
	}
	if !strings.Contains(out.String(), "Apply complete!") || strings.Contains(out.String(), `"@level"`) {
		t.Errorf("printed output is not Terraform's text:\n%s", out.String())
	}
	if res.Errors != 0 || !res.SawSummary || res.Lines == 0 {
		t.Errorf("result = %+v", res)
	}
	info, _ := os.Stat(path)
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestCopyReportsErrorsOnStderr(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.jsonl")
	var out, errOut bytes.Buffer
	res, err := Copy(bytes.NewReader(fixture(t, "apply_errored.jsonl")), path, &out, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	if res.Errors == 0 || !strings.HasPrefix(errOut.String(), "Error: ") {
		t.Errorf("errors = %d, stderr = %q", res.Errors, errOut.String())
	}
}

func TestCopyWithoutJSONFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.jsonl")
	var out, errOut bytes.Buffer
	_, err := Copy(strings.NewReader("Error: unknown flag -jsn\n"), path, &out, &errOut)
	if !errors.Is(err, ErrNotAStream) {
		t.Errorf("err = %v, want ErrNotAStream", err)
	}
	if !strings.Contains(out.String(), "unknown flag") {
		t.Errorf("plain text was not passed through: %q", out.String())
	}
}

func TestNewPathSortsByTime(t *testing.T) {
	a := NewPath("d", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	b := NewPath("d", time.Date(2026, 1, 2, 3, 4, 6, 0, time.UTC))
	if a >= b || !strings.HasSuffix(a, ".jsonl") {
		t.Errorf("paths %q and %q", a, b)
	}
}

func TestCopyTightensAnExistingFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions")
	}
	path := filepath.Join(t.TempDir(), "run.jsonl")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if _, err := Copy(bytes.NewReader(fixture(t, "apply_create.jsonl")), path, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 {
		t.Errorf("existing file mode = %v, want 0600", info.Mode().Perm())
	}
}
