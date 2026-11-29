// Command infraglass shows what Terraform built, as one live picture: every resource, how they
// link, who can access what, and each apply as it happens. It is read-only and works with any
// Terraform 1.x project, because it reads only Terraform's documented JSON output.
package main

import (
	"context"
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
  infraglass export [flags]    write a shareable HTML report or a Markdown summary
  infraglass healthcheck       check that a running viewer answers (for containers)
  infraglass version           print the version

Examples:
  infraglass serve                                  # current directory, live runs from .infraglass/runs
  infraglass serve --dir infra --plan-file tfplan   # what a saved plan will do
  terraform show -json > state.json && infraglass serve --state state.json
  terraform apply -json tfplan | infraglass record  # watch it build in the open viewer
  infraglass export --dir infra --plan-file tfplan --format markdown > plan.md

Flags for serve and demo can also come from INFRAGLASS_* environment variables, such as
INFRAGLASS_ADDR, INFRAGLASS_PORT and INFRAGLASS_ALLOW_REMOTE (the container image sets them).

Run "infraglass <command> -h" for a command's flags.
`

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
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
	fs.Var(&f.hosts, "allow-host", "extra Host header to accept, such as a name behind your own proxy (repeatable)")
	fs.BoolVar(&f.quiet, "quiet", false, "log only warnings and errors")
}

// addSourceFlags defines the flags that choose what to read.
func addSourceFlags(fs *flag.FlagSet, f *serveFlags) {
	fs.StringVar(&f.dir, "dir", ".", "Terraform working directory (already initialised); runs `terraform show -json` there")
	fs.StringVar(&f.state, "state", "", "a file written by `terraform show -json` (state)")
	fs.StringVar(&f.plan, "plan", "", "a file written by `terraform show -json <planfile>` (plan)")
	fs.StringVar(&f.planFile, "plan-file", "", "a saved plan file in --dir to show instead of the state")
	fs.StringVar(&f.terraform, "terraform", "", "terraform or tofu binary (default: found on PATH)")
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
	var f serveFlags
	addSourceFlags(fs, &f)
	addServerFlags(fs, &f)
	fs.StringVar(&f.follow, "follow", "", "stream file or directory to watch for live runs (default <dir>/.infraglass/runs)")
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
	return startServer(src, followPath, f, stderr, nil)
}

func demoCmd(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("demo", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var f serveFlags
	speed := fs.Float64("speed", 1, "replay speed (2 is twice as fast)")
	addServerFlags(fs, &f)
	if done, err := parseFlags(fs, args); done || err != nil {
		return err
	}
	return startServer(demo.Source{}, "", f, stderr, func(ctx context.Context, w *live.Watcher) {
		_ = demo.Replay(ctx, w, *speed)
	})
}

// exportCmd writes a static copy of the viewer (one HTML file) or a Markdown summary.
func exportCmd(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var f serveFlags
	addSourceFlags(fs, &f)
	var runs stringList
	fs.Var(&runs, "run", "a recorded stream (.jsonl) or a runs directory to include (repeatable)")
	format := fs.String("format", "html", "html (a self-contained page) or markdown (a summary for pull requests)")
	includeOutput := fs.Bool("include-run-output", false, "keep provisioner output and diagnostic details from --run (they can contain anything a script printed)")
	out := fs.String("o", "", "output file, or - for stdout (default infraglass-report.html for html, stdout for markdown)")
	if done, err := parseFlags(fs, args); done || err != nil {
		return err
	}
	if *format != "html" && *format != "markdown" && *format != "md" {
		return usageError{fmt.Sprintf("--format %q: use html or markdown", *format)}
	}
	src, err := sourceFrom(f)
	if err != nil {
		return err
	}
	opts := inventory.Options{ShowAccountIDs: f.showAccounts}
	mask := inventory.MaskAccountID
	if f.showAccounts {
		mask = nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	snap, err := src.Load(ctx, opts)
	if err != nil {
		return fmt.Errorf("loading %s: %w", src.Label(), err)
	}
	payload := report.Payload{
		Info: report.Info{
			Version: moduleVersion(), Label: src.Label(), Masked: !f.showAccounts,
			Static: report.ModeReport, Generated: time.Now().UTC().Truncate(time.Second),
		},
		Snapshot: snap,
	}
	for _, path := range runs {
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("--run: %w", err)
		}
		w := live.NewWatcher(path, 0, mask)
		w.Poll()
		found, _ := w.Runs()
		for _, r := range found {
			// Provisioner output and diagnostic details can quote anything a script printed, so a
			// shared report leaves them out unless asked.
			if !*includeOutput {
				r = r.Redacted()
			}
			payload.Runs = append(payload.Runs, r)
		}
	}
	payload.Info.Live = len(payload.Runs) > 0

	var data []byte
	target := *out
	if *format == "html" {
		if data, err = report.Standalone(web.Assets(), payload); err != nil {
			return err
		}
		if target == "" {
			target = "infraglass-report.html"
		}
	} else {
		data = []byte(report.Markdown(payload))
		if target == "" {
			target = "-"
		}
	}
	if target == "-" {
		_, err := stdout.Write(data)
		return err
	}
	// The report holds infrastructure details: readable by its owner only until they share it.
	if err := writePrivate(target, data); err != nil {
		return err
	}
	fmt.Fprintf(stderr, "infraglass: wrote %s (%d resources", target, len(snap.Resources))
	if n := len(payload.Runs); n > 0 {
		fmt.Fprintf(stderr, ", %d runs", n)
	}
	fmt.Fprintln(stderr, ")")
	return nil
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

func startServer(src source.Source, followPath string, f serveFlags, stderr io.Writer, feed func(context.Context, *live.Watcher)) error {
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
	if followPath != "" || feed != nil {
		watcher = live.NewWatcher(followPath, 0, mask)
	}

	srv, err := server.New(server.Config{
		Source: src, Watcher: watcher, Options: opts, Assets: web.Assets(),
		Version: moduleVersion(), Hosts: f.hosts, Logger: logger,
	})
	if err != nil {
		return err
	}
	if err := srv.Load(ctx); err != nil {
		return fmt.Errorf("loading %s: %w", src.Label(), err)
	}
	if watcher != nil {
		watcher.OnChange(func() {})
		if feed != nil {
			go feed(ctx, watcher)
		} else {
			go watcher.Run(ctx)
		}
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
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: terraform apply -json <plan> | infraglass record [file]")
		fs.PrintDefaults()
	}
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
