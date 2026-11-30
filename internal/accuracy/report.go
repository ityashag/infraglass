package accuracy

import (
	"fmt"
	"sort"
	"strings"
)

// Meta describes where the fixtures came from.
type Meta struct {
	Terraform  string
	Provider   string
	LocalStack string
	// About says what each fixture is, by file name.
	About map[string]string
}

// Render writes the accuracy page from the results.
func Render(m Meta, results []Result) string {
	var b strings.Builder
	b.WriteString(`# Accuracy

How what Infraglass reports compares with facts written by hand, on recorded output of the real
AWS provider. This page is generated from the tests (` + "`go test ./internal/accuracy -update`" + `),
and CI fails if it no longer matches what Infraglass does.

## What this measures, and what it doesn't

- **Real provider output, emulated API.** The fixtures are Terraform ` + m.Terraform + ` with the real
  ` + "`hashicorp/aws`" + ` provider ` + m.Provider + `, applied to [LocalStack](https://github.com/localstack/localstack)
  ` + m.LocalStack + `, an AWS emulator, by ` + "`scripts/gen-aws-fixtures.sh`" + `. Attribute names and shapes are
  the provider's own. Values the API computes come from LocalStack, which can differ from AWS.
  Resources LocalStack's free edition can't create (a load balancer, a database, an HTTP API) are
  only planned, never applied.
- **One stack.** About 80 resources covering a VPC, security groups in both rule styles, IAM
  roles, users and policies of every kind, DynamoDB, Lambda, S3, KMS, SQS and secrets. It's a
  check of the cases it covers, not a measure of every configuration.
- **Expectations written first.** Each fixture's expected facts were written from the
  configuration before Infraglass ran on it. Where Infraglass disagreed, the code was fixed, or the
  difference is listed below with its reason.
- **Not security assurance.** It checks that Infraglass reads correctly what the configuration
  declares. Access is still observed from policy text, not effective permissions: conditions,
  Deny statements, permission boundaries and SCPs aren't evaluated.

## Results

| Fixture | What it is | Expected facts | Found | Missed | False alarms |
|---|---|---|---|---|---|
`)
	var tExp, tFound, tMiss, tFalse int
	for _, r := range results {
		exp := len(r.Found) + len(r.Missed)
		tExp, tFound, tMiss, tFalse = tExp+exp, tFound+len(r.Found), tMiss+len(r.Missed), tFalse+len(r.FalseAlarms)
		fmt.Fprintf(&b, "| `%s` | %s | %d | %d | %d | %d |\n", r.Fixture, m.About[r.Fixture], exp, len(r.Found), len(r.Missed), len(r.FalseAlarms))
	}
	fmt.Fprintf(&b, "| **All** | | **%d** | **%d** | **%d** | **%d** |\n\n", tExp, tFound, tMiss, tFalse)

	b.WriteString("### By category\n\n| Category | What it checks | Expected | Found | Missed | False alarms |\n|---|---|---|---|---|---|\n")
	type counts struct{ exp, found, miss, fa int }
	byCat := map[string]*counts{}
	get := func(f string) *counts {
		c := category(f)
		if byCat[c] == nil {
			byCat[c] = &counts{}
		}
		return byCat[c]
	}
	for _, r := range results {
		for _, f := range r.Found {
			get(f).exp++
			get(f).found++
		}
		for _, f := range r.Missed {
			get(f).exp++
			get(f).miss++
		}
		for _, f := range r.FalseAlarms {
			get(f).fa++
		}
	}
	cats := make([]string, 0, len(byCat))
	for c := range byCat {
		cats = append(cats, c)
	}
	sort.Strings(cats)
	for _, c := range cats {
		n := byCat[c]
		fmt.Fprintf(&b, "| `%s` | %s | %d | %d | %d | %d |\n", c, categoryMeaning[c], n.exp, n.found, n.miss, n.fa)
	}

	b.WriteString("\n## Known misses and false alarms\n\n")
	listed := false
	for _, r := range results {
		for _, f := range append(append([]string{}, r.Missed...), r.FalseAlarms...) {
			kind := "Missed"
			if !contains(r.Missed, f) {
				kind = "False alarm"
			}
			fmt.Fprintf(&b, "- **%s** in `%s`: `%s`. %s\n", kind, r.Fixture, f, r.Reasons[f])
			listed = true
		}
	}
	if !listed {
		b.WriteString("None at the moment. Each one the fixtures found was fixed; the [changelog](https://github.com/ityashag/infraglass/blob/main/CHANGELOG.md) lists them.\n")
	}
	b.WriteString(`
## Reproducing it

` + "```bash" + `
./scripts/gen-aws-fixtures.sh            # needs Docker; never touches a real AWS account
go test ./internal/accuracy -update      # rewrites this page from the results
` + "```" + `

The expected facts are in ` + "`testdata/fixtures/aws/expected/`" + `, one per line, with the format
explained at the top of ` + "`state.txt`" + `. A new case starts there: add it to the configuration, write
what Infraglass should report, then regenerate.
`)
	return b.String()
}

var categoryMeaning = map[string]string{
	"action":           "planned action per resource",
	"actions":          "planned action counts",
	"can-access":       "what a role's evaluated policies reach",
	"drift":            "resources changed outside Terraform",
	"finding":          "access, exposure and data-protection findings",
	"gateway":          "internet, NAT and endpoint gateways",
	"index":            "DynamoDB secondary indexes",
	"outcome":          "what happened to each planned change in a run",
	"placed":           "which subnet a resource sits in",
	"replaced-because": "a replacement's cause is shown",
	"resource-policy":  "resource-based policies, public or not",
	"risk":             "what to review first",
	"role-policy":      "a role's policies and whether each is evaluated",
	"route":            "routes and their targets",
	"main-route-table": "a VPC's main route table",
	"role-attached":    "managed policies attached to a role",
	"runs-as":          "what runs as a role",
	"sg-ingress":       "security group inbound rules",
	"sg-used-by":       "what uses a security group",
	"stream-consumer":  "DynamoDB stream consumers",
	"subnet":           "public or private subnets",
	"table":            "DynamoDB keys",
	"table-reader":     "who can read a table",
	"table-ref":        "what refers to a table",
	"table-setting":    "DynamoDB billing, streams, TTL, backups, encryption",
	"table-writer":     "who can write a table",
	"trust":            "who can assume a role",
}
