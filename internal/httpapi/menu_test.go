package httpapi

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vacuumware/gmark/internal/config"
	"github.com/vacuumware/gmark/internal/marks"
)

// send sends a request with a raw body and content type. Empty origin,
// token, or contentType leaves that header out.
func (s *testServer) send(method, path, origin, token, contentType string, body io.Reader) *httptest.ResponseRecorder {
	s.t.Helper()
	req := httptest.NewRequest(method, path, body)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if token != "" {
		req.Header.Set(TokenHeader, token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)
	return rec
}

func (s *testServer) addVoice(id, contentType, body string) *httptest.ResponseRecorder {
	s.t.Helper()
	return s.send(http.MethodPost, "/marks/"+id+"/voice", origin, s.token, contentType, strings.NewReader(body))
}

func (s *testServer) folder(id string) string { return filepath.Join(config.MarksDir(s.dir), id) }

func (s *testServer) wantNoUploads() {
	s.t.Helper()
	for _, name := range s.markFiles() {
		if strings.HasPrefix(name, ".upload-") {
			s.t.Errorf("upload file left: %s", name)
		}
	}
}

func decodeSaved(t *testing.T, rec *httptest.ResponseRecorder) marks.Saved {
	t.Helper()
	var m marks.Saved
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("cannot decode %q: %v", rec.Body.String(), err)
	}
	return m
}

func TestDeleteMarkRemovesVoiceNotesAndPreviews(t *testing.T) {
	s := newTestServer(t)
	wantStatus(t, s.postParts(part{"mark", "", elementBody}, voicePart("audio/webm", "a")), http.StatusCreated)
	wantStatus(t, s.post(elementBody), http.StatusCreated)
	preview := filepath.Join(s.folder("M-1"), "preview-1.json")
	if err := os.WriteFile(preview, []byte(`{"schema_version":1,"number":1,"order":1,"summary":"x","css":"a{}","script":""}`), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := s.send(http.MethodDelete, "/marks/M-1", origin, s.token, "", nil)
	wantStatus(t, rec, http.StatusNoContent)
	wantCORS(t, rec, origin)
	if rec.Body.Len() != 0 {
		t.Errorf("body = %q, want none", rec.Body.String())
	}
	if !slices.Equal(s.markFiles(), []string{".highest", "M-2.json"}) {
		t.Errorf("marks directory = %v", s.markFiles())
	}
	wantError(t, s.send(http.MethodDelete, "/marks/M-1", origin, s.token, "", nil), http.StatusNotFound)
	wantError(t, s.send(http.MethodDelete, "/marks/M-9", origin, s.token, "", nil), http.StatusNotFound)
}

func TestListIncludesStoredPreviews(t *testing.T) {
	s := newTestServer(t)
	wantStatus(t, s.post(elementBody), http.StatusCreated)
	if err := os.Mkdir(s.folder("M-1"), 0o700); err != nil {
		t.Fatal(err)
	}
	preview := filepath.Join(s.folder("M-1"), "preview-1.json")
	if err := os.WriteFile(preview, []byte(`{"schema_version":1,"number":1,"order":4,"created_at":"2026-12-23T10:00:00Z","summary":"Make it green","css":"a{}","script":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := s.list(pageURL)
	wantStatus(t, rec, http.StatusOK)
	var got []marks.Saved
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := []marks.Preview{{SchemaVersion: 1, Number: 1, Order: 4, CreatedAt: "2026-12-23T10:00:00Z", Summary: "Make it green", CSS: "a{}"}}
	if len(got) != 1 || !slices.Equal(got[0].Previews, want) {
		t.Errorf("reply = %s", rec.Body.String())
	}
}

func TestAddVoiceNote(t *testing.T) {
	s := newTestServer(t)
	wantStatus(t, s.post(elementBody), http.StatusCreated)

	rec := s.addVoice("M-1", "audio/ogg; codecs=opus", "first")
	wantStatus(t, rec, http.StatusCreated)
	wantCORS(t, rec, origin)
	rec = s.addVoice("M-1", "audio/webm", "second note")
	wantStatus(t, rec, http.StatusCreated)
	got := decodeSaved(t, rec)
	want := []marks.VoiceNote{
		{Number: 1, File: "voice-1.ogg", Type: "audio/ogg", Bytes: 5},
		{Number: 2, File: "voice-2.webm", Type: "audio/webm", Bytes: 11},
	}
	if got.ID != "M-1" || got.Element == nil || !slices.Equal(noTimes(t, got.VoiceNotes), want) || got.Previews == nil {
		t.Errorf("reply = %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"path"`) || strings.Contains(rec.Body.String(), s.dir) {
		t.Errorf("reply reveals file paths: %s", rec.Body.String())
	}
	if data := readFile(t, filepath.Join(s.folder("M-1"), "voice-2.webm")); data != "second note" {
		t.Errorf("voice-2.webm = %q", data)
	}
	s.wantNoUploads()
}

func TestAddVoiceNoteRejects(t *testing.T) {
	for _, tc := range []struct {
		name, id, contentType, body string
		status                      int
	}{
		{"missing mark", "M-2", "audio/webm", "a", http.StatusNotFound},
		{"unsupported type", "M-1", "audio/wav", "a", http.StatusUnsupportedMediaType},
		{"missing type", "M-1", "", "a", http.StatusUnsupportedMediaType},
		{"video type", "M-1", "video/webm", "a", http.StatusUnsupportedMediaType},
		{"multipart", "M-1", "multipart/form-data; boundary=x", "a", http.StatusUnsupportedMediaType},
		{"empty", "M-1", "audio/webm", "", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t)
			wantStatus(t, s.post(elementBody), http.StatusCreated)
			wantError(t, s.addVoice(tc.id, tc.contentType, tc.body), tc.status)
			if !slices.Equal(s.markFiles(), []string{".highest", "M-1.json"}) {
				t.Errorf("marks directory = %v", s.markFiles())
			}
		})
	}

	t.Run("over 50 MiB", func(t *testing.T) {
		s := newTestServer(t)
		wantStatus(t, s.post(elementBody), http.StatusCreated)
		body := io.LimitReader(zeros{}, marks.MaxVoiceBytes+1)
		wantError(t, s.send(http.MethodPost, "/marks/M-1/voice", origin, s.token, "audio/webm", body), http.StatusRequestEntityTooLarge)
		if !slices.Equal(s.markFiles(), []string{".highest", "M-1.json"}) {
			t.Errorf("marks directory = %v", s.markFiles())
		}
	})

	t.Run("missing mark is refused before the body is read", func(t *testing.T) {
		s := newTestServer(t)
		body := &countingReader{r: strings.NewReader("audio")}
		wantError(t, s.send(http.MethodPost, "/marks/M-1/voice", origin, s.token, "audio/webm", body), http.StatusNotFound)
		if body.n != 0 {
			t.Errorf("%d body bytes read", body.n)
		}
		s.wantNoUploads()
	})
}

