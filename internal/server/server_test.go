package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ityashag/infraglass/internal/inventory"
	"github.com/ityashag/infraglass/internal/live"
	"github.com/ityashag/infraglass/internal/source"
	"github.com/ityashag/infraglass/web"
)

const testToken = "test-token-0123456789"

func fixture(name string) string {
	return filepath.Join("..", "..", "testdata", "fixtures", name)
}

func newServer(t *testing.T, w *live.Watcher) *Server {
	t.Helper()
	s, err := New(Config{
		Source:  source.File{Path: fixture("state.json")},
		Watcher: w,
		Assets:  web.Assets(),
		Version: "test",
		Token:   testToken,
		Hosts:   []string{"viewer.example.test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s
}

func request(t *testing.T, s *Server, method, target string, cookie bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), method, target, nil)
	req.Host = "127.0.0.1:7788"
	if cookie {
		req.AddCookie(&http.Cookie{Name: cookieName, Value: testToken})
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestTokenLinkSetsCookieAndStripsToken(t *testing.T) {
	s := newServer(t, nil)
	rec := request(t, s, http.MethodGet, "/?token="+testToken, false)

	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("status = %d, location = %q", rec.Code, rec.Header().Get("Location"))
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Value != testToken || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie = %+v", cookies)
	}
}

func TestRequestsWithoutTheTokenAreRefused(t *testing.T) {
	s := newServer(t, nil)
	for _, target := range []string{"/", "/api/snapshot", "/api/info", "/assets/app.js", "/?token=wrong", "/api/snapshot?token=" + testToken} {
		if rec := request(t, s, http.MethodGet, target, false); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without a session = %d, want 401", target, rec.Code)
		}
	}
	if rec := request(t, s, http.MethodGet, "/healthz", false); rec.Code != http.StatusOK {
		t.Errorf("/healthz = %d, want 200", rec.Code)
	}
}

func TestUnknownHostsAreRefused(t *testing.T) {
	s := newServer(t, nil)
	for host, want := range map[string]int{
		"127.0.0.1:7788":          http.StatusOK,
		"localhost:9999":          http.StatusOK,
		"[::1]:7788":              http.StatusOK,
		"viewer.example.test":     http.StatusOK,
		"evil.example.com":        http.StatusMisdirectedRequest,
		"127.0.0.1.evil.com:7788": http.StatusMisdirectedRequest,
		"localhost.evil.com":      http.StatusMisdirectedRequest,
		"":                        http.StatusMisdirectedRequest,
	} {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/info", nil)
		req.Host = host
		req.AddCookie(&http.Cookie{Name: cookieName, Value: testToken})
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("Host %q = %d, want %d", host, rec.Code, want)
		}
	}
}

func TestOnlyReadMethodsAreAllowed(t *testing.T) {
	s := newServer(t, nil)
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions} {
		rec := request(t, s, m, "/api/snapshot", true)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s = %d, want 405", m, rec.Code)
		}
	}
}

func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	s := newServer(t, nil)
	for _, target := range []string{"/", "/api/snapshot", "/assets/app.js", "/nope"} {
		rec := request(t, s, http.MethodGet, target, true)
		h := rec.Header()
		csp := h.Get("Content-Security-Policy")
		if !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe") {
			t.Errorf("%s CSP = %q", target, csp)
		}
		if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "DENY" || h.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s headers = %v", target, h)
		}
	}
}

func TestSnapshotAPIServesMaskedData(t *testing.T) {
	s := newServer(t, nil)
	rec := request(t, s, http.MethodGet, "/api/snapshot", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("snapshot may be cached")
	}
	var snap inventory.Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Resources) != 7 {
		t.Errorf("resources = %d", len(snap.Resources))
	}
	body := rec.Body.String()
	if strings.Contains(body, "123456789012") || strings.Contains(body, "not-a-real-password") {
		t.Errorf("snapshot leaks an account ID or a sensitive value")
	}
}

func TestConsoleRedirectsOnlyToAWS(t *testing.T) {
	s := newServer(t, nil)
	rec := request(t, s, http.MethodGet, "/console?address=terraform_data.role", true)
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), inventory.ConsolePrefix) {
		t.Fatalf("status = %d, location = %q", rec.Code, rec.Header().Get("Location"))
	}
	for _, target := range []string{"/console?address=nope", "/console", "/console?address=terraform_data.network"} {
		if rec := request(t, s, http.MethodGet, target, true); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", target, rec.Code)
		}
	}
}

