# Reports and CI

`infraglass export` turns a state, a plan and any recorded runs into something you can share.

## A single HTML file

```bash
infraglass export --dir . --plan-file tfplan -o plan.html
```

The file is the full viewer, with graph, table, timeline and details, and the data built in. It
opens from disk or as a CI artefact with no server and no network. Its Content-Security-Policy
allows only its own code, by hash. Sensitive values are hidden and account IDs masked, as in the
live viewer. The file is written with mode `0600`, so you decide who sees it.

Include runs to show how an apply went:

```bash
infraglass export --dir . --run .infraglass/runs -o apply.html
```

Provisioner output and diagnostic details can contain anything a script printed, so a report
leaves them out by default and says so. Add `--include-run-output` to keep them. Every kept line
still goes through the secret scrubber, but treat such a report as sensitive.

## A Markdown summary

```bash
infraglass export --dir . --plan-file tfplan --format markdown > plan.md
```

For a plan, it gives the totals and a table of every create, update, replace and delete, with the
attributes behind each replacement. It also lists any access findings, and how each included run
went. Values from Terraform are escaped, so nothing in a resource name can break the table.

## GitHub Actions

Comment a plan summary on every pull request, and keep the interactive report as an artefact:

```yaml
name: Plan
on: pull_request
permissions:
  contents: read
  pull-requests: write
jobs:
  plan:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v5
      - uses: hashicorp/setup-terraform@v3
        with:
          terraform_wrapper: false
      - uses: actions/setup-go@v6
        with:
          go-version: stable
      - run: go install github.com/ityashag/infraglass/cmd/infraglass@latest
      - run: terraform init -input=false
      - run: terraform plan -input=false -out=tfplan
      - run: infraglass export --plan-file tfplan --format markdown -o plan.md
      - run: infraglass export --plan-file tfplan -o plan.html
      - run: gh pr comment "$PR" --body-file plan.md
        env:
          GH_TOKEN: ${{ github.token }}
          PR: ${{ github.event.pull_request.number }}
      - uses: actions/upload-artifact@v4
        with:
          name: terraform-plan
          path: plan.html
```

Pin the actions to commit SHAs in your own workflows. Cloud credentials for `terraform plan` work
as they do today; Infraglass needs none.