type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

func TestAddVoiceNoteUploadSyncFailureSavesNothing(t *testing.T) {
	for _, step := range []string{"upload-sync", "upload-close"} {
		t.Run(step, func(t *testing.T) {
			s := newTestServer(t)
			wantStatus(t, s.post(elementBody), http.StatusCreated)
			steps := setFailpoint(t, step)
			wantError(t, s.addVoice("M-1", "audio/webm", "a"), http.StatusInternalServerError)
			if slices.Contains(*steps, "voice-rename") {
				t.Errorf("AddVoice was called: %v", *steps)
			}
			if !slices.Equal(s.markFiles(), []string{".highest", "M-1.json"}) {
				t.Errorf("marks directory = %v", s.markFiles())
			}
		})
	}
}

func TestUnconfirmedAddVoiceAndDeleteAre500(t *testing.T) {
	s := newTestServer(t)
	wantStatus(t, s.post(elementBody), http.StatusCreated)

	setFailpoint(t, "marks-sync")
	if msg := wantError(t, s.addVoice("M-1", "audio/webm", "a"), http.StatusInternalServerError); msg != "a voice note on M-1 was saved but not confirmed on disk" {
		t.Errorf("message = %q", msg)
	}
	marks.Failpoint = nil
	if m, err := marks.New(s.dir).Get("M-1"); err != nil || len(m.VoiceNotes) != 1 {
		t.Errorf("the unconfirmed voice note should stay: %+v, %v", m, err)
	}

	setFailpoint(t, "delete-sync")
	msg := wantError(t, s.send(http.MethodDelete, "/marks/M-1", origin, s.token, "", nil), http.StatusInternalServerError)
	if msg != "mark M-1 was deleted but not confirmed on disk" {
		t.Errorf("message = %q", msg)
	}
	if strings.Contains(msg, s.dir) {
		t.Errorf("message reveals a path: %q", msg)
	}
	if !slices.Contains(s.markFiles(), "M-1") {
		t.Error("the folder of an unconfirmed delete should be kept")
	}
}

