package inventory

import (
	"sort"
	"strings"

	"github.com/ityashag/infraglass/internal/policy"
)

// DynamoTable describes one DynamoDB table from its configuration, and who uses it: everything
// here comes from the state. Table contents are not read.
type DynamoTable struct {
	Address            string           `json:"address"`
	Name               string           `json:"name,omitempty"`
	BillingMode        string           `json:"billing_mode,omitempty"`
	Read               int              `json:"read_capacity,omitempty"`
	Write              int              `json:"write_capacity,omitempty"`
	TableClass         string           `json:"table_class,omitempty"`
	HashKey            KeyAttribute     `json:"hash_key"`
	RangeKey           *KeyAttribute    `json:"range_key,omitempty"`
	GSIs               []DynamoIndex    `json:"global_secondary_indexes"`
	LSIs               []DynamoIndex    `json:"local_secondary_indexes"`
	Stream             *DynamoStream    `json:"stream,omitempty"`
	TTL                string           `json:"ttl_attribute,omitempty"`
	Encryption         string           `json:"encryption"`
	KMSKey             string           `json:"kms_key,omitempty"`
	PITR               bool             `json:"point_in_time_recovery"`
	DeletionProtection bool             `json:"deletion_protection"`
	Replicas           []string         `json:"replicas,omitempty"`
	Readers            []TableAccess    `json:"readers"`
	Writers            []TableAccess    `json:"writers"`
	References         []string         `json:"references"`
	Findings           []policy.Finding `json:"findings,omitempty"`
}

// KeyAttribute is a key attribute and its type (S, N or B).
type KeyAttribute struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}

// DynamoIndex is a secondary index.
type DynamoIndex struct {
	Name       string        `json:"name"`
	HashKey    KeyAttribute  `json:"hash_key"`
	RangeKey   *KeyAttribute `json:"range_key,omitempty"`
	Projection string        `json:"projection"`
	NonKey     []string      `json:"non_key_attributes,omitempty"`
}

// DynamoStream is a table's change stream and what consumes it.
type DynamoStream struct {
	ViewType  string   `json:"view_type"`
	Consumers []string `json:"consumers"`
}

// TableAccess is a principal that can read or write a table, with the actions.
type TableAccess struct {
	Address string   `json:"address"`
	Actions []string `json:"actions"`
	Scope   string   `json:"scope"` // table, indexes, stream
}

var readActions = []string{"getitem", "batchgetitem", "query", "scan", "describetable", "getrecords", "getsharditerator", "describestream", "conditioncheckitem", "partiqlselect"}

func buildDynamo(s *Snapshot) []*DynamoTable {
	var out []*DynamoTable
	for _, r := range s.Resources {
		if r.Type != "aws_dynamodb_table" {
			continue
		}
		v := valuesOf(r)
		t := tableFromValues(r.Address, v)
		if t.KMSKey == UnknownPlaceholder {
			if keys := r.refs["server_side_encryption.kms_key_arn"]; len(keys) == 1 {
				t.KMSKey = keys[0]
			}
		}
		tableARN, streamARN := str(v, "arn"), str(v, "stream_arn")
		addStreamConsumers(t, s, streamARN)
		addTableAccess(t, s, tableARN, streamARN)
		addTableReferences(t, s, r.Address)
		t.Findings = tableFindings(t)
		out = append(out, t)
	}
	return out
}

// tableFromValues reads a table's keys, indexes and settings.
func tableFromValues(addr string, v map[string]any) *DynamoTable {
	types := map[string]string{}
	for _, b := range blocks(v, "attribute") {
		types[str(b, "name")] = str(b, "type")
	}
	key := func(name string) KeyAttribute { return KeyAttribute{Name: name, Type: types[name]} }
	optKey := func(name string) *KeyAttribute {
		if name == "" {
			return nil
		}
		k := key(name)
		return &k
	}
	t := &DynamoTable{
		Address: addr, Name: str(v, "name"), BillingMode: str(v, "billing_mode"), Read: num(v, "read_capacity"),
		Write: num(v, "write_capacity"), TableClass: str(v, "table_class"), HashKey: key(str(v, "hash_key")), RangeKey: optKey(str(v, "range_key")),
		GSIs: []DynamoIndex{}, LSIs: []DynamoIndex{}, Encryption: "AWS owned key", DeletionProtection: boolOf(v, "deletion_protection_enabled"),
		Readers: []TableAccess{}, Writers: []TableAccess{}, References: []string{},
	}
	for _, b := range blocks(v, "global_secondary_index") {
		t.GSIs = append(t.GSIs, DynamoIndex{Name: str(b, "name"), HashKey: key(str(b, "hash_key")), RangeKey: optKey(str(b, "range_key")), Projection: str(b, "projection_type"), NonKey: strs(b, "non_key_attributes")})
	}
	for _, b := range blocks(v, "local_secondary_index") {
		t.LSIs = append(t.LSIs, DynamoIndex{Name: str(b, "name"), HashKey: t.HashKey, RangeKey: optKey(str(b, "range_key")), Projection: str(b, "projection_type"), NonKey: strs(b, "non_key_attributes")})
	}
	if boolOf(v, "stream_enabled") {
		t.Stream = &DynamoStream{ViewType: str(v, "stream_view_type"), Consumers: []string{}}
	}
	readTableSettings(t, v)
	return t
}

