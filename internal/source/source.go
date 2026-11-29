// Package source loads snapshots: from a JSON file that `terraform show -json` wrote, or by
// running `terraform show -json` in a working directory through hashicorp/terraform-exec.
//
// Both are read-only. `terraform show` reads state through whatever backend the directory is
// configured with; it never plans, applies, locks or writes state.
package source

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/hashicorp/terraform-exec/tfexec"

	"github.com/ityashag/infraglass/internal/inventory"
)

// maxFileBytes bounds a JSON file read into memory.
const maxFileBytes = 512 << 20

// Source loads a snapshot.
type Source interface {
	Load(ctx context.Context, opts inventory.Options) (*inventory.Snapshot, error)
	Label() string
	// Reloadable reports whether loading again can show something new.
	Reloadable() bool
}

// File reads `terraform show -json` output saved to a file.
type File struct{ Path string }

// Label is the file's base name.
func (f File) Label() string { return filepath.Base(f.Path) }

// Reloadable is true: the file may be rewritten.
func (f File) Reloadable() bool { return true }

// Load reads and parses the file.
func (f File) Load(_ context.Context, opts inventory.Options) (*inventory.Snapshot, error) {
	info, err := os.Stat(f.Path)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxFileBytes {
		return nil, fmt.Errorf("%s is larger than %d MB", f.Path, maxFileBytes>>20)
	}
	data, err := os.ReadFile(f.Path)
	if err != nil {
		return nil, err
	}
	opts.Label = f.Label()
	return inventory.Load(data, opts)
}

// Dir runs `terraform show -json` (or, with PlanFile, `terraform show -json <planfile>`) in a
// working directory that `terraform init` has already set up.
type Dir struct {
	Path     string
	Binary   string // terraform or tofu; found on PATH when empty
	PlanFile string
	Timeout  time.Duration
}

// Label names the directory and the plan file, if any.
func (d Dir) Label() string {
	label := filepath.Base(d.Path)
	if abs, err := filepath.Abs(d.Path); err == nil {
		label = filepath.Base(abs)
	}
	if d.PlanFile != "" {
		label += " · " + filepath.Base(d.PlanFile)
	}
	return label
}

// Reloadable is true: state changes after every apply.
func (d Dir) Reloadable() bool { return true }

// ErrNoBinary means neither terraform nor tofu is on PATH.
var ErrNoBinary = errors.New("terraform was not found on PATH: install it, pass --terraform, or read saved JSON with --state or --plan (the output of `terraform show -json`)")

// FindBinary returns the binary to run: the given one, else terraform, else tofu.
func FindBinary(given string) (string, error) {
	if given != "" {
		return exec.LookPath(given)
	}
	for _, name := range []string{"terraform", "tofu"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", ErrNoBinary
}

// Load runs terraform show and parses its output.
func (d Dir) Load(ctx context.Context, opts inventory.Options) (*inventory.Snapshot, error) {
	bin, err := FindBinary(d.Binary)
	if err != nil {
		return nil, err
	}
	tf, err := tfexec.NewTerraform(d.Path, bin)
	if err != nil {
		return nil, err
	}
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	opts.Label = d.Label()
	if d.PlanFile != "" {
		plan, err := tf.ShowPlanFile(ctx, d.PlanFile)
		if err != nil {
			return nil, fmt.Errorf("terraform show %s: %w", filepath.Base(d.PlanFile), err)
		}
		return inventory.FromPlan(plan, opts), nil
	}
	state, err := tf.Show(ctx)
	if err != nil {
		return nil, fmt.Errorf("terraform show: %w", err)
	}
	return inventory.FromState(state, opts), nil
}
