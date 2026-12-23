package mcp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/vacuumware/gmark/internal/marks"
)

const elementBody = `{
  "kind": "element",
  "url": "http://localhost:3000/pricing",
  "element": {
    "selector": "button.primary", "tag": "button", "text": "Choose Pro",
    "html": "<button class=\"primary\">Choose Pro</button>", "html_truncated": false,
    "rect": { "x": 24, "y": 612, "width": 160, "height": 44 }
  },
  "viewport": { "width": 412, "height": 915, "device_pixel_ratio": 2.625, "scroll_x": 0, "scroll_y": 480 },
  "screen": { "width": 412, "height": 915 },
  "user_agent": "Mozilla/5.0"
}`

func newServer(t *testing.T, urls ...string) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	store := marks.New(dir)
	for _, u := range urls {
		m, err := marks.Decode([]byte(strings.Replace(elementBody, "http://localhost:3000/pricing", u, 1)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Create(*m); err != nil {
			t.Fatal(err)
		}
	}
	return New(dir), dir
}

// exchange sends the given lines and returns the decoded replies.
func exchange(t *testing.T, s *Server, lines ...string) []map[string]any {
	t.Helper()
	var out strings.Builder
	if err := s.Serve(strings.NewReader(strings.Join(lines, "\n")), &out); err != nil {
		t.Fatal(err)
	}
	var replies []map[string]any
	if out.Len() == 0 {
		return replies
	}
	if !strings.HasSuffix(out.String(), "\n") {
		t.Errorf("output does not end with a newline: %q", out.String())
	}
	for _, line := range strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n") {
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("reply is not one JSON object per line: %q", line)
		}
		if r["jsonrpc"] != "2.0" {
			t.Errorf("reply without jsonrpc 2.0: %q", line)
		}
		replies = append(replies, r)
	}
	return replies
}

func one(t *testing.T, s *Server, line string) map[string]any {
	t.Helper()
	replies := exchange(t, s, line)
	if len(replies) != 1 {
		t.Fatalf("got %d replies, want 1: %v", len(replies), replies)
	}
	return replies[0]
}

func call(t *testing.T, s *Server, name, args string) (string, bool) {
	t.Helper()
	r := one(t, s, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`)
	result, ok := r["result"].(map[string]any)
	if !ok {
		t.Fatalf("tools/call %s: no result: %v", name, r)
	}
	content := result["content"].([]any)
	if len(content) != 1 || content[0].(map[string]any)["type"] != "text" {
		t.Fatalf("tools/call %s: want one text content item: %v", name, content)
	}
	return content[0].(map[string]any)["text"].(string), result["isError"] == true
}

func errorCode(t *testing.T, r map[string]any) float64 {
	t.Helper()
	e, ok := r["error"].(map[string]any)
	if !ok {
		t.Fatalf("want a JSON-RPC error, got %v", r)
	}
	return e["code"].(float64)
}

func TestInitialize(t *testing.T) {
	s, _ := newServer(t)
	for _, tc := range [][2]string{
		{"2025-06-18", "2025-06-18"},
		{"2025-03-26", ProtocolVersion},
		{"2024-11-05", "2024-11-05"},
		{"1999-01-01", ProtocolVersion},
		{"", ProtocolVersion},
	} {
		requested, want := tc[0], tc[1]
		r := one(t, s, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"`+requested+`","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
		if r["id"] != 1.0 {
			t.Errorf("id = %v, want 1", r["id"])
		}
		result := r["result"].(map[string]any)
		if result["protocolVersion"] != want {
			t.Errorf("requested %q: protocolVersion %v, want %s", requested, result["protocolVersion"], want)
		}
		if _, ok := result["capabilities"].(map[string]any)["tools"]; !ok {
			t.Errorf("capabilities lack tools: %v", result["capabilities"])
		}
		if result["serverInfo"].(map[string]any)["name"] != "gmark" {
			t.Errorf("serverInfo: %v", result["serverInfo"])
		}
	}
}

func TestNotificationsAndResponsesGetNoReply(t *testing.T) {
	s, _ := newServer(t)
	replies := exchange(t, s,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":3}}`,
		`{"jsonrpc":"2.0","id":9,"result":{}}`,
		``,
		`{"jsonrpc":"2.0","id":"p","method":"ping"}`,
	)
	if len(replies) != 1 || replies[0]["id"] != "p" {
		t.Fatalf("want only the ping reply, got %v", replies)
	}
	if result, ok := replies[0]["result"].(map[string]any); !ok || len(result) != 0 {
		t.Errorf("ping result = %v, want {}", replies[0]["result"])
	}
}

