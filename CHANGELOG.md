# Changelog

All notable changes are listed here. The project follows [semantic versioning](https://semver.org/).

## [Unreleased]

### Added

- The image is also on Docker Hub as `yashcse21/infraglass` (same digest and build provenance as
  `ghcr.io/ityashag/infraglass`). Releases push there once the repository has a
  `DOCKERHUB_TOKEN` secret; without it they publish to GHCR only, as before.

### Changed

- Docs site: the sidebar is grouped (Start here, Features, Automate, Reference, Project), each
  page has "On this page", section links, previous and next links and a description for search
  results, code blocks have a Copy button and dimmed comments, GitHub-style `> [!NOTE]` callouts
  render as callouts, and phones and tablets get a menu that stays under the header and lists
  the page's sections as well as every page. The site now runs one small script of its own
  (`script-src 'self'`) for the Copy buttons and that menu; everything else works without it.
- The home page fits every screen: on phones the hero is left-aligned with full-width buttons
  and the screenshot shows its left part at a readable size; the screenshot opens the live demo.
  The hero eases in once, and not at all with reduced motion.
- Getting started leads with reviewing a plan and gives exact commands to download a release,
  check its checksum and verify its build provenance. Trying it on real pull requests has a
  complete workflow to copy, and every example pins the Action to the v0.2.3 commit. A test keeps
  the docs, README and `action.yml` naming one released version.
- `-h` names each flag's argument (`-state file`, `-plan-file file`) and starts with the command's
  usage line. It used to print `-state terraform show -json`.

### Fixed

- The GitLab CI example didn't run: the Terraform image's entrypoint is `terraform`, so the job
  needs `entrypoint: [""]`. It now also checks the download's checksum.
- The CI example that records an apply used an `infraglass` that wasn't on the `PATH`.
- The home page wrapped the Docker command in the middle of the image name, and on phones the
  install command made the whole page scroll sideways. Commands now wrap only at spaces and
  slashes, with continuation lines indented.
- The architecture diagram on the docs site's roadmap page showed as Mermaid code. It's now an
  SVG drawn to match the site, in light and dark, and the README uses it too.

## [0.2.3] - 2026-11-30

### Fixed

Found by running Infraglass on the official terraform-aws-modules examples (docs/real-world.md):

- Plans showed no subnets or route tables when the VPC ID passes through a `local`, as
  terraform-aws-vpc does; and references to a module output also linked to every resource in the
  module, inflating blast radius.
- A route table chosen with `coalescelist` (database, cache and Redshift tiers) was resolved to
  the wrong table, which could show a public subnet as private.
- In a `for_each` module, attachments went to the first instance's role at plan time.
- Gateway endpoints and network ACLs were placed in subnets; the VPC was shown as using its
  default security group; the default route table wasn't marked as main.
- A table encrypted with a key created alongside it was shown with an AWS-managed key in plans.
- `Describe` and `List` actions on `"*"`, which AWS only allows there, were flagged.
- Variable validations Terraform checks during apply were listed as risks.
- The CI summary listed every gate checked under "Gates failed"; the report now has a `failed`
  list.
- Graph names lost their index when shortened, and zooming was slow with a trackpad pinch.
- Edges into a node all ended at one point, so arrowheads stacked and a highlighted link's
  arrow could be covered by another; arrowheads also grew with line thickness.
- The graph flickered during a run: every step redrew every node and edge, restarting the
  "applying" animation and resetting hover tooltips. Nodes are now updated in place.
- Run notices piled up when runs finished quickly: a repeated notice now shows a count, at most
  three show at once, and a click dismisses one.
- Session tokens are now 48 hex digits. They could end in `_` or `-`, which chat apps, Markdown
  and some terminals drop when they turn a URL into a link, so a pasted link was refused.
- `infraglass demo` now plays exactly like the hosted demo: the page plays the recorded apply
  from the moment it loads, so a refresh watches it from the start, instead of joining a replay
  the server was already running.
- Resources Terraform only refreshes during a run were shown as pending, so the run read "2/7
  done" and the timeline listed resources it never changed. They're now marked unchanged.
- A first visit with no state, plan or runs showed the empty message twice, zoom buttons with
  nothing to zoom, a full progress bar and an empty Services heading. Each view now says once
  what's missing and the command that fills it.
- A link between two resources in the same column was drawn as a straight line through the
  nodes between them, so it looked like a chain; it now bows out to the left.
- Hovering a node turned its links purple but left their arrowheads grey and under other
  lines; a steep link met its arrowhead at an angle; and a highlighted access link had a purple
  arrowhead on an orange line.

### Changed

- The demo is now a plan: a pull request against the sample stack that replaces a DynamoDB
  table, attaches AdministratorAccess to a role, resizes the database and undoes a console
  change. It opens on what to review first, then replays the apply of those changes.

### Added

- A Guide, offered on the first visit and from the toolbar: what Infraglass answers and how to
  get each answer for your own project, explained with the findings, roles and resource
  policies of what's loaded.

- `scripts/realworld-smoke.sh`: plans the terraform-aws-modules examples on LocalStack and runs
  `infraglass check` on each.
- Double-click to zoom in on the graph (Shift to zoom out); two-finger scrolling pans.

## [0.2.2] - 2026-11-30

### Added

- Accuracy tests on real AWS provider output: a state, plans before and after creation, drift
  and a failed apply, recorded by applying a 60-resource stack to LocalStack
  (`make aws-fixtures`), each with a hand-written list of what Infraglass should report. The
  results are published in docs/accuracy.md, which CI keeps current.
- Plan analysis follows the configuration's references when IDs aren't known yet, so subnets,
  routes, placement and security group rules are shown before the first apply.
- An `incomplete` result in plan-vs-apply (and the JSON contract): a change that started but never
  finished in a run that ended, such as a replace whose destroy ran and whose create didn't.
- Issue templates for pilot feedback and for wrong or missed results, and a page on trying
  Infraglass on real pull requests.

### Fixed

What the real provider output showed, all fixed:

- Drift: a refresh that only fills in empty values (tags going from null to `{}`, computed lists)
  was reported as drift, on every resource. Only changes to recorded values count now.
- Policy documents from `aws_iam_policy_document` data sources got findings, links and resource
  policy entries of their own, including one only used inside a secret. Findings now appear where
  a policy is attached.
- The default KMS key policy (the account's own root with `kms:*`) and default VPC endpoint
  policies were flagged as risky or public.
- A broad AWS-managed policy was flagged on the role instead of the attachment that grants it, and
  missed for users.
- Readers and writers of a table through a customer-managed policy were shown as the policy, not
  the roles it's attached to; access through a table's stream ARN was missed.
- Refreshed states repeat what separate resources manage (a role's inline policies and attached
  ARNs, a bucket's or queue's policy); these were counted twice.
- In a plan, a rule whose security group ID wasn't known yet was attached to another group with an
  unknown ID, and public subnets showed as private.
- An update was blamed for bringing in a risky policy that was already there.
- Deleting a resource counted dependents that are deleted with it.

## [0.2.1] - 2026-11-30

### Security

- Shared reports now leave out diagnostic summaries too, not only their details: in the run's
  diagnostics, each resource's errors and the log. A summary can quote a value the secret
  scrubber doesn't recognise. What failed, where and with what severity is kept.

### Fixed

- Risks from check results always name what they're about (`check.health`, `var.replicas`,
  `output.url` or the resource), so the "Review first" table never has an empty address. Their
  message says what failed ("Check block failed: …") without repeating the address.

## [0.2.0] - 2026-11-30

### Security

- Policies inside attributes Terraform marks sensitive are no longer parsed, so their contents
  can't reach links, findings, snapshots or exported reports.
- Exported reports leave out provisioner output and diagnostic details unless
  `--include-run-output` is passed, and every kept run line goes through a secret scrubber.
- Exported reports and recorded runs are owner-only (`0600`) even when they replace an existing
  file.
- The docs-site generator only replaces a directory it created, never the working directory,
  a parent of it, or the docs.
- Releases and container images publish only after the tagged commit's required checks pass.

### Changed

- Each parsed policy lists what wasn't evaluated (NotPrincipal, NotResource, NotAction,
  conditions, Deny), and the docs say plainly that a remote state backend needs its own
  credentials.

