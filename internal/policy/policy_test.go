package policy

import (
	"strings"
	"testing"
)

func TestParseNormalisesSingleValues(t *testing.T) {
	doc, ok := Parse(`{"Version":"2012-10-17","Statement":{"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::b/*"}}`)
	if !ok {
		t.Fatal("Parse refused a valid document")
	}
	st := doc.Statements[0]
	if doc.Version != "2012-10-17" || st.Effect != "Allow" || len(st.Actions) != 1 || st.Resources[0] != "arn:aws:s3:::b/*" {
		t.Errorf("doc = %+v", doc)
	}
	if doc.Kind != "identity" {
		t.Errorf("kind = %q, want identity", doc.Kind)
	}
}

func TestParseRefusesNonPolicies(t *testing.T) {
	for _, s := range []string{"", "plain", `{"a":1}`, `{"Statement":"x"}`, `{"Statement":[]}`, `[{"Statement":[]}]`, `{"Statement": [`} {
		if _, ok := Parse(s); ok {
			t.Errorf("Parse(%q) accepted a non-policy", s)
		}
	}
}

func TestParsePrincipalForms(t *testing.T) {
	doc, _ := Parse(`{"Statement":[{"Effect":"Allow","Principal":"*","Action":"s3:GetObject"},{"Effect":"Allow","Principal":{"Service":["lambda.amazonaws.com"],"AWS":"arn:aws:iam::123456789012:root"},"Action":"sts:AssumeRole"}]}`)
	if doc.Kind != "resource" {
		t.Errorf("kind = %q, want resource", doc.Kind)
	}
	if got := doc.Statements[0].Principals["*"]; len(got) != 1 || got[0] != "*" {
		t.Errorf("star principal = %v", got)
	}
	if got := doc.Statements[1].Principals["Service"]; len(got) != 1 {
		t.Errorf("service principal = %v", got)
	}
}

func TestExtractFindsNestedDocumentsAndTrust(t *testing.T) {
	values := map[string]any{
		"assume_role_policy": `{"Statement":[{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole"}]}`,
		"inline_policy": []any{map[string]any{
			"name":   "x",
			"policy": `{"Statement":[{"Effect":"Allow","Action":"dynamodb:GetItem","Resource":"arn:aws:dynamodb:us-east-1:123456789012:table/t"}]}`,
		}},
		"description": "not a policy",
	}
	docs := Extract(values)
	if len(docs) != 2 {
		t.Fatalf("found %d documents, want 2: %+v", len(docs), docs)
	}
	if docs[0].Path != "assume_role_policy" || docs[0].Kind != "trust" {
		t.Errorf("first = %+v", docs[0])
	}
	if docs[1].Path != "inline_policy[0].policy" {
		t.Errorf("second path = %q", docs[1].Path)
	}
}

func TestAnalyzeFlagsRiskyStatements(t *testing.T) {
	doc, _ := Parse(`{"Statement":[
		{"Effect":"Allow","Action":"*","Resource":"*"},
		{"Effect":"Allow","Action":["s3:*"],"Resource":"arn:aws:s3:::b"},
		{"Effect":"Allow","Action":"iam:PassRole","Resource":"*"},
		{"Effect":"Allow","NotAction":"iam:*","Resource":"arn:aws:s3:::b"},
		{"Effect":"Allow","Principal":"*","Action":"s3:GetObject","Resource":"arn:aws:s3:::b/*"},
		{"Effect":"Allow","Principal":"*","Action":"s3:GetObject","Resource":"arn:aws:s3:::b/*","Condition":{"Bool":{"aws:SecureTransport":"true"}}},
		{"Effect":"Deny","Action":"*","Resource":"*"}
	]}`)
	rules := map[string][]int{}
	for _, f := range Analyze(doc) {
		rules[f.Rule] = append(rules[f.Rule], f.Statement)
	}
	want := map[string][]int{
		"all-actions":      {0},
		"all-resources":    {0, 2},
		"service-wildcard": {1},
		"pass-any-role":    {2},
		"not-action":       {3},
		"public-principal": {4},
	}
	for rule, stmts := range want {
		if got := rules[rule]; !equalInts(got, stmts) {
			t.Errorf("%s on statements %v, want %v", rule, got, stmts)
		}
	}
	for rule, stmts := range rules {
		for _, s := range stmts {
			if s == 5 || s == 6 {
				t.Errorf("%s flagged statement %d, which has a condition or is a Deny", rule, s)
			}
		}
	}
}

func TestAnalyzeResourcePolicyStarMeansItself(t *testing.T) {
	// A KMS key policy always says Resource "*", meaning this key.
	doc, _ := Parse(`{"Statement":[{"Effect":"Allow","Principal":{"AWS":"arn:aws:iam::123456789012:role/app"},"Action":["kms:Decrypt"],"Resource":"*"}]}`)
	for _, f := range Analyze(doc) {
		if f.Rule == "all-resources" {
			t.Errorf("resource policy flagged for Resource *: %+v", f)
		}
	}
}

func TestAnalyzeTrustPolicyIsNotFlaggedForResourceStar(t *testing.T) {
	doc, _ := Parse(`{"Statement":[{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole"}]}`)
	doc.Kind = "trust"
	if f := Analyze(doc); len(f) != 0 {
		t.Errorf("findings = %+v, want none", f)
	}
}

