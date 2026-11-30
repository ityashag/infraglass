// Package live reads Terraform's machine-readable UI stream (the output of
// `terraform apply -json`, `terraform plan -json` or `terraform destroy -json`) and keeps the
// state of each run: which resources are pending, applying, done or failed.
//
// The stream format is documented at
// https://developer.hashicorp.com/terraform/internals/machine-readable-ui. HashiCorp asks
// consumers to ignore fields they don't know and to refuse a major version they don't support,
// which is what this package does.
package live

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ityashag/infraglass/internal/redact"
)

// SupportedUIMajor is the stream format major version this package understands.
const SupportedUIMajor = 1

// Run statuses.
const (
	StatusRunning     = "running"
	StatusSucceeded   = "succeeded"
	StatusFailed      = "failed"
	StatusPlanned     = "planned"
	StatusUnsupported = "unsupported"
)

// Resource phases during a run.
const (
	PhasePending    = "pending"
	PhaseRefreshing = "refreshing"
	PhaseApplying   = "applying"
	PhaseComplete   = "complete"
	PhaseErrored    = "errored"
	// PhaseUnchanged is a resource Terraform only refreshed: the run doesn't change it.
	PhaseUnchanged = "unchanged"
)

// Limits that keep a long or noisy run bounded in memory.
const (
	maxLogLines          = 500
	maxResourceMessages  = 50
	maxDiagnostics       = 200
	maxMessageTextLength = 4000
)

// message is one line of the stream. Only the fields this package uses are declared.
type message struct {
	Level     string          `json:"@level"`
	Text      string          `json:"@message"`
	Timestamp string          `json:"@timestamp"`
	Type      string          `json:"type"`
	UI        string          `json:"ui"`
	Terraform string          `json:"terraform"`
	Hook      *hook           `json:"hook"`
	Change    *plannedChange  `json:"change"`
	Changes   *ChangeSummary  `json:"changes"`
	Diag      *rawDiagnostic  `json:"diagnostic"`
	Outputs   json.RawMessage `json:"outputs"`
}

type resourceAddr struct {
	Addr         string `json:"addr"`
	Module       string `json:"module"`
	ResourceType string `json:"resource_type"`
	ResourceName string `json:"resource_name"`
}

type hook struct {
	Resource    resourceAddr `json:"resource"`
	Action      string       `json:"action"`
	IDKey       string       `json:"id_key"`
	IDValue     string       `json:"id_value"`
	Elapsed     float64      `json:"elapsed_seconds"`
	Provisioner string       `json:"provisioner"`
	Output      string       `json:"output"`
}

type plannedChange struct {
	Resource resourceAddr `json:"resource"`
	Action   string       `json:"action"`
	Reason   string       `json:"reason"`
}

type rawDiagnostic struct {
	Severity string `json:"severity"`
	Summary  string `json:"summary"`
	Detail   string `json:"detail"`
	Address  string `json:"address"`
}

// ChangeSummary is the totals Terraform reports at the end of a plan or apply.
type ChangeSummary struct {
	Add       int    `json:"add"`
	Change    int    `json:"change"`
	Import    int    `json:"import"`
	Remove    int    `json:"remove"`
	Operation string `json:"operation"`
}

// Diagnostic is a warning or error from the run.
type Diagnostic struct {
	Severity string `json:"severity"`
	Summary  string `json:"summary"`
	Detail   string `json:"detail,omitempty"`
	Address  string `json:"address,omitempty"`
}

// ResourceStatus is one resource's progress in a run.
type ResourceStatus struct {
	Address  string     `json:"address"`
	Action   string     `json:"action,omitempty"`
	Reason   string     `json:"reason,omitempty"`
	Phase    string     `json:"phase"`
	Started  *time.Time `json:"started,omitempty"`
	Ended    *time.Time `json:"ended,omitempty"`
	Elapsed  float64    `json:"elapsed_seconds,omitempty"`
	IDKey    string     `json:"id_key,omitempty"`
	IDValue  string     `json:"id_value,omitempty"`
	Messages []string   `json:"messages,omitempty"`
	// Output is what provisioners printed. It can contain anything a script echoes, so shared
	// copies (Redacted) leave it out.
	Output    []string `json:"output,omitempty"`
	Errors    []string `json:"errors,omitempty"`
	destroyed bool
}

