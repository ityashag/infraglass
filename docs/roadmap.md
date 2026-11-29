# Assessment and roadmap

Where Infraglass is, what it's for, and what comes next. Everything under **Shipped** is built
and tested. Everything under **Research** is a design, not a feature.

## What Infraglass is for

A **trustworthy Terraform change-review and infrastructure-understanding tool** that runs on your
machine and in CI. It explains what a change does, what it could affect, and what a reviewer
should look at. It also shows what the infrastructure is (network, identities, data stores) and
how each apply went. It reads only Terraform's documented JSON, so it works with any Terraform
1.x project without changing it.

It is not a Terraform runner, a cloud console or a hosted platform. Those choices keep it safe to
point at production and easy to adopt.

## Architecture

```mermaid
flowchart LR
  subgraph inputs [Terraform's own output]
    S[terraform show -json<br/>state or plan]
    A[apply / plan / destroy -json<br/>via infraglass record]
  end
  S --> INV[inventory<br/>resources, links, policies,<br/>plan diff, drift, checks]
  INV --> EXP[explorers<br/>network, IAM, DynamoDB]
  INV --> AN[analysis<br/>blast radius, risks]
  A --> LIVE[live<br/>runs, redaction]
  EXP --> SNAP[(snapshot)]
  AN --> SNAP
  SNAP --> SRV[server<br/>127.0.0.1, token, read-only]
  LIVE --> SRV
  SNAP --> REP[report<br/>HTML, Markdown, JSON v1, gates]
  LIVE --> REP
  SRV --> UI[viewer: graph, table,<br/>explore, runs]
  REP --> CI[CLI check / GitHub Action]
```

| Package | Responsibility |
|---|---|
| `internal/inventory` | Load state and plans through `terraform-json`; mask; links; policies; plan diff; drift; checks; blast radius; risks; explorers; snapshot compare |
| `internal/policy` | Parse policy documents, findings, ARN patterns, what isn't evaluated |
| `internal/live` | Parse the machine-readable UI stream into runs; watch files; redacted copies |
| `internal/redact` | Best-effort secret scrubbing for free text |
| `internal/report` | Self-contained HTML, hosted page, Markdown, the `infraglass.report/v1` JSON contract, gates, plan-vs-apply |
| `internal/server` | Local HTTP server and its security controls |
| `internal/source`, `internal/record`, `internal/demo` | Where snapshots come from, recording streams, the sample stack |
| `tools/sitegen` | The documentation site and hosted demo |

Each package depends only on those to its left above. There is one binary and no database.

## Assessment of the earlier version (v0.1.x)

**Strengths:** the read-only security model, the strict reliance on documented formats, the
tests (race, fuzz, real Terraform 1.5 to latest) and the release supply chain.

**Gaps that limited real use:**

1. **Privacy bugs.** An external audit found sensitive values leaking through parsed policies and
   run exports, file modes not enforced on overwrite, an unsafe site-generator delete, and
   publishing not gated on checks. All are fixed, with regression tests (v0.1.2).
2. **Review depth.** It showed what changes, but not what a change could break, what drifted, or
   whether conditions failed.
3. **CI.** Only a Markdown export existed: no machine contract, no gates, no exit codes, no Action.
4. **Understanding.** The graph showed links, but nothing answered "what's in this VPC", "who can
   assume this role" or "who writes to this table".
5. **Runs.** There was a single run view, with no history browser, no log search and no
   plan-to-apply comparison.

## Shipped in this release