func TestIndexAndAssets(t *testing.T) {
	s := newServer(t, nil)
	rec := request(t, s, http.MethodGet, "/", true)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "assets/app.js") {
		t.Fatalf("index = %d", rec.Code)
	}
	if rec := request(t, s, http.MethodGet, "/assets/app.js", true); rec.Code != http.StatusOK {
		t.Errorf("app.js = %d", rec.Code)
	}
	if rec := request(t, s, http.MethodGet, "/assets/../embed.go", true); rec.Code == http.StatusOK {
		t.Errorf("path traversal served a file")
	}
}

func TestRunsAPIAndEvents(t *testing.T) {
	dir := t.TempDir()
	data, err := os.ReadFile(fixture("apply_create.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "2026-01-01T00-00-00.000Z.jsonl"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	w := live.NewWatcher(dir, time.Millisecond, nil)
	w.Poll()
	s := newServer(t, w)

	rec := request(t, s, http.MethodGet, "/api/runs", true)
	var runs struct {
		Runs []runSummary `json:"runs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &runs); err != nil || len(runs.Runs) != 1 {
		t.Fatalf("runs = %s (%v)", rec.Body, err)
	}
	if runs.Runs[0].Status != live.StatusSucceeded || runs.Runs[0].Progress[live.PhaseComplete] != 7 {
		t.Errorf("run summary = %+v", runs.Runs[0])
	}
	if rec := request(t, s, http.MethodGet, "/api/runs/latest", true); rec.Code != http.StatusOK {
		t.Errorf("latest = %d", rec.Code)
	}
	if rec := request(t, s, http.MethodGet, "/api/runs/missing", true); rec.Code != http.StatusNotFound {
		t.Errorf("missing run = %d", rec.Code)
	}

	// The event stream sends the current version straight away.
	srv := httptest.NewServer(s)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/events", nil)
	req.Host = "127.0.0.1"
	req.AddCookie(&http.Cookie{Name: cookieName, Value: testToken})
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type = %q", ct)
	}
	sc := bufio.NewScanner(resp.Body)
	found := false
	for sc.Scan() {
		if sc.Text() == "event: runs" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("no runs event")
	}
}

func TestReloadIsRateLimited(t *testing.T) {
	s := newServer(t, nil)
	first := s.loaded
	s.Reload(context.Background())
	if !s.loaded.Equal(first) {
		t.Errorf("reloaded within the minimum period")
	}
}

func TestURLUsesLoopbackForUnspecifiedAddress(t *testing.T) {
	s := newServer(t, nil)
	srv := httptest.NewServer(s)
	defer srv.Close()
	u := URL(srv.Listener.Addr(), "tok")
	if !strings.HasPrefix(u, "http://127.0.0.1:") || !strings.HasSuffix(u, "/?token=tok") {
		t.Errorf("URL = %q", u)
	}
}

func TestStaticDemoServesItsPageAndDataOnlyWithTheToken(t *testing.T) {
	s := newServer(t, nil)
	if rec := request(t, s, http.MethodGet, "/data.json", true); rec.Code != http.StatusNotFound {
		t.Errorf("/data.json without a static page = %d, want 404", rec.Code)
	}
	s.cfg.Static = &Static{Page: []byte("<!doctype html><title>demo page</title>"), Data: []byte(`{"frames":[]}`)}
	if rec := request(t, s, http.MethodGet, "/", true); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "demo page") {
		t.Errorf("/ = %d %q, want the static page", rec.Code, rec.Body.String())
	}
	if rec := request(t, s, http.MethodGet, "/data.json", true); rec.Code != http.StatusOK || rec.Body.String() != `{"frames":[]}` {
		t.Errorf("/data.json = %d %q", rec.Code, rec.Body.String())
	}
	if rec := request(t, s, http.MethodGet, "/data.json", false); rec.Code == http.StatusOK {
		t.Errorf("/data.json was served without the session token")
	}
}

func TestTokensAreOnlyLettersAndDigits(t *testing.T) {
	for range 200 {
		tok, err := NewToken()
		if err != nil {
			t.Fatal(err)
		}
		if len(tok) != 48 || strings.Trim(tok, "0123456789abcdef") != "" {
			t.Fatalf("token %q isn't 48 hex digits; a trailing _ or - gets dropped from pasted links", tok)
		}
	}
}
