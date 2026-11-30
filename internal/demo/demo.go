// Package demo holds a sample AWS stack, a plan that changes it and a simulated apply of the
// plan, so the viewer can be tried without Terraform, a cloud account or any credentials. Every
// ID in it is made up; 123456789012 is AWS's documented example account.
package demo

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ityashag/infraglass/internal/inventory"
	"github.com/ityashag/infraglass/internal/live"
)

//go:embed aws_state.json
var awsState []byte

// StreamName is the pseudo file name the replay feeds into the watcher.
const StreamName = "demo-apply.jsonl"

// Source serves the sample plan: a pull request against the embedded sample state.
type Source struct{}

// Label names the demo in the page header.
func (Source) Label() string { return "demo · a change to a sample AWS stack" }

// Reloadable is false: the sample never changes.
func (Source) Reloadable() bool { return false }

// Load parses the sample plan.
func (Source) Load(_ context.Context, opts inventory.Options) (*inventory.Snapshot, error) {
	opts.Label = Source{}.Label()
	data, err := buildPlan()
	if err != nil {
		return nil, err
	}
	return inventory.Load(data, opts)
}

// Event is one line of the simulated stream, At after the run starts.
type Event struct {
	At   time.Duration
	Line []byte
}

// Frames plays the script into a run and records it after each moment something happened, for
// a static page to play back. Each frame keeps the last logLines log lines.
func Frames(start time.Time, logLines int) ([]live.Frame, error) {
	events, err := Script(start)
	if err != nil {
		return nil, err
	}
	run := live.NewRun(StreamName, inventory.MaskAccountID)
	var frames []live.Frame
	for i, e := range events {
		run.Apply(e.Line)
		if i+1 < len(events) && events[i+1].At == e.At {
			continue // record once all events at this moment are applied
		}
		f := run.Clone()
		f.TrimLog(logLines)
		frames = append(frames, live.Frame{At: e.At.Milliseconds(), Run: f})
	}
	return frames, nil
}

// Script returns the simulated apply of the sample plan, with timestamps from start. It is
// deterministic: the same start gives the same events.
func Script(start time.Time) ([]Event, error) {
	var st sampleState
	if err := json.Unmarshal(awsState, &st); err != nil {
		return nil, err
	}
	known := map[string]*stateResource{}
	st.Values.RootModule.walk(func(r *stateResource) { known[r.Address] = r })

	var events []Event
	emit := func(at time.Duration, m map[string]any) {
		m["@level"] = "info"
		m["@module"] = "terraform.ui"
		m["@timestamp"] = start.Add(at).Format(time.RFC3339Nano)
		data, _ := json.Marshal(m)
		events = append(events, Event{At: at, Line: data})
	}
	res := func(c change) map[string]any {
		typ, name := c.typ, c.name
		if r := known[c.addr]; r != nil {
			typ, name = r.Type, r.Name
		}
		return map[string]any{"addr": c.addr, "module": "", "resource": c.addr, "resource_type": typ, "resource_name": name, "implied_provider": "aws"}
	}
	add, chg, del := planSummary()
	emit(0, map[string]any{"type": "version", "terraform": "1.17.2", "ui": "1.3", "@message": "Terraform 1.17.2 (demo replay)"})
	for _, c := range changes {
		action, verb := plannedAction(c.actions)
		ch := map[string]any{"resource": res(c), "action": action}
		if c.reason != "" {
			ch["reason"] = "cannot_update"
		}
		emit(0, map[string]any{"type": "planned_change", "@message": c.addr + ": Plan to " + verb, "change": ch})
	}
	emit(0, map[string]any{"type": "change_summary", "@message": fmt.Sprintf("Plan: %d to add, %d to change, %d to destroy.", add, chg, del), "changes": map[string]any{"add": add, "change": chg, "import": 0, "remove": del, "operation": "plan"}})

	for _, o := range schedule() {
		c := o.change
		id := ""
		if r := known[c.addr]; r != nil {
			id = fmt.Sprint(r.Values["id"])
		}
		if o.action != "delete" && c.newID != "" {
			id = c.newID
		}
		key := "id"
		verbs := map[string][3]string{"delete": {"Destroying...", "Still destroying...", "Destruction complete after %ds"}, "create": {"Creating...", "Still creating...", "Creation complete after %ds"}, "update": {"Modifying...", "Still modifying...", "Modifications complete after %ds"}}[o.action]
		startMsg := c.addr + ": " + verbs[0]
		if o.action != "create" {
			startMsg += fmt.Sprintf(" [%s=%s]", key, id)
		}
		emit(o.start, map[string]any{"type": "apply_start", "@message": startMsg, "hook": map[string]any{"resource": res(c), "action": o.action, "id_key": key, "id_value": id}})
		for p := 2 * time.Second; p < o.duration; p += 2 * time.Second {
			secs := int(p.Seconds())
			emit(o.start+p, map[string]any{"type": "apply_progress", "@message": fmt.Sprintf("%s: %s [%s=%s, %ds elapsed]", c.addr, verbs[1], key, id, secs), "hook": map[string]any{"resource": res(c), "action": o.action, "elapsed_seconds": secs}})
		}
		secs := int(o.duration.Round(time.Second).Seconds())
		hook := map[string]any{"resource": res(c), "action": o.action, "elapsed_seconds": secs}
		msg := c.addr + ": " + fmt.Sprintf(verbs[2], secs)
		if o.action != "delete" {
			hook["id_key"], hook["id_value"] = key, id
			msg += fmt.Sprintf(" [%s=%s]", key, id)
		}
		emit(o.start+o.duration, map[string]any{"type": "apply_complete", "@message": msg, "hook": hook})
	}
	end := time.Duration(0)
	for _, e := range events {
		end = max(end, e.At)
	}
	emit(end+300*time.Millisecond, map[string]any{"type": "change_summary", "@message": fmt.Sprintf("Apply complete! Resources: %d added, %d changed, %d destroyed.", add, chg, del), "changes": map[string]any{"add": add, "change": chg, "import": 0, "remove": del, "operation": "apply"}})
	sort.SliceStable(events, func(a, b int) bool { return events[a].At < events[b].At })
	return events, nil
}

