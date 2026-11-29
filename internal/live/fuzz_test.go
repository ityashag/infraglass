package live

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// FuzzApply checks that no stream line makes a run panic.
func FuzzApply(f *testing.F) {
	for _, name := range []string{"apply_create.jsonl", "apply_change.jsonl", "apply_errored.jsonl"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "fixtures", name))
		if err != nil {
			f.Fatal(err)
		}
		sc := bufio.NewScanner(bytes.NewReader(data))
		for sc.Scan() {
			f.Add(append([]byte(nil), sc.Bytes()...))
		}
	}
	f.Fuzz(func(t *testing.T, line []byte) {
		run := NewRun("fuzz", nil)
		run.Apply([]byte(`{"type":"version","ui":"1.3"}`))
		run.Apply(line)
		_ = run.Clone()
		_ = run.Progress()
	})
}
