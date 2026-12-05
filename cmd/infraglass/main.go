// Command infraglass shows what Terraform built, as one live picture: every resource, how they
// link, who can access what, and each apply as it happens. It is read-only and works with any
// Terraform 1.x project, because it reads only Terraform's documented JSON output.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ityashag/infraglass/internal/demo"
	"github.com/ityashag/infraglass/internal/inventory"
	"github.com/ityashag/infraglass/internal/live"
	"github.com/ityashag/infraglass/internal/record"
	"github.com/ityashag/infraglass/internal/report"
	"github.com/ityashag/infraglass/internal/server"
	"github.com/ityashag/infraglass/internal/source"
	"github.com/ityashag/infraglass/web"
)

// Set at build time with -ldflags "-X main.version=...".
var (
	version = "dev"
	commit  = ""
)

const usage = `Infraglass shows what Terraform built, as one live picture.

Usage:
  infraglass serve [flags]     open the viewer for a Terraform directory, state or plan
  infraglass record [file]     save a "terraform apply -json" stream while printing it
  infraglass demo              open the viewer on a built-in sample (no Terraform needed)
  infraglass export [flags]    write a shareable HTML report, a Markdown summary or JSON
  infraglass check [flags]     CI gate: write reports, exit 3 when --fail-on gates trip
  infraglass compare A B       what differs between two states or plans (saved JSON)
  infraglass healthcheck       check that a running viewer answers (for containers)
  infraglass version           print the version

Examples:
  infraglass serve                                  # current directory, live runs from .infraglass/runs
  infraglass serve --dir infra --plan-file tfplan   # what a saved plan will do
  terraform show -json > state.json && infraglass serve --state state.json
  terraform apply -json tfplan | infraglass record  # watch it build in the open viewer
  infraglass export --dir infra --plan-file tfplan --format markdown > plan.md
  infraglass check --plan-file tfplan --fail-on stateful-change,failed-check --json report.json

Flags for serve and demo can also come from INFRAGLASS_* environment variables, such as
INFRAGLASS_ADDR, INFRAGLASS_PORT and INFRAGLASS_ALLOW_REMOTE (the container image sets them).

Run "infraglass <command> -h" for a command's flags.
`

// Exit statuses are part of the CI contract: 0 success, 1 error, 2 usage error, 3 a check's
// gates failed.
func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, errGateFailed) {
			os.Exit(3)
		}
		if _, ok := errors.AsType[usageError](err); ok {
			fmt.Fprintln(os.Stderr, "infraglass:", err)
			os.Exit(2)
		}
		fmt.Fprintln(os.Stderr, "infraglass:", err)
		os.Exit(1)
	}
}

type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(stdout, usage)
		return nil
	}
	switch args[0] {
	case "serve":
		return serve(args[1:], stderr)
	case "record":
		return recordCmd(args[1:], stdin, stdout, stderr)
	case "demo":
		return demoCmd(args[1:], stderr)
	case "export":
		return exportCmd(args[1:], stdout, stderr)
	case "check":
		return checkCmd(args[1:], stdout, stderr)
	case "compare":
		return compareCmd(args[1:], stdout, stderr)
	case "healthcheck":
		return healthcheckCmd(args[1:], stderr)
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, versionString())
		return nil
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return nil
	default:
		return usageError{fmt.Sprintf("unknown command %q (try \"infraglass help\")", args[0])}
	}
}