// LogLine is one human-readable line of the run, as Terraform would print it.
type LogLine struct {
	Time    string `json:"time,omitempty"`
	Level   string `json:"level"`
	Type    string `json:"type,omitempty"`
	Text    string `json:"text"`
	Address string `json:"address,omitempty"`
}

// Run is one Terraform command's stream.
type Run struct {
	ID               string                     `json:"id"`
	File             string                     `json:"file,omitempty"`
	Status           string                     `json:"status"`
	Operation        string                     `json:"operation,omitempty"`
	TerraformVersion string                     `json:"terraform_version,omitempty"`
	UIVersion        string                     `json:"ui_version,omitempty"`
	Started          *time.Time                 `json:"started,omitempty"`
	Updated          *time.Time                 `json:"updated,omitempty"`
	Summary          *ChangeSummary             `json:"summary,omitempty"`
	Resources        map[string]*ResourceStatus `json:"resources"`
	Order            []string                   `json:"order"`
	Diagnostics      []Diagnostic               `json:"diagnostics,omitempty"`
	Log              []LogLine                  `json:"log"`
	Messages         int                        `json:"messages"`
	Skipped          int                        `json:"skipped_lines,omitempty"`
	// OutputOmitted is set on shared copies that leave out provisioner output and diagnostic
	// details (see Redacted).
	OutputOmitted bool `json:"output_omitted,omitempty"`
	mask          func(string) string
}

// NewRun starts an empty run. mask is applied to every text the run keeps (nil keeps text as is).
//
// Every text is also passed through redact.Text, so secret-shaped values in Terraform's output
// (keys, tokens, passwords) are replaced before the run keeps them.
func NewRun(id string, mask func(string) string) *Run {
	scrub := redact.Text
	if mask != nil {
		scrub = func(s string) string { return mask(redact.Text(s)) }
	}
	return &Run{ID: id, Status: StatusRunning, Resources: map[string]*ResourceStatus{}, mask: scrub}
}

// IsVersionLine reports whether line is the first message of a new stream.
func IsVersionLine(line []byte) bool {
	var m struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(line, &m) == nil && m.Type == "version"
}

// Apply updates the run with one line of the stream. Lines that aren't JSON messages (such as
// text Terraform printed before it started streaming) are counted and skipped.
func (r *Run) Apply(line []byte) {
	if r.Status == StatusUnsupported {
		return
	}
	var m message
	if err := json.Unmarshal(line, &m); err != nil || m.Type == "" {
		if strings.TrimSpace(string(line)) != "" {
			r.Skipped++
		}
		return
	}
	r.Messages++
	ts := parseTime(m.Timestamp)
	if ts != nil {
		if r.Started == nil {
			r.Started = ts
		}
		r.Updated = ts
	}
	text := r.mask(truncate(m.Text))

	switch {
	case m.Type == "version":
		if !r.applyVersion(m) {
			return
		}
	case m.Type == "planned_change" && m.Change != nil:
		st := r.resource(m.Change.Resource.Addr)
		st.Action = m.Change.Action
		st.Reason = m.Change.Reason
		if st.Phase == PhaseUnchanged || st.Phase == PhaseRefreshing {
			st.Phase = PhasePending
		}
	case m.Type == "diagnostic" && m.Diag != nil:
		r.applyDiagnostic(m.Diag)
	case m.Type == "change_summary" && m.Changes != nil:
		r.applySummary(*m.Changes)
	case m.Hook != nil:
		r.applyHook(m.Type, m.Hook, ts)
	}

	addr := m.address()
	if addr != "" && text != "" {
		if st, ok := r.Resources[addr]; ok {
			switch m.Type {
			case "provision_progress":
				st.Output = appendBounded(st.Output, text)
			case "diagnostic":
				// Kept in Diagnostics (and Errors), where Redacted can find and drop it.
			default:
				st.addMessage(text)
			}
		}
	}
	r.log(m, text, addr)
}

