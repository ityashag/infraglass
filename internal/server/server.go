// Package server serves the viewer page and its read-only JSON API.
//
// Security model: the server is meant for one person on their own machine. It listens on
// loopback by default, refuses any Host header it isn't serving (so a web page can't reach it
// through DNS rebinding), requires a random session token (so other local users and pages can't
// read it), answers only GET and HEAD, and sends a strict Content-Security-Policy. Nothing it
// does writes to Terraform, state or the cloud.
package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ityashag/infraglass/internal/inventory"
	"github.com/ityashag/infraglass/internal/live"
	"github.com/ityashag/infraglass/internal/source"
)

const (
	cookieName      = "infraglass_session"
	minReloadPeriod = 2 * time.Second
	heartbeat       = 20 * time.Second
)

// Config sets up a server.
type Config struct {
	Source  source.Source
	Watcher *live.Watcher // nil when no stream is followed
	Options inventory.Options
	Assets  fs.FS
	Version string
	Token   string   // generated when empty
	Hosts   []string // extra Host names to accept, besides loopback
	Logger  *slog.Logger
	// Static, when set, serves a page that plays its own data instead of the live viewer: the
	// demo, exactly as the hosted one runs. The page's data is at /data.json.
	Static *Static
}

// Static is a self-playing page and the data it loads.
type Static struct {
	Page []byte
	Data []byte
}

// Server is the HTTP handler and the snapshot cache behind it.
type Server struct {
	cfg     Config
	token   string
	mux     *http.ServeMux
	mu      sync.Mutex
	snap    *inventory.Snapshot
	loadErr string
	loaded  time.Time
	hosts   map[string]bool
}

// New builds a server. Call Load once before serving to fail fast on a bad source.
func New(cfg Config) (*Server, error) {
	if cfg.Source == nil || cfg.Assets == nil {
		return nil, errors.New("server: source and assets are required")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	token := cfg.Token
	if token == "" {
		var err error
		if token, err = NewToken(); err != nil {
			return nil, err
		}
	}
	s := &Server{cfg: cfg, token: token, mux: http.NewServeMux(), hosts: map[string]bool{}}
	for _, h := range cfg.Hosts {
		s.hosts[strings.ToLower(h)] = true
	}
	s.routes()
	return s, nil
}

// NewToken returns a random token of 48 hex digits (192 bits). Letters and digits only: chat
// apps, Markdown and some terminals drop a trailing "_" or "-" when they turn a URL into a link,
// which would break the link the viewer prints.
func NewToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Token is the session token the first page load must carry.
func (s *Server) Token() string { return s.token }

// Load reads the source now.
func (s *Server) Load(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked(ctx)
}

func (s *Server) loadLocked(ctx context.Context) error {
	snap, err := s.cfg.Source.Load(ctx, s.cfg.Options)
	s.loaded = time.Now()
	if err != nil {
		s.loadErr = err.Error()
		s.cfg.Logger.Warn("loading the snapshot failed", "error", err)
		return err
	}
	s.snap, s.loadErr = snap, ""
	s.cfg.Logger.Info("snapshot loaded", "source", snap.Source, "resources", len(snap.Resources), "edges", len(snap.Edges))
	return nil
}

// Reload reads the source again unless it was read in the last two seconds.
func (s *Server) Reload(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.Source.Reloadable() && time.Since(s.loaded) >= minReloadPeriod {
		_ = s.loadLocked(ctx)
	}
}

func (s *Server) current() (*inventory.Snapshot, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snap, s.loadErr
}

func (s *Server) routes() {
	s.mux.HandleFunc("/{$}", s.handleIndex)
	s.mux.Handle("/assets/", http.StripPrefix("/assets/", http.FileServerFS(s.cfg.Assets)))
	s.mux.HandleFunc("/data.json", s.handleStaticData)
	s.mux.HandleFunc("/api/info", s.handleInfo)
	s.mux.HandleFunc("/api/snapshot", s.handleSnapshot)
	s.mux.HandleFunc("/api/runs", s.handleRuns)
	s.mux.HandleFunc("/api/runs/{id}", s.handleRun)
	s.mux.HandleFunc("/api/events", s.handleEvents)
	s.mux.HandleFunc("/console", s.handleConsole)
	s.mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
}

// ServeHTTP applies the security checks, then routes.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; font-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")

	if !s.allowedHost(r.Host) {
		http.Error(w, "unknown host", http.StatusMisdirectedRequest)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.Set("Allow", "GET, HEAD")
		http.Error(w, "read-only", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path == "/healthz" {
		s.mux.ServeHTTP(w, r)
		return
	}
	switch s.authorise(w, r) {
	case authOK:
	case authRedirected:
		return
	case authDenied:
		http.Error(w, "open the link infraglass printed when it started (it carries the session token)", http.StatusUnauthorized)
		return
	}
	s.mux.ServeHTTP(w, r)
}

// allowedHost accepts loopback names on any port, plus configured hosts.
func (s *Server) allowedHost(host string) bool {
	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	}
	name = strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(name, "["), "]"))
	switch name {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return s.hosts[name] || s.hosts[strings.ToLower(host)]
}

type authResult int

const (
	authDenied authResult = iota
	authOK
	authRedirected
)