// moduleVersion is the version `go install module@vX.Y.Z` records in the binary, used when the
// release build's -ldflags didn't set one.
func moduleVersion() string {
	if version != "dev" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && strings.HasPrefix(info.Main.Version, "v") {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	return version
}

func versionString() string {
	v := "infraglass " + moduleVersion()
	if commit != "" {
		v += " (" + commit + ")"
	}
	return v + " " + runtime.GOOS + "/" + runtime.GOARCH
}

type serveFlags struct {
	dir, state, plan, planFile, follow, terraform, addr string
	port                                                int
	noLive, noOpen, showAccounts, allowRemote, quiet    bool
	hosts                                               stringList
	static                                              *server.Static // demo only
}

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

// lookupEnv reads the environment; tests replace it.
var lookupEnv = os.LookupEnv

// envFlags can also be set as INFRAGLASS_<NAME> environment variables, so a container image can
// default to listening on all interfaces. A flag on the command line always wins.
var envFlags = []string{"addr", "port", "no-open", "allow-remote", "show-account-ids", "quiet"}

func envName(flagName string) string {
	return "INFRAGLASS_" + strings.ToUpper(strings.ReplaceAll(flagName, "-", "_"))
}

// parseFlags parses args, then fills unset flags from the environment. It reports done when
// the person only asked for help.
// usageLine makes -h start with how to call the command, then list its flags.
func usageLine(fs *flag.FlagSet, stderr io.Writer, line string) {
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: "+line)
		fs.PrintDefaults()
	}
}

func parseFlags(fs *flag.FlagSet, args []string) (done bool, err error) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return true, nil
		}
		return false, usageError{err.Error()}
	}
	if fs.NArg() > 0 {
		return false, usageError{fmt.Sprintf("unexpected argument %q", fs.Arg(0))}
	}
	set := map[string]bool{}
	fs.Visit(func(fl *flag.Flag) { set[fl.Name] = true })
	for _, name := range envFlags {
		if set[name] || fs.Lookup(name) == nil {
			continue
		}
		if v, ok := lookupEnv(envName(name)); ok && v != "" {
			if err := fs.Set(name, v); err != nil {
				return false, usageError{fmt.Sprintf("%s=%q: %v", envName(name), v, err)}
			}
		}
	}
	return false, nil
}

// addServerFlags defines the flags every command that starts the viewer shares.
func addServerFlags(fs *flag.FlagSet, f *serveFlags) {
	fs.StringVar(&f.addr, "addr", "127.0.0.1", "address to listen on")
	fs.IntVar(&f.port, "port", 7788, "port to listen on (0 picks a free one)")
	fs.BoolVar(&f.noOpen, "no-open", false, "don't open a browser")
	fs.BoolVar(&f.allowRemote, "allow-remote", false, "allow listening on a non-loopback address (anyone with the link can read your infrastructure)")
	fs.Var(&f.hosts, "allow-host", "an extra `host` name to accept in the Host header, such as one behind your own proxy (repeatable)")
	fs.BoolVar(&f.quiet, "quiet", false, "log only warnings and errors")
}

// addSourceFlags defines the flags that choose what to read.
func addSourceFlags(fs *flag.FlagSet, f *serveFlags) {
	// A word in backticks is the argument name -h prints (-state file), so commands stay unquoted.
	fs.StringVar(&f.dir, "dir", ".", "Terraform working `directory` (already initialized); runs terraform show -json there")
	fs.StringVar(&f.state, "state", "", "a `file` written by terraform show -json (state)")
	fs.StringVar(&f.plan, "plan", "", "a `file` written by terraform show -json <planfile> (plan)")
	fs.StringVar(&f.planFile, "plan-file", "", "a saved plan `file` in --dir to show instead of the state")
	fs.StringVar(&f.terraform, "terraform", "", "the terraform or tofu `binary` (default: found on PATH)")
	fs.BoolVar(&f.showAccounts, "show-account-ids", false, "show AWS account IDs instead of masking them")
}

func sourceFrom(f serveFlags) (source.Source, error) {
	if (f.state != "" && f.plan != "") || ((f.state != "" || f.plan != "") && f.planFile != "") {
		return nil, usageError{"use one of --state, --plan or --dir [--plan-file]"}
	}
	switch {
	case f.state != "":
		return source.File{Path: f.state}, nil
	case f.plan != "":
		return source.File{Path: f.plan}, nil
	default:
		return source.Dir{Path: f.dir, Binary: f.terraform, PlanFile: f.planFile}, nil
	}
}

