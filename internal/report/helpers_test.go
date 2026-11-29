package report

import "github.com/ityashag/infraglass/internal/policy"

func inventoryFinding() policy.Finding {
	return policy.Finding{Severity: policy.SeverityHigh, Rule: "all-actions", Message: "Allows every action", Path: "policy", Statement: 0}
}
