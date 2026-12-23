package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vacuumware/gmark/internal/config"
	"github.com/vacuumware/gmark/internal/marks"
	"github.com/vacuumware/gmark/internal/notify"
	"github.com/vacuumware/gmark/overlay"
)

const (
	origin      = "http://localhost:3000"
	otherOrigin = "https://dev.example.ts.net"
	pageURL     = "http://localhost:3000/pricing?plan=pro"
)

const elementBody = `{
  "kind": "element",
  "url": "http://localhost:3000/pricing?plan=pro",
  "title": "Pricing",
  "element": {
    "selector": "main > section:nth-of-type(2) > button.primary",
    "tag": "button",
    "text": "Choose Pro",
    "html": "<button class=\"primary\">Choose Pro</button>",
    "html_truncated": false,
    "rect": { "x": 24, "y": 612, "width": 160, "height": 44 }
  },
  "viewport": { "width": 412, "height": 915, "device_pixel_ratio": 2.625, "scroll_x": 0, "scroll_y": 480 },
  "screen": { "width": 412, "height": 915 },
  "user_agent": "Mozilla/5.0 (Linux; Android 15) Chrome/131",
  "client_hints": { "platform": "Android", "mobile": true }
}`

const boxBody = `{
  "kind": "box",
  "url": "http://localhost:3000/",
  "box": {
    "rect": { "x": 20, "y": 600, "width": 370, "height": 180 },
    "elements": [
      { "selector": "h2", "tag": "h2", "text": "Pro", "rect": { "x": 24, "y": 612, "width": 80, "height": 30 } }
    ],
    "elements_truncated": false
  },
  "viewport": { "width": 1280, "height": 800, "device_pixel_ratio": 1, "scroll_x": 0, "scroll_y": 0 },
  "screen": { "width": 1920, "height": 1080 },
  "user_agent": "Mozilla/5.0 Firefox/133"
}`

var corsHeaders = []string{
	"Access-Control-Allow-Origin",
	"Access-Control-Allow-Methods",
	"Access-Control-Allow-Headers",
	"Vary",
}

type testServer struct {
	t       *testing.T
	dir     string
	token   string
	handler http.Handler
	notify  *notify.Notifier
	logs    *bytes.Buffer
}

func newTestServer(t *testing.T) *testServer {
	t.Helper()
	return newTestServerWithNotify(t, nil)
}

func newTestServerWithNotify(t *testing.T, cfg *config.Notify) *testServer {
	t.Helper()
	return newTestServerWith(t, cfg, true)
}

// newNoTokenServer returns a server for "require_token": false.
func newNoTokenServer(t *testing.T) *testServer {
	t.Helper()
	return newTestServerWith(t, nil, false)
}

func newTestServerWith(t *testing.T, cfg *config.Notify, requireToken bool) *testServer {
	t.Helper()
	dir := t.TempDir()
	tok, err := config.EnsureToken(dir)
	if err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	logger := log.New(logs, "", 0)
	n := notify.New(cfg, logger)
	h := New(dir, []string{origin, otherOrigin}, requireToken, overlay.ScriptFor(requireToken), n, logger)
	return &testServer{t: t, dir: dir, token: tok, handler: h, notify: n, logs: logs}
}

// do sends a request. Empty origin or token leaves that header out.
func (s *testServer) do(method, target, origin, token, body string) *httptest.ResponseRecorder {
	s.t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if token != "" {
		req.Header.Set(TokenHeader, token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)
	return rec
}

func (s *testServer) post(body string) *httptest.ResponseRecorder {
	s.t.Helper()
	return s.do(http.MethodPost, "/marks", origin, s.token, body)
}

func (s *testServer) list(page string) *httptest.ResponseRecorder {
	s.t.Helper()
	return s.do(http.MethodGet, "/marks?url="+url.QueryEscape(page), origin, s.token, "")
}

// markFiles returns the names of all files in the marks directory.
func (s *testServer) markFiles() []string {
	s.t.Helper()
	entries, err := os.ReadDir(config.MarksDir(s.dir))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		s.t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status %d, want %d; body: %s", rec.Code, status, rec.Body.String())
	}
}

