package main

import (
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vacuumware/gmark/internal/config"
	"github.com/vacuumware/gmark/overlay"
)

const testConfig = `{
  "listen": "127.0.0.1:7391",
  "origins": ["http://localhost:3000", "https://dev.example.ts.net"]
}`

// TestMain stops serve from blocking: by default the server returns at once.
// Tests that need it replace serveHTTP themselves.
func TestMain(m *testing.M) {
	serveHTTP = func(net.Listener, http.Handler) error { return nil }
	os.Exit(m.Run())
}

func stubServe(t *testing.T, fn func(net.Listener, http.Handler) error) {
	t.Helper()
	prev := serveHTTP
	serveHTTP = fn
	t.Cleanup(func() { serveHTTP = prev })
}

// newDataDir returns a data directory whose config listens on a free local port.
func newDataDir(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	cfg := strings.Replace(testConfig, "127.0.0.1:7391", addr, 1)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func listenAddr(t *testing.T, dir string) string {
	t.Helper()
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Listen
}

func runCmd(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestServeStartupNeverPrintsToken(t *testing.T) {
	dir := newDataDir(t)
	addr := listenAddr(t, dir)
	served := false
	stubServe(t, func(ln net.Listener, h http.Handler) error {
		served = true
		if ln.Addr().String() != addr {
			t.Errorf("listening on %s, want %s", ln.Addr(), addr)
		}
		go http.Serve(ln, h)
		base := "http://" + addr

		resp, err := http.Get(base + "/gmark.js")
		if err != nil {
			t.Fatal(err)
		}
		script, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !bytes.Equal(script, overlay.Script) {
			t.Errorf("GET /gmark.js: status %d, body %q", resp.StatusCode, script)
		}

		tok, err := config.ReadToken(dir)
		if err != nil {
			t.Fatal(err)
		}
		req, _ := http.NewRequest(http.MethodGet, base+"/marks?url=http%3A%2F%2Flocalhost%3A3000%2F", nil)
		req.Header.Set("Origin", "http://localhost:3000")
		req.Header.Set("X-Gmark-Token", tok)
		resp, err = http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "[]" {
			t.Errorf("GET /marks: status %d, body %q", resp.StatusCode, body)
		}
		return nil
	})

	code, out, errOut := runCmd("serve", "--data", dir)
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errOut)
	}
	if !served {
		t.Fatal("serve did not start the HTTP server")
	}
	tok, err := config.ReadToken(dir)
	if err != nil {
		t.Fatalf("serve did not create a valid token: %v", err)
	}
	if strings.Contains(out, tok) || strings.Contains(errOut, tok) || strings.Contains(out, "#gmark=") {
		t.Fatal("serve printed the token")
	}
	if !strings.Contains(out, addr) || !strings.Contains(out, "gmark link") {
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

func TestServeLogsTokenFileProblemsWithoutToken(t *testing.T) {
	dir := newDataDir(t)
	stubServe(t, func(ln net.Listener, h http.Handler) error {
		tok, err := config.ReadToken(dir)
		if err != nil {
			t.Fatal(err)
		}
		// A token file holding a broken token rejects the request and is logged.
		broken := tok[:len(tok)-1]
		if err := os.WriteFile(config.TokenPath(dir), []byte(broken+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, "/marks?url=x", nil)
		req.Header.Set("Origin", "http://localhost:3000")
		req.Header.Set("X-Gmark-Token", broken)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("status %d, want 401", rec.Code)
		}
		return nil
	})
	code, out, errOut := runCmd("serve", "--data", dir)
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errOut)
	}
	if !strings.Contains(errOut, "token") {
		t.Errorf("token file problem not logged to stderr: %q", errOut)
	}
	data, _ := os.ReadFile(config.TokenPath(dir))
	if broken := strings.TrimSpace(string(data)); strings.Contains(out+errOut, broken) {
		t.Error("serve output contains the token file contents")
	}
}

func TestServeReportsListenAndServerErrors(t *testing.T) {
	dir := newDataDir(t)
	ln, err := net.Listen("tcp", listenAddr(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCmd("serve", "--data", dir)
	ln.Close()
	if code != 1 || out != "" || !strings.Contains(errOut, "cannot listen") {
		t.Fatalf("port in use: exit %d, stdout %q, stderr %q", code, out, errOut)
	}

	stubServe(t, func(net.Listener, http.Handler) error { return errors.New("boom") })
	code, _, errOut = runCmd("serve", "--data", dir)
	if code != 1 || !strings.Contains(errOut, "boom") {
		t.Fatalf("server failure: exit %d, stderr %q", code, errOut)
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
