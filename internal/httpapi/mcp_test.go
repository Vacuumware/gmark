package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/vacuumware/gmark/internal/config"
)

const initializeBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`

// mcpRequest sends a request to /mcp. Empty origin or token leaves that
// header out; headers holds any others.
func (s *testServer) mcpRequest(method, origin, token, body string, headers ...string) *httptest.ResponseRecorder {
	s.t.Helper()
	req := httptest.NewRequest(method, "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if token != "" {
		req.Header.Set(TokenHeader, token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)
	return rec
}

func (s *testServer) mcpPost(body string) *httptest.ResponseRecorder {
	s.t.Helper()
	return s.mcpRequest(http.MethodPost, "", s.token, body)
}

// mcpReply checks a 200 JSON reply and decodes it.
func mcpReply(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	wantStatus(t, rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type %q, want application/json", ct)
	}
	var reply map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		t.Fatalf("reply is not JSON: %v: %s", err, rec.Body)
	}
	if reply["jsonrpc"] != "2.0" {
		t.Errorf("reply jsonrpc %v: %s", reply["jsonrpc"], rec.Body)
	}
	return reply
}

func TestMCPInitializeListAndCall(t *testing.T) {
	s := newTestServer(t)
	wantStatus(t, s.post(elementBody), http.StatusCreated)

	initReply := mcpReply(t, s.mcpPost(initializeBody))
	result := obj(initReply, "result")
	if result["protocolVersion"] != "2025-06-18" || obj(result, "serverInfo")["name"] != "gmark" {
		t.Fatalf("initialize result: %v", result)
	}

	list := mcpReply(t, s.mcpPost(`{"jsonrpc":"2.0","id":"two","method":"tools/list"}`))
	if list["id"] != "two" {
		t.Errorf("id %v, want two", list["id"])
	}
	var names []string
	for _, tool := range obj(list, "result")["tools"].([]any) {
		names = append(names, tool.(map[string]any)["name"].(string))
	}
	if got := strings.Join(names, ","); got != "list_marks,get_mark,delete_mark,propose_preview" {
		t.Errorf("tools %s", got)
	}

	get := mcpReply(t, s.mcpPost(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_mark","arguments":{"id":"M-1"}}}`))
	res := obj(get, "result")
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	if res["isError"] != false || !strings.Contains(text, `"id": "M-1"`) {
		t.Errorf("get_mark: %v", res)
	}

	del := mcpReply(t, s.mcpPost(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"delete_mark","arguments":{"id":"M-1"}}}`))
	if obj(del, "result")["isError"] != false {
		t.Errorf("delete_mark: %v", del)
	}
	wantStatus(t, s.do(http.MethodDelete, "/marks/M-1", origin, s.token, ""), http.StatusNotFound)
	if rec := s.mcpPost(initializeBody); rec.Header().Get("Mcp-Session-Id") != "" {
		t.Error("server sent Mcp-Session-Id")
	}
}

func TestMCPProposePreviewOverHTTP(t *testing.T) {
	s := newTestServer(t)
	wantStatus(t, s.post(elementBody), http.StatusCreated)
	reply := mcpReply(t, s.mcpPost(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"propose_preview","arguments":{"id":"M-1","summary":"Bigger button","css":"button{font-size:2em}"}}}`))
	if obj(reply, "result")["isError"] != false {
		t.Fatalf("propose_preview: %v", reply)
	}
	// The token check in propose_preview also applies over HTTP.
	reply = mcpReply(t, s.mcpPost(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"propose_preview","arguments":{"id":"M-1","summary":"x","script":"fetch('/?t=`+s.token+`')"}}}`))
	if obj(reply, "result")["isError"] != true {
		t.Fatalf("proposal containing the token accepted: %v", reply)
	}
}

func TestMCPNotificationsAndResponsesGet202(t *testing.T) {
	s := newTestServer(t)
	for _, body := range []string{
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1}}`,
		`{"jsonrpc":"2.0","id":7,"result":{}}`,
		`{"jsonrpc":"2.0","id":"a","error":{"code":-32601,"message":"no"}}`,
	} {
		rec := s.mcpPost(body)
		wantStatus(t, rec, http.StatusAccepted)
		if rec.Body.Len() != 0 {
			t.Errorf("%s: body %q, want none", body, rec.Body)
		}
	}
}

