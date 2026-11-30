package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/ityashag/infraglass/internal/inventory"
	"github.com/ityashag/infraglass/internal/live"
	"github.com/ityashag/infraglass/internal/policy"
)

// maxRows bounds each table, so a huge plan still makes a comment GitHub accepts.
const maxRows = 50

var actionSymbol = map[string]string{
	inventory.ActionCreate:  "+ create",
	inventory.ActionUpdate:  "~ update",
	inventory.ActionReplace: "± replace",
	inventory.ActionDelete:  "− delete",
	inventory.ActionRead:    "↻ read",
	inventory.ActionForget:  "⊘ forget",
}

var actionRank = map[string]int{
	inventory.ActionDelete: 0, inventory.ActionReplace: 1, inventory.ActionUpdate: 2,
	inventory.ActionCreate: 3, inventory.ActionForget: 4, inventory.ActionRead: 5,
}

// Markdown summarises a snapshot (and any runs) for a pull-request comment or a CI summary.
// Every value that comes from Terraform is escaped for a Markdown table cell.
func Markdown(p Payload) string {
	s := p.Snapshot
	var b strings.Builder
	if s.Source == inventory.SourcePlan {
		b.WriteString("## Terraform plan\n\n")
		fmt.Fprintf(&b, "**%s**", planLine(s.Summary.Actions))
	} else {
		b.WriteString("## Terraform state\n\n")
		fmt.Fprintf(&b, "**%d resources**, %d data sources, %d modules", s.Summary.Resources, s.Summary.DataSources, s.Summary.Modules)
	}
	if s.TerraformVersion != "" {
		fmt.Fprintf(&b, " · Terraform %s", cell(s.TerraformVersion))
	}
	b.WriteString("\n\n")
	for _, n := range s.Notes {
		fmt.Fprintf(&b, "> %s\n\n", cell(n))
	}

	if g := p.Gate; g != nil && len(g.FailOn) > 0 {
		if g.Passed {
			fmt.Fprintf(&b, "✅ **Gates passed** (%s)\n\n", cell(strings.Join(g.FailOn, ", ")))
		} else {
			fmt.Fprintf(&b, "❌ **Gates failed:** %s (checked: %s)\n\n", cell(strings.Join(g.Failed, ", ")), cell(strings.Join(g.FailOn, ", ")))
			for i, r := range g.Reasons {
				if i == 10 {
					fmt.Fprintf(&b, "- …and %d more\n", len(g.Reasons)-10)
					break
				}
				fmt.Fprintf(&b, "- %s\n", cell(r))
			}
			b.WriteString("\n")
		}
	}
	writeRisks(&b, s)
	if s.Source == inventory.SourcePlan {
		writeChanges(&b, s)
	}
	writeDrift(&b, s)
	writeChecks(&b, s)
	writeFindings(&b, s)
	for _, r := range p.Runs {
		writeRun(&b, r)
		if s.Source == inventory.SourcePlan {
			writeOutcome(&b, Compare(s, r))
		}
	}

	fmt.Fprintf(&b, "<sub>Made with [Infraglass](https://github.com/ityashag/infraglass) %s", cell(p.Info.Version))
	if p.Info.Masked {
		b.WriteString(" · AWS account IDs masked")
	}
	b.WriteString("</sub>\n")
	return b.String()
}

func planLine(actions map[string]int) string {
	add := actions[inventory.ActionCreate] + actions[inventory.ActionReplace]
	change := actions[inventory.ActionUpdate]
	destroy := actions[inventory.ActionDelete] + actions[inventory.ActionReplace]
	line := fmt.Sprintf("%d to add, %d to change, %d to destroy", add, change, destroy)
	if n := actions[inventory.ActionReplace]; n > 0 {
		line += fmt.Sprintf(" (%d replaced)", n)
	}
	return line
}

func writeChanges(b *strings.Builder, s *inventory.Snapshot) {
	var rows []*inventory.Resource
	for _, r := range s.Resources {
		if _, ok := actionRank[r.Action]; ok && r.Action != inventory.ActionRead {
			rows = append(rows, r)
		}
	}
	if len(rows) == 0 {
		b.WriteString("No changes.\n\n")
		return
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if actionRank[rows[i].Action] != actionRank[rows[j].Action] {
			return actionRank[rows[i].Action] < actionRank[rows[j].Action]
		}
		return rows[i].Address < rows[j].Address
	})
	b.WriteString("| Action | Resource | Details |\n|---|---|---|\n")
	for i, r := range rows {
		if i == maxRows {
			fmt.Fprintf(b, "| | …and %d more | |\n", len(rows)-maxRows)
			break
		}
		fmt.Fprintf(b, "| %s | %s | %s |\n", actionSymbol[r.Action], code(r.Address), cell(details(r)))
	}
	b.WriteString("\n")
}

