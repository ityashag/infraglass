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
  infraglass version           print the version

Examples:
  infraglass serve                                  # current directory, live runs from .infraglass/runs
  infraglass serve --dir infra --plan-file tfplan   # what a saved plan will do
  terraform show -json > state.json && infraglass serve --state state.json
  terraform apply -json tfplan | infraglass record  # watch it build in the open viewer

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

func serve(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var f serveFlags
	fs.StringVar(&f.dir, "dir", ".", "Terraform working directory (already initialised); runs `terraform show -json` there")
	fs.StringVar(&f.state, "state", "", "a file written by `terraform show -json` (state)")
	fs.StringVar(&f.plan, "plan", "", "a file written by `terraform show -json <planfile>` (plan)")
	fs.StringVar(&f.planFile, "plan-file", "", "a saved plan file in --dir to show instead of the state")
	fs.StringVar(&f.follow, "follow", "", "stream file or directory to watch for live runs (default <dir>/.infraglass/runs)")
	fs.BoolVar(&f.noLive, "no-live", false, "don't watch for live runs")
	fs.StringVar(&f.terraform, "terraform", "", "terraform or tofu binary (default: found on PATH)")
	fs.StringVar(&f.addr, "addr", "127.0.0.1", "address to listen on")
	fs.IntVar(&f.port, "port", 7788, "port to listen on (0 picks a free one)")
	fs.BoolVar(&f.noOpen, "no-open", false, "don't open a browser")
	fs.BoolVar(&f.showAccounts, "show-account-ids", false, "show AWS account IDs instead of masking them")
	fs.BoolVar(&f.allowRemote, "allow-remote", false, "allow listening on a non-loopback address (anyone with the link can read your infrastructure)")
	fs.Var(&f.hosts, "allow-host", "extra Host header to accept, such as a name behind your own proxy (repeatable)")
	fs.BoolVar(&f.quiet, "quiet", false, "log only warnings and errors")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return usageError{err.Error()}
	}
	if fs.NArg() > 0 {
		return usageError{fmt.Sprintf("unexpected argument %q", fs.Arg(0))}
	}

	set := 0
	for _, v := range []string{f.state, f.plan} {
		if v != "" {
			set++
		}
	}
	if set > 1 || (set == 1 && f.planFile != "") {
		return usageError{"use one of --state, --plan or --dir [--plan-file]"}
	}
	var src source.Source
	switch {
	case f.state != "":
		src = source.File{Path: f.state}
	case f.plan != "":
		src = source.File{Path: f.plan}
	default:
		src = source.Dir{Path: f.dir, Binary: f.terraform, PlanFile: f.planFile}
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
	fs.StringVar(&f.addr, "addr", "127.0.0.1", "address to listen on")
	fs.IntVar(&f.port, "port", 7788, "port to listen on (0 picks a free one)")
	fs.BoolVar(&f.noOpen, "no-open", false, "don't open a browser")
	fs.BoolVar(&f.quiet, "quiet", false, "log only warnings and errors")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return usageError{err.Error()}
	}
	return startServer(demo.Source{}, "", f, stderr, func(ctx context.Context, w *live.Watcher) {
		_ = demo.Replay(ctx, w, *speed)
	})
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
		fmt.Fprintln(stderr, "  WARNING: listening beyond this machine. Anyone with the link can read your infrastructure.")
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