func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int) string {
	t.Helper()
	wantStatus(t, rec, status)
	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error == "" {
		t.Fatalf("error body should be {\"error\": ...}, got %q", rec.Body.String())
	}
	return body.Error
}

func wantCORS(t *testing.T, rec *httptest.ResponseRecorder, origin string) {
	t.Helper()
	want := [][2]string{
		{"Access-Control-Allow-Origin", origin},
		{"Vary", "Origin"},
		{"Access-Control-Allow-Methods", "GET, POST, DELETE"},
		{"Access-Control-Allow-Headers", "X-Gmark-Token, Content-Type"},
	}
	for _, kv := range want {
		if got := rec.Header().Values(kv[0]); len(got) != 1 || got[0] != kv[1] {
			t.Errorf("%s = %q, want %q", kv[0], got, kv[1])
		}
	}
}

func wantNoCORS(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	for _, k := range corsHeaders {
		if v := rec.Header().Values(k); len(v) > 0 {
			t.Errorf("unexpected header %s: %q", k, v)
		}
	}
}

// edit decodes body into a generic map, applies fn, and re-encodes it.
func edit(t *testing.T, body string, fn func(m map[string]any)) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatal(err)
	}
	fn(m)
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func obj(m map[string]any, key string) map[string]any { return m[key].(map[string]any) }

func TestScript(t *testing.T) {
	s := newTestServer(t)
	rec := s.do(http.MethodGet, "/gmark.js", "", "", "")
	wantStatus(t, rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != "text/javascript; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	if len(overlay.Script) == 0 || !bytes.Equal(rec.Body.Bytes(), overlay.Script) {
		t.Error("body is not the embedded overlay")
	}
	disk, err := os.ReadFile(filepath.Join("..", "..", "overlay", "gmark.js"))
	if err != nil || !bytes.Equal(disk, overlay.Script) {
		t.Errorf("embedded overlay differs from overlay/gmark.js: %v", err)
	}
	if bytes.Contains(rec.Body.Bytes(), []byte(s.token)) {
		t.Error("script contains the token")
	}
	wantNoCORS(t, rec)

	wantError(t, s.do(http.MethodPost, "/gmark.js", origin, s.token, ""), http.StatusMethodNotAllowed)
}

func TestUnknownPath(t *testing.T) {
	s := newTestServer(t)
	for _, path := range []string{"/", "/marks/", "/gmark.css", "/token", "/marksx"} {
		rec := s.do(http.MethodGet, path, origin, s.token, "")
		wantError(t, rec, http.StatusNotFound)
	}
}

func TestOriginChecks(t *testing.T) {
	s := newTestServer(t)
	bad := []string{"", "http://evil.example", "http://localhost:3001", "http://localhost:3000/", "null", "*"}
	for _, o := range bad {
		for _, method := range []string{http.MethodOptions, http.MethodGet, http.MethodPost, http.MethodDelete} {
			rec := s.do(method, "/marks?url="+url.QueryEscape(pageURL), o, s.token, elementBody)
			wantError(t, rec, http.StatusForbidden)
			wantNoCORS(t, rec)
		}
	}
	if files := s.markFiles(); len(files) != 0 {
		t.Fatalf("marks saved from a rejected origin: %v", files)
	}

	// Two Origin headers are rejected, even if one is listed.
	req := httptest.NewRequest(http.MethodGet, "/marks?url=x", nil)
	req.Header.Add("Origin", origin)
	req.Header.Add("Origin", otherOrigin)
	req.Header.Set(TokenHeader, s.token)
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)
	wantError(t, rec, http.StatusForbidden)

	for _, o := range []string{origin, otherOrigin} {
		rec := s.do(http.MethodGet, "/marks?url="+url.QueryEscape(pageURL), o, s.token, "")
		wantStatus(t, rec, http.StatusOK)
		wantCORS(t, rec, o)
	}
}