func TestLastLineWithoutNewline(t *testing.T) {
	s, _ := newServer(t)
	var out strings.Builder
	if err := s.Serve(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != `{"jsonrpc":"2.0","id":1,"result":{}}`+"\n" {
		t.Fatalf("got %q", out.String())
	}
}

func TestHandleMatchesServe(t *testing.T) {
	s, _ := newServer(t, "http://localhost:3000/pricing")
	for _, tc := range []struct {
		msg     string
		invalid bool
	}{
		{`{"jsonrpc":"2.0","id":1,"method":"ping"}`, false},
		{`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_mark","arguments":{"id":"M-1"}}}`, false},
		{`{"jsonrpc":"2.0","id":3,"method":"nope"}`, false},
		{`{"jsonrpc":"1.0","id":4,"method":"ping"}`, true},
		{`[{"jsonrpc":"2.0","id":5,"method":"ping"}]`, true},
		{`{}`, true},
		{`{"jsonrpc":"2.0"}`, true},
		{`{"method":"notifications/initialized"}`, true},
		{`{"jsonrpc":"2.0","id":7}`, true},
		{`{"jsonrpc":"2.0","result":{}}`, true},
		{`{"jsonrpc":"2.0","id":7,"result":{},"error":{"code":1,"message":"x"}}`, true},
		{`{oops`, true},
		{``, true},
		{"  \n", true},
	} {
		reply, invalid, err := s.Handle([]byte(tc.msg))
		if err != nil {
			t.Fatalf("%q: %v", tc.msg, err)
		}
		if invalid != tc.invalid {
			t.Errorf("%q: invalid %v, want %v", tc.msg, invalid, tc.invalid)
		}
		if strings.TrimSpace(tc.msg) == "" {
			continue // stdio skips blank lines
		}
		var out strings.Builder
		if err := s.Serve(strings.NewReader(tc.msg+"\n"), &out); err != nil {
			t.Fatal(err)
		}
		if string(reply)+"\n" != out.String() {
			t.Errorf("%q: Handle %q, Serve %q", tc.msg, reply, out.String())
		}
	}
	for _, msg := range []string{
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":9,"result":{}}`,
	} {
		if reply, invalid, err := s.Handle([]byte(msg)); reply != nil || invalid || err != nil {
			t.Errorf("%q: got %q, %v, %v; want no reply", msg, reply, invalid, err)
		}
	}
}

func TestSupportedVersion(t *testing.T) {
	for v, want := range map[string]bool{"2025-06-18": true, "2024-11-05": true, "2025-03-26": false, "": false} {
		if SupportedVersion(v) != want {
			t.Errorf("SupportedVersion(%q) = %v, want %v", v, !want, want)
		}
	}
}

func TestToolsList(t *testing.T) {
	s, _ := newServer(t)
	r := one(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	list := r["result"].(map[string]any)["tools"].([]any)
	schemas := map[string]map[string]any{}
	for _, item := range list {
		tool := item.(map[string]any)
		if tool["description"] == "" {
			t.Errorf("%v has no description", tool["name"])
		}
		schemas[tool["name"].(string)] = tool["inputSchema"].(map[string]any)
	}
	if len(schemas) != 4 {
		t.Fatalf("tools: %v", list)
	}

	pp := schemas["propose_preview"]
	if pp["type"] != "object" || !reflect.DeepEqual(pp["required"], []any{"id", "summary"}) || pp["additionalProperties"] != false {
		t.Errorf("propose_preview schema: %v", pp)
	}
	props := pp["properties"].(map[string]any)
	for _, name := range []string{"id", "summary", "css", "script"} {
		if p, ok := props[name].(map[string]any); !ok || p["type"] != "string" {
			t.Errorf("propose_preview %s: %v", name, props[name])
		}
	}

	ls := schemas["list_marks"]
	if ls["type"] != "object" || ls["required"] != nil {
		t.Errorf("list_marks schema: %v", ls)
	}
	if url := ls["properties"].(map[string]any)["url"].(map[string]any); url["type"] != "string" {
		t.Errorf("list_marks url: %v", url)
	}
	for _, name := range []string{"get_mark", "delete_mark"} {
		sc := schemas[name]
		if sc["type"] != "object" || !reflect.DeepEqual(sc["required"], []any{"id"}) {
			t.Errorf("%s schema: %v", name, sc)
		}
		id := sc["properties"].(map[string]any)["id"].(map[string]any)
		if id["type"] != "string" || id["pattern"] != "^M-[1-9][0-9]*$" {
			t.Errorf("%s id schema: %v", name, id)
		}
	}
}

func TestListMarks(t *testing.T) {
	s, _ := newServer(t, "http://localhost:3000/a", "http://localhost:3000/b", "http://localhost:3000/a")

	ids := func(text string) []string {
		var list []marks.Mark
		if err := json.Unmarshal([]byte(text), &list); err != nil {
			t.Fatalf("not a JSON list of marks: %q", text)
		}
		got := []string{}
		for _, m := range list {
			got = append(got, m.ID)
		}
		return got
	}
	for _, tc := range []struct {
		args string
		want []string
	}{
		{`{}`, []string{"M-1", "M-2", "M-3"}},
		{`null`, []string{"M-1", "M-2", "M-3"}},
		{`{"url":"http://localhost:3000/a"}`, []string{"M-1", "M-3"}},
		{`{"url":"http://localhost:3000/b"}`, []string{"M-2"}},
		{`{"url":"http://localhost:3000/a?x"}`, []string{}},
	} {
		text, isErr := call(t, s, "list_marks", tc.args)
		if isErr {
			t.Fatalf("%s: error %q", tc.args, text)
		}
		if got := ids(text); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.args, got, tc.want)
		}
	}

	text, isErr := call(t, s, "list_marks", `{"url":5}`)
	if !isErr || text == "" {
		t.Errorf("non-string url: %q, isError %v", text, isErr)
	}
	text, isErr = call(t, s, "list_marks", `{"page":"x"}`)
	if !isErr || !strings.Contains(text, "page") {
		t.Errorf("unknown argument: %q, isError %v", text, isErr)
	}
	// An explicit empty url is not the same as leaving the filter out.
	text, isErr = call(t, s, "list_marks", `{"url":""}`)
	if !isErr || strings.Contains(text, "M-1") {
		t.Errorf("empty url: %q, isError %v", text, isErr)
	}
	// An explicit null url is not the same as leaving the filter out.
	text, isErr = call(t, s, "list_marks", `{"url":null}`)
	if !isErr || strings.Contains(text, "M-") {
		t.Errorf("null url: %q, isError %v", text, isErr)
	}
	// Argument names match exactly, not case-insensitively.
	text, isErr = call(t, s, "list_marks", `{"URL":"http://localhost:3000/b"}`)
	if !isErr || strings.Contains(text, "M-1") {
		t.Errorf("wrong-case url: %q, isError %v", text, isErr)
	}
}

