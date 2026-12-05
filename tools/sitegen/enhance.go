package main

import (
	"html"
	"html/template"
	"regexp"
	"strings"
)

// The functions here post-process goldmark's HTML for our own docs. Raw HTML is off in goldmark,
// so the patterns below only ever see markup it wrote.

// Heading is one section of a page, for "On this page".
type Heading struct {
	ID   string
	HTML template.HTML // the heading's inline markup, such as code spans
}

var headingTag = regexp.MustCompile(`<h([23]) id="([^"]+)">(.*?)</h[23]>`)

// linkHeadings gives every h2 and h3 a link to itself and returns the h2s as an outline.
func linkHeadings(body string) (string, []Heading) {
	var outline []Heading
	body = headingTag.ReplaceAllStringFunc(body, func(tag string) string {
		m := headingTag.FindStringSubmatch(tag)
		level, id, inner := m[1], m[2], m[3]
		if level == "2" {
			outline = append(outline, Heading{ID: id, HTML: template.HTML(inner)}) // #nosec G203 -- goldmark output of our own docs
		}
		return `<h` + level + ` id="` + id + `">` + inner +
			`<a class="anchor" href="#` + id + `" aria-label="Link to this section"></a></h` + level + `>`
	})
	return body, outline
}

var calloutStart = regexp.MustCompile(`<blockquote>\n<p>\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\](?:</p>\n<p>|\n)`)

// callouts renders GitHub's alert syntax (a quote starting with [!NOTE], [!TIP] and so on) the
// way GitHub shows it, so a page reads the same in the repository and on the site.
func callouts(body string) string {
	return calloutStart.ReplaceAllStringFunc(body, func(open string) string {
		kind := calloutStart.FindStringSubmatch(open)[1]
		title := kind[:1] + strings.ToLower(kind[1:])
		return `<blockquote class="callout callout-` + strings.ToLower(kind) + `">` + "\n" +
			`<p class="callout-title">` + title + `</p>` + "\n<p>"
	})
}

var hashCommentBlock = regexp.MustCompile(`(?s)<pre><code class="language-(?:bash|sh|shell|console|yaml|yml|hcl|terraform|dockerfile|toml)">(.*?)</code></pre>`)

// dimComments wraps "#" comments in shell, YAML and HCL blocks in a span the stylesheet dims, so
// the commands stand out from the notes about them.
func dimComments(body string) string {
	return hashCommentBlock.ReplaceAllStringFunc(body, func(block string) string {
		start := strings.Index(block, ">") + 1         // end of <pre>
		start += strings.Index(block[start:], ">") + 1 // end of <code ...>
		end := strings.LastIndex(block, "</code></pre>")
		lines := strings.Split(block[start:end], "\n")
		for i, line := range lines {
			if at := commentStart(line); at >= 0 {
				lines[i] = line[:at] + `<span class="c">` + line[at:] + `</span>`
			}
		}
		return block[:start] + strings.Join(lines, "\n") + block[end:]
	})
}

// commentStart finds a "#" that starts a comment: outside quotes, at the start of the line or
// after a space. The line is HTML-escaped, so a double quote is &quot;.
func commentStart(line string) int {
	inSingle, inDouble := false, false
	for i := 0; i < len(line); i++ {
		switch {
		case strings.HasPrefix(line[i:], "&quot;"):
			if !inSingle {
				inDouble = !inDouble
			}
			i += len("&quot;") - 1
		case line[i] == '\'' && !inDouble:
			inSingle = !inSingle
		case line[i] == '#' && !inSingle && !inDouble && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t'):
			return i
		}
	}
	return -1
}

var (
	firstParagraph = regexp.MustCompile(`(?s)<p>(.*?)</p>`)
	tags           = regexp.MustCompile(`<[^>]+>`)
)

// summary is the page's first paragraph as plain text, for the description search engines and
// link previews show.
func summary(body string) string {
	m := firstParagraph.FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	text := strings.Join(strings.Fields(html.UnescapeString(tags.ReplaceAllString(m[1], ""))), " ")
	const limit = 200
	if len(text) > limit {
		if cut := strings.LastIndex(text[:limit], " "); cut > 0 {
			text = strings.TrimRight(text[:cut], ",;:") + "…"
		}
	}
	return text
}
