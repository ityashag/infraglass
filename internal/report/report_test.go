package report

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/ityashag/infraglass/internal/inventory"
	"github.com/ityashag/infraglass/internal/live"
	"github.com/ityashag/infraglass/web"
)

func load(t *testing.T, name string) *inventory.Snapshot {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "fixtures", name))
	if err != nil {
		t.Fatal(err)
	}
	snap, err := inventory.Load(data, inventory.Options{Label: name, Now: func() time.Time { return time.Unix(0, 0) }})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func payload(t *testing.T, name string) Payload {
	t.Helper()
	return Payload{Info: Info{Version: "test", Label: name, Masked: true, Static: ModeReport}, Snapshot: load(t, name)}
}

var (
	styleRe  = regexp.MustCompile(`(?s)<style>(.*?)</style>`)
	scriptRe = regexp.MustCompile(`(?s)<script>(.*?)</script>`)
	dataRe   = regexp.MustCompile(`(?s)<script id="infraglass-data" type="application/json">(.*?)</script>`)
)

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
}

func TestStandaloneInlinesEverythingWithMatchingHashes(t *testing.T) {
	page, err := Standalone(web.Assets(), payload(t, "plan_change.json"))
	if err != nil {
		t.Fatal(err)
	}
	html := string(page)
	for _, external := range []string{`src="assets/`, `href="assets/`} {
		if strings.Contains(html, external) {
			t.Errorf("page still loads %s", external)
		}
	}
	style := styleRe.FindStringSubmatch(html)
	script := scriptRe.FindStringSubmatch(html)
	if style == nil || script == nil {
		t.Fatal("inline style or script missing")
	}
	if !strings.Contains(html, "style-src '"+sha(style[1])+"'") || !strings.Contains(html, "script-src '"+sha(script[1])+"'") {
		t.Errorf("CSP hashes don't match the inline code")
	}
	if strings.Contains(html, "unsafe-inline") || strings.Contains(html, "connect-src") {
		t.Errorf("CSP is looser than it needs to be")
	}
	data := dataRe.FindStringSubmatch(html)
	if data == nil {
		t.Fatal("embedded data missing")
	}
	var back Payload
	if err := json.Unmarshal([]byte(data[1]), &back); err != nil {
		t.Fatalf("embedded data isn't valid JSON: %v", err)
	}
	if back.Snapshot == nil || len(back.Snapshot.Resources) != 8 || back.Info.Static != ModeReport {
		t.Errorf("embedded data = %+v", back.Info)
	}
}

func TestStandaloneDataCannotCloseItsScriptTag(t *testing.T) {
	p := payload(t, "state.json")
	p.Info.Label = `</script><script>alert(1)</script>`
	page, err := Standalone(web.Assets(), p)
	if err != nil {
		t.Fatal(err)
	}
	data := dataRe.FindStringSubmatch(string(page))
	if data == nil || strings.Contains(data[1], "</script") || strings.Contains(data[1], "<script") {
		t.Fatalf("the label escaped its JSON")
	}
	if n := strings.Count(string(page), "<script"); n != 2 {
		t.Errorf("page has %d script elements, want 2", n)
	}
}

func TestHostedPointsAtItsData(t *testing.T) {
	page, err := Hosted(web.Assets(), `data.json"><x`)
	if err != nil {
		t.Fatal(err)
	}
	html := string(page)
	if !strings.Contains(html, `<meta name="infraglass-data" content="data.json&quot;&gt;&lt;x">`) {
		t.Errorf("data URL not escaped into the meta tag")
	}
	if !strings.Contains(html, `src="assets/app.js"`) || !strings.Contains(html, "script-src 'self'") {
		t.Errorf("hosted page should load its assets from the site")
	}
}

