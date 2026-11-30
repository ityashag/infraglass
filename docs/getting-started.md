# Getting started

Infraglass reads what Terraform already writes, `terraform show -json` and the `-json` stream of
an apply, and shows it as one picture in your browser. It's a single binary. It changes nothing
and makes no cloud API calls of its own. (When your state is in a remote backend, `terraform show`
needs that backend's usual credentials; saved JSON from `terraform show -json` needs none.)

## Install

Pick one:

```bash
# Go 1.27 or later
go install github.com/ityashag/infraglass/cmd/infraglass@latest

# Docker (see the Docker page)
docker run --rm -p 127.0.0.1:7788:7788 ghcr.io/ityashag/infraglass
```

Or download a binary for macOS, Linux or Windows from the
[releases page](https://github.com/ityashag/infraglass/releases). Every release has a
`checksums.txt` and signed build provenance, which you can check with
`gh attestation verify <file> -R ityashag/infraglass`.

## Try the demo

```bash
infraglass demo
```

A browser opens on a plan for a sample AWS stack, a pull request with changes worth catching, and
then replays its apply. Every ID in it is made up. Press **Guide** for a one-minute walk-through. Or open the
[live demo](../demo/index.html), which runs entirely in your browser.

## Look at your own project

In any Terraform directory where `terraform init` has run:

```bash
infraglass serve
```

Infraglass runs `terraform show -json`, starts a viewer on `127.0.0.1`, and opens a link that
carries a one-time session token. Press `Ctrl+C` to stop it.

To see what a change will do before you apply it:

```bash
terraform plan -out=tfplan
infraglass serve --plan-file tfplan
```

If you already have JSON, for example from CI, point at it directly:

```bash
terraform show -json > state.json
infraglass serve --state state.json
```

## Find your way around

- **Graph** lays resources out from foundations on the left to the things that use them on the
  right. Drag to pan, scroll to zoom, press `F` to fit, and click a resource for its details.
- **Table** lists everything and sorts by any column. It's the default view above 600 resources.
- **Timeline** shows a run as one bar per resource. See [Live applies](live-applies.md).
- The **sidebar** shows totals, the plan breakdown, access findings, services and modules. Click
  any row to filter the graph.
- The **details panel** has four tabs: *Overview* (what it depends on, what uses it, what it can
  access, and for plans the attribute changes), *Attributes* (searchable, with sensitive values
  hidden), *Access* (policies and findings) and *Activity* (its part in the current run).

Press `?` for keyboard shortcuts.

## Next

- [Watch an apply live](live-applies.md)
- [Review a plan](plan-review.md)
- [Share a report or post a summary from CI](reports-and-ci.md)