func TestPreflight(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest(http.MethodOptions, "/marks", nil)
	req.Header.Set("Origin", otherOrigin)
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "x-gmark-token, content-type")
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)
	wantStatus(t, rec, http.StatusNoContent)
	wantCORS(t, rec, otherOrigin)
	if rec.Body.Len() != 0 {
		t.Errorf("preflight body should be empty, got %q", rec.Body.String())
	}
}

func TestTokenChecks(t *testing.T) {
	s := newTestServer(t)
	other, _ := config.NewToken()
	cases := map[string]string{
		"missing":    "",
		"wrong":      other,
		"prefix":     s.token[:20],
		"extended":   s.token + "x",
		"lower case": strings.ToLower(s.token),
	}
	for name, tok := range cases {
		if tok == s.token {
			continue
		}
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
			rec := s.do(method, "/marks?url="+url.QueryEscape(pageURL), origin, tok, elementBody)
			wantError(t, rec, http.StatusUnauthorized)
			wantCORS(t, rec, origin)
			if t.Failed() {
				t.Fatalf("%s token, %s", name, method)
			}
		}
	}

	// The token in the URL is never accepted.
	rec := s.do(http.MethodGet, "/marks?url=x&token="+s.token, origin, "", "")
	wantError(t, rec, http.StatusUnauthorized)

	if files := s.markFiles(); len(files) != 0 {
		t.Fatalf("marks saved without the right token: %v", files)
	}
}

func TestOtherMethodsAfterChecks(t *testing.T) {
	s := newTestServer(t)
	for _, method := range []string{http.MethodDelete, http.MethodPut, http.MethodPatch} {
		rec := s.do(method, "/marks", origin, s.token, "")
		wantError(t, rec, http.StatusMethodNotAllowed)
		wantCORS(t, rec, origin)
		if allow := rec.Header().Get("Allow"); allow != "GET, POST, OPTIONS" {
			t.Errorf("Allow = %q", allow)
		}
	}
}

func TestRotationTakesEffectWithoutRestart(t *testing.T) {
	s := newTestServer(t)
	wantStatus(t, s.list(pageURL), http.StatusOK)

	old := s.token
	tok, err := config.RotateToken(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	wantError(t, s.do(http.MethodGet, "/marks?url=x", origin, old, ""), http.StatusUnauthorized)
	wantError(t, s.do(http.MethodPost, "/marks", origin, old, elementBody), http.StatusUnauthorized)
	wantStatus(t, s.do(http.MethodGet, "/marks?url=x", origin, tok, ""), http.StatusOK)
	wantStatus(t, s.do(http.MethodPost, "/marks", origin, tok, elementBody), http.StatusCreated)
}

func TestBadTokenFileRejectsEverything(t *testing.T) {
	cases := map[string]func(path string) error{
		"missing":   os.Remove,
		"empty":     func(p string) error { return os.WriteFile(p, nil, 0o600) },
		"short":     func(p string) error { return os.WriteFile(p, []byte("abc\n"), 0o600) },
		"not b64":   func(p string) error { return os.WriteFile(p, []byte(strings.Repeat("!", 43)+"\n"), 0o600) },
		"directory": func(p string) error { os.Remove(p); return os.Mkdir(p, 0o700) },
	}
	for name, breakFile := range cases {
		t.Run(name, func(t *testing.T) {
			s := newTestServer(t)
			path := config.TokenPath(s.dir)
			data, _ := os.ReadFile(path)
			if err := breakFile(path); err != nil {
				t.Fatal(err)
			}
			stored := strings.TrimSpace(string(data))
			for _, tok := range []string{"", s.token, "abc", strings.Repeat("!", 43)} {
				for _, method := range []string{http.MethodGet, http.MethodPost} {
					rec := s.do(method, "/marks?url=x", origin, tok, elementBody)
					wantError(t, rec, http.StatusUnauthorized)
					wantCORS(t, rec, origin)
				}
			}
			logs := s.logs.String()
			if !strings.Contains(logs, "token") {
				t.Errorf("token file problem not logged: %q", logs)
			}
			if strings.Contains(logs, stored) {
				t.Error("log contains the token")
			}
			if files := s.markFiles(); len(files) != 0 {
				t.Fatalf("marks saved with a bad token file: %v", files)
			}
		})
	}
}

func TestPostElementAndBox(t *testing.T) {
	s := newTestServer(t)

	rec := s.post(elementBody)
	wantStatus(t, rec, http.StatusCreated)
	wantCORS(t, rec, origin)
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	var m marks.Mark
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m.ID != "M-1" || m.Number != 1 || m.SchemaVersion != marks.SchemaVersion || m.CreatedAt == "" {
		t.Errorf("server-set fields wrong: %+v", m)
	}
	if m.Kind != marks.KindElement || m.URL != pageURL || m.Element == nil || m.Element.Tag != "button" {
		t.Errorf("mark = %+v", m)
	}
	saved, err := marks.New(s.dir).Get("M-1")
	if err != nil {
		t.Fatal(err)
	}
	if saved.CreatedAt != m.CreatedAt || saved.URL != m.URL {
		t.Errorf("response %+v differs from saved %+v", m, saved)
	}

	rec = s.post(boxBody)
	wantStatus(t, rec, http.StatusCreated)
	var box marks.Mark
	if err := json.Unmarshal(rec.Body.Bytes(), &box); err != nil {
		t.Fatal(err)
	}
	if box.ID != "M-2" || box.Kind != marks.KindBox || box.Box == nil || len(box.Box.Elements) != 1 || box.Element != nil {
		t.Errorf("box mark = %+v", box)
	}

	for _, name := range s.markFiles() {
		data, err := os.ReadFile(filepath.Join(config.MarksDir(s.dir), name))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(s.token)) {
			t.Errorf("%s contains the token", name)
		}
	}
}

