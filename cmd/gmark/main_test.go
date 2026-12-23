package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	return runCmdIn("", args...)
}

func runCmdIn(stdin string, args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(args, strings.NewReader(stdin), &out, &errOut)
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

		req, _ = http.NewRequest(http.MethodPost, base+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Gmark-Token", tok)
		resp, err = http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "propose_preview") {
			t.Errorf("POST /mcp: status %d, body %q", resp.StatusCode, body)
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
	if !strings.Contains(out, "http://"+addr+"/mcp") {
		t.Fatalf("serve output should name the /mcp address:\n%s", out)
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

// setRequireToken adds "require_token": value to the config in dir.
func setRequireToken(t *testing.T, dir, value string) {
	t.Helper()
	path := filepath.Join(dir, "config.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg := strings.Replace(string(data), "{", `{"require_token": `+value+`,`, 1)
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestServeWithoutRequiredToken(t *testing.T) {
	dir := newDataDir(t)
	setRequireToken(t, dir, "false")
	addr := listenAddr(t, dir)
	stubServe(t, func(ln net.Listener, h http.Handler) error {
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
		if !bytes.Equal(script, overlay.ScriptFor(false)) || !bytes.Contains(script, []byte("var REQUIRE_TOKEN = false;")) {
			t.Error("GET /gmark.js should serve the script with REQUIRE_TOKEN = false")
		}

		for o, want := range map[string]int{"http://localhost:3000": http.StatusOK, "http://evil.example": http.StatusForbidden, "": http.StatusForbidden} {
			req, _ := http.NewRequest(http.MethodGet, base+"/marks?url=http%3A%2F%2Flocalhost%3A3000%2F", nil)
			if o != "" {
				req.Header.Set("Origin", o)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != want {
				t.Errorf("GET /marks from origin %q without token: status %d, want %d", o, resp.StatusCode, want)
			}
		}
		return nil
	})

	code, out, errOut := runCmd("serve", "--data", dir)
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errOut)
	}
	if !strings.Contains(out, "require_token is false") || strings.Contains(out, "gmark link") {
		t.Fatalf("serve output should say no token is needed:\n%s", out)
	}
	tok, err := config.ReadToken(dir)
	if err != nil {
		t.Fatalf("serve did not create a valid token: %v", err)
	}
	if strings.Contains(out, tok) || strings.Contains(errOut, tok) {
		t.Fatal("serve printed the token")
	}
}

func TestServeRejectsNonBooleanRequireToken(t *testing.T) {
	for _, v := range []string{`"false"`, `null`, `0`} {
		dir := newDataDir(t)
		setRequireToken(t, dir, v)
		code, out, errOut := runCmd("serve", "--data", dir)
		if code != 1 || out != "" || !strings.Contains(errOut, "require_token") {
			t.Errorf("require_token %s: exit %d, stdout %q, stderr %q", v, code, out, errOut)
		}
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
		code := run(args, strings.NewReader(""), failingWriter{}, &errOut)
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

// mcpReplies decodes the newline-delimited JSON-RPC replies written by gmark mcp.
func mcpReplies(t *testing.T, out string) []map[string]any {
	t.Helper()
	var replies []map[string]any
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("stdout line is not JSON-RPC: %q", line)
		}
		replies = append(replies, r)
	}
	return replies
}

// toolText returns the text of a tools/call reply and whether it is an error.
func toolText(t *testing.T, reply map[string]any) (string, bool) {
	t.Helper()
	result, ok := reply["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result in reply: %v", reply)
	}
	content := result["content"].([]any)
	return content[0].(map[string]any)["text"].(string), result["isError"] == true
}

func TestMCPNeedsNoConfig(t *testing.T) {
	in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_marks","arguments":{}}}
`
	code, out, errOut := runCmdIn(in, "mcp", "--data", t.TempDir())
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	replies := mcpReplies(t, out)
	if len(replies) != 2 {
		t.Fatalf("got %d replies, want 2:\n%s", len(replies), out)
	}
	if text, isErr := toolText(t, replies[1]); isErr || text != "[]" {
		t.Fatalf("list_marks: %q, isError %v", text, isErr)
	}
}

func TestMCPUsageErrors(t *testing.T) {
	for _, args := range [][]string{{"mcp", "extra"}, {"mcp", "--nope"}} {
		if code, out, _ := runCmd(args...); code != 2 || out != "" {
			t.Errorf("%v: exit %d, stdout %q", args, code, out)
		}
	}
}

// TestEndToEnd runs the whole loop: a browser-style POST /marks saves a mark,
// the notify command fires with its ID, gmark mcp lists, gets, and deletes it,
// and GET /marks no longer returns it.
func TestEndToEnd(t *testing.T) {
	dir := newDataDir(t)
	runs := filepath.Join(t.TempDir(), "runs")
	script := filepath.Join(t.TempDir(), "notify.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"$1 $GMARK_MARK_ID $GMARK_MARK_FILE\" >> \""+runs+"\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := strings.Replace(testConfig, `"origins"`, `"notify": {"command": ["`+script+`"], "timeout": "5s"},
  "origins"`, 1)
	cfg = strings.Replace(cfg, "127.0.0.1:7391", listenAddr(t, dir), 1)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	const page = "http://localhost:3000/pricing?plan=pro"
	body := `{
	  "kind": "element",
	  "url": "` + page + `",
	  "title": "Pricing",
	  "element": {
	    "selector": "main > button.primary", "tag": "button", "text": "Choose Pro",
	    "html": "<button class=\"primary\">Choose Pro</button>", "html_truncated": false,
	    "rect": { "x": 24, "y": 612, "width": 160, "height": 44 }
	  },
	  "viewport": { "width": 412, "height": 915, "device_pixel_ratio": 2.625, "scroll_x": 0, "scroll_y": 480 },
	  "screen": { "width": 412, "height": 915 },
	  "user_agent": "Mozilla/5.0 (Linux; Android 15) Chrome/131"
	}`

	served := false
	stubServe(t, func(ln net.Listener, h http.Handler) error {
		served = true
		go http.Serve(ln, h)
		base := "http://" + ln.Addr().String()
		tok, err := config.ReadToken(dir)
		if err != nil {
			t.Fatal(err)
		}
		request := func(method, target, body string) (int, string) {
			t.Helper()
			req, _ := http.NewRequest(method, base+target, strings.NewReader(body))
			req.Header.Set("Origin", "http://localhost:3000")
			req.Header.Set("X-Gmark-Token", tok)
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			data, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, string(data)
		}
		listPage := "/marks?url=" + url.QueryEscape(page)

		// Save a mark the way the overlay does.
		status, saved := request(http.MethodPost, "/marks", body)
		if status != http.StatusCreated || !strings.Contains(saved, `"id":"M-1"`) {
			t.Fatalf("POST /marks: %d %s", status, saved)
		}

		// The notify command fires with the new ID.
		markFile := filepath.Join(dir, "marks", "M-1.json")
		deadline := time.Now().Add(10 * time.Second)
		for {
			data, _ := os.ReadFile(runs)
			if got := string(data); got != "" {
				if want := "M-1 M-1 " + markFile + "\n"; got != want {
					t.Fatalf("notify ran with %q, want %q", got, want)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("notify command did not run")
			}
			time.Sleep(20 * time.Millisecond)
		}

		// An agent lists, gets, and deletes the mark through gmark mcp.
		in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_marks","arguments":{"url":"` + page + `"}}}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_mark","arguments":{"id":"M-1"}}}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"delete_mark","arguments":{"id":"M-1"}}}
{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"get_mark","arguments":{"id":"M-1"}}}
`
		code, out, errOut := runCmdIn(in, "mcp", "--data", dir)
		if code != 0 {
			t.Fatalf("gmark mcp exit %d: %s", code, errOut)
		}
		replies := mcpReplies(t, out)
		if len(replies) != 5 {
			t.Fatalf("got %d MCP replies, want 5:\n%s", len(replies), out)
		}
		var listed []map[string]any
		text, _ := toolText(t, replies[1])
		if err := json.Unmarshal([]byte(text), &listed); err != nil || len(listed) != 1 || listed[0]["id"] != "M-1" {
			t.Fatalf("list_marks: %s", text)
		}
		text, isErr := toolText(t, replies[2])
		var got map[string]any
		if err := json.Unmarshal([]byte(text), &got); err != nil || isErr || got["id"] != "M-1" || got["url"] != page {
			t.Fatalf("get_mark: %s", text)
		}
		if text, isErr := toolText(t, replies[3]); isErr || !strings.Contains(text, "M-1") {
			t.Fatalf("delete_mark: %q, isError %v", text, isErr)
		}
		if text, isErr := toolText(t, replies[4]); !isErr || !strings.Contains(text, "not found") {
			t.Fatalf("get_mark after delete: %q, isError %v", text, isErr)
		}

		// Reloading the page no longer shows the mark.
		if status, list := request(http.MethodGet, listPage, ""); status != http.StatusOK || strings.TrimSpace(list) != "[]" {
			t.Fatalf("GET /marks after delete: %d %s", status, list)
		}
		if _, err := os.Stat(markFile); !os.IsNotExist(err) {
			t.Fatalf("mark file still exists: %v", err)
		}
		return nil
	})

	if code, _, errOut := runCmd("serve", "--data", dir); code != 0 {
		t.Fatalf("serve exit %d: %s", code, errOut)
	}
	if !served {
		t.Fatal("serve did not start the HTTP server")
	}
}
