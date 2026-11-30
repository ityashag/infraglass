#!/usr/bin/env bash
# Regenerates testdata/fixtures/aws from testdata/terraform/aws with the real AWS provider,
# applied to LocalStack in Docker. It never touches a real AWS account:
#   - every AWS variable from your shell is cleared, and the config and credentials files are
#     replaced with empty ones, so no profile or SSO session can be picked up;
#   - the endpoint is a LocalStack container this script starts on 127.0.0.1, with fake keys;
#   - the provider has allowed_account_ids = ["000000000000"] (LocalStack's account), so it
#     refuses to act on any other account.
# Needs Docker, Terraform and network access to download the providers and the LocalStack and
# Lambda images. Like gen-fixtures.sh, it works in a temporary copy.
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
out="${repo}/testdata/fixtures/aws"
image="localstack/localstack:4.14.0"
port="${INFRAGLASS_LOCALSTACK_PORT:-4567}"
name="infraglass-fixtures-localstack"
work="$(mktemp -d)"
empty="${work}/empty"

cleanup() {
  docker rm -f "$name" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

for v in $(env | grep -oE '^AWS_[A-Z_]+' || true); do unset "$v"; done
: >"$empty"
export AWS_CONFIG_FILE="$empty" AWS_SHARED_CREDENTIALS_FILE="$empty"
export AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=us-east-1
# localhost.localstack.cloud and its subdomains resolve to 127.0.0.1. A bare IP won't do: S3
# Control puts the account ID in the host name.
export AWS_ENDPOINT_URL="http://localhost.localstack.cloud:${port}" AWS_EC2_METADATA_DISABLED=true
export CHECKPOINT_DISABLE=1 TF_IN_AUTOMATION=1
case "$AWS_ENDPOINT_URL" in
  http://localhost.localstack.cloud:*) ;;
  *) echo "refusing: the endpoint must be a local LocalStack" >&2; exit 2 ;;
esac
if [ "$(python3 -c 'import socket; print(socket.gethostbyname("localhost.localstack.cloud"))')" != "127.0.0.1" ]; then
  echo "refusing: localhost.localstack.cloud doesn't resolve to 127.0.0.1" >&2
  exit 2
fi

docker rm -f "$name" >/dev/null 2>&1 || true
docker run -d --name "$name" -p "127.0.0.1:${port}:4566" \
  -v /var/run/docker.sock:/var/run/docker.sock "$image" >/dev/null
health="http://127.0.0.1:${port}/_localstack/health"
for _ in $(seq 1 90); do
  curl -sf "$health" >/dev/null && break
  sleep 2
done
curl -sf "$health" >/dev/null || { echo "LocalStack didn't start" >&2; exit 1; }
# Only LocalStack answers its health endpoint with its edition; anything else stops here.
curl -sf "$health" | grep -q '"edition"' || { echo "refusing: no LocalStack on port ${port}" >&2; exit 2; }

cp -R "${repo}/testdata/terraform/aws" "${work}/aws"
cp -R "${repo}/testdata/terraform/aws-drift" "${work}/drift"
mkdir -p "$out"
cd "${work}/aws"
tf() { terraform "$@" -input=false -no-color; }

tf init >/dev/null
cp .terraform.lock.hcl "${repo}/testdata/terraform/aws/.terraform.lock.hcl"

# 1. A plan of everything, including what LocalStack's free edition can't create. Never applied.
tf plan -var emulator_unsupported=true -out=full.tfplan >/dev/null
terraform show -json full.tfplan >"${out}/plan_create.json"

# 2. Create the stack: the apply stream and the resulting state.
tf plan -out=create.tfplan >/dev/null
terraform apply -input=false -json create.tfplan >"${out}/apply_create.jsonl"
terraform show -json >"${out}/state.json"

# 3. A change: replace the items table, resize the bastion, delete the queue, widen a policy.
change=(-var table_hash_key=id -var bastion_instance_type=t3.small -var keep_queue=false -var 'api_table_actions=["dynamodb:*"]')
tf plan "${change[@]}" -out=change.tfplan >/dev/null
terraform show -json change.tfplan >"${out}/plan_change.json"
terraform apply -input=false -json change.tfplan >"${out}/apply_change.jsonl" || true

# 4. Drift: open RDP and tag the VPC from outside this configuration, then plan again.
sg="$(terraform output -raw bastion_security_group_id)"
vpc="$(terraform output -raw vpc_id)"
(cd "${work}/drift" && tf init >/dev/null &&
  tf apply -auto-approve -var "bastion_security_group_id=${sg}" -var "vpc_id=${vpc}" >/dev/null)
tf plan "${change[@]}" -out=drift.tfplan >/dev/null
terraform show -json drift.tfplan >"${out}/plan_drift.json"

echo "AWS fixtures written to ${out} with $(terraform version | head -1) and ${image}."
