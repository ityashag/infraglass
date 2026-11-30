package inventory

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/ityashag/infraglass/internal/policy"
	"github.com/ityashag/infraglass/internal/redact"
)

// Risk kinds.
const (
	RiskStatefulReplace = "stateful-replace"
	RiskStatefulDelete  = "stateful-delete"
	RiskDependents      = "dependents-affected"
	RiskDrift           = "drift"
	RiskFailedCheck     = "failed-check"
	RiskNewAccess       = "risky-access"
)

// Risk is something a reviewer should look at before applying a plan, or a problem in a state.
type Risk struct {
	Severity string `json:"severity"`
	Kind     string `json:"kind"`
	Address  string `json:"address,omitempty"`
	Message  string `json:"message"`
}

// Drift is a resource that changed outside Terraform, as Terraform found when it refreshed.
type Drift struct {
	Address string   `json:"address"`
	Action  string   `json:"action"`
	Changes []Change `json:"changes,omitempty"`
}

// Check is the result of a precondition, postcondition, check block or variable validation.
type Check struct {
	Address  string   `json:"address"`
	Kind     string   `json:"kind"`
	Status   string   `json:"status"`
	Problems []string `json:"problems,omitempty"`
}

// statefulTypes hold data that a replace or delete destroys.
var statefulTypes = map[string]bool{
	"aws_db_instance": true, "aws_rds_cluster": true, "aws_rds_cluster_instance": true, "aws_dynamodb_table": true,
	"aws_s3_bucket": true, "aws_kms_key": true, "aws_efs_file_system": true, "aws_ebs_volume": true,
	"aws_elasticache_cluster": true, "aws_elasticache_replication_group": true, "aws_redshift_cluster": true,
	"aws_docdb_cluster": true, "aws_neptune_cluster": true, "aws_opensearch_domain": true, "aws_elasticsearch_domain": true,
	"aws_secretsmanager_secret": true, "aws_ecr_repository": true, "aws_cloudwatch_log_group": true, "aws_msk_cluster": true,
	"aws_kinesis_stream": true, "aws_sqs_queue": true, "aws_backup_vault": true, "aws_fsx_lustre_file_system": true,
	"google_sql_database_instance": true, "google_storage_bucket": true, "google_bigquery_dataset": true,
	"google_bigquery_table": true, "google_spanner_instance": true, "google_spanner_database": true, "google_kms_crypto_key": true,
	"google_compute_disk": true, "google_redis_instance": true, "google_bigtable_instance": true,
	"azurerm_storage_account": true, "azurerm_mssql_database": true, "azurerm_postgresql_flexible_server": true,
	"azurerm_mysql_flexible_server": true, "azurerm_cosmosdb_account": true, "azurerm_key_vault": true,
	"azurerm_managed_disk": true, "azurerm_redis_cache": true, "kubernetes_persistent_volume_claim": true,
	"kubernetes_persistent_volume": true,
}

// IsStateful reports whether replacing or deleting a resource of this type destroys data.
func IsStateful(resourceType string) bool {
	return statefulTypes[resourceType]
}

// dependencyKinds are the edge kinds that mean "From needs To" (access grants don't).
func isDependencyEdge(e *Edge) bool {
	for _, k := range e.Kinds {
		if k == EdgeReference || k == EdgeDependsOn || k == EdgeValue {
			return true
		}
	}
	return false
}

// Dependents returns the resources that depend on addr directly and through other resources,
// each sorted.
func (s *Snapshot) Dependents(addr string) (direct, all []string) {
	users := map[string][]string{}
	for _, e := range s.Edges {
		if isDependencyEdge(e) {
			users[e.To] = append(users[e.To], e.From)
		}
	}
	seen := map[string]bool{addr: true}
	queue := []string{addr}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, u := range users[cur] {
			if seen[u] {
				continue
			}
			seen[u] = true
			all = append(all, u)
			if cur == addr {
				direct = append(direct, u)
			}
			queue = append(queue, u)
		}
	}
	sort.Strings(direct)
	sort.Strings(all)
	return direct, all
}

// analyse fills in blast-radius counts and the review risks. It runs after links are built.
func (b *builder) analyse(mask func(string) string) {
	s := b.snap
	for _, r := range s.Resources {
		direct, all := s.Dependents(r.Address)
		r.DirectDependents, r.Dependents = len(direct), len(all)
	}
	for _, d := range s.Drift {
		if r := b.byAddr[d.Address]; r != nil {
			r.Drifted = true
		}
		s.Risks = append(s.Risks, Risk{
			Severity: policy.SeverityMedium, Kind: RiskDrift, Address: d.Address,
			Message: "Changed outside Terraform since the last apply; this plan will " + driftVerb(d.Action),
		})
	}
	for _, c := range s.Checks {
		switch c.Status {
		case string(tfjson.CheckStatusFail), string(tfjson.CheckStatusError):
			msg := checkSubject(c.Kind) + " failed"
			if c.Status == string(tfjson.CheckStatusError) {
				msg = checkSubject(c.Kind) + " couldn't be evaluated"
			}
			if len(c.Problems) > 0 {
				msg += ": " + c.Problems[0]
			}
			s.Risks = append(s.Risks, Risk{Severity: policy.SeverityHigh, Kind: RiskFailedCheck, Address: c.Address, Message: msg})
		case string(tfjson.CheckStatusUnknown):
			// A variable validation Terraform can only check during apply is routine; modules
			// have many. Conditions and check blocks still say they're pending.
			if c.Kind == "var" {
				continue
			}
			s.Risks = append(s.Risks, Risk{
				Severity: policy.SeverityLow, Kind: RiskFailedCheck, Address: c.Address,
				Message: checkSubject(c.Kind) + " can only be evaluated during apply",
			})
		}
	}
	if s.Source != SourcePlan {
		sortRisks(s.Risks)
		return
	}
	for _, r := range s.Resources {
		switch r.Action {
		case ActionReplace, ActionDelete:
			verb := map[string]string{ActionReplace: "Replacing", ActionDelete: "Deleting"}[r.Action]
			if IsStateful(r.Type) {
				kind := RiskStatefulReplace
				if r.Action == ActionDelete {
					kind = RiskStatefulDelete
				}
				s.Risks = append(s.Risks, Risk{
					Severity: policy.SeverityHigh, Kind: kind, Address: r.Address,
					Message: fmt.Sprintf("%s %s destroys the data it holds", verb, r.Type),
				})
			}
			// Dependents deleted along with it are no longer affected.
			if all, direct := b.survivingDependents(r.Address); all > 0 {
				s.Risks = append(s.Risks, Risk{
					Severity: policy.SeverityMedium, Kind: RiskDependents, Address: r.Address,
					Message: fmt.Sprintf("%s it affects %d resource%s that depend on it (%d directly)", verb, all, plural(all), direct),
				})
			}
		case ActionCreate, ActionUpdate:
			for _, f := range r.Findings {
				if f.Severity == policy.SeverityHigh && !b.priorHigh[r.Address+" "+f.Rule] {
					s.Risks = append(s.Risks, Risk{
						Severity: policy.SeverityHigh, Kind: RiskNewAccess, Address: r.Address,
						Message: fmt.Sprintf("This %s brings in a risky policy: %s", r.Action, f.Message),
					})
				}
			}
		}
	}
	for i := range s.Risks {
		s.Risks[i].Message = mask(s.Risks[i].Message)
	}
	sortRisks(s.Risks)
}