| Area | What | Tested by |
|---|---|---|
| Security | Sensitive values never parsed into policies, links or reports; run output redacted in shares; `0600` enforced on overwrite; sitegen delete guard; release gate | `privacy_test.go`, report leak tests, `record`/`export` mode tests, sitegen guard tests |
| Review | Blast radius (direct and transitive dependents), stateful replace/delete risks, drift from `resource_drift`, check results (pre/postconditions, check blocks, validations) | `analysis_test.go` on real and synthetic fixtures |
| CI | `check` with `--fail-on` gates and exit code 3; `infraglass.report/v1` JSON; plan-vs-apply outcomes; a composite GitHub Action, run in CI against fixtures | `contract_test.go`, CLI tests, the CI `GitHub Action` job |
| Explorers | Network (VPCs, subnets, public or private with the reason, routes, gateways, placement, security groups and exposure); IAM (roles, trust, attachments with evaluation status, users, reach, resource policies); DynamoDB (keys, indexes, streams, TTL, encryption, backups, readers and writers with actions, references) | `explore_test.go` on the sample stack |
| Runs | History list, timeline, filterable log viewer with jump-to-resource and redacted download, plan-vs-apply table | browser checks; outcome logic tested in Go |
| Compare | `infraglass compare A B` across states and plans | CLI and inventory tests |

## Competitors and where Infraglass stands

Based on public descriptions of each project. Strengths named here are theirs, not ours.

| Project | Strongest at | Where Infraglass differs |
|---|---|---|
| Rover | Interactive exploration of a plan's configuration and state | Rover draws the graph; Infraglass adds access analysis, plan diffs with replacement causes, live applies, risks and CI gates |
| InfraMap | Clean, simplified provider diagrams | InfraMap aims at diagrams; Infraglass at review and investigation |
| Pluralith | Plan visualisation and PR workflows | Similar PR goal; Infraglass is open source, runs locally with no account, and adds IAM and run views |
| InfraLens | GCP estate viewing with IAM and network views | Comparable explorer idea for another cloud; Infraglass is Terraform-first and AWS-first |
| AIB | Multi-IaC graphs, drift and blast radius | Broader IaC coverage than ours; Infraglass is narrower and stricter about read-only local use |
| TerraGUI, TerraLens | Running and managing Terraform (GUI or terminal) | They run Terraform; Infraglass deliberately never does |
| InfraGraph | Multi-IaC visualisation with an AI advisor | Infraglass has no AI and no hosted service |
| HCP Terraform, Spacelift, env0 | Hosted runs, policy, cost and governance | Infraglass leaves your workflow alone and needs no account |

**What is genuinely different:** one local, read-only tool that covers the whole loop. You can
review a change (diff, causes, blast radius, risks), understand the system (network, IAM, data),
and watch the apply (timeline, logs, plan vs apply). The same answers feed CI as JSON and gates.
And it is strict about privacy.

**Where competitors are stronger:** multi-IaC (CloudFormation, CDK, Pulumi), multi-cloud access
analysis, cost estimates, hosted collaboration, and real drift against live cloud APIs.

## Roadmap

Priorities, by how much they help a reviewer, weighted for security cost and maintenance.

### M1: Trusted review (next)

- **OpenTofu in CI.** Add `setup-opentofu` to the compatibility matrix and document the versions
  tested. *Done when* the same `TestDir*` suite passes on OpenTofu 1.8 or later in CI.
- **Policy attachments, fully.** Evaluate customer-managed policies attached by ARN when the
  policy is in the same state, and add the AWS-managed policy documents for the 50 most common
  policies as a bundled, versioned dataset. *Done when* attached policies contribute access
  links, and the dataset has its own update and tests.
- **Replacement causes in the graph.** Draw "forces replacement" on the edge that causes it.

### M2: Cost delta (optional, offline-first)

Estimate monthly cost changes for common AWS resources from a bundled price table, with
unpriced resources listed explicitly and no account needed. An optional live price refresh would
be a separate, opt-in command. *Done when* the estimate is shown per resource with its
assumptions, and every type we price has a golden test.

### M3: Environments and workspaces

`serve` across several states at once (`--state a.json --state b.json`), grouped by workspace,
account, region and module, with `compare` built into the viewer. *Done when* two environments
can be explored side by side and differences highlighted.

### M4: Effective access (research first)

Model permission boundaries, SCPs (from an optional organisations export), session policies and
conditions with a real evaluator, kept separate from "observed". *Done when* every result says
which layers it considered, and a corpus of AWS documentation examples passes.

### Later: live drift

