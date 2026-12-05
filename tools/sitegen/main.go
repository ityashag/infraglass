// Command sitegen builds the documentation website published on GitHub Pages: a landing page,
// the Markdown files in docs/ rendered as pages, and a live demo of the viewer that runs in the
// browser with no server.
//
//	go run ./tools/sitegen -out _site
//
// Everything is relative, so the site works at any base path (such as /infraglass/ on Pages).
package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"

	"github.com/ityashag/infraglass/internal/demo"
	"github.com/ityashag/infraglass/internal/report"
	"github.com/ityashag/infraglass/web"
)

//go:embed templates
var templates embed.FS

// SiteURL is where the site is published, for the sitemap and social previews.
const SiteURL = "https://ityashag.github.io/infraglass/"

// Repo is the project's GitHub page.
const Repo = "https://github.com/ityashag/infraglass"

// Page is one documentation page, in navigation order.
type Page struct {
	Slug        string // file name without .md
	Group       string // sidebar section
	Nav         string // short name for the sidebar
	Title       string // from the first "# " heading
	Description string // the first paragraph, for search results and link previews
	Body        template.HTML
	Outline     []Heading // the page's sections, for "On this page"
}

// NavGroup is one sidebar section.
type NavGroup struct {
	Title string
	Pages []Page
}

// pages lists docs/<slug>.md in the order the sidebar shows them.
var pages = []Page{
	{Slug: "getting-started", Group: "Start here", Nav: "Getting started"},
	{Slug: "plan-review", Group: "Start here", Nav: "Reviewing plans"},
	{Slug: "live-applies", Group: "Start here", Nav: "Live applies"},
	{Slug: "access", Group: "Features", Nav: "Access analysis"},
	{Slug: "explore", Group: "Features", Nav: "Explorers"},
	{Slug: "reports-and-ci", Group: "Automate", Nav: "Sharing reports"},
	{Slug: "ci", Group: "Automate", Nav: "CI and pipelines"},
	{Slug: "docker", Group: "Automate", Nav: "Docker"},
	{Slug: "cli", Group: "Reference", Nav: "Command reference"},
	{Slug: "security", Group: "Reference", Nav: "Security"},
	{Slug: "accuracy", Group: "Reference", Nav: "Accuracy"},
	{Slug: "real-world", Group: "Reference", Nav: "Real-world modules"},
	{Slug: "faq", Group: "Reference", Nav: "FAQ"},
	{Slug: "pilot", Group: "Project", Nav: "Trying it on real PRs"},
	{Slug: "roadmap", Group: "Project", Nav: "Roadmap"},
}

// groups splits the pages into sidebar sections, keeping their order.
func groups(rendered []Page) []NavGroup {
	var out []NavGroup
	for _, p := range rendered {
		if len(out) == 0 || out[len(out)-1].Title != p.Group {
			out = append(out, NavGroup{Title: p.Group})
		}
		out[len(out)-1].Pages = append(out[len(out)-1].Pages, p)
	}
	return out
}

