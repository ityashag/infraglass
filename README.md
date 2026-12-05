<p align="center">
  <img src="docs/logo.svg" width="112" height="112" alt="Infraglass logo: a dependency graph on a glass tile">
</p>

<h1 align="center">Infraglass</h1>

<p align="center"><strong>See which Terraform changes deserve a closer look, and why. Locally.</strong></p>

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

Infraglass reads a Terraform plan and shows which changes deserve a closer review, and why:
resources that hold data being replaced or deleted, failed checks, drift, and the **blast radius**
of each change (what depends on it). In CI, the same review becomes a pull-request comment, JSON,
and gates that fail the build on what you choose.

Around that, it draws your state as a graph, records applies as they happen with searchable logs,
and shows the access, network and DynamoDB settings it can read from your state. Those are aids to
investigation; see [Limits](#limits).

It's a single binary. It's read-only, runs on your machine, makes no cloud API calls of its own
and needs no account. Because it only reads Terraform's documented JSON output, it works with any
Terraform 1.x project and any provider. (With a remote state backend, `terraform show` needs
that backend's usual credentials; saved JSON needs none.)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshot-dark.png">
  <img alt="Infraglass showing a sample AWS stack: a sidebar with resource counts, access findings and services, and a graph of the resources with their dependencies and live apply status" src="docs/screenshot-light.png">
</picture>

## Try it in ten seconds

```bash
go install github.com/ityashag/infraglass/cmd/infraglass@latest
infraglass demo
```

The demo opens a plan for a sample AWS stack (every ID in it is made up): a pull request that
replaces a DynamoDB table, attaches AdministratorAccess to a role and undoes a console change.
It shows what to review first, then replays the apply, all without Terraform or an account.
Press **Guide** to see how to get each answer for your own project.

Release binaries for macOS, Linux and Windows are on the
[releases page](https://github.com/ityashag/infraglass/releases), with checksums and signed build
provenance ([how to download and verify one](https://ityashag.github.io/infraglass/docs/getting-started.html#install)).
Or with Docker (the image is also on Docker Hub as `yashcse21/infraglass`):

```bash
docker run --rm -p 127.0.0.1:7788:7788 ghcr.io/ityashag/infraglass
```

## Use it on your project

In any initialized Terraform directory:

```bash
infraglass serve                      # the current state
```

Before you apply, see what a plan will do:

```bash
terraform plan -out=tfplan
infraglass serve --plan-file tfplan   # creates, updates, replaces and deletes, color-coded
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

Gate a pipeline on what matters to you (exit status 3 when a gate fails):

```bash
infraglass check --plan-file tfplan --fail-on stateful-change,failed-check,high-finding \
  --json report.json --markdown report.md --html report.html
```

Or use the GitHub Action, which also comments on the pull request and uploads the reports:

```yaml
- uses: ityashag/infraglass@a986fa72abbd3a3458944d9b17784c7d07a1a492 # v0.2.3
  with:
    plan-file: tfplan
    fail-on: stateful-change,failed-check
```

You can also point it at saved JSON, which suits CI artifacts:

```bash
terraform show -json > state.json && infraglass serve --state state.json
terraform show -json tfplan > plan.json && infraglass serve --plan plan.json
```

## What you get

| | |
|---|---|
| **Review first** | Risks ranked by severity: resources that hold data replaced or deleted, failed preconditions, postconditions and check blocks, drift, and changes to resources others depend on. Each resource shows its blast radius, and can highlight it on the graph. |
| **Plans** | Every create, update, replace and delete is color-coded, with a before-and-after view of each changed attribute and the attribute that forces each replacement. |
| **Reports and CI** | One self-contained HTML file, a Markdown summary, or the `infraglass.report/v1` JSON. `infraglass check` gates on risks, findings, drift and checks; `infraglass compare` diffs two snapshots. A GitHub Action posts the summary on the pull request. |
| **Live applies** | Each resource goes pending → applying → done or failed. The Runs view has a history, a Jenkins-style timeline, a log viewer with search and filters, and a plan-vs-apply table. |
| **Graph** | Resources laid out from foundations (left) to the things that use them (right), with service icons, modules and data sources. Links come from references in your configuration, dependencies Terraform recorded, and attribute values that point at another resource's ARN or ID. |
| **Observed access** (AWS) | Policy documents found in any attribute (role trust and inline policies, bucket and key policies, log resource policies, `aws_iam_policy_document` output) are drawn as links: *this role's policy allows `dynamodb:PutItem` on that table*. Risky statements are flagged: every action or resource, public principals with no condition, `iam:PassRole` on `*`, `NotAction`, whole-service wildcards. Read from policy text only. |
| **Explorers** (AWS) | **Network:** subnets marked public or private with the reason, route tables, gateways, what runs where, and security groups open to the internet. **Identity:** each role's trust, its attachments (marked when not evaluated), what runs as it. **DynamoDB:** keys, indexes, streams and consumers, TTL, encryption, backups, and whose policies allow reads and writes. |
| **Details** | Each resource's attributes (searchable, sensitive values hidden), its policies, its links, its run activity, and a link to it in the AWS console. |
| **Views** | Graph, table, explore and runs. Filter by service, module or plan action, search, use the minimap, export an SVG, switch between light and dark themes. |

<img alt="A DynamoDB table selected in the graph: its blast radius lists the eight resources that depend on it, directly or two steps away, and the graph highlights them" src="docs/screenshot-access.png">

<img alt="The network explorer: a VPC with public and private subnets, the reason each is public or private, what is placed in each, and route tables" src="docs/screenshot-explore.png">

<img alt="The Runs view: a list of recorded applies and the log viewer with search, level, event and resource filters" src="docs/screenshot-runs.png">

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
provisioner output unless you ask for it, and run text goes through a secret scrubber.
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
  --format html|markdown|json   self-contained page (default), a pull-request summary, or JSON
  --run PATH            include a recorded run or runs directory (repeatable)
  --include-run-output  keep provisioner output and diagnostic messages (left out by default)
  -o FILE               output (default infraglass-report.html, or stdout otherwise)

infraglass check [source flags]    review for CI; exit 3 when a gate fails
  --fail-on GATES       high-risk, risk, stateful-change, delete, high-finding, finding,
                        drift, failed-check, failed-run
  --json FILE, --markdown FILE, --html FILE

infraglass compare [--format text|markdown|json] BASE.json HEAD.json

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
  TF[terraform show -json] --> L[inventory: resources, links, policies, diff, drift, checks]
  L --> X[explorers and risks: network, IAM, DynamoDB, blast radius]
  AJ[terraform apply -json] --> R[infraglass record] --> F[.infraglass/runs/*.jsonl]
  F --> W[live: runs, redacted]
  X --> S[local server: 127.0.0.1, token, read-only API]
  W --> S
  S --> UI[browser: graph, table, explore, runs]
  X --> C[check and export: HTML, Markdown, JSON, gates]
  W --> C
```

## Limits

- **Access is observed, not effective.** It's read from the policy text in your state. Conditions,
  Deny statements, permission boundaries, SCPs, session policies and AWS-managed policies attached
  by ARN aren't evaluated. Use it to decide what to look into, not as a verdict on who can do what.
- **The AWS analysis is checked on one real stack and sixteen module examples, not every
  configuration.** The [accuracy tests](https://ityashag.github.io/infraglass/docs/accuracy.html)
  compare what Infraglass reports with facts written by hand, on states, plans, drift and a failed
  apply recorded from the real AWS provider (applied to LocalStack, an AWS emulator), and
  [terraform-aws-modules examples](https://ityashag.github.io/infraglass/docs/real-world.html) were
  checked the same way. Please
  [report anything wrong or missed](https://github.com/ityashag/infraglass/issues/new?template=wrong_result.yml):
  each report becomes a new case.
- **Provider support.** The graph, plans, risks, runs and CI work with any provider. Access, the
  explorers and console links are AWS-only.

The [assessment and roadmap](https://ityashag.github.io/infraglass/docs/roadmap.html) page has
the architecture and a comparison with other tools.

## Roadmap

Now: trying it on real pull requests ([how to help](https://ityashag.github.io/infraglass/docs/pilot.html)),
more accuracy cases from what people report, and OpenTofu in CI. Bigger ideas (cost estimates,
several environments, effective permissions, a visual editor, a team mode) wait until people
using it ask for them. [Issues](https://github.com/ityashag/infraglass/issues) are the place to ask.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). `make check` runs what CI runs.

## License

[Apache License 2.0](LICENSE). Terraform is a trademark of HashiCorp, Inc. Infraglass is an
independent project, not affiliated with or endorsed by HashiCorp.
