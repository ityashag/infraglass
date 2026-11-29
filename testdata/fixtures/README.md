# Test fixtures

Real Terraform output, regenerated offline by `make fixtures` (`scripts/gen-fixtures.sh`) from the
configurations in `testdata/terraform/` (built-in `terraform_data` only: no provider, network or
account):

| File | What it is |
|---|---|
| `state.json` | `terraform show -json` after applying `basic/` |
| `plan_create.json`, `plan_change.json` | saved plans: everything new, then an update, two replaces, a create and a delete |
| `apply_create.jsonl`, `apply_change.jsonl`, `apply_errored.jsonl` | `terraform apply -json` streams, including a failed provisioner |
| `plan_checks.json` | a plan from `checks/`: a failing `check` block, a passing precondition and variable validation |

Synthetic (hand-made from real output, because `terraform_data` can't drift):

| File | What it is |
|---|---|
| `plan_drift.json` | `plan_change.json` plus a `resource_drift` entry for `terraform_data.role`, in Terraform's documented plan format |
