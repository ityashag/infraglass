// Package redact removes secret-shaped text (keys, tokens, passwords, private keys) from free
// text such as Terraform log lines and provisioner output.
//
// It is a best-effort second line of defence: Terraform's own sensitive marking and leaving raw
// output out of shared reports come first. Patterns are deliberately broad; a redacted word that
// wasn't a secret is cheaper than a leaked one.
package redact

import "regexp"

// Placeholder replaces every redacted value.
const Placeholder = "[redacted]"

type rule struct {
	re   *regexp.Regexp
	repl string
}

var rules = []rule{
	// PEM private keys, whole block.
	{regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?(-----END [A-Z0-9 ]*PRIVATE KEY-----|$)`), Placeholder},
	// Credentials in URLs: scheme://user:password@host.
	{regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^\s/@:]+:[^\s/@]+@`), "${1}" + Placeholder + "@"},
	// AWS access key IDs.
	{regexp.MustCompile(`\b(AKIA|ASIA|AIDA|AROA)[A-Z0-9]{16}\b`), Placeholder},
	// GitHub, Slack, GitLab and Stripe-style tokens.
	{regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,}|xox[abprs]-[A-Za-z0-9-]{10,}|glpat-[A-Za-z0-9_-]{20,}|sk_(live|test)_[A-Za-z0-9]{16,})\b`), Placeholder},
	// JSON Web Tokens.
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`), Placeholder},
	// Authorization headers.
	{regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9\-._~+/]{8,}=*`), "${1} " + Placeholder},
	// name=value or name: value where the name says it is a secret.
	{regexp.MustCompile(`(?i)\b([a-z0-9_.-]*(password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|client[_-]?secret|credential)[a-z0-9_.-]*)(\s*[=:]\s*|"\s*:\s*)("?)[^\s"',;}]+`), "${1}${3}${4}" + Placeholder},
}

// Text returns s with secret-shaped values replaced.
func Text(s string) string {
	if s == "" {
		return s
	}
	for _, r := range rules {
		s = r.re.ReplaceAllString(s, r.repl)
	}
	return s
}
