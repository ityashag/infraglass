<p align="center">
  <img src="docs/logo.svg" width="112" height="112" alt="Infraglass logo: a dependency graph on a glass tile">
</p>

<h1 align="center">Infraglass</h1>

<p align="center"><strong>See what Terraform built, as one live picture.</strong></p>

<p align="center">
  <a href="https://github.com/ityashag/infraglass/actions/workflows/ci.yml"><img src="https://github.com/ityashag/infraglass/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/ityashag/infraglass/actions/workflows/security.yml"><img src="https://github.com/ityashag/infraglass/actions/workflows/security.yml/badge.svg?branch=main" alt="Security"></a>
  <a href="https://github.com/ityashag/infraglass/releases/latest"><img src="https://img.shields.io/github/v/release/ityashag/infraglass?color=5b4bdb" alt="Latest release"></a>
  <a href="https://pkg.go.dev/github.com/ityashag/infraglass"><img src="https://pkg.go.dev/badge/github.com/ityashag/infraglass.svg" alt="Go reference"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/ityashag/infraglass?color=5b4bdb" alt="Apache 2.0 license"></a>
</p>

<p align="center">
  <a href="https://ityashag.github.io/infraglass/demo/index.html"><strong>Live demo</strong></a> ·
  <a href="https://ityashag.github.io/infraglass/docs/getting-started.html"><strong>Documentation</strong></a> ·
  <a href="https://github.com/ityashag/infraglass/releases"><strong>Download</strong></a>
</p>

Infraglass turns a Terraform state or plan into a map of your infrastructure: every resource,
how they depend on each other, and **who can access what**, worked out from the IAM and resource
policies in your state. Pipe an apply into it and you watch the change happen, resource by
resource, like a build pipeline.