func TestPostRejectsInvalidBodies(t *testing.T) {
	s := newTestServer(t)
	long := strings.Repeat("a", marks.MaxTextLength+1)
	elem := func(fn func(m map[string]any)) string { return edit(t, elementBody, fn) }
	cases := []struct{ name, body string }{
		{"not JSON", `{"kind":`},
		{"empty", ``},
		{"array", `[]`},
		{"unknown field", elem(func(m map[string]any) { m["comment"] = "x" })},
		{"nested unknown", elem(func(m map[string]any) { obj(m, "element")["color"] = "red" })},
		{"server id", elem(func(m map[string]any) { m["id"] = "M-9" })},
		{"server number", elem(func(m map[string]any) { m["number"] = 9 })},
		{"server created_at", elem(func(m map[string]any) { m["created_at"] = "2026-01-01T00:00:00Z" })},
		{"server schema_version", elem(func(m map[string]any) { m["schema_version"] = 1 })},
		{"wrong kind", elem(func(m map[string]any) { m["kind"] = "area" })},
		{"missing element", elem(func(m map[string]any) { delete(m, "element") })},
		{"missing box", edit(t, boxBody, func(m map[string]any) { delete(m, "box") })},
		{"element and box", elem(func(m map[string]any) { m["box"] = obj(mustMap(t, boxBody), "box") })},
		{"missing tag", elem(func(m map[string]any) { delete(obj(m, "element"), "tag") })},
		{"missing html_truncated", elem(func(m map[string]any) { delete(obj(m, "element"), "html_truncated") })},
		{"missing viewport", elem(func(m map[string]any) { delete(m, "viewport") })},
		{"missing user_agent", elem(func(m map[string]any) { delete(m, "user_agent") })},
		{"negative width", elem(func(m map[string]any) { obj(obj(m, "element"), "rect")["width"] = -1 })},
		{"string rect", elem(func(m map[string]any) { obj(obj(m, "element"), "rect")["x"] = "1" })},
		{"zero screen", elem(func(m map[string]any) { obj(m, "screen")["width"] = 0 })},
		{"long text", elem(func(m map[string]any) { obj(m, "element")["text"] = long })},
		{"url fragment", elem(func(m map[string]any) { m["url"] = "http://localhost:3000/pricing#faq" })},
		{"relative url", elem(func(m map[string]any) { m["url"] = "/pricing" })},
	}
	for _, c := range cases {
		rec := s.post(c.body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400; body %s", c.name, rec.Code, rec.Body.String())
			continue
		}
		wantError(t, rec, http.StatusBadRequest)
	}
	if files := s.markFiles(); len(files) != 0 {
		t.Fatalf("invalid bodies were saved: %v", files)
	}
}

