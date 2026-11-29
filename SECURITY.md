# Security policy

## Reporting a vulnerability

Please report vulnerabilities privately through GitHub:
**Security → Report a vulnerability** on this repository. Don't open a public issue.

Include what you found, how to reproduce it and the version (`infraglass version`). You'll get
an acknowledgement within three working days and a plan within ten. Fixes are released as a new
patch version, with credit to the reporter unless you'd rather not.

## Supported versions

Only the latest release gets security fixes while the project is below 1.0.

## Security model

Infraglass is a local, read-only viewer for one person's infrastructure. It is designed so that
running it can't change anything and can't leak more than the person running it can already see.

**It never changes anything.**

- It reads Terraform's documented JSON output (`terraform show -json`) and the stream that
  `terraform apply -json` writes. It never runs `plan`, `apply`, `import` or `state` commands,
  never takes a state lock and never writes state.
- The HTTP API accepts only `GET` and `HEAD`.
- Infraglass itself makes no calls to any cloud or provider API. With `--state`, `--plan` or
  `demo` it needs no credentials at all.
- `--dir` (the default for `serve` and `export`) runs `terraform show`, and Terraform reads the
  state through your backend configuration exactly as if you ran it yourself. A remote backend
  (S3, Azure Storage, GCS, HCP Terraform and others) therefore needs whatever credentials it
  normally needs, and Terraform makes its usual read requests to it. Infraglass never sees or
  stores those credentials. To avoid backend access, pass saved JSON with `--state` or `--plan`.

**Only you can open the page.**

- It listens on `127.0.0.1` by default. Listening on any other address needs `--allow-remote`.
- Every start creates a random 192-bit session token. The link printed in the terminal carries
  it once. The page swaps it for an `HttpOnly`, `SameSite=Strict` cookie and removes it from the
  address bar. Tokens are compared in constant time.
- Requests whose `Host` header isn't a loopback name (or one you allowed with `--allow-host`) are
  refused, which blocks DNS-rebinding attacks from web pages.

**The page can't be turned against you.**

- A strict Content-Security-Policy (`default-src 'none'`, scripts and styles from the page itself
  only, no inline code) plus `X-Frame-Options: DENY`, `nosniff` and `no-referrer`.
- All values from state, plans and streams are inserted as text, never as HTML.
- The "Open in the AWS console" link is a server-side redirect that only ever goes to
  `https://console.aws.amazon.com/`.

**It shows less than Terraform does.**

- Values Terraform marks sensitive are replaced with `(sensitive)`, and attributes with
  credential-shaped names (`password`, `secret`, `token`, `private_key` and similar) are hidden
  even when a provider forgot to mark them.
- AWS account IDs are masked (`••••••••9012`) unless you pass `--show-account-ids`.
- Recorded streams and exported reports are owner-only (`0600`), including when they replace an
  existing file: reports are written to a new file and renamed into place, and `record` tightens
  an existing file before appending.
- Every line kept from a run goes through a secret scrubber (access keys, tokens, JWTs, private
  keys, credentials in URLs, `password=`-style pairs). It is best effort, so shared reports also
  leave out provisioner output and diagnostic messages unless you pass `--include-run-output`.
- Policy analysis works only from values Terraform didn't mark sensitive, so a policy inside a
  sensitive attribute is never parsed into links, findings or reports.

### Remote use

`--allow-remote` serves plain HTTP. Anyone who can see the traffic can read the token and your
infrastructure. Put it behind a TLS-terminating proxy or an SSH tunnel
(`ssh -L 7788:127.0.0.1:7788 host`), and add the proxy's host name with `--allow-host`.

## How the code is checked

Every change runs `go test -race`, golangci-lint (including gosec), govulncheck and CodeQL for
Go, JavaScript and GitHub Actions. The parsers that read untrusted input have fuzz tests. All
GitHub Actions are pinned to commit SHAs with least-privilege permissions, and release binaries
carry signed build provenance.
