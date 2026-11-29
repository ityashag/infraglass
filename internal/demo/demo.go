// Package demo holds a sample AWS stack and a simulated apply, so the viewer can be tried
// without Terraform, a cloud account or any credentials. Every ID in it is made up;
// 123456789012 is AWS's documented example account.
package demo

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/ityashag/infraglass/internal/inventory"
	"github.com/ityashag/infraglass/internal/live"
)

//go:embed aws_state.json
var awsState []byte

// StreamName is the pseudo file name the replay feeds into the watcher.
const StreamName = "demo-apply.jsonl"

// Source serves the embedded sample state.
type Source struct{}

// Label names the demo in the page header.
func (Source) Label() string { return "demo · sample AWS stack" }

// Reloadable is false: the sample never changes.
func (Source) Reloadable() bool { return false }

// Load parses the sample.
func (Source) Load(_ context.Context, opts inventory.Options) (*inventory.Snapshot, error) {
	opts.Label = Source{}.Label()
	return inventory.Load(awsState, opts)
}

// Replay feeds a simulated `terraform apply -json` of the sample into w, in dependency order,
// then waits and starts again, until ctx is done (it then returns ctx.Err()). speed scales
// every delay (1 is real time).
func Replay(ctx context.Context, w *live.Watcher, speed float64) error {
	snap, err := Source{}.Load(ctx, inventory.Options{ShowAccountIDs: true})
	if err != nil {
		return err
	}
	steps := plan(snap)
	if speed <= 0 {
		speed = 1
	}
	for {
		// replayOnce and sleep stop only when ctx is done, which ends the demo.
		if replayOnce(ctx, w, steps, speed) != nil || !sleep(ctx, scaled(12*time.Second, speed)) {
			return ctx.Err()
		}
	}
}

type step struct {
	addr, typ, name, module string
	layer                   int
	duration                time.Duration
	idKey, idValue          string
}

// plan orders the managed resources by dependency depth.
func plan(snap *inventory.Snapshot) []step {
	deps := map[string][]string{}
	for _, e := range snap.Edges {
		for _, k := range e.Kinds {
			if k != inventory.EdgeGrants {
				deps[e.From] = append(deps[e.From], e.To)
				break
			}
		}
	}
	layer := map[string]int{}
	var depth func(addr string, seen map[string]bool) int
	depth = func(addr string, seen map[string]bool) int {
		if l, ok := layer[addr]; ok {
			return l
		}
		if seen[addr] {
			return 0
		}
		seen[addr] = true
		l := 0
		for _, d := range deps[addr] {
			l = max(l, depth(d, seen)+1)
		}
		layer[addr] = l
		return l
	}
	var steps []step
	for _, r := range snap.Resources {
		if r.Mode != "managed" {
			continue
		}
		vals, _ := r.Values.(map[string]any)
		key, id := "id", fmt.Sprint(vals["id"])
		if arn, ok := vals["arn"].(string); ok {
			key, id = "arn", arn
		}
		steps = append(steps, step{
			addr: r.Address, typ: r.Type, name: r.Name, module: r.Module,
			layer: depth(r.Address, map[string]bool{}), duration: durationOf(r.Type),
			idKey: key, idValue: id,
		})
	}
	sort.SliceStable(steps, func(i, j int) bool { return steps[i].layer < steps[j].layer })
	return steps
}

func durationOf(typ string) time.Duration {
	switch typ {
	case "aws_dynamodb_table":
		return 7 * time.Second
	case "aws_lambda_function":
		return 6 * time.Second
	case "aws_kms_key", "aws_vpc":
		return 3 * time.Second
	case "aws_iam_role", "aws_security_group":
		return 2 * time.Second
	default:
		return 1200 * time.Millisecond
	}
}

func replayOnce(ctx context.Context, w *live.Watcher, steps []step, speed float64) error {
	emit := func(m map[string]any) {
		m["@level"] = "info"
		m["@module"] = "terraform.ui"
		m["@timestamp"] = time.Now().Format(time.RFC3339Nano)
		data, _ := json.Marshal(m)
		w.Feed(StreamName, data)
	}
	res := func(s step) map[string]any {
		return map[string]any{"addr": s.addr, "module": s.module, "resource": s.addr, "resource_type": s.typ, "resource_name": s.name, "implied_provider": "aws"}
	}
	emit(map[string]any{"type": "version", "terraform": "1.17.2", "ui": "1.3", "@message": "Terraform 1.17.2 (demo replay)"})
	for _, s := range steps {
		emit(map[string]any{"type": "planned_change", "@message": s.addr + ": Plan to create", "change": map[string]any{"resource": res(s), "action": "create"}})
	}
	emit(map[string]any{"type": "change_summary", "@message": fmt.Sprintf("Plan: %d to add, 0 to change, 0 to destroy.", len(steps)), "changes": map[string]any{"add": len(steps), "change": 0, "import": 0, "remove": 0, "operation": "plan"}})

	for i := 0; i < len(steps); {
		j := i
		for j < len(steps) && steps[j].layer == steps[i].layer {
			j++
		}
		batch := steps[i:j]
		for _, s := range batch {
			emit(map[string]any{"type": "apply_start", "@message": s.addr + ": Creating...", "hook": map[string]any{"resource": res(s), "action": "create"}})
		}
		start := time.Now()
		done := map[string]bool{}
		lastProgress := map[string]int{}
		for len(done) < len(batch) {
			if !sleep(ctx, scaled(500*time.Millisecond, speed)) {
				return ctx.Err()
			}
			elapsed := time.Since(start)
			for _, s := range batch {
				if done[s.addr] {
					continue
				}
				if elapsed >= scaled(s.duration, speed) {
					done[s.addr] = true
					secs := int(s.duration.Seconds())
					emit(map[string]any{
						"type":     "apply_complete",
						"@message": fmt.Sprintf("%s: Creation complete after %ds [%s=%s]", s.addr, secs, s.idKey, s.idValue),
						"hook":     map[string]any{"resource": res(s), "action": "create", "id_key": s.idKey, "id_value": s.idValue, "elapsed_seconds": secs},
					})
				} else if secs := int(elapsed / scaled(time.Second, speed)); secs >= 2 && secs%2 == 0 && lastProgress[s.addr] != secs {
					lastProgress[s.addr] = secs
					emit(map[string]any{
						"type":     "apply_progress",
						"@message": fmt.Sprintf("%s: Still creating... [%ds elapsed]", s.addr, secs),
						"hook":     map[string]any{"resource": res(s), "action": "create", "elapsed_seconds": secs},
					})
				}
			}
		}
		i = j
	}
	emit(map[string]any{"type": "change_summary", "@message": fmt.Sprintf("Apply complete! Resources: %d added, 0 changed, 0 destroyed.", len(steps)), "changes": map[string]any{"add": len(steps), "change": 0, "import": 0, "remove": 0, "operation": "apply"}})
	return nil
}

func scaled(d time.Duration, speed float64) time.Duration {
	return time.Duration(float64(d) / speed)
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