func details(r *inventory.Resource) string {
	var forced, changed []string
	for _, c := range r.Changes {
		if c.ForcesReplacement {
			forced = append(forced, c.Path)
		} else {
			changed = append(changed, c.Path)
		}
	}
	var parts []string
	if len(forced) > 0 {
		parts = append(parts, "replaced because of "+list(forced, 3))
	} else if r.ActionReason != "" {
		parts = append(parts, strings.ReplaceAll(r.ActionReason, "_", " "))
	}
	if len(changed) > 0 {
		parts = append(parts, "changes "+list(changed, 4))
	}
	return strings.Join(parts, "; ")
}

func list(items []string, n int) string {
	if len(items) <= n {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(items[:n], ", "), len(items)-n)
}

func writeRisks(b *strings.Builder, s *inventory.Snapshot) {
	if len(s.Risks) == 0 {
		return
	}
	fmt.Fprintf(b, "### Review first: %d high, %d medium, %d low\n\n", s.Summary.Risks[policy.SeverityHigh], s.Summary.Risks[policy.SeverityMedium], s.Summary.Risks[policy.SeverityLow])
	b.WriteString("| Severity | Address | Why |\n|---|---|---|\n")
	for i, r := range s.Risks {
		if i == maxRows {
			fmt.Fprintf(b, "| | …and %d more | |\n", len(s.Risks)-maxRows)
			break
		}
		addr := ""
		if r.Address != "" {
			addr = code(r.Address)
		}
		fmt.Fprintf(b, "| %s | %s | %s |\n", r.Severity, addr, cell(r.Message))
	}
	b.WriteString("\n")
}

func writeDrift(b *strings.Builder, s *inventory.Snapshot) {
	if len(s.Drift) == 0 {
		return
	}
	fmt.Fprintf(b, "### Drift: %d resource%s changed outside Terraform\n\n", len(s.Drift), map[bool]string{true: "", false: "s"}[len(s.Drift) == 1])
	for _, d := range s.Drift {
		var paths []string
		for _, c := range d.Changes {
			paths = append(paths, c.Path)
		}
		fmt.Fprintf(b, "- %s: %s\n", code(d.Address), cell(list(paths, 5)))
	}
	b.WriteString("\n")
}

func writeChecks(b *strings.Builder, s *inventory.Snapshot) {
	var bad []inventory.Check
	for _, c := range s.Checks {
		if c.Status != "pass" {
			bad = append(bad, c)
		}
	}
	if len(s.Checks) == 0 {
		return
	}
	if len(bad) == 0 {
		fmt.Fprintf(b, "**Checks:** all %d passed.\n\n", len(s.Checks))
		return
	}
	b.WriteString("### Checks\n\n| Status | Check | Problem |\n|---|---|---|\n")
	for _, c := range bad {
		problem := ""
		if len(c.Problems) > 0 {
			problem = c.Problems[0]
		}
		fmt.Fprintf(b, "| %s | %s | %s |\n", c.Status, code(c.Address), cell(problem))
	}
	b.WriteString("\n")
}

func writeOutcome(b *strings.Builder, o *Outcome) {
	if o.Planned == 0 && o.Unplanned == 0 {
		return
	}
	fmt.Fprintf(b, "**Plan vs apply:** %d of %d planned changes applied", o.Applied, o.Planned)
	if o.Failed > 0 {
		fmt.Fprintf(b, ", %d failed", o.Failed)
	}
	if o.Incomplete > 0 {
		fmt.Fprintf(b, ", %d started but not finished", o.Incomplete)
	}
	if o.NotAttempted > 0 {
		fmt.Fprintf(b, ", %d not attempted", o.NotAttempted)
	}
	if o.Unplanned > 0 {
		fmt.Fprintf(b, ", %d not in the plan", o.Unplanned)
	}
	b.WriteString(".\n\n")
}

