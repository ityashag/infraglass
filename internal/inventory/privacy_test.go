package inventory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// secretState marks a policy attribute and a nested value sensitive. Nothing derived from them
// (parsed policies, findings, links, labels) may carry the secret into the snapshot.
const secretMarker = "SYNTHETIC-SECRET-7f3a"

const secretState = `{"format_version":"1.0","terraform_version":"1.17.2","values":{"root_module":{"resources":[
 {"address":"aws_iam_role_policy.p","mode":"managed","type":"aws_iam_role_policy","name":"p","provider_name":"registry.terraform.io/hashicorp/aws",
  "values":{"name":"p","role":"r","policy":"{\"Statement\":[{\"Effect\":\"Allow\",\"Action\":\"s3:GetObject\",\"Resource\":\"arn:aws:s3:::` + secretMarker + `/*\",\"Condition\":{\"StringEquals\":{\"aws:Referer\":\"` + secretMarker + `\"}}}]}",
   "nested":{"token":"` + secretMarker + `","plain":"ok"}},
  "sensitive_values":{"policy":true,"nested":{"token":true}}},
 {"address":"aws_s3_bucket.b","mode":"managed","type":"aws_s3_bucket","name":"b","provider_name":"registry.terraform.io/hashicorp/aws",
  "values":{"arn":"arn:aws:s3:::` + secretMarker + `","id":"` + secretMarker + `","bucket":"` + secretMarker + `"},
  "sensitive_values":{"arn":true,"id":true,"bucket":true}}
]}}}`

func TestSensitiveValuesNeverReachTheSnapshot(t *testing.T) {
	snap, err := Load([]byte(secretState), Options{Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), secretMarker) {
		t.Fatalf("a sensitive value reached the snapshot:\n%s", data)
	}
	if snap.ConsoleURL("aws_s3_bucket.b") != "" {
		t.Errorf("a console link was built from a sensitive ARN")
	}
	p := byAddress(snap)["aws_iam_role_policy.p"]
	if len(p.Policies) != 0 {
		t.Errorf("a sensitive policy was parsed: %+v", p.Policies)
	}
}

func TestSensitiveValuesNeverReachAPlanSnapshot(t *testing.T) {
	plan := `{"format_version":"1.2","terraform_version":"1.17.2","resource_changes":[{"address":"a.b","mode":"managed","type":"aws_iam_policy","name":"b",
	 "change":{"actions":["update"],
	  "before":{"policy":"{\"Statement\":[{\"Effect\":\"Allow\",\"Action\":\"*\",\"Resource\":\"` + secretMarker + `-old\"}]}"},
	  "after":{"policy":"{\"Statement\":[{\"Effect\":\"Allow\",\"Action\":\"*\",\"Resource\":\"` + secretMarker + `-new\"}]}"},
	  "before_sensitive":{"policy":true},"after_sensitive":{"policy":true},"after_unknown":{}}}]}`
	snap, err := Load([]byte(plan), Options{Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(snap)
	if strings.Contains(string(data), secretMarker) {
		t.Fatalf("a sensitive value reached the plan snapshot:\n%s", data)
	}
	// The change itself is still reported, masked.
	if c := snap.Resources[0].Changes; len(c) != 1 || c[0].After != SensitivePlaceholder {
		t.Errorf("changes = %+v", c)
	}
}

// sensitiveStrings collects every string value a state marks sensitive.
func sensitiveStrings(values, marks any, out *[]string) {
	switch m := marks.(type) {
	case bool:
		if m {
			collectStrings(values, out)
		}
	case map[string]any:
		v, _ := values.(map[string]any)
		for k, mk := range m {
			sensitiveStrings(v[k], mk, out)
		}
	case []any:
		v, _ := values.([]any)
		for i, mk := range m {
			if i < len(v) {
				sensitiveStrings(v[i], mk, out)
			}
		}
	}
}

func collectStrings(v any, out *[]string) {
	switch t := v.(type) {
	case string:
		if len(t) >= 8 {
			*out = append(*out, t)
		}
	case map[string]any:
		for _, x := range t {
			collectStrings(x, out)
		}
	case []any:
		for _, x := range t {
			collectStrings(x, out)
		}
	}
}

// The real AWS provider's state (recorded against LocalStack) holds a generated access key
// secret and secret strings, one of them a policy document allowing everything to everyone.
func TestRealAWSSensitiveValuesNeverReachTheSnapshot(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "fixtures", "aws", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Values struct {
			Root struct {
				Resources []struct {
					Address   string         `json:"address"`
					Values    map[string]any `json:"values"`
					Sensitive map[string]any `json:"sensitive_values"`
				} `json:"resources"`
			} `json:"root_module"`
		} `json:"values"`
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	var secrets []string
	for _, r := range st.Values.Root.Resources {
		sensitiveStrings(r.Values, r.Sensitive, &secrets)
	}
	if len(secrets) < 3 {
		t.Fatalf("expected the fixture's sensitive values (access key secret, secret strings), found %d", len(secrets))
	}
	snap := loadFixture(t, filepath.Join("aws", "state.json"), Options{ShowAccountIDs: true})
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range secrets {
		if strings.Contains(string(data), s) {
			t.Errorf("a sensitive value (%d characters) reached the snapshot", len(s))
		}
	}
	for _, r := range snap.Resources {
		if r.Address == "aws_secretsmanager_secret_version.hidden_policy" && (len(r.Policies) > 0 || len(r.Findings) > 0) {
			t.Errorf("the policy inside the sensitive secret was parsed: %d policies, %d findings", len(r.Policies), len(r.Findings))
		}
	}
}
