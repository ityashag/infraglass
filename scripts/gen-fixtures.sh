#!/usr/bin/env bash
# Regenerates testdata/fixtures from testdata/terraform/basic with the installed Terraform.
# It runs in a temporary copy, so no .terraform directory, state file or plan file is ever
# written inside the repository. Needs no network, no provider and no cloud credentials.
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
out="${repo}/testdata/fixtures"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

cp -R "${repo}/testdata/terraform/basic/." "$work/"
mkdir -p "$out"
cd "$work"

terraform init -input=false -no-color >/dev/null
terraform plan -input=false -no-color -out=create.tfplan >/dev/null
terraform show -json create.tfplan >"${out}/plan_create.json"
terraform apply -input=false -json create.tfplan >"${out}/apply_create.jsonl"
terraform show -json >"${out}/state.json"

# A second plan with an update, a replace and a delete.
sed -i.bak 's#net-0a1b2c3d4e5f#net-9f8e7d6c5b4a#' main.tf
sed -i.bak 's#^module "logs" {#module "logs_removed" {#' main.tf
terraform init -input=false -no-color >/dev/null
terraform plan -input=false -no-color -var release=v2 -out=change.tfplan >/dev/null
terraform show -json change.tfplan >"${out}/plan_change.json"
terraform apply -input=false -json change.tfplan >"${out}/apply_change.jsonl"

# An apply that fails part-way, for the error path.
cat >>main.tf <<'TF'

resource "terraform_data" "broken" {
  depends_on = [terraform_data.network]
  provisioner "local-exec" {
    command = "echo failing on purpose >&2; exit 3"
  }
}
TF
terraform plan -input=false -no-color -var release=v2 -out=broken.tfplan >/dev/null
terraform apply -input=false -json broken.tfplan >"${out}/apply_errored.jsonl" || true

# Check results: a failing check block and a passing precondition.
checks="$(mktemp -d)"
cp -R "${repo}/testdata/terraform/checks/." "$checks/"
(cd "$checks" && terraform init -input=false -no-color >/dev/null &&
  terraform plan -input=false -no-color -out=checks.tfplan >/dev/null &&
  terraform show -json checks.tfplan >"${out}/plan_checks.json")
rm -rf "$checks"

echo "Fixtures written to ${out} with $(terraform version | head -1)."