func readTableSettings(t *DynamoTable, v map[string]any) {
	for _, b := range blocks(v, "ttl") {
		if boolOf(b, "enabled") {
			t.TTL = str(b, "attribute_name")
		}
	}
	for _, b := range blocks(v, "server_side_encryption") {
		if boolOf(b, "enabled") {
			t.Encryption, t.KMSKey = "AWS KMS", str(b, "kms_key_arn")
			switch {
			case t.KMSKey == "" && unknown(b, "kms_key_arn"):
				// In a plan, a key created alongside the table has no ARN yet.
				t.KMSKey = UnknownPlaceholder
			case t.KMSKey == "":
				t.Encryption = "AWS managed KMS key"
			}
		}
	}
	for _, b := range blocks(v, "point_in_time_recovery") {
		t.PITR = boolOf(b, "enabled")
	}
	for _, b := range blocks(v, "replica") {
		t.Replicas = append(t.Replicas, str(b, "region_name"))
	}
}

// addStreamConsumers lists event source mappings that read the table's stream.
func addStreamConsumers(t *DynamoTable, s *Snapshot, streamARN string) {
	if t.Stream == nil || streamARN == "" {
		return
	}
	for _, other := range s.Resources {
		ov := valuesOf(other)
		if other.Type == "aws_lambda_event_source_mapping" && str(ov, "event_source_arn") == streamARN {
			t.Stream.Consumers = append(t.Stream.Consumers, other.Address+" → "+lastSegment(str(ov, "function_name")))
			t.References = appendUnique(t.References, other.Address)
		}
	}
}

// addTableAccess finds who can read or write: Allow statements whose Resource covers the
// table, its indexes or its stream.
func addTableAccess(t *DynamoTable, s *Snapshot, tableARN, streamARN string) {
	if tableARN == "" {
		return
	}
	access := map[string]map[string]bool{}
	scopes := map[string]map[string]bool{}
	for _, holder := range s.Resources {
		if holder.Mode == "data" {
			continue
		}
		grantees := granteesOfValues(holder, s)
		for _, d := range holder.Policies {
			if d.Kind == "trust" || d.Kind == policy.KindRestricting {
				continue
			}
			for _, st := range d.Statements {
				actions := dynamoActions(st)
				if len(actions) == 0 {
					continue
				}
				for _, scope := range statementScopes(st, tableARN, streamARN) {
					for _, grantee := range grantees {
						if access[grantee] == nil {
							access[grantee], scopes[grantee] = map[string]bool{}, map[string]bool{}
						}
						scopes[grantee][scope] = true
						for _, a := range actions {
							access[grantee][a] = true
						}
					}
				}
			}
		}
	}
	grantees := make([]string, 0, len(access))
	for g := range access {
		grantees = append(grantees, g)
	}
	sort.Strings(grantees)
	for _, g := range grantees {
		reads, writes := splitActions(access[g])
		var sc []string
		for _, k := range []string{"table", "indexes", "stream"} {
			if scopes[g][k] {
				sc = append(sc, k)
			}
		}
		scope := strings.Join(sc, ", ")
		if len(reads) > 0 {
			t.Readers = append(t.Readers, TableAccess{Address: g, Actions: reads, Scope: scope})
		}
		if len(writes) > 0 {
			t.Writers = append(t.Writers, TableAccess{Address: g, Actions: writes, Scope: scope})
		}
	}
}

