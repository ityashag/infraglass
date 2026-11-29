package inventory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// FuzzLoad checks that no input makes Load panic, and that whatever it accepts can be served.
func FuzzLoad(f *testing.F) {
	for _, name := range []string{"state.json", "plan_create.json", "plan_change.json"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "fixtures", name))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Add([]byte(`{"format_version":"1.0","values":{"root_module":{"resources":[{"address":"a.b","values":{"policy":"{\"Statement\":[{\"Effect\":\"Allow\",\"Resource\":\"*\"}]}"}}]}}}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		snap, err := Load(data, Options{Now: fixedNow})
		if err != nil {
			return
		}
		if _, err := json.Marshal(snap); err != nil {
			t.Fatalf("an accepted snapshot doesn't serialise: %v", err)
		}
	})
}

func FuzzConfigAddress(f *testing.F) {
	for _, s := range []string{"a.b", `module.a["x.y]"].b.c[0]`, `["\"]`, "[[[", "module."} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		_ = ConfigAddress(s)
		_ = moduleOf(s)
	})
}