func mustMap(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestPostNonASCIITextAtLimit(t *testing.T) {
	s := newTestServer(t)
	text := strings.Repeat("ü", marks.MaxTextLength)
	html := strings.Repeat("😀", marks.MaxHTMLLength)
	body := edit(t, elementBody, func(m map[string]any) {
		obj(m, "element")["text"] = text
		obj(m, "element")["html"] = html
	})
	if len(body) > MaxBodySize {
		t.Fatal("test body too large")
	}
	rec := s.post(body)
	wantStatus(t, rec, http.StatusCreated)
}

func TestPostBodyTooLarge(t *testing.T) {
	s := newTestServer(t)
	pad := strings.Repeat("a", MaxBodySize)
	body := edit(t, elementBody, func(m map[string]any) { m["title"] = pad })
	wantError(t, s.post(body), http.StatusRequestEntityTooLarge)

	// A body of exactly the limit is read in full and then judged on content.
	exact := edit(t, elementBody, func(m map[string]any) { m["title"] = "" })
	exact = strings.Replace(exact, `"title":""`, `"title":"`+strings.Repeat("a", MaxBodySize-len(exact))+`"`, 1)
	if len(exact) != MaxBodySize {
		t.Fatalf("exact body is %d bytes", len(exact))
	}
	wantStatus(t, s.post(exact), http.StatusCreated)

	if files := s.markFiles(); len(files) != 2 { // .highest and M-1.json
		t.Fatalf("files = %v", files)
	}
}

func TestPostRejectsBodyContainingToken(t *testing.T) {
	s := newTestServer(t)
	tok := s.token
	elem := func(fn func(m map[string]any)) string { return edit(t, elementBody, fn) }
	// Escaping a middle character splits the raw token at a backslash, which is
	// not a base64url character, so the raw body can never contain the token.
	mid := len(tok) / 2
	escapedTitle := tok[:mid] + `\u00` + hexByte(tok[mid]) + tok[mid+1:]
	escaped := strings.Replace(elementBody, `"title": "Pricing"`, `"title": "`+escapedTitle+`"`, 1)
	if strings.Contains(escaped, tok) || !strings.Contains(escaped, escapedTitle) {
		t.Fatal("escaped body should hold the token only in escaped form")
	}
	var decoded struct{ Title string }
	if err := json.Unmarshal([]byte(escaped), &decoded); err != nil || decoded.Title != tok {
		t.Fatalf("escaped title should decode to the token: err %v", err)
	}
	cases := []struct{ name, body string }{
		{"title", elem(func(m map[string]any) { m["title"] = "see " + tok })},
		{"element.text", elem(func(m map[string]any) { obj(m, "element")["text"] = tok })},
		{"element.html", elem(func(m map[string]any) { obj(m, "element")["html"] = `<a href="/#gmark=` + tok + `">x</a>` })},
		{"url", elem(func(m map[string]any) { m["url"] = "http://localhost:3000/?t=" + tok })},
		{"box element", edit(t, boxBody, func(m map[string]any) {
			obj(m, "box")["elements"].([]any)[0].(map[string]any)["selector"] = "#" + tok
		})},
		{"user_agent", elem(func(m map[string]any) { m["user_agent"] = tok })},
		{"client_hints", elem(func(m map[string]any) { obj(m, "client_hints")["platform"] = tok })},
		{"JSON escape", escaped},
	}
	for _, c := range cases {
		rec := s.post(c.body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400; body %s", c.name, rec.Code, rec.Body.String())
			continue
		}
		msg := wantError(t, rec, http.StatusBadRequest)
		if !strings.Contains(msg, "token") || strings.Contains(msg, tok) {
			t.Errorf("%s: error message %q", c.name, msg)
		}
	}
	if files := s.markFiles(); len(files) != 0 {
		t.Fatalf("bodies containing the token were saved: %v", files)
	}
	if strings.Contains(s.logs.String(), s.token) {
		t.Error("log contains the token")
	}
}

func hexByte(b byte) string {
	const digits = "0123456789ABCDEF"
	return string([]byte{digits[b>>4], digits[b&0xf]})
}

func TestListFiltersByExactURL(t *testing.T) {
	s := newTestServer(t)
	other := edit(t, elementBody, func(m map[string]any) { m["url"] = "http://localhost:3000/pricing" })
	for _, body := range []string{elementBody, other, elementBody, boxBody} {
		wantStatus(t, s.post(body), http.StatusCreated)
	}

	rec := s.list(pageURL)
	wantStatus(t, rec, http.StatusOK)
	wantCORS(t, rec, origin)
	var list []marks.Mark
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != "M-1" || list[1].ID != "M-3" {
		t.Fatalf("list = %+v", list)
	}

	rec = s.list("http://localhost:3000/pricing")
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list) != 1 || list[0].ID != "M-2" {
		t.Fatalf("list = %+v, %v", list, err)
	}

	for _, page := range []string{"http://localhost:3000/nothing", pageURL + "&x=1", "http://localhost:3000/pricing?plan=PRO"} {
		rec := s.list(page)
		wantStatus(t, rec, http.StatusOK)
		if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
			t.Errorf("%s: got %s, want []", page, got)
		}
	}

	wantError(t, s.do(http.MethodGet, "/marks", origin, s.token, ""), http.StatusBadRequest)
	wantError(t, s.do(http.MethodGet, "/marks?url=", origin, s.token, ""), http.StatusBadRequest)
}

