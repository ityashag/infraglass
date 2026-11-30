// Package inventory turns Terraform's JSON output (`terraform show -json` for state or for a
// saved plan) into a provider-agnostic snapshot: resources, the links between them, and the
// access policies found in their attributes.
//
// It only reads Terraform's documented JSON formats through hashicorp/terraform-json, which
// rejects a format major version it does not know. It never reads raw state files.
package inventory

import (
	"time"

	"github.com/ityashag/infraglass/internal/policy"
)

// Source kinds.
const (
	SourceState = "state"
	SourcePlan  = "plan"
)

// Actions a plan can take on a resource. A state snapshot leaves Action empty.
const (
	ActionCreate  = "create"
	ActionUpdate  = "update"
	ActionReplace = "replace"
	ActionDelete  = "delete"
	ActionRead    = "read"
	ActionNoOp    = "no-op"
	ActionForget  = "forget"
)

// Edge kinds. "From" uses or depends on "To", except for grants, where From can reach To.
const (
	EdgeReference = "reference"  // an expression in From's configuration refers to To
	EdgeDependsOn = "depends_on" // Terraform recorded To as a dependency of From
	EdgeValue     = "value"      // one of From's attribute values is To's ARN or ID
	EdgeGrants    = "grants"     // a policy lets From act on To
)

// Placeholders written in place of values that are not shown.
const (
	SensitivePlaceholder = "(sensitive)"
	UnknownPlaceholder   = "(known after apply)"
	HiddenPlaceholder    = "(hidden)"
)

// Snapshot is everything the viewer shows about one state or plan.
type Snapshot struct {
	Source           string      `json:"source"`
	Label            string      `json:"label"`
	FormatVersion    string      `json:"format_version"`
	TerraformVersion string      `json:"terraform_version"`
	LoadedAt         time.Time   `json:"loaded_at"`
	Resources        []*Resource `json:"resources"`
	Edges            []*Edge     `json:"edges"`
	Summary          Summary     `json:"summary"`
	Notes            []string    `json:"notes,omitempty"`
	// Risks are what a reviewer should look at first, most severe first.
	Risks []Risk `json:"risks"`
	// Drift lists resources Terraform found changed outside it while planning.
	Drift []Drift `json:"drift,omitempty"`
	// Checks are precondition, postcondition, check-block and validation results.
	Checks []Check `json:"checks,omitempty"`
	// Insights are the explorer views built from the resources.
	Insights Insights `json:"insights"`
}

// Insights groups the explorers: network structure, identities and access, DynamoDB tables.
type Insights struct {
	Network  *Network       `json:"network,omitempty"`
	IAM      *IAM           `json:"iam,omitempty"`
	DynamoDB []*DynamoTable `json:"dynamodb,omitempty"`
}

// Resource is one resource instance (or a deposed object of one).
type Resource struct {
	Address      string            `json:"address"`
	Module       string            `json:"module,omitempty"`
	Mode         string            `json:"mode"`
	Type         string            `json:"type"`
	Name         string            `json:"name"`
	Index        any               `json:"index,omitempty"`
	Provider     string            `json:"provider"`
	Action       string            `json:"action,omitempty"`
	ActionReason string            `json:"action_reason,omitempty"`
	Tainted      bool              `json:"tainted,omitempty"`
	Deposed      string            `json:"deposed,omitempty"`
	Values       any               `json:"values"`
	Policies     []policy.Document `json:"policies,omitempty"`
	Findings     []policy.Finding  `json:"findings,omitempty"`
	// Changes lists the attributes an update or replace changes, for plans only.
	Changes          []Change `json:"changes,omitempty"`
	ChangesTruncated int      `json:"changes_truncated,omitempty"`
	// Dependents counts the resources that depend on this one, directly and through others: its
	// blast radius.
	Dependents       int  `json:"dependents"`
	DirectDependents int  `json:"direct_dependents"`
	Drifted          bool `json:"drifted,omitempty"`
	// HasConsole says the server can redirect to this resource in the AWS console. The link
	// itself is kept out of the snapshot, so a masked page never holds an account ID.
	HasConsole bool `json:"has_console,omitempty"`

	// raw holds the values with Terraform's sensitive values already removed (but before account
	// masking and credential hiding). Links and policies are built from it, so nothing derived
	// from a resource can contain a value Terraform marked sensitive.
	raw        map[string]any
	configAddr string
	// refs maps an attribute to the instances its configuration refers to (plans only), for
	// when the attribute's value is still unknown.
	refs       map[string][]string
	consoleURL string
}

// ConsoleURL returns the AWS console link for the resource at addr, or "".
func (s *Snapshot) ConsoleURL(addr string) string {
	for _, r := range s.Resources {
		if r.Address == addr {
			return r.consoleURL
		}
	}
	return ""
}

// Edge links two resources by address.
type Edge struct {
	From  string   `json:"from"`
	To    string   `json:"to"`
	Kinds []string `json:"kinds"`
	Label string   `json:"label,omitempty"`
}

// Summary counts what the snapshot holds.
type Summary struct {
	Resources   int            `json:"resources"`
	DataSources int            `json:"data_sources"`
	Modules     int            `json:"modules"`
	Actions     map[string]int `json:"actions"`
	Types       map[string]int `json:"types"`
	Findings    map[string]int `json:"findings"`
	Edges       map[string]int `json:"edges"`
	Risks       map[string]int `json:"risks"`
	Drifted     int            `json:"drifted"`
	Checks      map[string]int `json:"checks"`
}

// Options control how values are shown.
type Options struct {
	// ShowAccountIDs keeps 12-digit AWS account IDs in ARNs instead of masking them.
	ShowAccountIDs bool
	// Label names the source in the page header, such as a file name.
	Label string
	// Now sets LoadedAt; tests pass a fixed time.
	Now func() time.Time
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now().UTC()
	}
	return time.Now().UTC()
}