// survivingDependents counts the resources that depend on addr, all and direct, leaving out
// those the plan deletes.
func (b *builder) survivingDependents(addr string) (all, direct int) {
	d, a := b.snap.Dependents(addr)
	count := func(list []string) int {
		n := 0
		for _, x := range list {
			if r := b.byAddr[x]; r == nil || r.Action != ActionDelete {
				n++
			}
		}
		return n
	}
	return count(a), count(d)
}

func sortRisks(rs []Risk) {
	rank := map[string]int{policy.SeverityHigh: 0, policy.SeverityMedium: 1, policy.SeverityLow: 2}
	sort.SliceStable(rs, func(i, j int) bool {
		if rank[rs[i].Severity] != rank[rs[j].Severity] {
			return rank[rs[i].Severity] < rank[rs[j].Severity]
		}
		return rs[i].Address < rs[j].Address
	})
}

func driftVerb(action string) string {
	switch action {
	case ActionDelete:
		return "recreate it (it was deleted)"
	default:
		return "put it back as configured"
	}
}

// checkSubject names what a check result is about. The risk's address says which one, so the
// message doesn't repeat it.
func checkSubject(kind string) string {
	switch kind {
	case "resource":
		return "A condition on this resource"
	case "output_value":
		return "A condition on this output"
	case "var":
		return "Variable validation"
	}
	return "Check block"
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// driftFrom reads a plan's resource_drift into Drift entries, showing only masked values.
func driftFrom(changes []*tfjson.ResourceChange) []Drift {
	var out []Drift
	for _, rc := range changes {
		if rc == nil || rc.Change == nil {
			continue
		}
		d := Drift{Address: rc.Address, Action: actionOf(rc.Change.Actions)}
		if d.Action == ActionNoOp {
			continue
		}
		before, after := meaningfulDrift(normalise(rc.Change.Before), normalise(rc.Change.After))
		if before == nil {
			continue
		}
		shownBefore := hideSecrets(applySensitive(before, normalise(rc.Change.BeforeSensitive)), 0)
		shownAfter := hideSecrets(applySensitive(after, normalise(rc.Change.AfterSensitive)), 0)
		d.Changes, _ = diffValues(before, after, shownBefore, shownAfter, nil)
		out = append(out, d)
	}
	return out
}

// meaningfulDrift keeps only the top-level attributes that changed from a value Terraform had
// recorded. A refresh also fills in what was empty (tags going from null to {}, computed lists
// such as a role's managed_policy_arns, a security group's rules from separate rule resources),
// which isn't a change made outside Terraform. It returns nils when nothing meaningful changed.
func meaningfulDrift(before, after any) (map[string]any, map[string]any) {
	b, _ := before.(map[string]any)
	a, _ := after.(map[string]any)
	if b == nil {
		return nil, nil
	}
	keptB, keptA := map[string]any{}, map[string]any{}
	for k, bv := range b {
		av := a[k]
		if isEmptyValue(bv) || reflect.DeepEqual(bv, av) {
			continue
		}
		keptB[k], keptA[k] = bv, av
	}
	if len(keptB) == 0 {
		return nil, nil
	}
	return keptB, keptA
}

// isEmptyValue reports a value Terraform records before anything is known: null, "", 0,
// false, or an empty list or map.
func isEmptyValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case bool:
		return !x
	case float64:
		return x == 0
	case int64:
		return x == 0
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

// checksFrom reads a plan's or state's checks. Problem messages come from the configuration's
// error_message, which can interpolate values, so they are scrubbed.
func checksFrom(results []tfjson.CheckResultStatic, mask func(string) string) []Check {
	var out []Check
	for _, r := range results {
		c := Check{Address: r.Address.ToDisplay, Kind: string(r.Address.Kind), Status: string(r.Status)}
		for _, inst := range r.Instances {
			for _, p := range inst.Problems {
				msg := strings.TrimSpace(p.Message)
				if msg != "" && len(c.Problems) < 10 {
					c.Problems = append(c.Problems, mask(redact.Text(msg)))
				}
			}
		}
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
}
