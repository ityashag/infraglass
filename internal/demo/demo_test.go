package demo

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ityashag/infraglass/internal/inventory"
	"github.com/ityashag/infraglass/internal/live"
)

func TestSampleLoadsWithFindingsAndGrants(t *testing.T) {
	snap, err := Source{}.Load(context.Background(), inventory.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if snap.Summary.Resources != 43 || snap.Summary.DataSources != 1 || snap.Summary.Modules != 1 {
		t.Errorf("summary = %+v", snap.Summary)
	}
	if snap.Summary.Findings["high"] == 0 {
		t.Errorf("the sample should show high-severity findings")
	}
	grants := map[[2]string]bool{}
	for _, e := range snap.Edges {
		for _, k := range e.Kinds {
			if k == inventory.EdgeGrants {
				grants[[2]string{e.From, e.To}] = true
			}
		}
	}
	for _, want := range [][2]string{
		{"aws_iam_role.api", "aws_dynamodb_table.items"},     // inline policy on the role
		{"aws_iam_role.api", "aws_cloudwatch_log_group.api"}, // ARN with a :* suffix
		{"aws_iam_role.api", "aws_s3_bucket.assets"},         // bucket policy principal and inline policy
		{"aws_iam_role.api", "aws_kms_key.data"},             // key policy principal
	} {
		if !grants[want] {
			t.Errorf("missing grant %s -> %s", want[0], want[1])
		}
	}
	// A bucket policy grants access to the bucket, not to the policy resource itself.
	if grants[[2]string{"aws_iam_role.api", "aws_s3_bucket_policy.assets"}] {
		t.Errorf("grant points at the bucket policy instead of the bucket")
	}
}

func TestScriptIsDeterministicAndOrdered(t *testing.T) {
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	a, err := Script(start)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Script(start)
	if len(a) != len(b) || len(a) < 40 {
		t.Fatalf("script has %d and %d events", len(a), len(b))
	}
	for i := range a {
		if a[i].At != b[i].At || string(a[i].Line) != string(b[i].Line) {
			t.Fatalf("event %d differs between runs", i)
		}
		if i > 0 && a[i].At < a[i-1].At {
			t.Fatalf("event %d is out of order", i)
		}
	}
}

func TestFramesEndWithEveryResourceComplete(t *testing.T) {
	frames, err := Frames(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) < 10 {
		t.Fatalf("%d frames", len(frames))
	}
	last := frames[len(frames)-1].Run
	if last.Status != live.StatusSucceeded || last.Progress()[live.PhaseComplete] != 43 || len(last.Log) > 30 {
		t.Errorf("last frame: status %s, progress %v, %d log lines", last.Status, last.Progress(), len(last.Log))
	}
	data, _ := json.Marshal(frames)
	if strings.Contains(string(data), "123456789012") {
		t.Errorf("frames leak the (example) account ID unmasked")
	}
	// A frame in the middle shows work in progress.
	mid := frames[len(frames)/2].Run.Progress()
	if mid[live.PhaseApplying] == 0 && mid[live.PhasePending] == 0 {
		t.Errorf("middle frame shows nothing in progress: %v", mid)
	}
}

func TestPayloadPlaysFasterWithSpeed(t *testing.T) {
	now := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	normal, err := Payload("test", now, 1)
	if err != nil {
		t.Fatal(err)
	}
	fast, err := Payload("test", now, 4)
	if err != nil {
		t.Fatal(err)
	}
	last := len(normal.Frames) - 1
	if last < 1 || len(fast.Frames) != len(normal.Frames) {
		t.Fatalf("frames = %d and %d", len(normal.Frames), len(fast.Frames))
	}
	if got, want := fast.Frames[last].At, normal.Frames[last].At/4; got != want {
		t.Errorf("at speed 4 the last frame is at %d ms, want %d", got, want)
	}
	if normal.Info.Static != "demo" || normal.Snapshot == nil {
		t.Errorf("payload isn't a demo: %+v", normal.Info)
	}
}