func TestChangedPageIsRefused(t *testing.T) {
	assets := fstest.MapFS{
		"index.html":  {Data: []byte(`<meta charset="utf-8"><p>no assets</p>`)},
		"app.css":     {Data: []byte("")},
		"app.js":      {Data: []byte("")},
		"favicon.svg": {Data: []byte("<svg/>")},
	}
	if _, err := Standalone(assets, payload(t, "state.json")); !errors.Is(err, ErrPageChanged) {
		t.Errorf("err = %v, want ErrPageChanged", err)
	}
}

func TestMarkdownForAPlan(t *testing.T) {
	md := Markdown(payload(t, "plan_change.json"))
	for _, want := range []string{
		"## Terraform plan",
		"**3 to add, 1 to change, 3 to destroy (2 replaced)**",
		"| − delete | `module.logs.terraform_data.group` |",
		"replaced because of triggers_replace[0]",
		"| ~ update | `terraform_data.network` | changes input.id, output |",
		"no risky policy statements",
		"AWS account IDs masked",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
	if strings.Index(md, "delete") > strings.Index(md, "+ create") {
		t.Errorf("deletes should come before creates")
	}
}

func TestMarkdownForStateWithFindingsAndRun(t *testing.T) {
	p := payload(t, "state.json")
	p.Snapshot.Resources[0].Findings = append(p.Snapshot.Resources[0].Findings, inventoryFinding())
	p.Snapshot.Summary.Findings = map[string]int{"high": 1}
	run := live.NewRun("r", nil)
	for _, l := range []string{`{"type":"version","ui":"1.3"}`, `{"type":"apply_start","hook":{"resource":{"addr":"a.b"},"action":"create"}}`, `{"type":"diagnostic","diagnostic":{"severity":"error","summary":"boom | <b>bad</b>","address":"a.b"}}`} {
		run.Apply([]byte(l))
	}
	p.Runs = []*live.Run{run}
	md := Markdown(p)
	for _, want := range []string{"## Terraform state", "### Access findings: 1 high", "| high |", "Failed: `a.b`", `boom \| &lt;b&gt;bad&lt;/b&gt;`} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
}

func TestCellAndCodeEscape(t *testing.T) {
	if got := cell("a|b\nc<d>`e"); got != `a\|b c&lt;d&gt;'e` {
		t.Errorf("cell = %q", got)
	}
	if got := code("x`|y"); got != "`x'\\|y`" {
		t.Errorf("code = %q", got)
	}
}

func TestExportedReportCarriesNoSensitiveValues(t *testing.T) {
	const secret = "SYNTHETIC-SECRET-91c2"
	state := `{"format_version":"1.0","values":{"root_module":{"resources":[{"address":"aws_iam_policy.p","mode":"managed","type":"aws_iam_policy","name":"p",
	 "values":{"policy":"{\"Statement\":[{\"Effect\":\"Allow\",\"Action\":\"*\",\"Resource\":\"` + secret + `\"}]}","password":"` + secret + `","name":"p"},
	 "sensitive_values":{"policy":true}}]}}}`
	snap, err := inventory.Load([]byte(state), inventory.Options{})
	if err != nil {
		t.Fatal(err)
	}
	run := live.NewRun("r", inventory.MaskAccountID)
	run.Apply([]byte(`{"type":"version","ui":"1.3"}`))
	run.Apply([]byte(`{"@message":"x (local-exec): ` + secret + `","type":"provision_progress","hook":{"resource":{"addr":"aws_iam_policy.p"},"provisioner":"local-exec","output":"` + secret + `"}}`))
	page, err := Standalone(web.Assets(), Payload{Info: Info{Static: ModeReport}, Snapshot: snap, Runs: []*live.Run{run.Redacted()}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(page), secret) {
		t.Fatal("a sensitive value, credential-named attribute or provisioner output reached the exported report")
	}
	if md := Markdown(Payload{Snapshot: snap, Runs: []*live.Run{run.Redacted()}}); strings.Contains(md, secret) {
		t.Fatal("a secret reached the Markdown summary")
	}
}