func writeFindings(b *strings.Builder, s *inventory.Snapshot) {
	type row struct {
		addr string
		f    policy.Finding
	}
	var rows []row
	for _, r := range s.Resources {
		for _, f := range r.Findings {
			rows = append(rows, row{r.Address, f})
		}
	}
	if len(rows) == 0 {
		b.WriteString("**Access:** no risky policy statements found.\n\n")
		return
	}
	rank := map[string]int{policy.SeverityHigh: 0, policy.SeverityMedium: 1, policy.SeverityLow: 2}
	sort.SliceStable(rows, func(i, j int) bool {
		if rank[rows[i].f.Severity] != rank[rows[j].f.Severity] {
			return rank[rows[i].f.Severity] < rank[rows[j].f.Severity]
		}
		return rows[i].addr < rows[j].addr
	})
	counts := s.Summary.Findings
	fmt.Fprintf(b, "### Access findings: %d high, %d medium, %d low\n\n", counts[policy.SeverityHigh], counts[policy.SeverityMedium], counts[policy.SeverityLow])
	b.WriteString("| Severity | Resource | Finding |\n|---|---|---|\n")
	for i, r := range rows {
		if i == maxRows {
			fmt.Fprintf(b, "| | …and %d more | |\n", len(rows)-maxRows)
			break
		}
		where := r.f.Path
		if r.f.Sid != "" {
			where += " · " + r.f.Sid
		}
		fmt.Fprintf(b, "| %s | %s | %s (%s) |\n", r.f.Severity, code(r.addr), cell(r.f.Message), cell(where))
	}
	b.WriteString("\n")
}

func writeRun(b *strings.Builder, r *live.Run) {
	icon := map[string]string{live.StatusSucceeded: "✅", live.StatusFailed: "❌", live.StatusRunning: "⏳", live.StatusPlanned: "📝"}[r.Status]
	op := r.Operation
	if op == "" {
		op = "run"
	}
	fmt.Fprintf(b, "### %s Terraform %s %s", icon, cell(op), r.Status)
	if r.Started != nil && r.Updated != nil {
		fmt.Fprintf(b, " in %s", r.Updated.Sub(*r.Started).Round(1e9))
	}
	b.WriteString("\n\n")
	if r.Summary != nil {
		fmt.Fprintf(b, "%d added, %d changed, %d destroyed.\n\n", r.Summary.Add, r.Summary.Change, r.Summary.Remove)
	}
	var failed []string
	for _, addr := range r.Order {
		if st := r.Resources[addr]; st != nil && st.Phase == live.PhaseErrored {
			failed = append(failed, code(addr))
		}
	}
	if len(failed) > 0 {
		fmt.Fprintf(b, "Failed: %s\n\n", strings.Join(failed, ", "))
	}
	for _, d := range r.Diagnostics {
		if d.Severity == "error" {
			fmt.Fprintf(b, "> **Error:** %s\n", cell(d.Summary))
		}
	}
	if len(r.Diagnostics) > 0 {
		b.WriteString("\n")
	}
}

// cell makes text safe inside a Markdown table cell: no pipes, no line breaks, no HTML.
func cell(s string) string {
	r := strings.NewReplacer("|", `\|`, "\n", " ", "\r", " ", "<", "&lt;", ">", "&gt;", "`", "'")
	return r.Replace(s)
}

// code wraps a Terraform address in a code span.
func code(s string) string {
	return "`" + strings.NewReplacer("`", "'", "|", `\|`, "\n", " ").Replace(s) + "`"
}

// CompareMarkdown summarises what differs between two snapshots.
func CompareMarkdown(base, head string, d inventory.SnapshotDiff) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## %s → %s\n\n**%d added, %d removed, %d changed**, %d unchanged\n\n", cell(base), cell(head), len(d.Added), len(d.Removed), len(d.Changed), d.Same)
	if len(d.Added)+len(d.Removed)+len(d.Changed) == 0 {
		return b.String()
	}
	b.WriteString("| | Resource | Attributes |\n|---|---|---|\n")
	for _, a := range d.Added {
		fmt.Fprintf(&b, "| + | %s | |\n", code(a))
	}
	for _, a := range d.Removed {
		fmt.Fprintf(&b, "| − | %s | |\n", code(a))
	}
	for _, c := range d.Changed {
		paths := make([]string, 0, len(c.Changes))
		for _, ch := range c.Changes {
			paths = append(paths, ch.Path)
		}
		fmt.Fprintf(&b, "| ~ | %s | %s |\n", code(c.Address), cell(list(paths, 6)))
	}
	return b.String()
}