### Added

- Review first: risks ranked by severity for stateful resources replaced or deleted, failed
  checks, drift, and changes to resources others depend on; a blast radius for every resource,
  with a graph highlight; drift from `resource_drift`; and check results (preconditions,
  postconditions, `check` blocks and variable validations).
- `infraglass check`, with `--fail-on` gates and exit status 3, and the `infraglass.report/v1`
  JSON contract (also `export --format json`), including plan-vs-apply outcomes for runs.
- A GitHub Action (`uses: ityashag/infraglass`) that verifies the release it installs, writes the
  job summary, keeps one pull-request comment up to date, uploads reports and fails on gates.
- `infraglass compare` for two states or plans, as text, Markdown or JSON.
- Explorers: network (VPCs, subnets with why each is public or private, route tables, gateways,
  placement, security groups and internet exposure), identity (roles, trust, attachments with
  evaluation status, users, what runs as a role and what it can reach, resource policies) and
  DynamoDB (keys, indexes, streams and consumers, TTL, encryption, backups, readers and writers).
- A Runs view: run history, timeline, a log viewer with search and filters, copy and redacted
  download, and a plan-vs-apply table.
- A larger demo stack with a VPC, load balancer, database, bastion and a DynamoDB table with
  indexes and a stream.
- Plan review: a before-and-after view of every attribute an update or replace changes, marking
  the attributes that force a replacement. Changed secrets show as changes but stay masked.
