# FAQ

## Which Terraform versions work?

Terraform 1.x. CI runs the real Terraform 1.5.7, 1.9.8 and the latest release against every
change. Infraglass reads only documented formats through HashiCorp's
[terraform-json](https://github.com/hashicorp/terraform-json) library, which refuses a format major
version it doesn't know instead of misreading it.

## Which providers?

All of them. The graph, plans, live applies, reports and attribute views don't depend on the
provider. Access links and console links currently understand AWS-style policies and ARNs.

## Does it work with OpenTofu?

OpenTofu writes the same JSON formats, and `--terraform tofu` (or a `tofu` binary on `PATH`) is
supported, but it isn't tested in CI yet. Saved JSON from `tofu show -json` works with `--state`
and `--plan`.

## Do I have to change my Terraform code?

No. There's no provider, module or plugin to add. Infraglass never wraps or patches Terraform.

## Does it send anything anywhere?

No. There's no telemetry and no cloud API calls. The only network activity is your browser talking
to the viewer on `127.0.0.1`.

## Can my team share one viewer?

Today it's designed for one person on their own machine. To share, send an exported HTML report.
For a shared viewer, put it behind your own TLS proxy with `--allow-remote --allow-host <name>`
and read [SECURITY.md](https://github.com/ityashag/infraglass/blob/main/SECURITY.md) first. A team
server with sign-in is on the roadmap.

## How big can a state be?

The graph is comfortable up to a few hundred resources. Above 600 the viewer opens in the table
view; the graph is still one click away. Files up to 512 MB are accepted.

## How is this different from…

- **`terraform graph`** draws configuration dependencies only. It shows no state, no access, no
  plans and no runs.
- **Terraform visualisers** (Rover, Blast Radius, tfmap and others) draw a graph of the
  configuration or state. Infraglass adds who can access what, attribute-level plan review, live
  applies with a timeline, and shareable reports.
- **HCP Terraform, Spacelift and similar platforms** run Terraform for you. Infraglass leaves your
  workflow as it is and only reads its output.