func TestCompilePattern(t *testing.T) {
	cases := []struct {
		pattern, arn string
		want         bool
	}{
		{"arn:aws:s3:::b/*", "arn:aws:s3:::b/key", true},
		{"arn:aws:s3:::b/*", "arn:aws:s3:::other/key", false},
		{"arn:aws:logs:*:*:log-group:/aws/lambda/f:*", "arn:aws:logs:us-east-1:123456789012:log-group:/aws/lambda/f:*", true},
		{"arn:aws:dynamodb:us-east-1:123456789012:table/t", "arn:aws:dynamodb:us-east-1:123456789012:table/t", true},
		{"arn:aws:dynamodb:us-east-1:123456789012:table/t", "arn:aws:dynamodb:us-east-1:123456789012:table/t2", false},
		{"arn:aws:iam::123456789012:role/${aws:username}", "arn:aws:iam::123456789012:role/alice", true},
		{"arn:aws:sqs:us-east-1:123456789012:q?", "arn:aws:sqs:us-east-1:123456789012:q1", true},
		{"arn:aws:s3:::a.b", "arn:aws:s3:::aXb", false},
	}
	for _, c := range cases {
		if got := CompilePattern(c.pattern).Match(c.arn); got != c.want {
			t.Errorf("%q matches %q = %v, want %v", c.pattern, c.arn, got, c.want)
		}
	}
}

func TestMaskAppliesToEveryStringField(t *testing.T) {
	doc, _ := Parse(`{"Statement":[{"Effect":"Allow","Principal":{"AWS":"arn:aws:iam::123456789012:root"},"Action":"kms:*","Resource":"arn:aws:kms:us-east-1:123456789012:key/k","Condition":{"StringEquals":{"aws:SourceAccount":"123456789012"}}}]}`)
	masked := doc.Mask(func(s string) string { return strings.ReplaceAll(s, "123456789012", "X") })
	st := masked.Statements[0]
	if st.Principals["AWS"][0] != "arn:aws:iam::X:root" || st.Resources[0] != "arn:aws:kms:us-east-1:X:key/k" {
		t.Errorf("masked = %+v", st)
	}
	cond := st.Condition.(map[string]any)["StringEquals"].(map[string]any)["aws:SourceAccount"]
	if cond != "X" {
		t.Errorf("condition = %v", cond)
	}
	if doc.Statements[0].Resources[0] == st.Resources[0] {
		t.Errorf("Mask changed the original document")
	}
}

func TestActionSummary(t *testing.T) {
	cases := map[string]Statement{
		"s3:GetObject": {Actions: []string{"s3:GetObject"}},
		"a, b +2":      {Actions: []string{"a", "b", "c", "d"}},
		"NotAction":    {NotActions: []string{"iam:*"}},
	}
	for want, st := range cases {
		if got := st.ActionSummary(); got != want {
			t.Errorf("ActionSummary = %q, want %q", got, want)
		}
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestParseListsWhatIsNotEvaluated(t *testing.T) {
	doc, _ := Parse(`{"Statement":[
		{"Effect":"Allow","NotPrincipal":{"AWS":"arn:aws:iam::123456789012:role/a"},"Action":"s3:GetObject","Resource":"*"},
		{"Effect":"Allow","Action":"s3:*","NotResource":"arn:aws:s3:::b","Condition":{"Bool":{"aws:SecureTransport":"true"}}},
		{"Effect":"Deny","Action":"*","Resource":"*"},
		{"Effect":"Allow","Action":"s3:GetObject","Resource":"arn:aws:s3:::b/*"}]}`)
	got := strings.Join(doc.NotEvaluated, "\n")
	for _, want := range []string{"statement 1: NotPrincipal", "statement 2: NotResource", "statement 2: conditions", "statement 3: Deny"} {
		if !strings.Contains(got, want) {
			t.Errorf("NotEvaluated lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "statement 4") {
		t.Errorf("a plain statement was listed: %s", got)
	}
}

func TestOwnAccountDelegationIsNotFlaggedButAnotherAccountIs(t *testing.T) {
	doc := Document{Kind: "resource", Statements: []Statement{{
		Effect: "Allow", Actions: []string{"kms:*"}, Resources: []string{"*"},
		Principals: map[string][]string{"AWS": {"arn:aws:iam::111122223333:root"}},
	}}}
	if got := AnalyzeOwned(doc, "111122223333"); len(got) != 0 {
		t.Errorf("the default key policy was flagged: %+v", got)
	}
	if got := AnalyzeOwned(doc, "444455556666"); len(got) == 0 {
		t.Errorf("kms:* for another account wasn't flagged")
	}
	if got := Analyze(doc); len(got) == 0 {
		t.Errorf("without a known account, kms:* to a root wasn't flagged")
	}
	mixed := doc
	mixed.Statements = []Statement{{
		Effect: "Allow", Actions: []string{"kms:*"}, Resources: []string{"*"},
		Principals: map[string][]string{"AWS": {"arn:aws:iam::111122223333:root", "arn:aws:iam::444455556666:root"}},
	}}
	if got := AnalyzeOwned(mixed, "111122223333"); len(got) == 0 {
		t.Errorf("a statement that also names another account wasn't flagged")
	}
}

func TestDescribeAndListOnEveryResourceAreNotFlaggedButGetIs(t *testing.T) {
	stmt := func(actions ...string) Document {
		return Document{Kind: "identity", Statements: []Statement{{Effect: "Allow", Actions: actions, Resources: []string{"*"}}}}
	}
	has := func(fs []Finding, rule string) bool {
		for _, f := range fs {
			if f.Rule == rule {
				return true
			}
		}
		return false
	}
	if has(Analyze(stmt("ec2:Describe*", "s3:ListAllMyBuckets")), "all-resources") {
		t.Errorf("Describe and List on * were flagged; AWS only allows them there")
	}
	if !has(Analyze(stmt("s3:GetObject")), "all-resources") {
		t.Errorf("s3:GetObject on * wasn't flagged")
	}
	if !has(Analyze(stmt("ec2:DescribeInstances", "ec2:TerminateInstances")), "all-resources") {
		t.Errorf("a write mixed with describes on * wasn't flagged")
	}
}
