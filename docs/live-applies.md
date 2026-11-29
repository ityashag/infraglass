# Live applies

Keep the viewer open and pipe any Terraform command that supports `-json` into
`infraglass record`:

```bash
terraform apply -json tfplan | infraglass record
```

`record` prints the same messages Terraform would, so your terminal looks as usual. It also saves
the stream to `.infraglass/runs/<time>.jsonl`, which `infraglass serve` watches by default.

While it runs:

- each resource goes **pending → applying → done**, or **failed**, right on the graph;
- resources that don't exist in the state yet appear as dashed placeholders;
- the footer shows progress, elapsed time and the totals Terraform reports;
- the **Timeline** view shows one bar per resource, like a CI pipeline's stage view;
- **Log** opens the full output, with errors and warnings highlighted.

When the run finishes, the viewer reloads the state on its own. Earlier runs stay in the run
picker in the footer.

## Other commands

`record` works with any command that streams JSON:

```bash
terraform plan -json | infraglass record          # shown as a planned run
terraform destroy -json | infraglass record
terraform apply -json -auto-approve | infraglass record
```

## In CI

`record` exits with status 1 when Terraform reports an error, so the step fails even if your shell
doesn't use `set -o pipefail`. It also fails when its input isn't a JSON stream, which usually
means `-json` was left out.

Save to a known file and keep it as an artefact, or turn it into a report with
`infraglass export --run`:

```bash
terraform apply -json tfplan | infraglass record runs/apply.jsonl
infraglass export --dir . --run runs/apply.jsonl -o apply-report.html
```

## Where runs are kept

| Setting | Default |
|---|---|
| Where `record` writes | `.infraglass/runs/` in the current directory (`--dir` to change, or name a file) |
| What `serve` watches | `<dir>/.infraglass/runs` (`--follow` for another file or directory, `--no-live` for none) |
| How many it keeps | The 50 newest files |
| File permissions | `0600` in a `0700` directory, because streams can include provisioner output |

Add `.infraglass/` to your `.gitignore`.

## Compatibility

The stream is Terraform's
[machine-readable UI](https://developer.hashicorp.com/terraform/internals/machine-readable-ui).
Infraglass ignores fields it doesn't know and refuses a major version it doesn't support (it reads
`1.x`), as HashiCorp recommends.
