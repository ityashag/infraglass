package demo

import (
	"context"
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
	if snap.Summary.Resources != 18 || snap.Summary.DataSources != 1 || snap.Summary.Modules != 1 {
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

func TestReplayCompletesEveryResource(t *testing.T) {
	w := live.NewWatcher("", time.Millisecond, nil)
	snap, _ := Source{}.Load(context.Background(), inventory.Options{ShowAccountIDs: true})
	if err := replayOnce(context.Background(), w, plan(snap), 200); err != nil {
		t.Fatal(err)
	}
	run := w.Latest()
	if run == nil || run.Status != live.StatusSucceeded {
		t.Fatalf("run = %+v", run)
	}
	if got := run.Progress()[live.PhaseComplete]; got != 18 {
		t.Errorf("complete = %d, want 18", got)
	}
}