func main() {
	out := flag.String("out", "_site", "output directory (replaced)")
	docs := flag.String("docs", "docs", "Markdown sources")
	version := flag.String("version", "", "version shown on the site")
	flag.Parse()
	if err := build(*out, *docs, *version, time.Now().UTC()); err != nil {
		fmt.Fprintln(os.Stderr, "sitegen:", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "sitegen: wrote %s\n", *out)
}

// site holds the two directories sitegen touches. Every read is scoped to docs and every write
// to out (os.Root), so no path can escape them.
type site struct {
	out  *os.Root
	docs *os.Root
}

// markerFile is written into every output directory. sitegen only ever deletes a directory
// that has it, so a mistyped -out can't remove anything sitegen didn't create.
const markerFile = ".infraglass-site"

func build(out, docsDir, version string, now time.Time) error {
	if err := checkOutput(out, docsDir); err != nil {
		return err
	}
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil { // #nosec G301 -- a public website
		return err
	}
	outRoot, err := os.OpenRoot(out)
	if err != nil {
		return err
	}
	defer func() { _ = outRoot.Close() }()
	docsRoot, err := os.OpenRoot(docsDir)
	if err != nil {
		return err
	}
	defer func() { _ = docsRoot.Close() }()
	return site{out: outRoot, docs: docsRoot}.build(version, now)
}

// checkOutput refuses an output directory that sitegen must not replace: the working directory
// or any directory above it, the docs folder or anything above it, and any existing directory
// that sitegen didn't create.
func checkOutput(out, docsDir string) error {
	if strings.TrimSpace(out) == "" {
		return errors.New("-out is empty")
	}
	abs, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	docs, err := filepath.Abs(docsDir)
	if err != nil {
		return err
	}
	for _, protected := range []string{cwd, docs} {
		if within(protected, abs) {
			return fmt.Errorf("refusing to replace %s: it contains %s", abs, protected)
		}
	}
	info, err := os.Lstat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("refusing to replace %s: it isn't a directory", abs)
	}
	if _, err := os.Lstat(filepath.Join(abs, markerFile)); err != nil {
		return fmt.Errorf("refusing to replace %s: sitegen didn't create it (no %s); remove it yourself or pick another -out", abs, markerFile)
	}
	return nil
}

// within reports whether path is dir or inside it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))))
}

func (s site) build(version string, now time.Time) error {
	tpl, err := template.ParseFS(templates, "templates/*.html")
	if err != nil {
		return err
	}
	md := goldmark.New(
		goldmark.WithExtensions(extension.GFM),
		goldmark.WithParserOptions(parser.WithAutoHeadingID()),
	)
	var rendered []Page
	for _, p := range pages {
		src, err := s.docs.ReadFile(p.Slug + ".md")
		if err != nil {
			return err
		}
		title, markdown := splitTitle(string(src))
		var buf bytes.Buffer
		if err := md.Convert([]byte(markdown), &buf); err != nil {
			return fmt.Errorf("%s: %w", p.Slug, err)
		}
		body, outline := linkHeadings(dimComments(callouts(rewriteLinks(buf.String()))))
		p.Title = title
		p.Description = summary(body)
		p.Body = template.HTML(body) // #nosec G203 -- goldmark output of our own docs, raw HTML disabled
		p.Outline = outline
		rendered = append(rendered, p)
	}

	data := map[string]any{"Pages": rendered, "Groups": groups(rendered), "Version": version, "Repo": Repo, "SiteURL": SiteURL, "Year": now.Year()}
	if err := s.writeTemplate(tpl, "home.html", "index.html", withRoot(data, "")); err != nil {
		return err
	}
	if err := s.writeTemplate(tpl, "notfound.html", "404.html", withRoot(data, SiteURL)); err != nil {
		return err
	}
	for i, p := range rendered {
		d := withRoot(data, "../")
		d["Page"] = p
		if i > 0 {
			d["Prev"] = rendered[i-1]
		}
		if i < len(rendered)-1 {
			d["Next"] = rendered[i+1]
		}
		if err := s.writeTemplate(tpl, "doc.html", "docs/"+p.Slug+".html", d); err != nil {
			return err
		}
	}
	if err := s.copyStatic(); err != nil {
		return err
	}
	if err := s.buildDemo("demo", version, now); err != nil {
		return err
	}
	return s.writeSitemap(rendered)
}

func withRoot(data map[string]any, root string) map[string]any {
	d := maps.Clone(data)
	d["Root"] = root
	return d
}

var headingRe = regexp.MustCompile(`(?m)^# (.+)$`)

// splitTitle takes the first "# " heading as the page title and returns the rest.
func splitTitle(src string) (string, string) {
	m := headingRe.FindStringSubmatchIndex(src)
	if m == nil {
		return "", src
	}
	return strings.TrimSpace(src[m[2]:m[3]]), src[:m[0]] + src[m[1]:]
}