func TestNotifyRunsOncePerNewVoiceNote(t *testing.T) {
	runs := filepath.Join(t.TempDir(), "runs")
	s := newTestServerWithNotify(t, &config.Notify{Command: voiceNotifyScript(t, runs), Timeout: 5 * time.Second})
	wantStatus(t, s.post(elementBody), http.StatusCreated)
	s.notify.Wait()

	wantStatus(t, s.addVoice("M-1", "audio/webm", "a"), http.StatusCreated)
	s.notify.Wait()
	wantStatus(t, s.addVoice("M-1", "audio/ogg", "b"), http.StatusCreated)
	// Requests that add no voice note never notify, and nor do previews,
	// deletes, or reads.
	wantError(t, s.addVoice("M-9", "audio/webm", "a"), http.StatusNotFound)
	wantError(t, s.addVoice("M-1", "audio/wav", "a"), http.StatusUnsupportedMediaType)
	wantError(t, s.addVoice("M-1", "audio/webm", ""), http.StatusBadRequest)
	wantError(t, s.send(http.MethodPost, "/marks/M-1/voice", origin, "wrong", "audio/webm", strings.NewReader("a")), http.StatusUnauthorized)
	wantStatus(t, s.send(http.MethodGet, "/marks/M-1/voice/1", origin, s.token, "", nil), http.StatusOK)
	wantStatus(t, s.list(pageURL), http.StatusOK)
	s.notify.Wait()
	wantStatus(t, s.send(http.MethodDelete, "/marks/M-1", origin, s.token, "", nil), http.StatusNoContent)
	s.notify.Wait()

	want := "new_mark M-1: \n" +
		"voice_note M-1: voice-1.webm \n" +
		"voice_note M-1: voice-1.webm voice-2.ogg \n"
	if got := readFile(t, runs); got != want {
		t.Errorf("notify runs:\n%s\nwant:\n%s", got, want)
	}
	if s.logs.Len() != 0 {
		t.Errorf("unexpected log output: %q", s.logs.String())
	}
}

func TestNotifyForVoiceNoteArgumentsAndFailure(t *testing.T) {
	runs := filepath.Join(t.TempDir(), "runs")
	s := newTestServerWithNotify(t, &config.Notify{Command: notifyScript(t, runs, 1), Timeout: 5 * time.Second})
	wantStatus(t, s.post(elementBody), http.StatusCreated)
	s.notify.Wait()
	s.logs.Reset()

	rec := s.addVoice("M-1", "audio/webm", "a")
	wantStatus(t, rec, http.StatusCreated)
	s.notify.Wait()

	file := filepath.Join(config.MarksDir(s.dir), "M-1.json")
	lines := strings.Split(strings.TrimSpace(readFile(t, runs)), "\n")
	if want := "args=" + runs + " M-1 event=voice_note id=M-1 file=" + file + " saved=yes"; len(lines) != 2 || lines[1] != want {
		t.Errorf("notify runs:\n%s\nwant the second to be:\n%s", strings.Join(lines, "\n"), want)
	}
	if got := s.logs.String(); !strings.Contains(got, "voice_note on M-1") || !strings.Contains(got, "exit status 1") {
		t.Errorf("log should report the failed notify for the voice note on M-1: %q", got)
	}
	if m, err := marks.New(s.dir).Get("M-1"); err != nil || len(m.VoiceNotes) != 1 {
		t.Errorf("voice note lost after failed notify: %+v, %v", m, err)
	}
}

func TestUnconfirmedVoiceNoteDoesNotNotify(t *testing.T) {
	runs := filepath.Join(t.TempDir(), "runs")
	s := newTestServerWithNotify(t, &config.Notify{Command: voiceNotifyScript(t, runs), Timeout: 5 * time.Second})
	wantStatus(t, s.post(elementBody), http.StatusCreated)
	s.notify.Wait()

	setFailpoint(t, "marks-sync")
	wantError(t, s.addVoice("M-1", "audio/webm", "a"), http.StatusInternalServerError)
	marks.Failpoint = nil
	s.notify.Wait()
	if got := readFile(t, runs); got != "new_mark M-1: \n" {
		t.Errorf("notify runs = %q", got)
	}
}