func serve(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	usageLine(fs, stderr, "infraglass serve [flags]")
	var f serveFlags
	addSourceFlags(fs, &f)
	addServerFlags(fs, &f)
	fs.StringVar(&f.follow, "follow", "", "watch this `path` for live runs: a stream file or runs directory (default <dir>/.infraglass/runs)")
	fs.BoolVar(&f.noLive, "no-live", false, "don't watch for live runs")
	if done, err := parseFlags(fs, args); done || err != nil {
		return err
	}
	src, err := sourceFrom(f)
	if err != nil {
		return err
	}
	followPath := ""
	if !f.noLive {
		followPath = f.follow
		if followPath == "" {
			followPath = filepath.Join(f.dir, record.DefaultDir)
		}
	}
	return startServer(src, followPath, f, stderr)
}

func demoCmd(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("demo", flag.ContinueOnError)
	fs.SetOutput(stderr)
	usageLine(fs, stderr, "infraglass demo [flags]")
	var f serveFlags
	speed := fs.Float64("speed", 1, "replay speed (2 is twice as fast)")
	addServerFlags(fs, &f)
	if done, err := parseFlags(fs, args); done || err != nil {
		return err
	}
	// The same page and data as the hosted demo: the browser plays the recorded apply from the
	// moment the page loads, so every refresh watches it from the start.
	payload, err := demo.Payload(moduleVersion(), time.Now(), *speed)
	if err != nil {
		return err
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	page, err := report.Hosted(web.Assets(), "data.json")
	if err != nil {
		return err
	}
	f.static = &server.Static{Page: page, Data: data}
	return startServer(demo.Source{}, "", f, stderr)
}

// exportFlags are the flags export and check share.
type exportFlags struct {
	src           serveFlags
	runs          stringList
	includeOutput bool
}

func addExportFlags(fs *flag.FlagSet, e *exportFlags) {
	addSourceFlags(fs, &e.src)
	fs.Var(&e.runs, "run", "include the run at this `path`: a recorded stream (.jsonl) or runs directory (repeatable)")
	fs.BoolVar(&e.includeOutput, "include-run-output", false, "keep provisioner output and diagnostic messages from --run (they can contain anything a script printed)")
}

// buildPayload loads the source and any runs into what reports are made from.
func buildPayload(e exportFlags) (report.Payload, error) {
	src, err := sourceFrom(e.src)
	if err != nil {
		return report.Payload{}, err
	}
	opts := inventory.Options{ShowAccountIDs: e.src.showAccounts}
	mask := inventory.MaskAccountID
	if e.src.showAccounts {
		mask = nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	snap, err := src.Load(ctx, opts)
	if err != nil {
		return report.Payload{}, fmt.Errorf("loading %s: %w", src.Label(), err)
	}
	payload := report.Payload{
		Info: report.Info{
			Version: moduleVersion(), Label: src.Label(), Masked: !e.src.showAccounts,
			Static: report.ModeReport, Generated: time.Now().UTC().Truncate(time.Second),
		},
		Snapshot: snap,
	}
	for _, path := range e.runs {
		if _, err := os.Stat(path); err != nil {
			return report.Payload{}, fmt.Errorf("--run: %w", err)
		}
		w := live.NewWatcher(path, 0, mask)
		w.Poll()
		found, _ := w.Runs()
		for _, r := range found {
			// Provisioner output and diagnostic messages can quote anything a script printed, so a
			// shared report leaves them out unless asked.
			if !e.includeOutput {
				r = r.Redacted()
			}
			payload.Runs = append(payload.Runs, r)
		}
	}
	payload.Info.Live = len(payload.Runs) > 0
	return payload, nil
}

// render produces one report format.
func render(p report.Payload, format string) ([]byte, error) {
	switch format {
	case "html":
		return report.Standalone(web.Assets(), p)
	case "markdown", "md":
		return []byte(report.Markdown(p)), nil
	case "json":
		data, err := json.MarshalIndent(report.BuildJSON(p), "", "  ")
		return append(data, '\n'), err
	}
	return nil, usageError{fmt.Sprintf("--format %q: use html, markdown or json", format)}
}

// writeOutput writes data to path, or to stdout for "-".
func writeOutput(path string, data []byte, stdout io.Writer) error {
	if path == "-" {
		_, err := stdout.Write(data)
		return err
	}
	// The report holds infrastructure details: readable by its owner only until they share it.
	return writePrivate(path, data)
}

// exportCmd writes a static copy of the viewer (one HTML file), a Markdown summary or the JSON
// report.
func exportCmd(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	fs.SetOutput(stderr)
	usageLine(fs, stderr, "infraglass export [flags]")
	var e exportFlags
	addExportFlags(fs, &e)
	format := fs.String("format", "html", "html (a self-contained page), markdown (a pull-request summary) or json (the infraglass.report/v1 contract)")
	out := fs.String("o", "", "output `file`, or - for stdout (default infraglass-report.html for html, stdout otherwise)")
	if done, err := parseFlags(fs, args); done || err != nil {
		return err
	}
	switch *format {
	case "html", "markdown", "md", "json":
	default:
		return usageError{fmt.Sprintf("--format %q: use html, markdown or json", *format)}
	}
	payload, err := buildPayload(e)
	if err != nil {
		return err
	}
	data, err := render(payload, *format)
	if err != nil {
		return err
	}
	target := *out
	if target == "" {
		target = "-"
		if *format == "html" {
			target = "infraglass-report.html"
		}
	}
	if err := writeOutput(target, data, stdout); err != nil {
		return err
	}
	if target != "-" {
		fmt.Fprintf(stderr, "infraglass: wrote %s (%d resources", target, len(payload.Snapshot.Resources))
		if n := len(payload.Runs); n > 0 {
			fmt.Fprintf(stderr, ", %d runs", n)
		}
		fmt.Fprintln(stderr, ")")
	}
	return nil
}

// compareCmd prints what differs between two saved states or plans.
func compareCmd(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	fs.SetOutput(stderr)
	format := fs.String("format", "text", "text, markdown or json")
	showAccounts := fs.Bool("show-account-ids", false, "show AWS account IDs instead of masking them")
	usageLine(fs, stderr, "infraglass compare [flags] BASE.json HEAD.json  (each from terraform show -json)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return usageError{err.Error()}
	}
	if fs.NArg() != 2 {
		return usageError{"compare takes two files: BASE.json HEAD.json"}
	}
	opts := inventory.Options{ShowAccountIDs: *showAccounts}
	var snaps [2]*inventory.Snapshot
	for i, path := range fs.Args() {
		snap, err := source.File{Path: path}.Load(context.Background(), opts)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		snaps[i] = snap
	}
	d := inventory.Diff(snaps[0], snaps[1])
	switch *format {
	case "json":
		data, err := json.MarshalIndent(map[string]any{"schema": "infraglass.compare/v1", "base": fs.Arg(0), "head": fs.Arg(1), "diff": d}, "", "  ")
		if err != nil {
			return err
		}
		_, err = stdout.Write(append(data, '\n'))
		return err
	case "markdown", "md":
		_, err := io.WriteString(stdout, report.CompareMarkdown(fs.Arg(0), fs.Arg(1), d))
		return err
	case "text":
		fmt.Fprintf(stdout, "%s → %s: %d added, %d removed, %d changed, %d unchanged\n", fs.Arg(0), fs.Arg(1), len(d.Added), len(d.Removed), len(d.Changed), d.Same)
		for _, a := range d.Added {
			fmt.Fprintf(stdout, "  + %s\n", a)
		}
		for _, a := range d.Removed {
			fmt.Fprintf(stdout, "  - %s\n", a)
		}
		for _, c := range d.Changed {
			paths := make([]string, 0, len(c.Changes))
			for _, ch := range c.Changes {
				paths = append(paths, ch.Path)
			}
			fmt.Fprintf(stdout, "  ~ %s: %s\n", c.Address, strings.Join(paths, ", "))
		}
		return nil
	}
	return usageError{fmt.Sprintf("--format %q: use text, markdown or json", *format)}
}

// errGateFailed makes check exit with status 3.
var errGateFailed = errors.New("gates failed")

// checkCmd is the CI entry point: it writes the requested reports, prints a short summary and
// fails (exit status 3) when a --fail-on gate trips.
func checkCmd(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	usageLine(fs, stderr, "infraglass check [flags]")
	var e exportFlags
	addExportFlags(fs, &e)
	failOn := fs.String("fail-on", "", "comma-separated `gates` that fail the check (exit 3): "+strings.Join(report.GateNames(), ", "))
	jsonOut := fs.String("json", "", "write the infraglass.report/v1 JSON to this `file`")
	mdOut := fs.String("markdown", "", "write the Markdown summary to this `file`")
	htmlOut := fs.String("html", "", "write the self-contained HTML report to this `file`")
	if done, err := parseFlags(fs, args); done || err != nil {
		return err
	}
	gates, err := report.ParseGates(*failOn)
	if err != nil {
		return usageError{"--fail-on: " + err.Error()}
	}
	payload, err := buildPayload(e)
	if err != nil {
		return err
	}
	result := report.Evaluate(payload, gates)
	payload.Gate = &result
	for _, o := range []struct{ path, format string }{{*jsonOut, "json"}, {*mdOut, "markdown"}, {*htmlOut, "html"}} {
		if o.path == "" {
			continue
		}
		data, err := render(payload, o.format)
		if err != nil {
			return err
		}
		if err := writeOutput(o.path, data, stdout); err != nil {
			return err
		}
	}
	printCheckSummary(stdout, payload, result)
	if !result.Passed {
		return errGateFailed
	}
	return nil
}

func printCheckSummary(w io.Writer, p report.Payload, g report.GateResult) {
	s := p.Snapshot
	fmt.Fprintf(w, "infraglass: %s %s, %d resources", s.Source, s.Label, s.Summary.Resources)
	if s.Source == inventory.SourcePlan {
		a := s.Summary.Actions
		fmt.Fprintf(w, ", +%d ~%d ±%d −%d", a["create"], a["update"], a["replace"], a["delete"])
	}
	fmt.Fprintf(w, "\n  risks: %d high, %d medium, %d low · findings: %d high · drift: %d · failed checks: %d\n",
		s.Summary.Risks["high"], s.Summary.Risks["medium"], s.Summary.Risks["low"], s.Summary.Findings["high"],
		s.Summary.Drifted, s.Summary.Checks["fail"]+s.Summary.Checks["error"])
	if len(g.FailOn) == 0 {
		return
	}
	if g.Passed {
		fmt.Fprintf(w, "  gates passed: %s\n", strings.Join(g.FailOn, ", "))
		return
	}
	fmt.Fprintf(w, "  gates FAILED: %s (checked: %s)\n", strings.Join(g.Failed, ", "), strings.Join(g.FailOn, ", "))
	for _, r := range g.Reasons {
		fmt.Fprintf(w, "    - %s\n", r)
	}
}

// writePrivate replaces path with data, readable by its owner only. It writes a new file and
// renames it into place, so an existing file's wider permissions are never kept.
func writePrivate(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp") // created with mode 0600
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	if err := tmp.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// healthcheckCmd checks that a viewer on this machine answers, for a container HEALTHCHECK.
func healthcheckCmd(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	usageLine(fs, stderr, "infraglass healthcheck [-port n]")
	port := fs.Int("port", 7788, "port the viewer listens on")
	if done, err := parseFlags(fs, args); done || err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	url := "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)) + "/healthz"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("not healthy: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("not healthy: %s", resp.Status)
	}
	return nil
}

func startServer(src source.Source, followPath string, f serveFlags, stderr io.Writer) error {
	level := slog.LevelInfo
	if f.quiet {
		level = slog.LevelWarn
	}
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: level}))

	ip := net.ParseIP(f.addr)
	if f.addr == "localhost" {
		ip = net.IPv4(127, 0, 0, 1)
	}
	if ip == nil {
		return usageError{fmt.Sprintf("--addr %q is not an IP address", f.addr)}
	}
	if !ip.IsLoopback() && !f.allowRemote {
		return usageError{"--addr is not a loopback address; add --allow-remote if you really want other machines to reach it"}
	}

	opts := inventory.Options{ShowAccountIDs: f.showAccounts}
	mask := inventory.MaskAccountID
	if f.showAccounts {
		mask = nil
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var watcher *live.Watcher
	if followPath != "" {
		watcher = live.NewWatcher(followPath, 0, mask)
	}

	srv, err := server.New(server.Config{
		Source: src, Watcher: watcher, Options: opts, Assets: web.Assets(),
		Version: moduleVersion(), Hosts: f.hosts, Logger: logger, Static: f.static,
	})
	if err != nil {
		return err
	}
	if err := srv.Load(ctx); err != nil {
		return fmt.Errorf("loading %s: %w", src.Label(), err)
	}
	if watcher != nil {
		watcher.OnChange(func() {})
		go watcher.Run(ctx)
	}

	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(f.port)))
	if err != nil {
		return fmt.Errorf("listening on %s:%d: %w (try --port 0)", ip, f.port, err)
	}
	httpServer := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second, // the event stream lifts it for itself
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	url := server.URL(ln.Addr(), srv.Token())
	fmt.Fprintf(stderr, "\n  Infraglass %s is reading %s\n  Open %s\n", moduleVersion(), src.Label(), url)
	if watcher != nil && followPath != "" {
		fmt.Fprintf(stderr, "  Watching %s for live runs:  terraform apply -json <plan> | infraglass record\n", followPath)
	}
	if !ip.IsLoopback() {
		fmt.Fprintf(stderr, "  WARNING: listening on %s, not just this machine. Anyone who can reach the port and has the link\n", ip)
		fmt.Fprintln(stderr, "  can read your infrastructure. In Docker, publish it to this machine only: -p 127.0.0.1:7788:7788")
	}
	fmt.Fprintln(stderr, "  Press Ctrl+C to stop.")
	fmt.Fprintln(stderr)
	if !f.noOpen {
		openBrowser(context.WithoutCancel(ctx), url, logger)
	}

	errc := make(chan error, 1)
	go func() { errc <- httpServer.Serve(ln) }()
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return httpServer.Shutdown(shutdown)
}

