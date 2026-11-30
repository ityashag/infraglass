# AWS fixtures

Output of the real `hashicorp/aws` provider, recorded by `scripts/gen-aws-fixtures.sh` (or
`make aws-fixtures`) from `testdata/terraform/aws`, applied to LocalStack in Docker. Every ID and
ARN in them is LocalStack's, in its account `000000000000`; the access keys are LocalStack's fake
`LKIA…` keys and AWS's documented example key.

| File | What it is |
|---|---|
| `plan_create.json` | everything new, including a load balancer, database and HTTP API that LocalStack's free edition can't create, so this plan is never applied |
| `apply_create.jsonl`, `state.json` | the create applied, and the resulting state |
| `plan_change.json` | the items table replaced (new hash key), the bastion resized, the jobs queue deleted, the API policy widened to `dynamodb:*` |
| `apply_change.jsonl` | that change applied. It fails part-way: LocalStack was still deleting the old table when the provider created the new one (on AWS the provider waits), so it's a real failed replace |
| `plan_drift.json` | after `testdata/terraform/aws-drift` opened RDP and tagged the VPC outside the configuration |
| `expected/*.txt` | what Infraglass should report for each, written by hand from the configuration |

`internal/accuracy` compares them, and generates `docs/accuracy.md`.
