// Command gmark serves the gmark overlay, stores marks, and offers MCP tools.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/vacuumware/gmark/internal/config"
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
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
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
		err = withDataDir("serve", rest, func(dir string) error { return serve(dir, stdout) })
	case "link":
		err = withDataDir("link", rest, func(dir string) error { return link(dir, stdout) })
	case "mcp":
		err = withDataDir("mcp", rest, func(string) error {
			return errors.New("gmark mcp is not implemented yet")
		})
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

// serve prepares the data directory. It never prints the token, so the
// token stays out of service logs.
func serve(dataDir string, stdout io.Writer) error {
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
	_, err = fmt.Fprintf(stdout, "gmark: data directory %s\n"+
		"gmark: listen address %s\n"+
		"gmark: run 'gmark link' to print the enable links\n", dataDir, cfg.Listen)
	if err != nil {
		return fmt.Errorf("cannot write the start-up message: %v", err)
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