It is a single binary. It's read-only, runs on your machine, makes no cloud API calls of its own
and needs no account. Because it only reads Terraform's documented JSON output, it works with any
Terraform 1.x project and any provider. (With a remote state backend, `terraform show` needs
that backend's usual credentials; saved JSON needs none.)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshot-dark.png">
  <img alt="Infraglass showing a serverless AWS stack: a sidebar with resource counts, access findings and services, and a graph of the resources with their dependencies and live apply status" src="docs/screenshot-light.png">
</picture>

## Try it in ten seconds

```bash
go install github.com/ityashag/infraglass/cmd/infraglass@latest
infraglass demo
```

The demo opens a sample AWS stack (every ID in it is made up) and replays an apply, so you can
see everything without Terraform or an account. Release binaries for macOS, Linux and Windows
are on the [releases page](https://github.com/ityashag/infraglass/releases).

Or with Docker:

```bash
docker run --rm -p 127.0.0.1:7788:7788 ghcr.io/ityashag/infraglass
```

## Use it on your project

In any initialised Terraform directory:

```bash
infraglass serve                      # the current state
```

Before you apply, see what a plan will do:

```bash
terraform plan -out=tfplan
infraglass serve --plan-file tfplan   # creates, updates, replaces and deletes, colour-coded
```

Watch an apply live. Leave the viewer open, and in another terminal:

```bash
terraform apply -json tfplan | infraglass record
```

`record` saves the stream to `.infraglass/runs/` and prints the same messages Terraform would,
so your terminal looks as usual. The viewer animates each resource as it's created, shows the
run as a timeline, keeps a history of runs, and reloads the state when the apply finishes.

Share a plan or a run as one HTML file that opens anywhere, or post a summary on a pull request:

```bash
infraglass export --plan-file tfplan -o plan.html
infraglass export --plan-file tfplan --format markdown > plan.md
```

You can also point it at saved JSON, which suits CI artefacts:

```bash
terraform show -json > state.json && infraglass serve --state state.json
terraform show -json tfplan > plan.json && infraglass serve --plan plan.json
```

## What you get

| | |
|---|---|
| **One picture** | Resources laid out from foundations (left) to the things that use them (right), with service icons, modules and data sources. Links come from three places: references in your configuration, dependencies Terraform recorded, and attribute values that point at another resource's ARN or ID. |
| **Who can access what** | Policy documents are found in any attribute (role trust policies, inline policies, bucket and key policies, log resource policies, `aws_iam_policy_document` output) and drawn as access links: *this role can `dynamodb:PutItem` on that table*. |
| **Access findings** | Risky statements flagged with a severity: every action (`*`), every resource, public principals with no condition, `iam:PassRole` on `*`, `NotAction`, and whole-service wildcards. |
| **Plans** | Every create, update, replace and delete is colour-coded, with a before-and-after view of each changed attribute and the attribute that forces each replacement. |
| **Reports** | `infraglass export` writes the whole viewer and its data into one HTML file, with a strict CSP that allows only its own code, or a Markdown summary for pull requests and CI. |
| **Live applies** | Each resource goes pending → applying → done or failed. There's a progress bar, a Jenkins-style timeline, the full log, and a history of past runs. |
| **Details** | Each resource's attributes (searchable, sensitive values hidden), its policies, its links, its run activity, and a link to it in the AWS console. |
| **Views** | Graph, table and timeline. Filter by service, module or plan action, search, use the minimap, export an SVG, switch between light and dark themes. |

<img alt="The details panel for an IAM role policy, listing what it depends on and what uses it, next to the graph centred on that resource" src="docs/screenshot-access.png">

## Compatibility

Infraglass reads only what Terraform publishes for tools like it:

- `terraform show -json` for state and plans, through
  [hashicorp/terraform-json](https://github.com/hashicorp/terraform-json), which refuses a format
  major version it doesn't know instead of misreading it.
- The [machine-readable UI](https://developer.hashicorp.com/terraform/internals/machine-readable-ui)
  stream of `apply -json`, `plan -json` and `destroy -json`. Unknown fields are ignored and an
  unknown major version is refused, as HashiCorp recommends.

It never parses raw state files, never wraps or patches Terraform, and needs no provider, plugin
or module in your configuration. CI runs it against real Terraform 1.5, 1.9 and the latest
release. Any provider works: the graph, plan and live views are provider-agnostic. Access links
and console links currently understand AWS-style policies and ARNs.

## Security

Infraglass is read-only and local by design. It listens on `127.0.0.1` only, behind a random
session token. It rejects unknown `Host` headers, answers only `GET`, and serves a strict
Content-Security-Policy. Values Terraform marks sensitive are hidden, and so are
credential-shaped attributes and AWS account IDs. Infraglass makes no cloud API calls of its own;
`terraform show` reads a remote backend as it normally does. Shared reports leave out
provisioner output unless you ask for it.
[SECURITY.md](SECURITY.md) has the full model and how to report a vulnerability.

## Command reference

```text
infraglass serve [flags]
  --dir DIR             Terraform working directory (default ".")
  --plan-file FILE      show a saved plan in --dir instead of the state
  --state FILE          JSON from `terraform show -json`
  --plan FILE           JSON from `terraform show -json <planfile>`
  --follow PATH         stream file or directory to watch (default <dir>/.infraglass/runs)
  --no-live             don't watch for runs
  --terraform BIN       terraform or tofu binary (default: found on PATH)
  --port N              port (default 7788; 0 picks a free one)
  --no-open             don't open a browser
  --show-account-ids    don't mask AWS account IDs
  --addr IP, --allow-remote, --allow-host NAME   serve beyond this machine (see SECURITY.md)

infraglass record [file]    save `terraform ... -json` output while printing it
  --dir DIR             where new run files go (default .infraglass/runs)

infraglass export [source flags]   write a shareable report
  --format html|markdown   self-contained page (default) or a pull-request summary
  --run PATH            include a recorded run or runs directory (repeatable)
  -o FILE               output (default infraglass-report.html, or stdout for markdown)

infraglass demo [--speed N]
infraglass healthcheck      for container health checks
infraglass version
```

Flags for `serve` and `demo` can also be set with `INFRAGLASS_*` environment variables, such as
`INFRAGLASS_ADDR`, which the container image uses. The
[command reference](https://ityashag.github.io/infraglass/docs/cli.html) lists them all.

`record` exits non-zero when Terraform reports an error, so `terraform apply -json tfplan |
infraglass record` fails a CI step even without `set -o pipefail`.

## How it works

```mermaid
flowchart LR
  TF[terraform show -json] --> L[inventory: resources, links, policies]
  AJ[terraform apply -json] --> R[infraglass record] --> F[.infraglass/runs/*.jsonl]
  F --> W[live: run status per resource]
  L --> S[local server: 127.0.0.1, token, read-only API]
  W --> S
  S --> UI[browser: graph, table, timeline]
```

## Roadmap

- OpenTofu in CI
- CloudWatch Logs and metrics next to each resource (read-only, with your own credentials)
- Drift: state against live infrastructure
- Several workspaces in one view
- Policies for Google Cloud and Azure
- A team server mode with sign-in, and a Backstage plugin

Ideas and votes are welcome in [issues](https://github.com/ityashag/infraglass/issues).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). `make check` runs what CI runs.

## License

[Apache License 2.0](LICENSE). Terraform is a trademark of HashiCorp, Inc. Infraglass is an
independent project, not affiliated with or endorsed by HashiCorp.