func TestListWithoutMarksDirectory(t *testing.T) {
	s := newTestServer(t)
	rec := s.list(pageURL)
	wantStatus(t, rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
		t.Fatalf("got %s, want []", got)
	}
}

func TestListReportsBrokenMarkFile(t *testing.T) {
	s := newTestServer(t)
	wantStatus(t, s.post(elementBody), http.StatusCreated)
	broken := filepath.Join(config.MarksDir(s.dir), "M-1.json")
	if err := os.WriteFile(broken, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	msg := wantError(t, s.list(pageURL), http.StatusInternalServerError)
	if strings.Contains(msg, s.dir) {
		t.Errorf("error response reveals file paths: %q", msg)
	}
	if !strings.Contains(s.logs.String(), broken) {
		t.Errorf("log should name the broken file: %q", s.logs.String())
	}
}

func TestOverHTTP(t *testing.T) {
	s := newTestServer(t)
	srv := httptest.NewServer(s.handler)
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/marks", strings.NewReader(elementBody))
	req.Header.Set("Origin", origin)
	req.Header.Set(TokenHeader, s.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != origin {
		t.Errorf("Access-Control-Allow-Origin = %q", got)
	}
}

// notifyScript writes an executable notify command that appends one line per
// run to runs: its arguments, the GMARK_ variables, and whether the mark
// file already held the mark when it ran. It then exits with status.
func notifyScript(t *testing.T, runs string, status int) []string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "notify.sh")
	body := `#!/bin/sh
saved=no
grep -q "\"id\": \"$GMARK_MARK_ID\"" "$GMARK_MARK_FILE" && saved=yes
echo "args=$* event=$GMARK_EVENT id=$GMARK_MARK_ID file=$GMARK_MARK_FILE saved=$saved" >> "$1"
exit ` + strconv.Itoa(status) + "\n"
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	return []string{path, runs}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestNotifyRunsOncePerNewMark(t *testing.T) {
	runs := filepath.Join(t.TempDir(), "runs")
	s := newTestServerWithNotify(t, &config.Notify{Command: notifyScript(t, runs, 0), Timeout: 5 * time.Second})

	wantStatus(t, s.post(elementBody), http.StatusCreated)
	wantStatus(t, s.post(boxBody), http.StatusCreated)
	// Requests that create no mark never notify.
	wantStatus(t, s.post(`{"kind":"nope"}`), http.StatusBadRequest)
	wantStatus(t, s.do(http.MethodPost, "/marks", origin, "wrong", elementBody), http.StatusUnauthorized)
	wantStatus(t, s.list(pageURL), http.StatusOK)
	s.notify.Wait()

	marksDir := config.MarksDir(s.dir)
	if !filepath.IsAbs(marksDir) {
		t.Fatalf("test data directory %q is not absolute", marksDir)
	}
	var want []string
	for _, id := range []string{"M-1", "M-2"} {
		file := filepath.Join(marksDir, id+".json")
		want = append(want, "args="+runs+" "+id+" event=new_mark id="+id+" file="+file+" saved=yes")
	}
	lines := strings.Split(strings.TrimSpace(readFile(t, runs)), "\n")
	sort.Strings(lines)
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("notify runs:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	if s.logs.Len() != 0 {
		t.Errorf("unexpected log output: %q", s.logs.String())
	}
}

func TestNotifyFailureKeepsMark(t *testing.T) {
	runs := filepath.Join(t.TempDir(), "runs")
	s := newTestServerWithNotify(t, &config.Notify{Command: notifyScript(t, runs, 1), Timeout: 5 * time.Second})

	rec := s.post(elementBody)
	wantStatus(t, rec, http.StatusCreated)
	s.notify.Wait()

	if got := s.logs.String(); !strings.Contains(got, "M-1") || !strings.Contains(got, "exit status 1") {
		t.Errorf("log should report the failed notify for M-1: %q", got)
	}
	if got := strings.Count(readFile(t, runs), "\n"); got != 1 {
		t.Errorf("notify ran %d times, want 1 (no retry)", got)
	}
	m, err := marks.New(s.dir).Get("M-1")
	if err != nil {
		t.Fatalf("mark lost after failed notify: %v", err)
	}
	stored, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(stored), strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("mark changed after failed notify:\n%s\nwant:\n%s", got, want)
	}
	list := s.list(pageURL)
	wantStatus(t, list, http.StatusOK)
	if !strings.Contains(list.Body.String(), `"M-1"`) {
		t.Errorf("list misses M-1: %s", list.Body.String())
	}
}

