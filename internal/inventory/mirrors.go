package inventory

import "fmt"

// A refreshed state fills some attributes with what other resources manage: a role's
// inline_policy repeats its aws_iam_role_policy resources, a bucket's policy repeats its
// aws_s3_bucket_policy, a queue's policy its aws_sqs_queue_policy, a topic's policy its
// aws_sns_topic_policy. Reading both would report the same policy twice, once on a resource
// that doesn't declare it. These helpers find the mirrored copies so they can be skipped.

// mirroredPolicyPaths returns the attribute paths of r whose policy another resource in the
// snapshot manages.
func mirroredPolicyPaths(r *Resource, all []*Resource) map[string]bool {
	out := map[string]bool{}
	v := r.raw
	switch r.Type {
	case "aws_iam_role":
		names := map[string]bool{}
		for _, o := range all {
			if o.Type == "aws_iam_role_policy" && o.raw != nil {
				if role := str(o.raw, "role"); role != "" && (role == str(v, "name") || role == str(v, "id")) {
					names[str(o.raw, "name")] = true
				}
			}
		}
		for i, b := range blocks(v, "inline_policy") {
			if names[str(b, "name")] {
				out[fmt.Sprintf("inline_policy[%d].policy", i)] = true
			}
		}
	case "aws_s3_bucket":
		if managedBy(all, "aws_s3_bucket_policy", "bucket", str(v, "id"), str(v, "bucket")) {
			out["policy"] = true
		}
	case "aws_sqs_queue":
		if managedBy(all, "aws_sqs_queue_policy", "queue_url", str(v, "id"), str(v, "url")) {
			out["policy"] = true
		}
	case "aws_sns_topic":
		if managedBy(all, "aws_sns_topic_policy", "arn", str(v, "arn"), "") {
			out["policy"] = true
		}
	}
	return out
}

// managedBy reports whether a resource of type typ has attr equal to one of the given values.
func managedBy(all []*Resource, typ, attr string, values ...string) bool {
	for _, o := range all {
		if o.Type != typ || o.raw == nil {
			continue
		}
		got := str(o.raw, attr)
		for _, want := range values {
			if want != "" && got == want {
				return true
			}
		}
	}
	return false
}
