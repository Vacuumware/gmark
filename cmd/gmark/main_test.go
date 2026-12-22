package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vacuumware/gmark/internal/config"
)

const testConfig = `{
  "listen": "127.0.0.1:7391",
  "origins": ["http://localhost:3000", "https://dev.example.ts.net"]
}`

func newDataDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(testConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func runCmd(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestServeStartupNeverPrintsToken(t *testing.T) {
	dir := newDataDir(t)
	code, out, errOut := runCmd("serve", "--data", dir)
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errOut)
	}
	tok, err := config.ReadToken(dir)
	if err != nil {
		t.Fatalf("serve did not create a valid token: %v", err)
	}
	if strings.Contains(out, tok) || strings.Contains(errOut, tok) || strings.Contains(out, "#gmark=") {
		t.Fatal("serve printed the token")
	}
	if !strings.Contains(out, "127.0.0.1:7391") || !strings.Contains(out, "gmark link") {
		t.Fatalf("serve output should name the listen address and gmark link:\n%s", out)
	}
	if info, err := os.Stat(filepath.Join(dir, "marks")); err != nil || !info.IsDir() {
		t.Fatalf("marks directory not created: %v", err)
	}

	// A second start keeps the existing token.
	if code, _, errOut := runCmd("serve", "--data", dir); code != 0 {
		t.Fatalf("second serve exit %d: %s", code, errOut)
	}
	if again, _ := config.ReadToken(dir); again != tok {
		t.Fatal("serve replaced an existing token")
	}
}

func TestMissingConfigNamesPath(t *testing.T) {
	for _, args := range [][]string{{"serve"}, {"link"}, {"token", "rotate"}} {
		dir := t.TempDir()
		code, out, errOut := runCmd(append(args, "--data", dir)...)
		if code != 1 {
			t.Errorf("%v: exit %d, want 1", args, code)
		}
		if out != "" || !strings.Contains(errOut, filepath.Join(dir, "config.json")) {
			t.Errorf("%v: stderr should name the config path, got %q", args, errOut)
		}
		if _, err := os.Stat(config.TokenPath(dir)); err == nil {
			t.Errorf("%v: token created without a valid config", args)
		}
	}
}

func TestInvalidConfigFails(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"listen": ":1", "origins": ["http://x/"]}`), 0o600)
	code, _, errOut := runCmd("serve", "--data", dir)
	if code != 1 || !strings.Contains(errOut, "origin") {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
}

func TestLinkPrintsOneLinkPerOrigin(t *testing.T) {
	dir := newDataDir(t)
	code, out, errOut := runCmd("link", "--data", dir)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	tok, err := config.ReadToken(dir)
	if err != nil {
		t.Fatalf("link did not create the token: %v", err)
	}
	want := "http://localhost:3000/#gmark=" + tok + "\n" +
		"https://dev.example.ts.net/#gmark=" + tok + "\n"
	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}

	_, again, _ := runCmd("link", "--data", dir)
	if again != out {
		t.Fatal("link changed the token")
	}
}

func TestTokenRotatePrintsNewLinks(t *testing.T) {
	dir := newDataDir(t)
	_, before, _ := runCmd("link", "--data", dir)
	old, _ := config.ReadToken(dir)

	code, out, errOut := runCmd("token", "rotate", "--data", dir)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	tok, err := config.ReadToken(dir)
	if err != nil || tok == old {
		t.Fatalf("token not rotated: %v", err)
	}
	want := "http://localhost:3000/#gmark=" + tok + "\n" +
		"https://dev.example.ts.net/#gmark=" + tok + "\n"
	if out != want || out == before {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.Name() != "config.json" && e.Name() != "token" {
			t.Errorf("unexpected file left behind: %s", e.Name())
		}
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestStdoutWriteFailureExitsWithError(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"serve"}, {"link"}, {"token", "rotate"}} {
		dir := newDataDir(t)
		if args[0] != "help" {
			args = append(args, "--data", dir)
		}
		var errOut bytes.Buffer
		code := run(args, failingWriter{}, &errOut)
		if code != 1 {
			t.Errorf("%v: exit %d, want 1", args, code)
		}
		if !strings.Contains(errOut.String(), "disk full") {
			t.Errorf("%v: stderr should report the write error, got %q", args, errOut.String())
		}
		if tok, err := config.ReadToken(dir); err == nil && strings.Contains(errOut.String(), tok) {
			t.Errorf("%v: stderr contains the token", args)
		}
	}
}

func TestDataDirFromEnvironment(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)
	dir := filepath.Join(xdg, "gmark")
	os.Mkdir(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(testConfig), 0o600)
	if code, _, errOut := runCmd("link"); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if _, err := config.ReadToken(dir); err != nil {
		t.Fatal(err)
	}
}

func TestHelp(t *testing.T) {
	code, out, _ := runCmd("help")
	if code != 0 || !strings.Contains(out, "gmark token rotate") {
		t.Fatalf("exit %d, out %q", code, out)
	}
}

func TestUsageErrors(t *testing.T) {
	cases := [][]string{
		{},
		{"bogus"},
		{"help", "extra"},
		{"token"},
		{"token", "show"},
		{"serve", "--nope"},
		{"serve", "extra"},
		{"link", "--data"},
		{"token", "rotate", "extra"},
	}
	for _, args := range cases {
		code, out, errOut := runCmd(args...)
		if code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
		if out != "" || !strings.Contains(errOut, "Usage:") {
			t.Errorf("%v: usage should go to stderr, got stdout %q stderr %q", args, out, errOut)
		}
	}
}

func TestMCPNotImplemented(t *testing.T) {
	code, _, errOut := runCmd("mcp", "--data", t.TempDir())
	if code != 1 || !strings.Contains(errOut, "not implemented") {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
}