func TestNoTokenScript(t *testing.T) {
	s := newNoTokenServer(t)
	rec := s.do(http.MethodGet, "/gmark.js", "", "", "")
	wantStatus(t, rec, http.StatusOK)
	body := rec.Body.Bytes()
	if !bytes.Equal(body, overlay.ScriptFor(false)) || !bytes.Contains(body, []byte("var REQUIRE_TOKEN = false;")) {
		t.Error("script should be served with REQUIRE_TOKEN = false")
	}
	if bytes.Contains(body, []byte(s.token)) {
		t.Error("script contains the token")
	}
}

func TestNoTokenAcceptsListedOriginWithoutToken(t *testing.T) {
	s := newNoTokenServer(t)
	other, _ := config.NewToken()
	// No token, the right token, and a wrong token (say, an old one still
	// stored in a browser) are all accepted: the token header is ignored.
	for i, tok := range []string{"", s.token, other} {
		rec := s.do(http.MethodPost, "/marks", origin, tok, elementBody)
		wantStatus(t, rec, http.StatusCreated)
		wantCORS(t, rec, origin)
		if !strings.Contains(rec.Body.String(), `"M-`+strconv.Itoa(i+1)+`"`) {
			t.Errorf("POST %d: body %s", i, rec.Body.String())
		}

		rec = s.do(http.MethodGet, "/marks?url="+url.QueryEscape(pageURL), otherOrigin, tok, "")
		wantStatus(t, rec, http.StatusOK)
		wantCORS(t, rec, otherOrigin)
		var list []map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list) != i+1 {
			t.Errorf("GET %d: %d marks, err %v", i, len(list), err)
		}
	}

	for _, method := range []string{http.MethodDelete, http.MethodPut} {
		rec := s.do(method, "/marks", origin, "", "")
		wantError(t, rec, http.StatusMethodNotAllowed)
	}
	if strings.Contains(s.logs.String(), s.token) {
		t.Error("log contains the token")
	}
}