func dynamoActions(st policy.Statement) []string {
	if !strings.EqualFold(st.Effect, "Allow") {
		return nil
	}
	var out []string
	for _, a := range st.Actions {
		if strings.HasPrefix(strings.ToLower(a), "dynamodb:") || a == "*" {
			out = append(out, a)
		}
	}
	return out
}

func statementScopes(st policy.Statement, tableARN, streamARN string) []string {
	var out []string
	for _, pat := range st.Resources {
		if pat == "*" {
			continue
		}
		p := policy.CompilePattern(pat)
		switch {
		case p.Match(tableARN):
			out = append(out, "table")
		case p.Match(tableARN + "/index/x"):
			out = append(out, "indexes")
		case streamARN != "" && p.Match(streamARN):
			out = append(out, "stream")
		}
	}
	return out
}

func splitActions(set map[string]bool) (reads, writes []string) {
	for a := range set {
		short := strings.ToLower(strings.TrimPrefix(strings.ToLower(a), "dynamodb:"))
		switch {
		case a == "*" || short == "*":
			reads, writes = append(reads, a), append(writes, a)
		case isRead(short):
			reads = append(reads, a)
		default:
			writes = append(writes, a)
		}
	}
	sort.Strings(reads)
	sort.Strings(writes)
	return reads, writes
}

// addTableReferences lists what is linked to the table by value (environment variables,
// mappings) and autoscaling targets for it.
func addTableReferences(t *DynamoTable, s *Snapshot, addr string) {
	data := map[string]bool{}
	for _, r := range s.Resources {
		data[r.Address] = r.Mode == "data"
	}
	for _, e := range s.Edges {
		if e.To == addr && hasKind(e, EdgeValue) && !data[e.From] {
			t.References = appendUnique(t.References, e.From)
		}
	}
	for _, other := range s.Resources {
		if other.Type == "aws_appautoscaling_target" && t.Name != "" && strings.Contains(str(valuesOf(other), "resource_id"), "table/"+t.Name) {
			t.References = appendUnique(t.References, other.Address)
		}
	}
	sort.Strings(t.References)
}

func tableFindings(t *DynamoTable) []policy.Finding {
	var out []policy.Finding
	if !t.PITR {
		out = append(out, policy.Finding{Severity: policy.SeverityMedium, Rule: "no-pitr", Message: "Point-in-time recovery is off: a bad write or delete can't be rolled back", Path: "point_in_time_recovery"})
	}
	if !t.DeletionProtection {
		out = append(out, policy.Finding{Severity: policy.SeverityLow, Rule: "no-deletion-protection", Message: "Deletion protection is off", Path: "deletion_protection_enabled"})
	}
	return out
}

func isRead(action string) bool {
	for _, r := range readActions {
		if action == r || (strings.HasSuffix(action, "*") && strings.HasPrefix(r, strings.TrimSuffix(action, "*"))) {
			return true
		}
	}
	return strings.HasPrefix(action, "get") || strings.HasPrefix(action, "describe") || strings.HasPrefix(action, "list")
}

// granteesOfValues are the roles a policy resource grants to: its "role" attribute for an
// inline policy, or every role a customer-managed policy is attached to. A policy nothing in
// the state attaches stands for itself.
func granteesOfValues(r *Resource, s *Snapshot) []string {
	roleAddr := func(ref string) string {
		for _, c := range s.Resources {
			if c.Type == "aws_iam_role" {
				v := valuesOf(c)
				if ref != "" && (str(v, "name") == ref || str(v, "arn") == ref || str(v, "id") == ref) {
					return c.Address
				}
			}
		}
		return ""
	}
	if r.Type == "aws_iam_policy" {
		arn := str(valuesOf(r), "arn")
		var out []string
		for _, a := range s.Resources {
			if arn == "" || a.Type != "aws_iam_role_policy_attachment" || str(valuesOf(a), "policy_arn") != arn {
				continue
			}
			if role := roleAddr(str(valuesOf(a), "role")); role != "" {
				out = appendUnique(out, role)
			}
		}
		if len(out) > 0 {
			sort.Strings(out)
			return out
		}
		return []string{r.Address}
	}
	if role := roleAddr(str(valuesOf(r), "role")); role != "" {
		return []string{role}
	}
	return []string{r.Address}
}

func lastSegment(s string) string {
	for _, sep := range []string{":", "/"} {
		if i := strings.LastIndex(s, sep); i >= 0 {
			s = s[i+1:]
		}
	}
	return s
}