// applyVersion records the stream's versions and reports whether the format is supported.
func (r *Run) applyVersion(m message) bool {
	r.TerraformVersion = m.Terraform
	r.UIVersion = m.UI
	if major, ok := majorOf(m.UI); ok && major == SupportedUIMajor {
		return true
	}
	r.Status = StatusUnsupported
	r.log(m, fmt.Sprintf("Stream format %q is not supported (this build reads %d.x).", m.UI, SupportedUIMajor), "")
	return false
}

// applyHook handles the per-resource progress messages.
func (r *Run) applyHook(typ string, h *hook, ts *time.Time) {
	st := r.resource(h.Resource.Addr)
	switch typ {
	case "refresh_start":
		if st.Phase == PhasePending {
			st.Phase = PhaseRefreshing
		}
	case "refresh_complete":
		// Refreshed, and not (yet) part of the plan: a planned change makes it pending.
		if st.Phase == PhaseRefreshing {
			st.Phase = PhaseUnchanged
		}
	case "apply_start":
		if r.Status == StatusPlanned {
			// `terraform apply` without a saved plan reports the plan's summary first.
			r.Status = StatusRunning
			r.Operation = "apply"
		}
		if st.Action == "" {
			st.Action = h.Action
		}
		st.Phase = PhaseApplying
		if st.Started == nil {
			st.Started = ts
		}
		st.Ended = nil
	case "apply_progress":
		st.Phase = PhaseApplying
		st.Elapsed = h.Elapsed
	case "apply_complete":
		r.applyComplete(st, h, ts)
	case "apply_errored":
		st.Phase = PhaseErrored
		st.Elapsed = h.Elapsed
		st.Ended = ts
	case "provision_errored":
		st.Phase = PhaseErrored
	}
}

func (r *Run) applyComplete(st *ResourceStatus, h *hook, ts *time.Time) {
	st.Elapsed = h.Elapsed
	st.Ended = ts
	if h.IDValue != "" {
		st.IDKey = h.IDKey
		st.IDValue = r.mask(h.IDValue)
	}
	// A replace is a delete then a create (or the reverse): it is complete only once both
	// halves have finished. A finished create leaves an ID; a finished delete doesn't.
	if st.Action == "replace" && h.Action == "delete" && !st.destroyed {
		st.destroyed = true
		if st.IDValue == "" {
			st.Phase = PhaseApplying
			return
		}
	}
	st.Phase = PhaseComplete
}

func (r *Run) applyDiagnostic(raw *rawDiagnostic) {
	d := Diagnostic{
		Severity: raw.Severity,
		Summary:  r.mask(truncate(raw.Summary)),
		Detail:   r.mask(truncate(raw.Detail)),
		Address:  raw.Address,
	}
	if len(r.Diagnostics) < maxDiagnostics {
		r.Diagnostics = append(r.Diagnostics, d)
	}
	if d.Severity != "error" {
		return
	}
	if d.Address != "" {
		st := r.resource(d.Address)
		st.Phase = PhaseErrored
		st.Errors = append(st.Errors, d.Summary)
	}
	r.Status = StatusFailed
}

func (r *Run) applySummary(cs ChangeSummary) {
	r.Summary = &cs
	r.Operation = cs.Operation
	switch {
	case r.Status == StatusFailed:
	case cs.Operation == "plan":
		r.Status = StatusPlanned
	default:
		r.Status = StatusSucceeded
	}
}