func TestNoTokenKeepsOriginChecks(t *testing.T) {
	s := newNoTokenServer(t)
	bad := []string{"", "http://evil.example", "http://localhost:3001", "http://localhost:3000/", "null", "*"}
	for _, o := range bad {
		for _, tok := range []string{"", s.token} {
			for _, method := range []string{http.MethodOptions, http.MethodGet, http.MethodPost} {
				rec := s.do(method, "/marks?url="+url.QueryEscape(pageURL), o, tok, elementBody)
				wantError(t, rec, http.StatusForbidden)
				wantNoCORS(t, rec)
			}
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/marks?url=x", nil)
	req.Header.Add("Origin", origin)
	req.Header.Add("Origin", otherOrigin)
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)
	wantError(t, rec, http.StatusForbidden)

	if files := s.markFiles(); len(files) != 0 {
		t.Fatalf("marks saved from a rejected origin: %v", files)
	}
}

func TestNoTokenStillRejectsBodyContainingToken(t *testing.T) {
	s := newNoTokenServer(t)
	body := edit(t, elementBody, func(m map[string]any) { m["title"] = "see " + s.token })
	rec := s.do(http.MethodPost, "/marks", origin, "", body)
	msg := wantError(t, rec, http.StatusBadRequest)
	if !strings.Contains(msg, "token") || strings.Contains(msg, s.token) {
		t.Errorf("error message %q", msg)
	}
	if files := s.markFiles(); len(files) != 0 {
		t.Fatalf("body containing the token was saved: %v", files)
	}

	// Without a token file there is no token to refuse, and marks still save.
	if err := os.Remove(config.TokenPath(s.dir)); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, s.do(http.MethodPost, "/marks", origin, "", elementBody), http.StatusCreated)
	wantStatus(t, s.do(http.MethodGet, "/marks?url=x", origin, "", ""), http.StatusOK)
}

// In no-token mode only a missing token file lets POST /marks skip the body
// check. Any other token file problem means the body cannot be checked, so
// POST is refused; GET does not need the token and still works.
func TestNoTokenBadTokenFileRejectsPost(t *testing.T) {
	cases := map[string]func(path string) error{
		"unreadable": func(p string) error { os.Remove(p); return os.Mkdir(p, 0o700) },
		"empty":      func(p string) error { return os.WriteFile(p, nil, 0o600) },
		"not b64":    func(p string) error { return os.WriteFile(p, []byte(strings.Repeat("!", 43)+"\n"), 0o600) },
	}
	for name, breakFile := range cases {
		t.Run(name, func(t *testing.T) {
			s := newNoTokenServer(t)
			if err := breakFile(config.TokenPath(s.dir)); err != nil {
				t.Fatal(err)
			}
			withToken := edit(t, elementBody, func(m map[string]any) { m["title"] = "see " + s.token })
			for _, body := range []string{elementBody, withToken} {
				rec := s.do(http.MethodPost, "/marks", origin, "", body)
				wantError(t, rec, http.StatusInternalServerError)
				wantCORS(t, rec, origin)
			}
			if files := s.markFiles(); len(files) != 0 {
				t.Fatalf("marks saved while the body could not be checked: %v", files)
			}
			wantStatus(t, s.do(http.MethodGet, "/marks?url=x", origin, "", ""), http.StatusOK)
			logs := s.logs.String()
			if !strings.Contains(logs, "token") {
				t.Errorf("token file problem not logged: %q", logs)
			}
			if strings.Contains(logs, s.token) {
				t.Error("log contains the token")
			}
		})
	}
}