func TestMCPInvalidBodiesGet400(t *testing.T) {
	s := newTestServer(t)
	for _, tc := range []struct {
		body string
		code float64
	}{
		{``, -32700},
		{`{not json`, -32700},
		{`[` + initializeBody + `]`, -32600},
		{`"hello"`, -32600},
		{`{"jsonrpc":"2.0","id":{},"method":"ping"}`, -32600},
		{`{}`, -32600},
		{`{"jsonrpc":"2.0"}`, -32600},
		{`{"method":"notifications/initialized"}`, -32600},
		{`{"jsonrpc":"1.0","method":"notifications/initialized"}`, -32600},
		{`{"jsonrpc":"2.0","id":7}`, -32600},
		{`{"jsonrpc":"2.0","id":null,"method":"ping"}`, -32600},
		{`{"jsonrpc":"2.0","id":7,"result":{},"error":{"code":1,"message":"x"}}`, -32600},
		{`{"jsonrpc":"2.0","result":{}}`, -32600},
		{`{"jsonrpc":"2.0","method":"notifications/initialized","result":{}}`, -32600},
		// Malformed fields are refused before notifications and responses
		// are recognised, so they never get 202.
		{`{"jsonrpc":"2.0","method":"notifications/initialized","params":42}`, -32600},
		{`{"jsonrpc":"2.0","method":"notifications/initialized","params":"x"}`, -32600},
		{`{"jsonrpc":"2.0","method":"notifications/initialized","params":null}`, -32600},
		{`{"jsonrpc":"2.0","id":1,"error":false}`, -32600},
		{`{"jsonrpc":"2.0","id":1,"error":{}}`, -32600},
		{`{"jsonrpc":"2.0","id":1,"error":{"code":"1","message":"x"}}`, -32600},
		{`{"jsonrpc":"2.0","id":1,"error":{"code":1.5,"message":"x"}}`, -32600},
		{`{"jsonrpc":"2.0","id":1,"error":{"code":1,"message":2}}`, -32600},
		{`{"jsonrpc":"2.0","id":1,"result":42}`, -32600},
		{`{"jsonrpc":"2.0","id":1,"result":null}`, -32600},
		{`{"jsonrpc":"2.0","id":1,"method":"ping","params":42}`, -32600},
	} {
		body, code := tc.body, tc.code
		rec := s.mcpPost(body)
		wantStatus(t, rec, http.StatusBadRequest)
		var reply map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatalf("%q: reply is not JSON: %s", body, rec.Body)
		}
		if got := obj(reply, "error")["code"]; got != code {
			t.Errorf("%q: error code %v, want %v", body, got, code)
		}
	}
	// An unknown method is a valid request with a JSON-RPC error result.
	reply := mcpReply(t, s.mcpPost(`{"jsonrpc":"2.0","id":1,"method":"nope"}`))
	if obj(reply, "error")["code"] != float64(-32601) {
		t.Errorf("unknown method: %v", reply)
	}
}

func TestMCPOriginChecks(t *testing.T) {
	s := newTestServer(t)
	// Any Origin is refused, a listed one included, with or without the
	// token, and in both token modes.
	for _, srv := range []*testServer{s, newNoTokenServer(t)} {
		for _, o := range []string{origin, "https://evil.example", "null"} {
			for _, token := range []string{srv.token, ""} {
				rec := srv.mcpRequest(http.MethodPost, o, token, initializeBody)
				wantError(t, rec, http.StatusForbidden)
				wantNoCORS(t, rec)
			}
		}
	}
	// An empty Origin header is still an Origin header.
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(initializeBody))
	req.Header["Origin"] = []string{""}
	req.Header.Set(TokenHeader, s.token)
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)
	wantError(t, rec, http.StatusForbidden)
	wantNoCORS(t, rec)

	// The origin check comes before the method check, preflight included.
	for _, m := range []string{http.MethodOptions, http.MethodGet} {
		rec := s.mcpRequest(m, origin, s.token, "")
		wantError(t, rec, http.StatusForbidden)
		wantNoCORS(t, rec)
	}
	// Without an Origin header the request is served, with no CORS headers.
	rec = s.mcpRequest(http.MethodPost, "", s.token, initializeBody)
	mcpReply(t, rec)
	wantNoCORS(t, rec)
}