var mdLink = regexp.MustCompile(`href="([a-z0-9-]+)\.md(#[^"]*)?"`)

// rewriteLinks points links between docs at the rendered pages.
func rewriteLinks(html string) string {
	return mdLink.ReplaceAllString(html, `href="$1.html$2"`)
}

func (s site) writeTemplate(tpl *template.Template, name, path string, data any) error {
	var buf bytes.Buffer
	if err := tpl.ExecuteTemplate(&buf, name, data); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return s.writeFile(path, buf.Bytes())
}

// writeFile writes path (slash-separated, relative to the output directory).
func (s site) writeFile(path string, data []byte) error {
	if dir := filepath.Dir(filepath.FromSlash(path)); dir != "." {
		if err := s.out.MkdirAll(dir, 0o755); err != nil { // #nosec G301 -- a public website
			return err
		}
	}
	return s.out.WriteFile(filepath.FromSlash(path), data, 0o644) // #nosec G306 -- a public website
}

// copyStatic copies the stylesheet, script, icon and screenshots.
func (s site) copyStatic() error {
	for _, name := range []string{"site.css", "site.js"} {
		b, err := fs.ReadFile(templates, "templates/"+name)
		if err != nil {
			return err
		}
		if err := s.writeFile(name, b); err != nil {
			return err
		}
	}
	icon, err := fs.ReadFile(web.Assets(), "favicon.svg")
	if err != nil {
		return err
	}
	if err := s.writeFile("favicon.svg", icon); err != nil {
		return err
	}
	pngs, err := fs.Glob(s.docs.FS(), "*.png")
	if err != nil {
		return err
	}
	// Diagrams are committed as SVG: the site doesn't load Mermaid, so a Mermaid block would show
	// as code.
	svgs, err := fs.Glob(s.docs.FS(), "*.svg")
	if err != nil {
		return err
	}
	for _, img := range append(pngs, svgs...) {
		b, err := s.docs.ReadFile(img)
		if err != nil {
			return err
		}
		if err := s.writeFile("docs/"+img, b); err != nil {
			return err
		}
	}
	// No Jekyll processing on Pages: serve the files as they are.
	if err := s.writeFile(markerFile, []byte("Built by tools/sitegen. sitegen replaces this directory on every build.\n")); err != nil {
		return err
	}
	return s.writeFile(".nojekyll", nil)
}

// buildDemo writes the viewer with the sample plan and a recorded apply it plays back.
func (s site) buildDemo(dir, version string, now time.Time) error {
	assets := web.Assets()
	page, err := report.Hosted(assets, "data.json")
	if err != nil {
		return err
	}
	if err := s.writeFile(dir+"/index.html", page); err != nil {
		return err
	}
	for _, name := range []string{"app.css", "app.js", "favicon.svg"} {
		b, err := fs.ReadFile(assets, name)
		if err != nil {
			return err
		}
		if err := s.writeFile(dir+"/assets/"+name, b); err != nil {
			return err
		}
	}
	payload, err := demo.Payload(version, now, 1)
	if err != nil {
		return err
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return s.writeFile(dir+"/data.json", data)
}

func (s site) writeSitemap(rendered []Page) error {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` + "\n")
	for _, u := range append([]string{"", "demo/"}, slugs(rendered)...) {
		fmt.Fprintf(&b, "  <url><loc>%s%s</loc></url>\n", SiteURL, u)
	}
	b.WriteString("</urlset>\n")
	if err := s.writeFile("sitemap.xml", []byte(b.String())); err != nil {
		return err
	}
	return s.writeFile("robots.txt", []byte("User-agent: *\nAllow: /\nSitemap: "+SiteURL+"sitemap.xml\n"))
}

func slugs(rendered []Page) []string {
	out := make([]string, len(rendered))
	for i, p := range rendered {
		out[i] = "docs/" + p.Slug + ".html"
	}
	return out
}
