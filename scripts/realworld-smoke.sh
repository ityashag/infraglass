#!/usr/bin/env bash
# Plans official terraform-aws-modules examples against LocalStack and runs infraglass check on
# each plan, to catch what real-world configurations do that our own fixtures don't. The results
# are summarised in docs/real-world.md.
#
# Safety, as in gen-aws-fixtures.sh: AWS settings from your shell are cleared, the endpoint is a
# LocalStack container on 127.0.0.1 with fake keys, and an override file pins every aws provider
# block to LocalStack's account. Examples, and modules they download, that run local programs
# (data "external", local-exec, remote-exec) are skipped before anything runs.
#
# Usage: scripts/realworld-smoke.sh [work-dir]   (needs Docker, Terraform, git and network access)
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
work="${1:-$(mktemp -d)}"
port="${INFRAGLASS_LOCALSTACK_PORT:-4567}"
name="infraglass-realworld-localstack"
image="localstack/localstack:4.14.0"

# module tag example...
examples=(
  "terraform-aws-vpc v6.9.0 simple complete separate-route-tables network-acls ipv6-dualstack"
  "terraform-aws-security-group v6.0.0 complete"
  "terraform-aws-dynamodb-table v5.5.3 basic autoscaling global-tables"
  "terraform-aws-iam v6.11.3 iam-role iam-policy iam-user iam-group iam-oidc-provider"
  "terraform-aws-s3-bucket v5.18.0 complete bucket-policies"
)

for v in $(env | grep -oE '^AWS_[A-Z_]+' || true); do unset "$v"; done
empty="${work}/empty"
mkdir -p "$work/src" "$work/out" "$work/plugins"
: >"$empty"
export AWS_CONFIG_FILE="$empty" AWS_SHARED_CREDENTIALS_FILE="$empty"
export AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=us-east-1
export AWS_ENDPOINT_URL="http://localhost.localstack.cloud:${port}" AWS_EC2_METADATA_DISABLED=true
export CHECKPOINT_DISABLE=1 TF_IN_AUTOMATION=1 TF_PLUGIN_CACHE_DIR="$work/plugins"
case "$AWS_ENDPOINT_URL" in
  http://localhost.localstack.cloud:*) ;;
  *) echo "refusing: the endpoint must be a local LocalStack" >&2; exit 2 ;;
esac
if [ "$(python3 -c 'import socket; print(socket.gethostbyname("localhost.localstack.cloud"))')" != "127.0.0.1" ]; then
  echo "refusing: localhost.localstack.cloud doesn't resolve to 127.0.0.1" >&2
  exit 2
fi

trap 'docker rm -f "$name" >/dev/null 2>&1 || true' EXIT
docker rm -f "$name" >/dev/null 2>&1 || true
docker run -d --name "$name" -p "127.0.0.1:${port}:4566" "$image" >/dev/null
for _ in $(seq 1 90); do
  curl -sf "http://127.0.0.1:${port}/_localstack/health" >/dev/null && break
  sleep 2
done
# Only LocalStack answers its health endpoint with its edition; anything else stops here.
curl -sf "http://127.0.0.1:${port}/_localstack/health" | grep -q '"edition"' || { echo "refusing: no LocalStack on port ${port}" >&2; exit 2; }

(cd "$repo" && go build -o "$work/infraglass" ./cmd/infraglass)

runs_local_programs() { grep -rqlE 'data "external"|local-exec|remote-exec' --include='*.tf' "$1" 2>/dev/null; }

for spec in "${examples[@]}"; do
  read -r mod tag rest <<<"$spec"
  [ -d "$work/src/$mod" ] || git clone -q --depth 1 --branch "$tag" "https://github.com/terraform-aws-modules/$mod.git" "$work/src/$mod" 2>/dev/null
  for ex in $rest; do
    dir="$work/src/$mod/examples/$ex"
    label="$mod/$ex"
    if runs_local_programs "$dir"; then
      echo "SKIP $label: runs local programs"
      continue
    fi
    aliases=$({ grep -hoE 'alias *= *"[^"]+"' "$dir"/*.tf 2>/dev/null || true; } | sed -E 's/.*"([^"]+)"/\1/' | sort -u)
    for a in "" $aliases; do
      printf 'provider "aws" {\n'
      [ -n "$a" ] && printf '  alias = "%s"\n' "$a"
      printf '  allowed_account_ids = ["000000000000"]\n  s3_use_path_style = true\n'
      printf '  skip_credentials_validation = true\n  skip_metadata_api_check = true\n}\n'
    done >"$dir/zz_infraglass_override.tf"
    out="$work/out/${mod#terraform-aws-}-$ex"
    if ! (cd "$dir" && terraform init -input=false -no-color >"$out.init.log" 2>&1); then
      echo "FAIL $label: terraform init"
      continue
    fi
    if runs_local_programs "$dir/.terraform/modules"; then
      echo "SKIP $label: a downloaded module runs local programs"
      continue
    fi
    if ! (cd "$dir" && terraform plan -input=false -no-color -out=tfplan >"$out.plan.log" 2>&1 &&
      terraform show -json tfplan >"$out.plan.json"); then
      echo "FAIL $label: terraform plan"
      continue
    fi
    set +e
    "$work/infraglass" check --plan "$out.plan.json" --json "$out.report.json" >"$out.check.log" 2>&1
    rc=$?
    set -e
    if [ "$rc" -ne 0 ]; then
      echo "FAIL $label: infraglass check exited $rc"
      continue
    fi
    echo "OK   $label: $(head -2 "$out.check.log" | tail -1 | sed 's/^ *//')"
  done
done
echo "Plans and reports are in $work/out."
