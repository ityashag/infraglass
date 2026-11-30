// Package accuracy measures what Infraglass reports against facts written by hand for recorded
// Terraform output. It turns a snapshot, or a run's outcome, into facts (one short line each),
// compares them with an expected list, and renders the results as a report.
package accuracy

import (
	"fmt"
	"sort"
	"strings"

	"github.com/ityashag/infraglass/internal/inventory"
	"github.com/ityashag/infraglass/internal/report"
)

// SnapshotFacts lists what Infraglass reports about a snapshot, in every category.
func SnapshotFacts(s *inventory.Snapshot) []string {
	f := facts{}
	f.plan(s)
	for _, r := range s.Resources {
		for _, fd := range r.Findings {
			f.add("finding", r.Address, fd.Rule, fd.Severity)
		}
	}
	if n := s.Insights.Network; n != nil {
		f.network(n)
	}
	if iam := s.Insights.IAM; iam != nil {
		f.iam(iam)
	}
	for _, t := range s.Insights.DynamoDB {
		f.table(t)
	}
	return f.list()
}

// OutcomeFacts lists what happened to each planned change in a run.
func OutcomeFacts(o *report.Outcome) []string {
	f := facts{}
	for _, item := range o.Resources {
		f.add("outcome", item.Address, item.Result)
	}
	return f.list()
}

type facts map[string]bool

func (f facts) add(parts ...string) { f[strings.Join(parts, " ")] = true }

func (f facts) list() []string {
	out := make([]string, 0, len(f))
	for k := range f {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (f facts) plan(s *inventory.Snapshot) {
	counts := map[string]int{}
	for _, r := range s.Resources {
		if r.Mode != "managed" || r.Action == "" || r.Action == "no-op" || r.Action == "read" {
			continue
		}
		counts[r.Action]++
		f.add("action", r.Address, r.Action)
		if r.Action != "replace" {
			continue
		}
		for _, c := range r.Changes {
			if c.ForcesReplacement {
				f.add("replaced-because", r.Address)
				break
			}
		}
	}
	for action, n := range counts {
		f.add("actions", fmt.Sprintf("%s=%d", action, n))
	}
	for _, r := range s.Risks {
		f.add("risk", r.Kind, r.Address, r.Severity)
	}
	for _, d := range s.Drift {
		f.add("drift", d.Address)
	}
}

func (f facts) network(n *inventory.Network) {
	for _, vpc := range n.VPCs {
		for _, sn := range vpc.Subnets {
			f.add("subnet", sn.Address, map[bool]string{true: "public", false: "private"}[sn.Public])
			for _, r := range sn.Resources {
				f.add("placed", r, sn.Address)
			}
		}
		for _, rt := range vpc.RouteTables {
			if rt.Main {
				f.add("main-route-table", rt.Address)
			}
			for _, rr := range rt.Routes {
				f.add("route", rt.Address, rr.Destination, rr.TargetKind)
			}
		}
		for _, g := range vpc.Gateways {
			kind, _, _ := strings.Cut(g.Kind, " ")
			f.add("gateway", g.Address, kind)
			if g.Subnet != "" {
				f.add("placed", g.Address, g.Subnet)
			}
		}
	}
	for _, sg := range n.SecurityGroups {
		for _, rule := range sg.Ingress {
			for _, src := range rule.Sources {
				f.add("sg-ingress", sg.Address, protocol(rule.Protocol), ports(rule.Ports), src)
			}
		}
		for _, u := range sg.UsedBy {
			f.add("sg-used-by", sg.Address, u)
		}
	}
}

func protocol(p string) string {
	switch strings.ToLower(p) {
	case "-1", "all", "", "any":
		return "all"
	}
	return strings.ToLower(p)
}

func ports(p string) string {
	switch p {
	case "", "all", "0-65535", "-1", "any":
		return "all"
	}
	if from, to, ok := strings.Cut(p, "-"); ok && from == to {
		return from
	}
	return p
}

func (f facts) iam(iam *inventory.IAM) {
	for _, role := range iam.Roles {
		for _, p := range role.TrustedBy {
			who := p.Value
			if p.Address != "" {
				who = p.Address
			}
			f.add("trust", role.Address, p.Kind, who)
		}
		for _, p := range role.Policies {
			name := p.Address
			if p.Kind != "inline" && p.ARN != "" {
				name = p.ARN[strings.LastIndex(p.ARN, "/")+1:]
			}
			f.add("role-policy", role.Address, p.Kind, name, map[bool]string{true: "evaluated", false: "not-evaluated"}[p.Evaluated])
			if p.Kind == "attached" && p.ARN != "" {
				f.add("role-attached", role.Address, p.ARN[strings.LastIndex(p.ARN, "/")+1:])
			}
		}
		for _, u := range role.UsedBy {
			f.add("runs-as", role.Address, u)
		}
		for _, a := range role.CanAccess {
			f.add("can-access", role.Address, a.Address)
		}
	}
	for _, rp := range iam.ResourcePolicies {
		f.add("resource-policy", rp.Address, map[bool]string{true: "public", false: "private"}[rp.Public])
	}
}

func (f facts) table(t *inventory.DynamoTable) {
	key := "hash=" + t.HashKey.Name + ":" + t.HashKey.Type
	if t.RangeKey != nil {
		key += " range=" + t.RangeKey.Name + ":" + t.RangeKey.Type
	}
	f.add("table", t.Address, key)
	index := func(kind string, ix inventory.DynamoIndex) {
		parts := []string{"index", t.Address, kind, ix.Name, "hash=" + ix.HashKey.Name}
		if ix.RangeKey != nil {
			parts = append(parts, "range="+ix.RangeKey.Name)
		}
		f.add(append(parts, "projection="+ix.Projection)...)
	}
	for _, ix := range t.GSIs {
		index("gsi", ix)
	}
	for _, ix := range t.LSIs {
		index("lsi", ix)
	}
	onOff := map[bool]string{true: "on", false: "off"}
	f.add("table-setting", t.Address, "billing="+t.BillingMode)
	if t.Stream != nil {
		f.add("table-setting", t.Address, "stream="+t.Stream.ViewType)
		for _, c := range t.Stream.Consumers {
			addr, _, _ := strings.Cut(c, " ")
			f.add("stream-consumer", t.Address, addr)
		}
	}
	if t.TTL != "" {
		f.add("table-setting", t.Address, "ttl="+t.TTL)
	}
	f.add("table-setting", t.Address, "pitr="+onOff[t.PITR])
	f.add("table-setting", t.Address, "encryption="+encryption(t))
	f.add("table-setting", t.Address, "deletion-protection="+onOff[t.DeletionProtection])
	for _, a := range t.Readers {
		f.add("table-reader", t.Address, a.Address)
	}
	for _, a := range t.Writers {
		f.add("table-writer", t.Address, a.Address)
	}
	for _, r := range t.References {
		f.add("table-ref", t.Address, r)
	}
}

func encryption(t *inventory.DynamoTable) string {
	switch {
	case t.KMSKey != "":
		return "customer-kms"
	case strings.Contains(t.Encryption, "managed"):
		return "aws-managed-kms"
	}
	return "aws-owned"
}
