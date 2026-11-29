package source

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ityashag/infraglass/internal/inventory"
)

func TestFileLoadsStateAndPlan(t *testing.T) {
	for _, name := range []string{"state.json", "plan_create.json", "plan_change.json"} {
		snap, err := File{Path: filepath.Join("..", "..", "testdata", "fixtures", name)}.Load(context.Background(), inventory.Options{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if snap.Label != name || len(snap.Resources) == 0 {
			t.Errorf("%s: label %q, %d resources", name, snap.Label, len(snap.Resources))
		}
	}
}

func TestFileErrors(t *testing.T) {
	if _, err := (File{Path: filepath.Join(t.TempDir(), "missing.json")}).Load(context.Background(), inventory.Options{}); err == nil {
		t.Error("missing file loaded")
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte(`{"hello":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (File{Path: bad}).Load(context.Background(), inventory.Options{}); err == nil {
		t.Error("non-Terraform JSON loaded")
	}
}

func TestFindBinaryWithMissingName(t *testing.T) {
	if _, err := FindBinary("definitely-not-terraform-binary"); err == nil {
		t.Error("found a binary that doesn't exist")
	}
}

// TestDirRunsTerraformShow runs the real terraform binary against the offline fixture
// configuration (terraform_data only: no provider, no network, no credentials).
func TestDirRunsTerraformShow(t *testing.T) {
	if testing.Short() {
		t.Skip("runs terraform")
	}
	if runtime.GOOS == "windows" {
		t.Skip("the fixture's local-exec provisioner uses a POSIX shell")
	}
	bin, err := FindBinary("")
	if err != nil {
		// CI sets this so a missing binary fails the compatibility job instead of skipping it.
		if os.Getenv("INFRAGLASS_REQUIRE_TERRAFORM") != "" {
			t.Fatal(err)
		}
		t.Skip("terraform is not installed")
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "testdata", "terraform", "basic"))); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(context.Background(), bin, args...) // #nosec G204 -- test runs terraform on its own fixture
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "TF_IN_AUTOMATION=1", "CHECKPOINT_DISABLE=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("terraform %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-input=false", "-no-color")

	empty, err := Dir{Path: dir}.Load(context.Background(), inventory.Options{})
	if err != nil {
		t.Fatalf("show before apply: %v", err)
	}
	if len(empty.Resources) != 0 {
		t.Errorf("resources before apply = %d", len(empty.Resources))
	}

	run("plan", "-input=false", "-no-color", "-out=tfplan")
	plan, err := Dir{Path: dir, PlanFile: "tfplan"}.Load(context.Background(), inventory.Options{})
	if err != nil {
		t.Fatalf("show plan: %v", err)
	}
	if plan.Source != inventory.SourcePlan || plan.Summary.Actions[inventory.ActionCreate] != 7 {
		t.Errorf("plan = %s with %v", plan.Source, plan.Summary.Actions)
	}

	run("apply", "-input=false", "-no-color", "tfplan")
	state, err := Dir{Path: dir}.Load(context.Background(), inventory.Options{})
	if err != nil {
		t.Fatalf("show state: %v", err)
	}
	if state.Source != inventory.SourceState || len(state.Resources) != 7 {
		t.Errorf("state = %s with %d resources", state.Source, len(state.Resources))
	}
}