func TestMCPAlwaysNeedsToken(t *testing.T) {
	for name, s := range map[string]*testServer{
		"require_token true":  newTestServer(t),
		"require_token false": newNoTokenServer(t),
	} {
		t.Run(name, func(t *testing.T) {
			wantError(t, s.mcpRequest(http.MethodPost, "", "", initializeBody), http.StatusUnauthorized)
			wantError(t, s.mcpRequest(http.MethodPost, "", s.token+"x", initializeBody), http.StatusUnauthorized)
			wantError(t, s.mcpRequest(http.MethodPost, "", strings.ToUpper(s.token), initializeBody), http.StatusUnauthorized)
			// The token check comes before the method check.
			wantError(t, s.mcpRequest(http.MethodGet, "", "", ""), http.StatusUnauthorized)
			mcpReply(t, s.mcpPost(initializeBody))
		})
	}
}

func TestMCPTokenFileProblemsRejectEverything(t *testing.T) {
	s := newTestServer(t)
	if err := os.Remove(config.TokenPath(s.dir)); err != nil {
		t.Fatal(err)
	}
	wantError(t, s.mcpPost(initializeBody), http.StatusUnauthorized)

	broken := s.token[:len(s.token)-1]
	if err := os.WriteFile(config.TokenPath(s.dir), []byte(broken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantError(t, s.mcpRequest(http.MethodPost, "", broken, initializeBody), http.StatusUnauthorized)
	if strings.Contains(s.logs.String(), broken) {
		t.Error("logs contain the token file contents")
	}
}

func TestMCPRotationTakesEffectWithoutRestart(t *testing.T) {
	s := newTestServer(t)
	fresh, err := config.RotateToken(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	wantError(t, s.mcpPost(initializeBody), http.StatusUnauthorized)
	mcpReply(t, s.mcpRequest(http.MethodPost, "", fresh, initializeBody))
}

func TestMCPMethodNotAllowed(t *testing.T) {
	s := newTestServer(t)
	for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPut, http.MethodOptions} {
		rec := s.mcpRequest(method, "", s.token, "")
		wantError(t, rec, http.StatusMethodNotAllowed)
		if allow := rec.Header().Get("Allow"); allow != "POST" {
			t.Errorf("%s: Allow %q, want POST", method, allow)
		}
	}
}

func TestMCPBodyTooLarge(t *testing.T) {
	s := newTestServer(t)
	pad := strings.Repeat("a", MaxMCPBodySize)
	wantError(t, s.mcpPost(`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"_meta":{"pad":"`+pad+`"}}}`), http.StatusRequestEntityTooLarge)

	exact := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	exact += strings.Repeat(" ", MaxMCPBodySize-len(exact))
	mcpReply(t, s.mcpPost(exact))
}

func TestMCPProtocolVersionHeader(t *testing.T) {
	s := newTestServer(t)
	for _, v := range []string{"2025-06-18", "2024-11-05"} {
		mcpReply(t, s.mcpRequest(http.MethodPost, "", s.token, initializeBody, MCPVersionHeader, v))
	}
	for _, v := range []string{"1999-01-01", "", "latest"} {
		wantError(t, s.mcpRequest(http.MethodPost, "", s.token, initializeBody, MCPVersionHeader, v), http.StatusBadRequest)
	}
	// A session ID sent by the client is ignored.
	mcpReply(t, s.mcpRequest(http.MethodPost, "", s.token, initializeBody, "Mcp-Session-Id", "abc"))
}

func TestMCPNeverLogsToken(t *testing.T) {
	s := newTestServer(t)
	s.mcpRequest(http.MethodPost, "", s.token+"x", initializeBody)
	s.mcpRequest(http.MethodPost, "https://evil.example", s.token, initializeBody)
	s.mcpPost(initializeBody)
	s.mcpPost(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_mark","arguments":{"id":"M-9"}}}`)
	if err := os.WriteFile(config.TokenPath(s.dir), []byte("short\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.mcpPost(initializeBody)
	if s.logs.Len() == 0 {
		t.Fatal("expected the token file problem to be logged")
	}
	if strings.Contains(s.logs.String(), s.token) {
		t.Errorf("logs contain the token: %s", s.logs)
	}
}
