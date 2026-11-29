package live

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxLineBytes bounds one stream line. Terraform's lines are small; anything larger is skipped.
const maxLineBytes = 8 << 20

// maxRunFiles is how many of the newest stream files in a runs directory are kept.
const maxRunFiles = 50

// Watcher follows stream files: a single file, or every *.jsonl file in a directory (newest
// last). It polls, so it works on every platform and on network file systems, and it copes with
// a file that doesn't exist yet, grows, or is truncated and rewritten.
type Watcher struct {
	path     string
	poll     time.Duration
	mask     func(string) string
	mu       sync.RWMutex
	files    map[string]*fileState
	runs     []*Run
	version  uint64
	changed  chan struct{}
	lastErr  string
	onChange func()
}

type fileState struct {
	name    string
	offset  int64
	size    int64
	modTime time.Time
	partial []byte
	runs    []*Run
}

// NewWatcher follows path. mask is applied to the text kept for each run.
func NewWatcher(path string, poll time.Duration, mask func(string) string) *Watcher {
	if poll <= 0 {
		poll = 300 * time.Millisecond
	}
	return &Watcher{path: path, poll: poll, mask: mask, files: map[string]*fileState{}, changed: make(chan struct{})}
}

// OnChange sets a function called (without locks held) after new messages arrive.
func (w *Watcher) OnChange(f func()) { w.onChange = f }

// Path is what the watcher follows.
func (w *Watcher) Path() string { return w.path }

// Run polls until ctx is done.
func (w *Watcher) Run(ctx context.Context) {
	t := time.NewTicker(w.poll)
	defer t.Stop()
	for {
		w.Poll()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Poll reads whatever is new once.
func (w *Watcher) Poll() {
	names, err := w.list()
	w.mu.Lock()
	if err != nil {
		w.lastErr = err.Error()
	} else {
		w.lastErr = ""
	}
	changed := false
	keep := map[string]bool{}
	for _, name := range names {
		keep[name] = true
		fsState, ok := w.files[name]
		if !ok {
			fsState = &fileState{name: name}
			w.files[name] = fsState
		}
		if w.read(fsState) {
			changed = true
		}
	}
	for name := range w.files {
		if !keep[name] {
			delete(w.files, name)
			changed = true
		}
	}
	if changed {
		w.rebuild(names)
		w.version++
		close(w.changed)
		w.changed = make(chan struct{})
	}
	onChange := w.onChange
	w.mu.Unlock()
	if changed && onChange != nil {
		onChange()
	}
}

func (w *Watcher) list() ([]string, error) {
	info, err := os.Stat(w.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []string{w.path}, nil
	}
	entries, err := os.ReadDir(w.path)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".jsonl") {
			names = append(names, filepath.Join(w.path, e.Name()))
		}
	}
	// Names from `infraglass record` start with a UTC timestamp, so they sort by time.
	sort.Strings(names)
	if len(names) > maxRunFiles {
		names = names[len(names)-maxRunFiles:]
	}
	return names, nil
}

// read consumes new bytes from one file and reports whether anything changed.
func (w *Watcher) read(f *fileState) bool {
	info, err := os.Stat(f.name)
	if err != nil {
		return false
	}
	if info.Size() == f.size && info.ModTime().Equal(f.modTime) {
		return false
	}
	if info.Size() < f.offset {
		// Truncated or rewritten: start over.
		f.offset, f.partial, f.runs = 0, nil, nil
	}
	file, err := os.Open(f.name)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }() // read-only: a close error loses nothing
	if _, err := file.Seek(f.offset, io.SeekStart); err != nil {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(file, 64<<20))
	if err != nil {
		return false
	}
	f.offset += int64(len(data))
	f.size, f.modTime = info.Size(), info.ModTime()
	buf := make([]byte, 0, len(f.partial)+len(data))
	buf = append(buf, f.partial...)
	buf = append(buf, data...)
	changed := false
	for {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			break
		}
		line := bytes.TrimRight(buf[:i], "\r")
		buf = buf[i+1:]
		if len(line) == 0 {
			continue
		}
		w.applyLine(f, line)
		changed = true
	}
	if len(buf) > maxLineBytes {
		buf = nil
	}
	f.partial = append([]byte(nil), buf...)
	return changed
}

func (w *Watcher) applyLine(f *fileState, line []byte) {
	if len(f.runs) == 0 || (IsVersionLine(line) && f.runs[len(f.runs)-1].Messages > 0) {
		id := filepath.Base(f.name)
		if len(f.runs) > 0 {
			id += "#" + strconv.Itoa(len(f.runs)+1)
		}
		run := NewRun(id, w.mask)
		run.File = filepath.Base(f.name)
		f.runs = append(f.runs, run)
	}
	f.runs[len(f.runs)-1].Apply(line)
}

func (w *Watcher) rebuild(names []string) {
	w.runs = w.runs[:0]
	for _, name := range names {
		if f, ok := w.files[name]; ok {
			w.runs = append(w.runs, f.runs...)
		}
	}
}

// Runs returns copies of every run, oldest first, and the version they belong to.
func (w *Watcher) Runs() ([]*Run, uint64) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	out := make([]*Run, len(w.runs))
	for i, r := range w.runs {
		out[i] = r.Clone()
	}
	return out, w.version
}

// RunByID returns a copy of the run with id, or nil.
func (w *Watcher) RunByID(id string) *Run {
	w.mu.RLock()
	defer w.mu.RUnlock()
	for _, r := range w.runs {
		if r.ID == id {
			return r.Clone()
		}
	}
	return nil
}

// Latest returns a copy of the newest run, or nil.
func (w *Watcher) Latest() *Run {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if len(w.runs) == 0 {
		return nil
	}
	return w.runs[len(w.runs)-1].Clone()
}

// Changed returns a channel closed at the next change, and the current version.
func (w *Watcher) Changed() (<-chan struct{}, uint64) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.changed, w.version
}

// Err is the last error listing the watched path, or "".
func (w *Watcher) Err() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.lastErr
}

// Feed applies lines that don't come from a file (the demo replay). It starts a new run at
// each version line.
func (w *Watcher) Feed(name string, line []byte) {
	w.mu.Lock()
	f, ok := w.files[name]
	if !ok {
		f = &fileState{name: name}
		w.files[name] = f
	}
	w.applyLine(f, line)
	if len(f.runs) > 20 {
		f.runs = f.runs[len(f.runs)-20:]
	}
	w.rebuild([]string{name})
	w.version++
	close(w.changed)
	w.changed = make(chan struct{})
	onChange := w.onChange
	w.mu.Unlock()
	if onChange != nil {
		onChange()
	}
}