Compare state with live cloud APIs using the user's own read-only credentials, as an explicit
opt-in command, never in `serve` by default. Terraform's own `plan -refresh-only` already covers
most of this, and Infraglass shows its drift today.

## Research: a visual Terraform editor

**The goal:** drag resources onto a canvas, connect them, edit properties, and get a correct,
reviewable change to the `.tf` files.

**Why it's hard:** HCL is a language, not a data format. Real code uses variables, locals,
modules, `for_each`, conditionals, dynamic blocks, references and comments. Regenerating files
from a diagram destroys all of that. A trustworthy editor has to make *minimal edits to the
existing syntax tree*.

**Approach:**

1. **Read** with `hashicorp/hcl/v2` and `hclwrite`, which keep comments and formatting, and map
   each block to its resource address. `terraform-config-inspect` gives modules and variables.
2. **Edit** only through operations that are safe on the tree: set a literal attribute, add or
   remove a block, add a reference between two resources, add a new resource from a template.
   Anything computed (an expression, a variable, a module input) is shown read-only, labelled
   with where it comes from.
3. **Validate** by writing to a scratch copy, then running `terraform fmt`, `terraform validate`
   and `terraform plan`, and showing the plan in Infraglass's own review view.
4. **Propose** the result as a unified diff for the user to apply or commit. Infraglass would
   never apply infrastructure and would never write files without an explicit confirmation.

**A realistic first version:** editing literal attributes of resources that already exist (an
instance type, a tag, a retention period). It would cover literals only, never expressions, and
go diff, then `fmt`, then `validate`, then plan review.

**Later:** add new resources from templates with references, and drag-to-connect for the few
reference attributes that are unambiguous (a security group to an instance).

**Out of reach for now:** editing inside modules from the root, rewriting `for_each`/`count`
structures, and round-tripping arbitrary expressions.

**Effort:** about 6 to 8 weeks for the first version with tests. It adds `hcl/v2`, which
HashiCorp maintains. It is the right long-term direction, but only after M1 to M3, because it
changes the product from read-only to an editor and needs its own security review.

## Research: a team or central mode

**The need:** one place to see many projects, workspaces and runs.

**The constraint:** state files contain secrets and must not be uploaded to a service by
default.

**Recommended design (if demand appears):**

- **Push reports, not state.** CI already produces the redacted `infraglass.report/v1` JSON and
  the HTML report. A central server would accept only those, signed with the CI's OIDC token, so
  it never sees raw state.
- **Isolation.** Projects are tenants. Each report is bound to a repository and workspace taken
  from the OIDC claims, not chosen by the uploader.
- **Authentication.** SSO through OIDC, with read access per project mapped from the identity
  provider's groups.
- **Storage.** Object storage plus a small metadata index, encrypted at rest, with a retention
  period per project (30 to 90 days by default) and deletion on request.
- **Operations.** It would be a separate deployable with its own threat model and penetration
  test before release. The local tool stays fully functional without it.

**Recommendation:** not before users ask for it. Exported reports and CI artefacts cover
sharing today.

## Research: a DynamoDB data viewer

**The value:** see a few real items next to the table's keys and indexes, to understand access
patterns.

**Design:**

- **Separate and opt in.** `serve --dynamodb-data` enables a read-only endpoint; without the flag,
  no AWS SDK code path exists at run time. It uses the user's own credentials through the
  default AWS chain.
- **Narrow.** Only tables present in the loaded snapshot, never arbitrary names. Only
  `DescribeTable`, `Scan` with a small `Limit` (25) and `Query` on declared keys, paginated with
  an opaque cursor, and nothing that writes.
- **Masked by default.** The viewer shows attribute names and types, with values masked. Values
  appear only after an explicit "reveal sample" click per page, and attributes named like
  secrets or personal data stay masked. Every request is logged locally.
- **Labelled.** "Live data from table X in account …9012, region Y", never mixed with state.

**Not built yet** because it adds the AWS SDK and live cloud calls, which change the
security posture this tool is built on. It needs that trade-off made deliberately, with
DynamoDB Local integration tests, before it ships.
