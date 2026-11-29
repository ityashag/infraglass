package redact

import (
	"strings"
	"testing"
)

func TestTextRemovesSecrets(t *testing.T) {
	cases := map[string]string{
		"export AWS_SECRET_ACCESS_KEY=wJalrXUtnFEMI/K7MDENG":     "AWS_SECRET_ACCESS_KEY=[redacted]",
		"key AKIAIOSFODNN7EXAMPLE used":                          "key [redacted] used",
		"db_password: hunter2":                                   "db_password: [redacted]",
		`{"client_secret": "abc123"}`:                            `"client_secret": "[redacted]"`,
		"Authorization: Bearer abcdefghijklmnop":                 "Bearer [redacted]",
		"postgres://admin:s3cret@db.internal:5432/app":           "postgres://[redacted]@db.internal",
		"token ghp_abcdefghijklmnopqrstuvwxyz0123456789":         "token [redacted]",
		"jwt eyJhbGciOiJIUzI1.eyJzdWIiOiIxMjM0.SflKxwRJSMeKKF2Q": "jwt [redacted]",
	}
	for in, want := range cases {
		got := Text(in)
		if !strings.Contains(got, want) {
			t.Errorf("Text(%q) = %q, want it to contain %q", in, got, want)
		}
	}
	pem := "-----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY-----"
	if got := Text("key:\n" + pem); strings.Contains(got, "MIIEow") {
		t.Errorf("PEM key survived: %q", got)
	}
}

func TestTextKeepsOrdinaryLogLines(t *testing.T) {
	for _, s := range []string{
		"aws_instance.web: Creation complete after 32s [id=i-0abc123def456]",
		"Plan: 3 to add, 1 to change, 0 to destroy.",
		"arn:aws:iam::123456789012:role/app",
		"",
	} {
		if got := Text(s); got != s {
			t.Errorf("Text(%q) changed it to %q", s, got)
		}
	}
}
