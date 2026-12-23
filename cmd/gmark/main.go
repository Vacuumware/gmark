// Command gmark serves the gmark overlay, stores marks, and offers MCP tools.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/vacuumware/gmark/internal/config"
	"github.com/vacuumware/gmark/internal/httpapi"
	"github.com/vacuumware/gmark/internal/mcp"
	"github.com/vacuumware/gmark/internal/notify"
	"github.com/vacuumware/gmark/overlay"
)

const usage = `Usage:
  gmark serve [--data <dir>]          run the server
  gmark link [--data <dir>]           print the enable links
  gmark mcp [--data <dir>]            run the MCP server on stdio
  gmark token rotate [--data <dir>]   replace the token with a new one
  gmark help                          show this help

The data directory defaults to $XDG_DATA_HOME/gmark, else ~/.local/share/gmark.
`

const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

// errUsage marks errors that should exit with exitUsage.
var errUsage = errors.New("usage error")

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}

	var err error
	switch cmd, rest := args[0], args[1:]; cmd {
	case "help", "-h", "-help", "--help":
		if len(rest) > 0 {
			err = usageErrorf("help takes no arguments")
			break
		}
		if _, werr := fmt.Fprint(stdout, usage); werr != nil {
			err = fmt.Errorf("cannot write the help: %v", werr)
		}
	case "serve":
		err = withDataDir("serve", rest, func(dir string) error { return serve(dir, stdout, stderr) })
	case "link":
		err = withDataDir("link", rest, func(dir string) error { return link(dir, stdout) })
	case "mcp":
		// mcp needs no config.json: it only reads and deletes marks in the data directory.
		err = withDataDir("mcp", rest, func(dir string) error { return mcp.New(dir).Serve(stdin, stdout) })
	case "token":
		if len(rest) == 0 || rest[0] != "rotate" {
			err = usageErrorf("expected 'gmark token rotate'")
			break
		}
		err = withDataDir("token rotate", rest[1:], func(dir string) error { return rotate(dir, stdout) })
	default:
		err = usageErrorf("unknown command %q", cmd)
	}

	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, errUsage):
		fmt.Fprintf(stderr, "gmark: %v\n\n%s", err, usage)
		return exitUsage
	default:
		fmt.Fprintf(stderr, "gmark: %v\n", err)
		return exitError
	}
}

func usageErrorf(format string, a ...any) error {
	return fmt.Errorf("%w: %s", errUsage, fmt.Sprintf(format, a...))
}

// withDataDir parses the --data flag for a command and calls fn with the
// resolved data directory.
func withDataDir(name string, args []string, fn func(dataDir string) error) error {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	data := fs.String("data", "", "data directory")
	if err := fs.Parse(args); err != nil {
		return usageErrorf("%s: %v", name, err)
	}
	if fs.NArg() > 0 {
		return usageErrorf("%s: unexpected argument %q", name, fs.Arg(0))
	}
	dir, err := config.DataDir(*data)
	if err != nil {
		return err
	}
	return fn(dir)
}

// serveHTTP serves h on ln until the server fails. Tests replace it so that
// serve returns.
var serveHTTP = func(ln net.Listener, h http.Handler) error {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	return srv.Serve(ln)
}

// serve prepares the data directory and serves HTTP on the configured listen
// address. It never prints the token, so the token stays out of service logs.
func serve(dataDir string, stdout, stderr io.Writer) error {
	cfg, err := config.Load(dataDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(config.MarksDir(dataDir), 0o700); err != nil {
		return fmt.Errorf("cannot create marks directory: %v", err)
	}
	if _, err := config.EnsureToken(dataDir); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("cannot listen on %s: %v", cfg.Listen, err)
	}
	defer ln.Close()
	enable := "gmark: run 'gmark link' to print the enable links\n"
	if !cfg.RequireToken {
		enable = "gmark: require_token is false: listed origins need no token\n"
	}
	_, err = fmt.Fprintf(stdout, "gmark: data directory %s\n"+
		"gmark: listen address %s\n%s"+
		"gmark: MCP at http://%s/mcp (send the token in the X-Gmark-Token header)\n",
		dataDir, cfg.Listen, enable, cfg.Listen)
	if err != nil {
		return fmt.Errorf("cannot write the start-up message: %v", err)
	}
	logger := log.New(stderr, "gmark: ", log.LstdFlags)
	h := httpapi.New(dataDir, cfg.Origins, cfg.RequireToken, overlay.ScriptFor(cfg.RequireToken), notify.New(cfg.Notify, logger), logger)
	if err := serveHTTP(ln, h); err != nil {
		return fmt.Errorf("server stopped: %v", err)
	}
	return nil
}

func link(dataDir string, stdout io.Writer) error {
	cfg, err := config.Load(dataDir)
	if err != nil {
		return err
	}
	tok, err := config.EnsureToken(dataDir)
	if err != nil {
		return err
	}
	return printLinks(stdout, cfg, tok)
}

func rotate(dataDir string, stdout io.Writer) error {
	cfg, err := config.Load(dataDir)
	if err != nil {
		return err
	}
	tok, err := config.RotateToken(dataDir)
	if err != nil {
		return err
	}
	return printLinks(stdout, cfg, tok)
}

func printLinks(w io.Writer, cfg *config.Config, tok string) error {
	for _, origin := range cfg.Origins {
		if _, err := fmt.Fprintf(w, "%s/#gmark=%s\n", origin, tok); err != nil {
			return fmt.Errorf("cannot write the enable links: %v", err)
		}
	}
	return nil
}
