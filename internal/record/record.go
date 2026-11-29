// Package record saves a Terraform JSON stream to a file while printing it the way Terraform
// would. It lets a person keep their normal command and add live viewing:
//
//	terraform apply -json plan.tfplan | infraglass record
//
// Terraform still does all the work. This only copies its output.
package record

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// DefaultDir is where runs are saved when no file is named.
const DefaultDir = ".infraglass/runs"

// Result describes a recorded stream.
type Result struct {
	Path       string
	Lines      int
	Errors     int
	SawVersion bool
	SawSummary bool
}

// ErrNotAStream means stdin never produced a Terraform JSON message, which usually means -json
// was left out or Terraform failed before it started.
var ErrNotAStream = errors.New("no Terraform JSON messages on stdin: did the command include -json?")

// NewPath returns a new file name in dir that sorts by time.
func NewPath(dir string, now time.Time) string {
	return filepath.Join(dir, now.UTC().Format("2006-01-02T15-04-05.000Z")+".jsonl")
}

// Copy reads the stream from in, appends every line to path (created with mode 0600, since a
// stream can carry provisioner output) and writes each message's human-readable text to out,
// and error details to errOut.
func Copy(in io.Reader, path string, out, errOut io.Writer) (res Result, err error) {
	res = Result{Path: path}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return res, err
	}
	// security: path is the person's own command-line argument (or the default runs
	// directory); writing where they ask is the point of the command.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) // #nosec G304 -- see above
	if err != nil {
		return res, err
	}
	// The mode above applies only when the file is created: tighten an existing file too, since
	// a stream can carry provisioner output.
	if runtime.GOOS != "windows" {
		if err := f.Chmod(0o600); err != nil {
			_ = f.Close()
			return res, fmt.Errorf("restricting %s to its owner: %w", path, err)
		}
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("closing %s: %w", path, cerr)
		}
	}()

	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if _, err := f.Write(append(append([]byte(nil), line...), '\n')); err != nil {
			return res, fmt.Errorf("writing %s: %w", path, err)
		}
		res.Lines++
		var m struct {
			Text  string `json:"@message"`
			Type  string `json:"type"`
			Level string `json:"@level"`
			Diag  *struct {
				Severity string `json:"severity"`
				Summary  string `json:"summary"`
				Detail   string `json:"detail"`
			} `json:"diagnostic"`
		}
		if err := json.Unmarshal(line, &m); err != nil || m.Type == "" {
			// Not a stream message (for example an error Terraform printed as plain text).
			fmt.Fprintln(out, string(line))
			continue
		}
		switch m.Type {
		case "version":
			res.SawVersion = true
		case "change_summary":
			res.SawSummary = true
		}
		if m.Diag != nil {
			w := out
			if m.Diag.Severity == "error" {
				res.Errors++
				w = errOut
			}
			fmt.Fprintf(w, "%s: %s\n", capital(m.Diag.Severity), m.Diag.Summary)
			if m.Diag.Detail != "" {
				fmt.Fprintln(w, m.Diag.Detail)
			}
			continue
		}
		if m.Text != "" {
			fmt.Fprintln(out, m.Text)
		}
	}
	if err := sc.Err(); err != nil {
		return res, fmt.Errorf("reading stdin: %w", err)
	}
	if err := f.Sync(); err != nil {
		return res, err
	}
	if !res.SawVersion {
		return res, ErrNotAStream
	}
	return res, nil
}

func capital(s string) string {
	if s == "" {
		return "Message"
	}
	b := []byte(s)
	if b[0] >= 'a' && b[0] <= 'z' {
		b[0] -= 'a' - 'A'
	}
	return string(b)
}
