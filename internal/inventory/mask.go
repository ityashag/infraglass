package inventory

import (
	"maps"
	"regexp"
	"strings"
)

// applySensitive replaces every value that Terraform marked sensitive with a placeholder.
// sens mirrors the shape of v, with true at each sensitive leaf (Terraform's sensitive_values,
// before_sensitive and after_sensitive).
func applySensitive(v, sens any) any {
	if b, ok := sens.(bool); ok && b {
		if v == nil {
			return nil
		}
		return SensitivePlaceholder
	}
	switch t := v.(type) {
	case map[string]any:
		sm, _ := sens.(map[string]any)
		out := make(map[string]any, len(t))
		for k, item := range t {
			out[k] = applySensitive(item, sm[k])
		}
		return out
	case []any:
		sl, _ := sens.([]any)
		out := make([]any, len(t))
		for i, item := range t {
			var s any
			if i < len(sl) {
				s = sl[i]
			}
			out[i] = applySensitive(item, s)
		}
		return out
	}
	return v
}

// applyUnknown marks values a plan can't know yet. unknown mirrors v (after_unknown) and may
// name keys that v leaves out entirely.
func applyUnknown(v, unknown any) any {
	if b, ok := unknown.(bool); ok && b {
		return UnknownPlaceholder
	}
	switch u := unknown.(type) {
	case map[string]any:
		m, ok := v.(map[string]any)
		if !ok {
			if v != nil {
				return v
			}
			m = map[string]any{}
		}
		out := make(map[string]any, len(m))
		maps.Copy(out, m)
		for k, sub := range u {
			out[k] = applyUnknown(m[k], sub)
		}
		return out
	case []any:
		l, _ := v.([]any)
		n := max(len(l), len(u))
		out := make([]any, n)
		for i := range n {
			var item, sub any
			if i < len(l) {
				item = l[i]
			}
			if i < len(u) {
				sub = u[i]
			}
			out[i] = applyUnknown(item, sub)
		}
		return out
	}
	return v
}

// secretKey matches attribute names that hold credentials even when a provider forgot to mark
// them sensitive. It is a second line of defence; Terraform's own marking comes first.
var secretKey = regexp.MustCompile(`(?i)(^|_)(password|passwd|secret|token|private_key|access_key|secret_key|api_key|client_secret|connection_string)s?($|_)`)

// hideSecrets replaces non-empty strings under credential-shaped keys.
func hideSecrets(v any, depth int) any {
	if depth > maxDepth {
		return v
	}
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, item := range t {
			if s, ok := item.(string); ok && s != "" && s != SensitivePlaceholder && s != UnknownPlaceholder && !strings.HasPrefix(s, "arn:") && secretKey.MatchString(k) {
				out[k] = HiddenPlaceholder
				continue
			}
			out[k] = hideSecrets(item, depth+1)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = hideSecrets(item, depth+1)
		}
		return out
	}
	return v
}

var (
	arnAccount  = regexp.MustCompile(`(arn:aws[a-zA-Z-]*:[a-zA-Z0-9-]*:[a-zA-Z0-9-]*:)(\d{12})([:/])`)
	bareAccount = regexp.MustCompile(`^\d{12}$`)
)

// MaskAccountID hides all but the last four digits of AWS account IDs inside ARNs and of bare
// 12-digit strings.
func MaskAccountID(s string) string {
	if bareAccount.MatchString(s) {
		return maskDigits(s)
	}
	if !strings.Contains(s, "arn:aws") {
		return s
	}
	return arnAccount.ReplaceAllStringFunc(s, func(m string) string {
		parts := arnAccount.FindStringSubmatch(m)
		return parts[1] + maskDigits(parts[2]) + parts[3]
	})
}

func maskDigits(id string) string {
	return strings.Repeat("•", len(id)-4) + id[len(id)-4:]
}

// mapStrings applies f to every string in v.
func mapStrings(v any, f func(string) string, depth int) any {
	if depth > maxDepth {
		return v
	}
	switch t := v.(type) {
	case string:
		return f(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, item := range t {
			out[k] = mapStrings(item, f, depth+1)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = mapStrings(item, f, depth+1)
		}
		return out
	}
	return v
}

// maxDepth bounds every walk over attribute values.
const maxDepth = 32