- `infraglass export`: one self-contained HTML file of the viewer and its data (state or plan,
  plus recorded runs), or a Markdown summary for pull requests and CI.
- A documentation website on GitHub Pages, with a live demo that runs in the browser.
- A container image (`ghcr.io/ityashag/infraglass`): distroless, non-root, multi-arch, with a
  health check and signed build provenance.
- `INFRAGLASS_*` environment variables for the `serve` and `demo` flags, and
  `infraglass healthcheck`.
- A logo, used for the app icon, the website, the README and link previews.

## [0.1.1] - 2026-11-29

### Fixed

- `infraglass version` reports the real version for binaries built with `go install`
  instead of `dev`.

## [0.1.0] - 2026-11-29

### Added

- `infraglass serve`: one picture of a Terraform state or saved plan. It shows every resource,
  how they depend on each other, and who can access what, read from the policy documents in
  their attributes.
- Live applies: `terraform apply -json | infraglass record` streams progress into the open
  viewer, with a graph overlay, a timeline view and a run history.
- Access findings for risky policy statements: all actions, all resources, public principals,
  `iam:PassRole` on `*`, `NotAction`.
- Graph, table and timeline views; sidebar summary with filters by service, module and plan
  action; minimap; search; SVG export; light and dark themes.
- `infraglass demo`: a sample AWS stack with a simulated apply, no Terraform needed.
- Security: loopback-only by default, session token, Host checks, strict CSP, read-only API,
  sensitive-value and account-ID masking.

[Unreleased]: https://github.com/ityashag/infraglass/compare/v0.2.3...HEAD
[0.2.3]: https://github.com/ityashag/infraglass/compare/v0.2.2...v0.2.3
[0.2.2]: https://github.com/ityashag/infraglass/compare/v0.2.1...v0.2.2
[0.2.1]: https://github.com/ityashag/infraglass/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/ityashag/infraglass/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/ityashag/infraglass/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/ityashag/infraglass/releases/tag/v0.1.0