func TestListMarksWithoutMarksDirectory(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "missing"))
	if text, isErr := call(t, s, "list_marks", `{}`); isErr || text != "[]" {
		t.Fatalf("got %q, isError %v", text, isErr)
	}
}

func TestGetMark(t *testing.T) {
	s, dir := newServer(t, "http://localhost:3000/pricing")
	text, isErr := call(t, s, "get_mark", `{"id":"M-1"}`)
	if isErr {
		t.Fatalf("error: %q", text)
	}
	want, err := marks.New(dir).Get("M-1")
	if err != nil {
		t.Fatal(err)
	}
	var got marks.Saved
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(&got, want) {
		t.Errorf("got %+v, want %+v", got, *want)
	}
	if !strings.Contains(text, `<button class=\"primary\">`) {
		t.Errorf("HTML should stay readable in the text: %s", text)
	}
}

func TestDeleteMark(t *testing.T) {
	s, dir := newServer(t, "http://localhost:3000/pricing", "http://localhost:3000/pricing")
	text, isErr := call(t, s, "delete_mark", `{"id":"M-2"}`)
	if isErr || !strings.Contains(text, "M-2") {
		t.Fatalf("got %q, isError %v", text, isErr)
	}
	if _, err := os.Stat(filepath.Join(dir, "marks", "M-2.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("mark file still there: %v", err)
	}
	if text, _ := call(t, s, "list_marks", `{}`); strings.Contains(text, "M-2") {
		t.Errorf("deleted mark still listed: %s", text)
	}

	// The deleted number is never reused.
	m, _ := marks.Decode([]byte(elementBody))
	created, err := marks.New(dir).Create(*m)
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "M-3" {
		t.Errorf("new mark after delete got %s, want M-3", created.ID)
	}
}

func TestNotFoundAndInvalidIDs(t *testing.T) {
	s, dir := newServer(t, "http://localhost:3000/pricing")
	for _, tool := range []string{"get_mark", "delete_mark"} {
		text, isErr := call(t, s, tool, `{"id":"M-9"}`)
		if !isErr || text != "Mark M-9 not found." {
			t.Errorf("%s missing: %q, isError %v", tool, text, isErr)
		}
		for _, args := range []string{`{"id":"M-01"}`, `{"id":"m-1"}`, `{"id":"M-0"}`, `{"id":"../config"}`, `{"id":7}`, `{"id":null}`, `{}`, `{"id":"M-1","x":1}`, `{"ID":"M-1"}`, `{"Id":"M-1"}`, `{"iD":"M-1"}`, `[]`, `"M-1"`} {
			text, isErr := call(t, s, tool, args)
			if !isErr || text == "" {
				t.Errorf("%s %s: %q, isError %v", tool, args, text, isErr)
			}
		}
	}
	if _, err := marks.New(dir).Get("M-1"); err != nil {
		t.Errorf("invalid calls changed the store: %v", err)
	}
}

func TestBrokenMarkFileIsToolError(t *testing.T) {
	s, dir := newServer(t, "http://localhost:3000/pricing")
	if err := os.WriteFile(filepath.Join(dir, "marks", "M-4.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ tool, args string }{{"list_marks", `{}`}, {"get_mark", `{"id":"M-4"}`}} {
		if text, isErr := call(t, s, tc.tool, tc.args); !isErr || !strings.Contains(text, "M-4.json") {
			t.Errorf("%s: %q, isError %v", tc.tool, text, isErr)
		}
	}
}

func TestProtocolErrors(t *testing.T) {
	s, _ := newServer(t)
	cases := []struct {
		line string
		code float64
		id   any
	}{
		{`{"jsonrpc":"2.0","id":1,"method":"resources/list"}`, codeMethodNotFound, 1.0},
		{`{"jsonrpc":"2.0","id":"a","method":"tools/call","params":{"name":"rm"}}`, codeInvalidParams, "a"},
		{`{"jsonrpc":"2.0","id":2,"method":"tools/call"}`, codeInvalidParams, 2.0},
		{`{"jsonrpc":"2.0","id":3,"method":"initialize","params":[]}`, codeInvalidParams, 3.0},
		{`{"id":4,"method":"ping"}`, codeInvalidRequest, 4.0},
		{`{"jsonrpc":"2.0","id":null,"method":"ping"}`, codeInvalidRequest, nil},
		{`{"jsonrpc":"2.0","id":{},"method":"ping"}`, codeInvalidRequest, nil},
		{`{"jsonrpc":"2.0","id":5,"method":3}`, codeInvalidRequest, nil},
		{`{"jsonrpc":"2.0","method":"notifications/initialized","params":42}`, codeInvalidRequest, nil},
		{`{"jsonrpc":"2.0","id":7,"error":false}`, codeInvalidRequest, 7.0},
		{`{"jsonrpc":"2.0","id":8,"error":{"code":1}}`, codeInvalidRequest, 8.0},
		{`{"jsonrpc":"2.0","id":9,"result":[]}`, codeInvalidRequest, 9.0},
		{`{"jsonrpc":"2.0","id":10,"method":"ping","params":true}`, codeInvalidRequest, 10.0},
		{`[{"jsonrpc":"2.0","id":6,"method":"ping"}]`, codeInvalidRequest, nil},
		{`{"jsonrpc":`, codeParseError, nil},
		{`not json`, codeParseError, nil},
	}
	for _, tc := range cases {
		r := one(t, s, tc.line)
		if got := errorCode(t, r); got != tc.code {
			t.Errorf("%s: code %v, want %v", tc.line, got, tc.code)
		}
		if r["id"] != tc.id {
			t.Errorf("%s: id %v, want %v", tc.line, r["id"], tc.id)
		}
	}

	// The server keeps going after errors.
	replies := exchange(t, s, `garbage`, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	if len(replies) != 2 || replies[1]["result"] == nil {
		t.Fatalf("server stopped after an error: %v", replies)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

func TestWriteFailureStops(t *testing.T) {
	s, _ := newServer(t)
	err := s.Serve(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"), failingWriter{})
	if err == nil || !strings.Contains(err.Error(), "broken pipe") {
		t.Fatalf("got %v", err)
	}
}