func recordCmd(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", record.DefaultDir, "directory for a new run file when no file is named")
	usageLine(fs, stderr, "terraform apply -json <plan> | infraglass record [file]")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return usageError{err.Error()}
	}
	if fs.NArg() > 1 {
		return usageError{"record takes at most one file name"}
	}
	path := record.NewPath(*dir, time.Now())
	if fs.NArg() == 1 {
		path = fs.Arg(0)
	}
	if f, ok := stdin.(*os.File); ok {
		if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			return usageError{"record reads Terraform's output from a pipe: terraform apply -json <plan> | infraglass record"}
		}
	}
	res, err := record.Copy(stdin, path, stdout, stderr)
	if err != nil {
		return err
	}
	if res.Errors > 0 {
		return fmt.Errorf("terraform reported %d error(s); the run is saved in %s", res.Errors, path)
	}
	fmt.Fprintf(stderr, "infraglass: run saved in %s\n", path)
	return nil
}

// openBrowser opens the link the server printed. The arguments are passed straight to the
// program, never through a shell, and url is built by this process, not taken from input.
func openBrowser(ctx context.Context, url string, logger *slog.Logger) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "open", url) // #nosec G204 -- fixed program, our own URL, no shell
	case "windows":
		cmd = exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", url) // #nosec G204 -- fixed program, our own URL, no shell
	default:
		cmd = exec.CommandContext(ctx, "xdg-open", url) // #nosec G204 -- fixed program, our own URL, no shell
	}
	if err := cmd.Start(); err != nil {
		logger.Info("couldn't open a browser; open the link above yourself", "error", err)
		return
	}
	go func() { _ = cmd.Wait() }()
}
