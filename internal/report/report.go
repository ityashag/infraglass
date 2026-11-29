// Package report builds static copies of the viewer: a single self-contained HTML file that
// carries its own data (for sharing a plan or a run, or keeping it as a CI artefact), the hosted
// demo page, and a Markdown summary for pull-request comments.
//
// The page code is the same as the live viewer's. In a static copy it reads the data embedded in
// the page (or a JSON file next to it) instead of calling the local server.
package report

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/ityashag/infraglass/internal/inventory"
	"github.com/ityashag/infraglass/internal/live"
)

// Static modes, shown in the page header.
const (
	ModeReport = "report"
	ModeDemo   = "demo"
)

// Info is what the page's /api/info call returns, for a static copy.
type Info struct {
	Version    string    `json:"version"`
	Label      string    `json:"label"`
	Reloadable bool      `json:"reloadable"`
	Live       bool      `json:"live"`
	Masked     bool      `json:"masked"`
	Static     string    `json:"static"`
	Generated  time.Time `json:"generated"`
}

// Payload is everything a static page shows.
type Payload struct {
	Info     Info                `json:"info"`
	Snapshot *inventory.Snapshot `json:"snapshot"`
	Runs     []*live.Run         `json:"runs,omitempty"`
	Frames   []live.Frame        `json:"frames,omitempty"`
	Gate     *GateResult         `json:"gate,omitempty"`
}

// The tags in index.html that a static copy rewrites. Tests check they are present, so a change
// to the page can't silently break exports.
const (
	cssTag     = `<link rel="stylesheet" href="assets/app.css">`
	scriptTag  = `<script src="assets/app.js"></script>`
	iconHref   = `assets/favicon.svg`
	charsetTag = `<meta charset="utf-8">`
)

// ErrPageChanged means index.html no longer has the tags a static copy rewrites.
var ErrPageChanged = errors.New("report: the viewer page is missing a tag the export rewrites")

// Standalone returns one HTML file with the page's CSS, script, icon and data inlined. It needs
// no server and no network, and its Content-Security-Policy allows only its own inline code
// (by hash), so the data it carries can't run as script.
func Standalone(assets fs.FS, p Payload) ([]byte, error) {
	page, css, js, icon, err := readAssets(assets)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(p) // escapes <, > and &, so the data can't close its script tag
	if err != nil {
		return nil, err
	}
	csp := fmt.Sprintf("default-src 'none'; style-src '%s'; script-src '%s'; img-src data:; base-uri 'none'; form-action 'none'",
		hash(css), hash(js))
	iconURI := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(icon)

	out := strings.Replace(page, charsetTag, charsetTag+"\n"+`<meta http-equiv="Content-Security-Policy" content="`+csp+`">`, 1)
	out = strings.Replace(out, cssTag, "<style>"+string(css)+"</style>", 1)
	out = strings.Replace(out, scriptTag,
		`<script id="infraglass-data" type="application/json">`+string(data)+"</script>\n<script>"+string(js)+"</script>", 1)
	out = strings.ReplaceAll(out, iconHref, iconURI)
	return []byte(out), nil
}

// Hosted returns the page for a static site: assets stay separate files under assets/, and the
// data is fetched from dataURL (relative to the page).
func Hosted(assets fs.FS, dataURL string) ([]byte, error) {
	page, _, _, _, err := readAssets(assets)
	if err != nil {
		return nil, err
	}
	csp := "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'none'"
	meta := `<meta http-equiv="Content-Security-Policy" content="` + csp + `">` + "\n" +
		`<meta name="infraglass-data" content="` + htmlAttr(dataURL) + `">`
	return []byte(strings.Replace(page, charsetTag, charsetTag+"\n"+meta, 1)), nil
}

func readAssets(assets fs.FS) (page string, css, js, icon []byte, err error) {
	read := func(name string) []byte {
		if err != nil {
			return nil
		}
		var b []byte
		b, err = fs.ReadFile(assets, name)
		return b
	}
	pageBytes := read("index.html")
	css, js, icon = read("app.css"), read("app.js"), read("favicon.svg")
	if err != nil {
		return "", nil, nil, nil, err
	}
	page = string(pageBytes)
	for _, tag := range []string{cssTag, scriptTag, iconHref, charsetTag} {
		if !strings.Contains(page, tag) {
			return "", nil, nil, nil, fmt.Errorf("%w: %s", ErrPageChanged, tag)
		}
	}
	// A literal "</script" inside the script would end the inline element early.
	if bytes.Contains(bytes.ToLower(js), []byte("</script")) {
		return "", nil, nil, nil, fmt.Errorf("%w: app.js contains </script", ErrPageChanged)
	}
	return page, css, js, icon, nil
}

func hash(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
}

func htmlAttr(s string) string {
	r := strings.NewReplacer(`&`, "&amp;", `"`, "&quot;", `<`, "&lt;", `>`, "&gt;")
	return r.Replace(s)
}
