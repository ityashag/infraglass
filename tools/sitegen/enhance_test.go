package main

import (
	"strings"
	"testing"
)

func TestDimCommentsOnlyDimsComments(t *testing.T) {
	cases := map[string]string{
		"go install x@latest   # Go 1.27":  `go install x@latest   <span class="c"># Go 1.27</span>`,
		"# a whole line":                   `<span class="c"># a whole line</span>`,
		"see ci.md#github-actions":         "see ci.md#github-actions",
		"echo &quot;# not a comment&quot;": "echo &quot;# not a comment&quot;",
		"grep ' #x' f # real":              `grep ' #x' f <span class="c"># real</span>`,
		"x: &#39;1&#39;":                   "x: &#39;1&#39;",
	}
	for in, want := range cases {
		got := dimComments(`<pre><code class="language-bash">` + in + "\n</code></pre>")
		if !strings.Contains(got, want+"\n</code>") {
			t.Errorf("%q became %q, want %q", in, got, want)
		}
	}
	groovy := "<pre><code class=\"language-groovy\">a # b\n</code></pre>"
	if dimComments(groovy) != groovy {
		t.Error("a language without # comments was changed")
	}
}

func TestCalloutsUseGitHubSyntax(t *testing.T) {
	for _, in := range []string{
		"<blockquote>\n<p>[!WARNING]\nKeep it private.</p>\n</blockquote>",
		"<blockquote>\n<p>[!WARNING]</p>\n<p>Keep it private.</p>\n</blockquote>",
	} {
		got := callouts(in)
		if !strings.Contains(got, `<blockquote class="callout callout-warning">`) || !strings.Contains(got, `<p class="callout-title">Warning</p>`) || strings.Contains(got, "[!WARNING]") || !strings.Contains(got, "<p>Keep it private.</p>") {
			t.Errorf("callouts(%q) = %q", in, got)
		}
	}
	plain := "<blockquote>\n<p>Just a quote.</p>\n</blockquote>"
	if callouts(plain) != plain {
		t.Error("a plain quote was changed")
	}
}

func TestLinkHeadingsBuildsTheOutline(t *testing.T) {
	body, outline := linkHeadings(`<h2 id="install">Install</h2><h3 id="go">Go</h3><h2 id="the-cli"><code>infraglass</code> CLI</h2>`)
	if len(outline) != 2 || outline[0].ID != "install" || outline[1].HTML != "<code>infraglass</code> CLI" {
		t.Errorf("outline = %+v", outline)
	}
	if !strings.Contains(body, `<h3 id="go">Go<a class="anchor" href="#go"`) {
		t.Errorf("h3 has no link: %s", body)
	}
}

func TestSummaryIsPlainAndShort(t *testing.T) {
	if got := summary(`<p>Reads <code>terraform show -json</code> &amp; more.</p><p>Second.</p>`); got != "Reads terraform show -json & more." {
		t.Errorf("summary = %q", got)
	}
	long := "<p>" + strings.Repeat("word ", 80) + "</p>"
	if got := summary(long); len(got) > 205 || !strings.HasSuffix(got, "…") {
		t.Errorf("long summary = %q", got)
	}
}
