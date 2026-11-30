# Contributing

Thanks for helping. Bug reports, ideas and pull requests are all welcome.

## Ground rules

- **Read-only, always.** Infraglass must never change infrastructure, state or anything in the
  cloud. A change that would need write access won't be merged.
- **Terraform's public formats only.** Read `terraform show -json` and the `-json` streams
  through `hashicorp/terraform-json`. Don't parse raw state files or depend on Terraform
  internals; that's what keeps it compatible with every Terraform version.
- **No provider-specific core.** The core works for any provider. Provider knowledge (such as AWS
  console links) stays small, optional and covered by tests.
- **No third-party code in the page.** The viewer is plain HTML, CSS and JavaScript with no
  build step, so it works offline and its CSP stays strict. Insert values with `textContent`,
  never `innerHTML`.

## Development

You need Go (the version in `go.mod`) and, for the end-to-end tests, Terraform 1.5 or later.

```bash
make test      # unit tests
make race      # with the race detector
make lint      # golangci-lint v2 (includes gosec)
make vuln      # govulncheck
make demo      # build and open the built-in sample
make check     # everything CI runs
```

Try your change in the browser:

```bash
go run ./cmd/infraglass demo                          # no Terraform needed
go run ./cmd/infraglass serve --plan testdata/fixtures/plan_change.json
```

### Test fixtures

`testdata/fixtures` holds real Terraform output generated from `testdata/terraform/basic`, which
uses only the built-in `terraform_data` resource, so no provider, network or account is needed.
To regenerate after a Terraform release:

```bash
make fixtures
```

`testdata/fixtures/aws` holds output of the real AWS provider for the accuracy tests
([docs/accuracy.md](docs/accuracy.md)), recorded by applying `testdata/terraform/aws` to
LocalStack in Docker. The script never touches a real AWS account (see its header). To regenerate,
or after changing the configuration:

```bash
make aws-fixtures                        # needs Docker and network access
go test ./internal/accuracy -update      # rewrites docs/accuracy.md
```

Write what Infraglass should report in `testdata/fixtures/aws/expected/` before running it, so
the expectations come from the configuration, not from the output.

## Pull requests

- Keep each pull request to one change, with tests for new behavior.
- `make check` must pass.
- Use a short imperative title, such as `Show drift in the timeline`.
- By contributing you agree that your contribution is licensed under the Apache License 2.0.

## Reporting security issues

Please don't open a public issue. See [SECURITY.md](SECURITY.md).