// address is the resource a message is about, or "".
func (m message) address() string {
	switch {
	case m.Hook != nil:
		return m.Hook.Resource.Addr
	case m.Change != nil:
		return m.Change.Resource.Addr
	case m.Diag != nil:
		return m.Diag.Address
	}
	return ""
}

func (r *Run) resource(addr string) *ResourceStatus {
	st, ok := r.Resources[addr]
	if !ok {
		st = &ResourceStatus{Address: addr, Phase: PhasePending}
		r.Resources[addr] = st
		r.Order = append(r.Order, addr)
	}
	return st
}

func (r *Run) log(m message, text, addr string) {
	if text == "" {
		return
	}
	r.Log = append(r.Log, LogLine{Time: m.Timestamp, Level: m.Level, Type: m.Type, Text: text, Address: addr})
	if len(r.Log) > maxLogLines {
		r.Log = append(r.Log[:0:0], r.Log[len(r.Log)-maxLogLines:]...)
	}
}

func appendBounded(list []string, text string) []string {
	list = append(list, text)
	if len(list) > maxResourceMessages {
		list = append(list[:0:0], list[len(list)-maxResourceMessages:]...)
	}
	return list
}

// OmittedText stands in for diagnostic text in a shared copy of a run.
const OmittedText = "[left out of shared reports]"

// Redacted returns a copy that is safer to share. Provisioner output and all diagnostic text
// (summaries and details, in the run, in each resource's errors and in the log) can quote
// values, so they are left out; what failed, where and with what severity stays.
// OutputOmitted says so.
func (r *Run) Redacted() *Run {
	c := r.Clone()
	c.OutputOmitted = true
	kept := c.Log[:0]
	for _, l := range c.Log {
		switch l.Type {
		case "provision_progress":
			continue
		case "diagnostic":
			l.Text = OmittedText
		}
		kept = append(kept, l)
	}
	c.Log = kept
	for _, st := range c.Resources {
		st.Output = nil
		for i := range st.Errors {
			st.Errors[i] = OmittedText
		}
	}
	for i := range c.Diagnostics {
		c.Diagnostics[i].Summary = OmittedText
		c.Diagnostics[i].Detail = ""
	}
	return c
}

func (s *ResourceStatus) addMessage(text string) {
	if text == "" {
		return
	}
	s.Messages = append(s.Messages, text)
	if len(s.Messages) > maxResourceMessages {
		s.Messages = append(s.Messages[:0:0], s.Messages[len(s.Messages)-maxResourceMessages:]...)
	}
}

// Progress counts resources by phase, ignoring no-op and read entries.
func (r *Run) Progress() map[string]int {
	out := map[string]int{}
	for _, st := range r.Resources {
		if st.Action == "noop" || st.Action == "no-op" || st.Action == "read" || st.Phase == PhaseUnchanged {
			continue
		}
		out[st.Phase]++
	}
	return out
}

// Clone returns a deep copy that is safe to serialise while the original keeps changing.
func (r *Run) Clone() *Run {
	data, _ := json.Marshal(r)
	var c Run
	_ = json.Unmarshal(data, &c)
	c.mask = r.mask
	return &c
}

func parseTime(s string) *time.Time {
	if s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil
	}
	t = t.UTC()
	return &t
}

func majorOf(v string) (int, bool) {
	head, _, _ := strings.Cut(v, ".")
	n, err := strconv.Atoi(head)
	return n, err == nil
}

func truncate(s string) string {
	if len(s) <= maxMessageTextLength {
		return s
	}
	return s[:maxMessageTextLength] + "…"
}

// Frame is a run as it stood At milliseconds after it started. A static page plays frames back
// to show a run without a server.
type Frame struct {
	At  int64 `json:"at"`
	Run *Run  `json:"run"`
}

// TrimLog keeps only the last n log lines, to keep frames small.
func (r *Run) TrimLog(n int) {
	if len(r.Log) > n {
		r.Log = append(r.Log[:0:0], r.Log[len(r.Log)-n:]...)
	}
}
