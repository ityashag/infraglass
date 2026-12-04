package main

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ityashag/infraglass/internal/report"
)

var (
	refRe      = regexp.MustCompile(`\s(?:href|src|srcset)="([^"]+)"`)
	localMDRef = regexp.MustCompile(`href="[a-z0-9-]+\.md`)
)

func buildSite(t *testing.T) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "site")
	if err := build(out, filepath.Join("..", "..", "docs"), "test", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSiteHasEveryPage(t *testing.T) {
	out := buildSite(t)
	want := []string{
		"index.html", "404.html", "site.css", "favicon.svg", ".nojekyll", "sitemap.xml", "robots.txt",
		"demo/index.html", "demo/data.json", "demo/assets/app.js", "demo/assets/app.css", "docs/screenshot-dark.png",
		"docs/architecture.svg",
	}
	for _, p := range pages {
		want = append(want, "docs/"+p.Slug+".html")
	}
	for _, f := range want {
		if _, err := os.Stat(filepath.Join(out, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
}

// TestSiteLinksResolve checks every relative link, image and stylesheet in every page.
func TestSiteLinksResolve(t *testing.T) {
	out := buildSite(t)
	err := filepath.WalkDir(out, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".html") || filepath.Base(path) == "404.html" {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range refRe.FindAllStringSubmatch(string(data), -1) {
			ref := m[1]
			u, err := url.Parse(ref)
			if err != nil {
				t.Errorf("%s: bad URL %q", path, ref)
				continue
			}
			if u.Scheme != "" || u.Host != "" || strings.HasPrefix(ref, "#") || strings.HasPrefix(ref, "data:") || strings.Contains(ref, " ") || u.Path == "" {
				continue
			}
			target := filepath.Join(filepath.Dir(path), filepath.FromSlash(u.Path))
			if _, err := os.Stat(target); err != nil {
				rel, _ := filepath.Rel(out, path)
				t.Errorf("%s links to %q, which doesn't exist", rel, ref)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDocsRenderTitlesAndTables(t *testing.T) {
	out := buildSite(t)
	page, err := os.ReadFile(filepath.Join(out, "docs", "access.html"))
	if err != nil {
		t.Fatal(err)
	}
	html := string(page)
	if !strings.Contains(html, "<title>Access analysis · Infraglass docs</title>") || !strings.Contains(html, "<table>") {
		t.Errorf("access page didn't render its title or table")
	}
	if localMDRef.MatchString(html) {
		t.Errorf("a link between docs still points at a .md file")
	}
	if !strings.Contains(html, `aria-current="page"`) {
		t.Errorf("the sidebar doesn't mark the current page")
	}
}

// TestDocsHaveNoMermaid: the site's Content-Security-Policy allows no scripts, so a Mermaid
// block would show as code. Commit the diagram as an SVG instead (see docs/architecture.mmd).
func TestDocsHaveNoMermaid(t *testing.T) {
	out := buildSite(t)
	for _, p := range pages {
		page, err := os.ReadFile(filepath.Join(out, "docs", p.Slug+".html"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(page), "language-mermaid") {
			t.Errorf("docs/%s.md has a Mermaid block, which the site shows as code", p.Slug)
		}
	}
}

func TestDemoDataLoads(t *testing.T) {
	out := buildSite(t)
	data, err := os.ReadFile(filepath.Join(out, "demo", "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > 2<<20 {
		t.Errorf("demo data is %d bytes; keep it under 2 MB", len(data))
	}
	var p report.Payload
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	if p.Info.Static != report.ModeDemo || len(p.Frames) < 10 || p.Snapshot == nil || len(p.Snapshot.Resources) != 45 || p.Snapshot.Source != "plan" {
		t.Errorf("demo payload: static=%q frames=%d", p.Info.Static, len(p.Frames))
	}
	if strings.Contains(string(data), "123456789012") {
		t.Errorf("demo data shows the example account ID unmasked")
	}
	page, _ := os.ReadFile(filepath.Join(out, "demo", "index.html"))
	if !strings.Contains(string(page), `<meta name="infraglass-data" content="data.json">`) {
		t.Errorf("demo page doesn't point at its data")
	}
}

func TestBuildRefusesDangerousOutput(t *testing.T) {
	docs := filepath.Join("..", "..", "docs")
	for _, out := range []string{"", ".", "/", "..", "../..", docs, filepath.Join(docs, "..")} {
		if err := build(out, docs, "", time.Now()); err == nil {
			t.Errorf("build(%q) was allowed", out)
		}
	}
	// An existing directory sitegen didn't create is left alone.
	foreign := filepath.Join(t.TempDir(), "keep")
	if err := os.MkdirAll(foreign, 0o755); err != nil {
		t.Fatal(err)
	}
	precious := filepath.Join(foreign, "precious.txt")
	if err := os.WriteFile(precious, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := build(foreign, docs, "", time.Now()); err == nil {
		t.Error("build replaced a directory it didn't create")
	}
	if _, err := os.Stat(precious); err != nil {
		t.Errorf("a file in a foreign directory was deleted: %v", err)
	}
}

func TestBuildReplacesItsOwnOutput(t *testing.T) {
	out := buildSite(t)
	stale := filepath.Join(out, "stale.html")
	if err := os.WriteFile(stale, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := build(out, filepath.Join("..", "..", "docs"), "test", time.Now()); err != nil {
		t.Fatalf("rebuilding its own output: %v", err)
	}
	if _, err := os.Stat(stale); err == nil {
		t.Error("a rebuild kept a stale file")
	}
}

func TestSplitTitleAndLinks(t *testing.T) {
	title, rest := splitTitle("# Hello\n\nbody")
	if title != "Hello" || strings.Contains(rest, "# Hello") {
		t.Errorf("splitTitle = %q, %q", title, rest)
	}
	if got := rewriteLinks(`<a href="live-applies.md#x">`); got != `<a href="live-applies.html#x">` {
		t.Errorf("rewriteLinks = %q", got)
	}
}