func TestServeVoiceNote(t *testing.T) {
	s := newTestServer(t)
	wantStatus(t, s.postParts(part{"mark", "", elementBody}, voicePart("audio/webm", "webm bytes"), voicePart("audio/mp4", "mp4 bytes")), http.StatusCreated)
	wantStatus(t, s.post(elementBody), http.StatusCreated)

	rec := s.send(http.MethodGet, "/marks/M-1/voice/2", origin, s.token, "", nil)
	wantStatus(t, rec, http.StatusOK)
	wantCORS(t, rec, origin)
	if rec.Body.String() != "mp4 bytes" {
		t.Errorf("body = %q", rec.Body.String())
	}
	for k, v := range map[string]string{
		"Content-Type":           "audio/mp4",
		"Cache-Control":          "no-store",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if got := s.send(http.MethodGet, "/marks/M-1/voice/1", origin, s.token, "", nil).Header().Get("Content-Type"); got != "audio/webm" {
		t.Errorf("Content-Type of voice 1 = %q", got)
	}

	for _, path := range []string{"/marks/M-1/voice/3", "/marks/M-2/voice/1", "/marks/M-3/voice/1"} {
		wantError(t, s.send(http.MethodGet, path, origin, s.token, "", nil), http.StatusNotFound)
	}
}

func TestMarkPathsReject(t *testing.T) {
	s := newTestServer(t)
	wantStatus(t, s.postParts(part{"mark", "", elementBody}, voicePart("audio/webm", "a")), http.StatusCreated)
	for _, path := range []string{
		"/marks/M-01", "/marks/M-0", "/marks/m-1", "/marks/X-1", "/marks/M-1/", "/marks/M-1/other",
		"/marks/M-1/voice/0", "/marks/M-1/voice/01", "/marks/M-1/voice/+1", "/marks/M-1/voice/x", "/marks/M-1/voice/1/x",
	} {
		wantError(t, s.send(http.MethodDelete, path, origin, s.token, "", nil), http.StatusNotFound)
		wantError(t, s.send(http.MethodGet, path, origin, s.token, "", nil), http.StatusNotFound)
	}
	for _, tc := range []struct{ method, path, allow string }{
		{http.MethodGet, "/marks/M-1", "DELETE, OPTIONS"},
		{http.MethodPost, "/marks/M-1", "DELETE, OPTIONS"},
		{http.MethodGet, "/marks/M-1/voice", "POST, OPTIONS"},
		{http.MethodDelete, "/marks/M-1/voice", "POST, OPTIONS"},
		{http.MethodPost, "/marks/M-1/voice/1", "GET, OPTIONS"},
		{http.MethodDelete, "/marks/M-1/voice/1", "GET, OPTIONS"},
	} {
		rec := s.send(tc.method, tc.path, origin, s.token, "audio/webm", strings.NewReader("a"))
		wantError(t, rec, http.StatusMethodNotAllowed)
		wantCORS(t, rec, origin)
		if got := rec.Header().Get("Allow"); got != tc.allow {
			t.Errorf("%s %s: Allow = %q, want %q", tc.method, tc.path, got, tc.allow)
		}
	}
	if !slices.Equal(s.markFiles(), []string{".highest", "M-1", "M-1.json"}) {
		t.Errorf("marks directory = %v", s.markFiles())
	}
}

// markRequests are the requests on one saved mark, each of which would
// succeed with the right origin and token.
var markRequests = []struct{ method, path, contentType, body string }{
	{http.MethodPost, "/marks/M-1/voice", "audio/webm", "a"},
	{http.MethodGet, "/marks/M-1/voice/1", "", ""},
	{http.MethodDelete, "/marks/M-1", "", ""},
}

func TestMarkPathsCheckOriginThenToken(t *testing.T) {
	s := newTestServer(t)
	wantStatus(t, s.postParts(part{"mark", "", elementBody}, voicePart("audio/webm", "a")), http.StatusCreated)
	before := s.markFiles()
	voiceFiles := func() int {
		entries, err := os.ReadDir(s.folder("M-1"))
		if err != nil {
			t.Fatal(err)
		}
		return len(entries)
	}

	for _, r := range markRequests {
		for _, o := range []string{"", "http://evil.example", "null"} {
			// The origin is checked first, even with the right token.
			rec := s.send(r.method, r.path, o, s.token, r.contentType, strings.NewReader(r.body))
			wantError(t, rec, http.StatusForbidden)
			wantNoCORS(t, rec)
		}
		for _, tok := range []string{"", "wrong", s.token + "x"} {
			rec := s.send(r.method, r.path, origin, tok, r.contentType, strings.NewReader(r.body))
			wantError(t, rec, http.StatusUnauthorized)
			wantCORS(t, rec, origin)
		}
		// Unknown and invalid paths are not revealed before the checks.
		wantError(t, s.send(r.method, "/marks/M-01", "http://evil.example", s.token, "", nil), http.StatusForbidden)
		wantError(t, s.send(r.method, "/marks/M-01", origin, "wrong", "", nil), http.StatusUnauthorized)

		req := httptest.NewRequest(http.MethodOptions, r.path, nil)
		req.Header.Set("Origin", otherOrigin)
		req.Header.Set("Access-Control-Request-Method", r.method)
		rec := httptest.NewRecorder()
		s.handler.ServeHTTP(rec, req)
		wantStatus(t, rec, http.StatusNoContent)
		wantCORS(t, rec, otherOrigin)
	}
	if !slices.Equal(s.markFiles(), before) || voiceFiles() != 1 {
		t.Errorf("rejected requests changed the marks: %v", s.markFiles())
	}

	for _, r := range markRequests {
		rec := s.send(r.method, r.path, origin, s.token, r.contentType, strings.NewReader(r.body))
		if rec.Code >= 300 {
			t.Errorf("%s %s with the token: %d %s", r.method, r.path, rec.Code, rec.Body.String())
		}
	}
}

func TestMarkPathsWithoutRequiredToken(t *testing.T) {
	s := newNoTokenServer(t)
	wantStatus(t, s.send(http.MethodPost, "/marks", origin, "", "application/json", strings.NewReader(elementBody)), http.StatusCreated)
	for _, r := range markRequests {
		rec := s.send(r.method, r.path, "http://evil.example", "", r.contentType, strings.NewReader(r.body))
		wantError(t, rec, http.StatusForbidden)
		wantNoCORS(t, rec)
	}
	for _, r := range markRequests {
		rec := s.send(r.method, r.path, origin, "", r.contentType, strings.NewReader(r.body))
		if rec.Code >= 300 {
			t.Fatalf("%s %s without a token: %d %s", r.method, r.path, rec.Code, rec.Body.String())
		}
		wantCORS(t, rec, origin)
	}
	if slices.Contains(s.markFiles(), "M-1.json") || slices.Contains(s.markFiles(), "M-1") {
		t.Errorf("marks directory = %v", s.markFiles())
	}
}

func TestSlowVoiceNoteUploadOutlastsServerTimeouts(t *testing.T) {
	s := newTestServer(t)
	wantStatus(t, s.post(elementBody), http.StatusCreated)
	addr := slowServer(t, s)
	if status := slowPost(t, s, addr, "/marks/M-1/voice", strings.Repeat("a", 4096), "audio/webm"); status != http.StatusCreated {
		t.Fatalf("slow voice note upload: status %d, want 201", status)
	}
	if m, err := marks.New(s.dir).Get("M-1"); err != nil || len(m.VoiceNotes) != 1 || m.VoiceNotes[0].Bytes != 4096 {
		t.Errorf("M-1 = %+v, %v", m, err)
	}
}

func TestSlowVoiceNoteDownloadOutlastsServerWriteTimeout(t *testing.T) {
	s := newTestServer(t)
	wantStatus(t, s.post(elementBody), http.StatusCreated)
	// Larger than the socket buffers, so the server must wait for the reader.
	const size = 32 << 20
	store := marks.New(s.dir)
	u, err := store.WriteUpload(io.LimitReader(zeros{}, size), ".webm")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddVoice("M-1", u); err != nil {
		t.Fatal(err)
	}
	addr := slowServer(t, s)

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "GET /marks/M-1/voice/1 HTTP/1.1\r\nHost: %s\r\nOrigin: %s\r\n%s: %s\r\nConnection: close\r\n\r\n", addr, origin, TokenHeader, s.token)
	time.Sleep(800 * time.Millisecond)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	n, err := io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK || n != size || err != nil {
		t.Errorf("slow download: status %d, %d of %d bytes, %v", resp.StatusCode, n, size, err)
	}
}

func TestBadTokenFileDoesNotBlockVoiceNotesWithoutRequiredToken(t *testing.T) {
	s := newNoTokenServer(t)
	wantStatus(t, s.send(http.MethodPost, "/marks", origin, "", "application/json", strings.NewReader(elementBody)), http.StatusCreated)
	// Voice notes are audio, not text, so they are never checked for the token.
	if err := os.WriteFile(config.TokenPath(s.dir), []byte("not a token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, s.send(http.MethodPost, "/marks/M-1/voice", origin, "", "audio/webm", strings.NewReader("a")), http.StatusCreated)
	if _, err := os.Stat(filepath.Join(s.folder("M-1"), "voice-1.webm")); errors.Is(err, os.ErrNotExist) {
		t.Error("voice note not saved")
	}
}