func plannedAction(actions []string) (action, verb string) {
	switch strings.Join(actions, ",") {
	case "create":
		return "create", "create"
	case "update":
		return "update", "update"
	case "delete":
		return "delete", "delete"
	default:
		return "replace", "replace"
	}
}

// op is one step of the simulated apply: a create, update or delete of one change.
type op struct {
	change   change
	action   string
	start    time.Duration
	duration time.Duration
}

// schedule orders the apply the way Terraform does: a replaced resource's dependents are
// destroyed before it, it's created again before them, and independent changes run at once.
func schedule() []op {
	const first, gap = 500 * time.Millisecond, 300 * time.Millisecond
	byAddr := map[string]change{}
	for _, c := range changes {
		byAddr[c.addr] = c
	}
	replaced := func(c change) bool { return len(c.actions) == 2 }
	dur := func(c change) time.Duration { return time.Duration(c.seconds * float64(time.Second)) }
	deleteEnd, doneEnd := map[string]time.Duration{}, map[string]time.Duration{}
	var ops []op
	var deleteOf, applyOf func(c change) time.Duration
	deleteOf = func(c change) time.Duration {
		if t, ok := deleteEnd[c.addr]; ok {
			return t
		}
		start := first
		for _, d := range changes { // dependents go first
			if replaced(d) && slices.Contains(d.after, c.addr) {
				start = max(start, deleteOf(d)+gap)
			}
		}
		d := max(time.Second, dur(c)/2).Round(100 * time.Millisecond)
		ops = append(ops, op{change: c, action: "delete", start: start, duration: d})
		deleteEnd[c.addr] = start + d
		return start + d
	}
	applyOf = func(c change) time.Duration {
		if t, ok := doneEnd[c.addr]; ok {
			return t
		}
		start := first
		if replaced(c) {
			start = max(start, deleteOf(c)+gap)
		}
		for _, a := range c.after {
			if dep, ok := byAddr[a]; ok {
				start = max(start, applyOf(dep)+gap)
			}
		}
		action := "update"
		if len(c.actions) == 1 && c.actions[0] == "create" || replaced(c) {
			action = "create"
		}
		ops = append(ops, op{change: c, action: action, start: start, duration: dur(c)})
		doneEnd[c.addr] = start + dur(c)
		return start + dur(c)
	}
	for _, c := range changes {
		applyOf(c)
	}
	sort.SliceStable(ops, func(i, j int) bool { return ops[i].start < ops[j].start })
	return ops
}