// authorise checks the session cookie, or a token in the query (the link printed at start),
// which it swaps for an HttpOnly cookie and strips from the URL with a redirect.
func (s *Server) authorise(w http.ResponseWriter, r *http.Request) authResult {
	if c, err := r.Cookie(cookieName); err == nil && s.tokenMatches(c.Value) {
		return authOK
	}
	// The token is accepted in the query only on the page itself, and only once: it is swapped
	// for a cookie and the URL is redirected without it, so it doesn't stay in the address bar.
	q := r.URL.Query().Get("token")
	if r.URL.Path != "/" || q == "" || !s.tokenMatches(q) {
		return authDenied
	}
	// security: Secure is set only over TLS. The default listener is plain HTTP on loopback,
	// where a Secure cookie would be dropped by some browsers; HttpOnly and SameSite=Strict
	// still keep the cookie away from scripts and other sites. Remote use belongs behind TLS.
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- see the comment above
		Name: cookieName, Value: s.token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: r.TLS != nil,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
	return authRedirected
}

func (s *Server) tokenMatches(v string) bool {
	return subtle.ConstantTimeCompare([]byte(v), []byte(s.token)) == 1
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Static != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(s.cfg.Static.Page)
		return
	}
	data, err := fs.ReadFile(s.cfg.Assets, "index.html")
	if err != nil {
		http.Error(w, "page missing from this build", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *Server) handleStaticData(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Static == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(s.cfg.Static.Data)
}

type info struct {
	Version    string `json:"version"`
	Label      string `json:"label"`
	Reloadable bool   `json:"reloadable"`
	Live       bool   `json:"live"`
	LivePath   string `json:"live_path,omitempty"`
	LiveError  string `json:"live_error,omitempty"`
	Masked     bool   `json:"masked"`
}

func (s *Server) handleInfo(w http.ResponseWriter, _ *http.Request) {
	out := info{
		Version:    s.cfg.Version,
		Label:      s.cfg.Source.Label(),
		Reloadable: s.cfg.Source.Reloadable(),
		Live:       s.cfg.Watcher != nil,
		Masked:     !s.cfg.Options.ShowAccountIDs,
	}
	if s.cfg.Watcher != nil {
		out.LivePath = s.cfg.Watcher.Path()
		out.LiveError = s.cfg.Watcher.Err()
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("reload") == "1" {
		s.Reload(r.Context())
	}
	snap, loadErr := s.current()
	if snap == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": loadErr})
		return
	}
	type response struct {
		*inventory.Snapshot
		Error string `json:"error,omitempty"`
	}
	writeJSON(w, http.StatusOK, response{Snapshot: snap, Error: loadErr})
}

type runSummary struct {
	ID        string              `json:"id"`
	File      string              `json:"file,omitempty"`
	Status    string              `json:"status"`
	Operation string              `json:"operation,omitempty"`
	Started   *time.Time          `json:"started,omitempty"`
	Updated   *time.Time          `json:"updated,omitempty"`
	Summary   *live.ChangeSummary `json:"summary,omitempty"`
	Progress  map[string]int      `json:"progress"`
}

func (s *Server) handleRuns(w http.ResponseWriter, _ *http.Request) {
	if s.cfg.Watcher == nil {
		writeJSON(w, http.StatusOK, map[string]any{"runs": []runSummary{}, "version": 0})
		return
	}
	runs, version := s.cfg.Watcher.Runs()
	out := make([]runSummary, len(runs))
	for i, r := range runs {
		out[i] = runSummary{ID: r.ID, File: r.File, Status: r.Status, Operation: r.Operation, Started: r.Started, Updated: r.Updated, Summary: r.Summary, Progress: r.Progress()}
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": out, "version": version})
}

func (s *Server) handleRun(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Watcher == nil {
		http.NotFound(w, r)
		return
	}
	id := r.PathValue("id")
	var run *live.Run
	if id == "latest" {
		run = s.cfg.Watcher.Latest()
	} else {
		run = s.cfg.Watcher.RunByID(id)
	}
	if run == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such run"})
		return
	}
	writeJSON(w, http.StatusOK, run)
}

// handleEvents streams a "runs" event whenever the watched stream changes, so the page fetches
// only when there is something new. It sends a comment every 20 seconds to keep proxies open.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	// The server's write timeout would cut this long-lived stream; lift it for this response.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "retry: 2000\n\n")
	flusher.Flush()

	tick := time.NewTicker(heartbeat)
	defer tick.Stop()
	sent := false
	var lastSent uint64
	for {
		var changed <-chan struct{}
		if s.cfg.Watcher != nil {
			ch, version := s.cfg.Watcher.Changed()
			changed = ch
			if !sent || version != lastSent {
				fmt.Fprintf(w, "event: runs\ndata: %d\n\n", version)
				flusher.Flush()
				sent, lastSent = true, version
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			fmt.Fprint(w, ": keep-alive\n\n")
			flusher.Flush()
		case <-changed:
			// Coalesce bursts: Terraform can write many lines at once.
			select {
			case <-r.Context().Done():
				return
			case <-time.After(150 * time.Millisecond):
			}
		}
	}
}

// handleConsole redirects to the AWS console for a resource, so the page never needs to hold
// the unmasked ARN.
func (s *Server) handleConsole(w http.ResponseWriter, r *http.Request) {
	snap, _ := s.current()
	addr := r.URL.Query().Get("address")
	if snap == nil || addr == "" {
		http.NotFound(w, r)
		return
	}
	target := snap.ConsoleURL(addr)
	// Only ever redirect to the AWS console, whatever a state file contains.
	if !strings.HasPrefix(target, inventory.ConsolePrefix) {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, target, http.StatusFound) // #nosec G710 -- target is checked against the fixed console prefix above
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(v)
}

// URL is the link to print and open: it carries the token once.
func URL(addr net.Addr, token string) string {
	host := "127.0.0.1"
	port := 0
	if tcp, ok := addr.(*net.TCPAddr); ok {
		port = tcp.Port
		if !tcp.IP.IsUnspecified() && !tcp.IP.IsLoopback() {
			host = tcp.IP.String()
		}
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port)) + "/?token=" + token
}
