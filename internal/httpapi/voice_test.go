package httpapi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vacuumware/gmark/internal/config"
	"github.com/vacuumware/gmark/internal/marks"
)

type part struct{ name, contentType, body string }

func voicePart(contentType, body string) part { return part{"voice", contentType, body} }

// multipartBody encodes parts as multipart/form-data and returns the body
// and its Content-Type.
func multipartBody(t *testing.T, parts ...part) (string, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, p := range parts {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename="blob"`, p.name))
		if p.contentType != "" {
			h.Set("Content-Type", p.contentType)
		}
		pw, err := w.CreatePart(h)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(pw, p.body)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String(), w.FormDataContentType()
}

func (s *testServer) postMultipart(body io.Reader, contentType, token string) *httptest.ResponseRecorder {
	s.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/marks", body)
	req.Header.Set("Origin", origin)
	if token != "" {
		req.Header.Set(TokenHeader, token)
	}
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)
	return rec
}

func (s *testServer) postParts(parts ...part) *httptest.ResponseRecorder {
	s.t.Helper()
	body, ct := multipartBody(s.t, parts...)
	return s.postMultipart(strings.NewReader(body), ct, s.token)
}

// wantNothingSaved checks that the marks directory holds no mark, folder, or
// upload file. .highest may have been raised.
func (s *testServer) wantNothingSaved() {
	s.t.Helper()
	for _, name := range s.markFiles() {
		if name != ".highest" {
			s.t.Errorf("left in marks directory: %s", name)
		}
	}
}

// noTimes checks that each note's created_at is UTC RFC 3339 in whole
// seconds, and returns a copy of notes without it, for comparing the rest.
func noTimes(t *testing.T, notes []marks.VoiceNote) []marks.VoiceNote {
	t.Helper()
	out := slices.Clone(notes)
	for i := range out {
		at, err := time.Parse(time.RFC3339, out[i].CreatedAt)
		if err != nil || at.UTC().Format(time.RFC3339) != out[i].CreatedAt {
			t.Errorf("voice note %d created_at = %q, want UTC RFC 3339 in whole seconds", out[i].Number, out[i].CreatedAt)
		}
		out[i].CreatedAt = ""
	}
	return out
}

func setFailpoint(t *testing.T, fail string) *[]string {
	t.Helper()
	var steps []string
	marks.Failpoint = func(step string) error {
		steps = append(steps, step)
		if step == fail {
			return errors.New("injected failure at " + step)
		}
		return nil
	}
	t.Cleanup(func() { marks.Failpoint = nil })
	return &steps
}

func TestPostMultipartSavesVoiceNotes(t *testing.T) {
	s := newTestServer(t)
	rec := s.postParts(
		part{"mark", "application/json", elementBody},
		voicePart("audio/webm;codecs=opus", "first note"),
		voicePart("audio/ogg", "second"),
	)
	wantStatus(t, rec, http.StatusCreated)
	wantCORS(t, rec, origin)
	if strings.Contains(rec.Body.String(), `"path"`) || strings.Contains(rec.Body.String(), s.dir) {
		t.Errorf("response reveals file paths: %s", rec.Body.String())
	}
	var got marks.Saved
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := []marks.VoiceNote{
		{Number: 1, File: "voice-1.webm", Type: "audio/webm", Bytes: 10},
		{Number: 2, File: "voice-2.ogg", Type: "audio/ogg", Bytes: 6},
	}
	if got.ID != "M-1" || !slices.Equal(noTimes(t, got.VoiceNotes), want) || got.Previews == nil {
		t.Errorf("saved = %+v", got)
	}
	folder := filepath.Join(config.MarksDir(s.dir), "M-1")
	for i, name := range []string{"voice-1.webm", "voice-2.ogg"} {
		if data := readFile(t, filepath.Join(folder, name)); data != []string{"first note", "second"}[i] {
			t.Errorf("%s = %q", name, data)
		}
	}
	if !slices.Equal(s.markFiles(), []string{".highest", "M-1", "M-1.json"}) {
		t.Errorf("marks directory = %v", s.markFiles())
	}

	list := s.list(pageURL)
	wantStatus(t, list, http.StatusOK)
	var listed []marks.Saved
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil || len(listed) != 1 || !slices.Equal(noTimes(t, listed[0].VoiceNotes), want) {
		t.Errorf("list = %s, %v", list.Body.String(), err)
	}
	if strings.Contains(list.Body.String(), `"path"`) {
		t.Errorf("list reveals file paths: %s", list.Body.String())
	}
}

func TestEveryMarkHasVoiceNotesAndPreviewsArrays(t *testing.T) {
	s := newTestServer(t)
	for _, rec := range []*httptest.ResponseRecorder{
		s.post(elementBody),
		s.postParts(part{"mark", "", elementBody}, voicePart("audio/mp4", "x")),
	} {
		wantStatus(t, rec, http.StatusCreated)
		var m map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		if _, ok := m["voice_notes"].([]any); !ok {
			t.Errorf("voice_notes = %v", m["voice_notes"])
		}
		if p, ok := m["previews"].([]any); !ok || len(p) != 0 {
			t.Errorf("previews = %v", m["previews"])
		}
	}
	var list []map[string]any
	if err := json.Unmarshal(s.list(pageURL).Body.Bytes(), &list); err != nil || len(list) != 2 {
		t.Fatalf("list = %v, %v", list, err)
	}
	for _, m := range list {
		if _, ok := m["voice_notes"].([]any); !ok {
			t.Errorf("%v: voice_notes = %v", m["id"], m["voice_notes"])
		}
		if _, ok := m["previews"].([]any); !ok {
			t.Errorf("%v: previews = %v", m["id"], m["previews"])
		}
	}
}

func TestVoiceNotesCarryCreatedAtFromTheirFile(t *testing.T) {
	s := newTestServer(t)
	wantStatus(t, s.postParts(part{"mark", "", elementBody}, voicePart("audio/webm", "first")), http.StatusCreated)
	at := time.Date(2026, 12, 24, 9, 30, 15, 250e6, time.UTC)
	if err := os.Chtimes(filepath.Join(s.folder("M-1"), "voice-1.webm"), at, at); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Truncate(time.Second)
	rec := s.addVoice("M-1", "audio/ogg", "second")
	wantStatus(t, rec, http.StatusCreated)

	for name, body := range map[string][]byte{"POST voice": rec.Body.Bytes(), "GET /marks": s.list(pageURL).Body.Bytes()} {
		var m map[string]any
		if name == "GET /marks" {
			var list []map[string]any
			if err := json.Unmarshal(body, &list); err != nil || len(list) != 1 {
				t.Fatalf("%s: %s, %v", name, body, err)
			}
			m = list[0]
		} else if err := json.Unmarshal(body, &m); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		notes, _ := m["voice_notes"].([]any)
		if len(notes) != 2 {
			t.Fatalf("%s: voice_notes = %v", name, m["voice_notes"])
		}
		first := notes[0].(map[string]any)
		var keys []string
		for k := range first {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if !slices.Equal(keys, []string{"bytes", "created_at", "file", "number", "type"}) {
			t.Errorf("%s: voice note fields = %v", name, keys)
		}
		if first["created_at"] != "2026-12-24T09:30:15Z" {
			t.Errorf("%s: voice-1 created_at = %v", name, first["created_at"])
		}
		second, err := time.Parse(time.RFC3339, notes[1].(map[string]any)["created_at"].(string))
		if err != nil || second.Before(start) || second.After(time.Now()) {
			t.Errorf("%s: voice-2 created_at = %v, %v", name, notes[1], err)
		}
	}
}

func TestPostMultipartRejects(t *testing.T) {
	mark := part{"mark", "application/json", elementBody}
	voice := voicePart("audio/webm", "audio")
	eleven := []part{mark}
	for i := 0; i < 11; i++ {
		eleven = append(eleven, voice)
	}
	ten := eleven[:11]
	big := part{"mark", "", strings.Replace(elementBody, `"title": "Pricing"`, `"title": "`+strings.Repeat("x", MaxBodySize)+`"`, 1)}
	for _, tc := range []struct {
		name   string
		parts  []part
		status int
	}{
		{"no parts", nil, http.StatusBadRequest},
		{"voice first", []part{voice, mark}, http.StatusBadRequest},
		{"mark only", []part{mark}, http.StatusBadRequest},
		{"eleven voice notes", eleven, http.StatusBadRequest},
		{"other part name", []part{mark, voice, {"note", "text/plain", "hi"}}, http.StatusBadRequest},
		{"unsupported type", []part{mark, voice, voicePart("audio/wav", "x")}, http.StatusUnsupportedMediaType},
		{"missing type", []part{mark, voicePart("", "x")}, http.StatusUnsupportedMediaType},
		{"video type", []part{mark, voicePart("video/webm", "x")}, http.StatusUnsupportedMediaType},
		{"empty voice note", []part{mark, voicePart("audio/webm", "")}, http.StatusBadRequest},
		{"invalid mark", []part{{"mark", "", `{"kind":"nope"}`}, voice}, http.StatusBadRequest},
		{"mark too large", []part{big, voice}, http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t)
			wantError(t, s.postParts(tc.parts...), tc.status)
			s.wantNothingSaved()
		})
	}

	t.Run("ten voice notes", func(t *testing.T) {
		s := newTestServer(t)
		wantStatus(t, s.postParts(ten...), http.StatusCreated)
	})
	t.Run("token in the mark", func(t *testing.T) {
		s := newTestServer(t)
		withToken := part{"mark", "", strings.Replace(elementBody, "Choose Pro", s.token, 1)}
		wantError(t, s.postParts(withToken, voice), http.StatusBadRequest)
		s.wantNothingSaved()
	})
	t.Run("wrong token", func(t *testing.T) {
		s := newTestServer(t)
		body, ct := multipartBody(t, mark, voice)
		wantError(t, s.postMultipart(strings.NewReader(body), ct, "wrong"), http.StatusUnauthorized)
		s.wantNothingSaved()
	})
}

func TestPostMultipartVoiceNoteOver50MiB(t *testing.T) {
	s := newTestServer(t)
	head, ct := multipartBody(t, part{"mark", "", elementBody})
	boundary := strings.TrimPrefix(ct, "multipart/form-data; boundary=")
	head = strings.TrimSuffix(head, "--"+boundary+"--\r\n")
	voiceHead := "--" + boundary + "\r\nContent-Disposition: form-data; name=\"voice\"; filename=\"blob\"\r\nContent-Type: audio/webm\r\n\r\n"
	body := io.MultiReader(
		strings.NewReader(head+voiceHead),
		io.LimitReader(zeros{}, marks.MaxVoiceBytes+1),
		strings.NewReader("\r\n--"+boundary+"--\r\n"),
	)
	wantError(t, s.postMultipart(body, ct, s.token), http.StatusRequestEntityTooLarge)
	s.wantNothingSaved()
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestFirstMultipartPostOnFreshDataDirectory(t *testing.T) {
	s := newTestServer(t)
	if _, err := os.Stat(config.MarksDir(s.dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("marks directory should not exist yet: %v", err)
	}
	wantStatus(t, s.postParts(part{"mark", "", elementBody}, voicePart("audio/webm", "a")), http.StatusCreated)
}

func TestPostMultipartWithoutRequiredToken(t *testing.T) {
	s := newNoTokenServer(t)
	body, ct := multipartBody(t, part{"mark", "", elementBody}, voicePart("audio/webm", "a"))
	wantStatus(t, s.postMultipart(strings.NewReader(body), ct, ""), http.StatusCreated)

	req := httptest.NewRequest(http.MethodPost, "/marks", strings.NewReader(body))
	req.Header.Set("Origin", "http://evil.example")
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)
	wantError(t, rec, http.StatusForbidden)
}

// voiceNotifyScript records, for each run, the event, the mark, the files in
// the mark's folder, and the names of any GMARK_ variables beyond the three
// in spec §7. It first clears the test's own GMARK_ variables until the test
// ends, so a developer's settings, which may hold secrets, never reach the
// command or a failure message.
func voiceNotifyScript(t *testing.T, runs string) []string {
	t.Helper()
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "GMARK_") {
			t.Setenv(name, "")
			os.Unsetenv(name)
		}
	}
	path := filepath.Join(t.TempDir(), "notify.sh")
	body := `#!/bin/sh
extra=$(env | grep '^GMARK_' | cut -d= -f1 | grep -v -x -e GMARK_EVENT -e GMARK_MARK_ID -e GMARK_MARK_FILE | tr '\n' ' ')
echo "$GMARK_EVENT $GMARK_MARK_ID: $(ls "$(dirname "$GMARK_MARK_FILE")/$GMARK_MARK_ID" | tr '\n' ' ')$extra" >> "$1"
`
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	return []string{path, runs}
}

func TestNotifyRunsOnceAfterVoiceNotesAreSaved(t *testing.T) {
	runs := filepath.Join(t.TempDir(), "runs")
	s := newTestServerWithNotify(t, &config.Notify{Command: voiceNotifyScript(t, runs), Timeout: 5 * time.Second})
	wantStatus(t, s.postParts(part{"mark", "", elementBody}, voicePart("audio/webm", "a"), voicePart("audio/webm", "b")), http.StatusCreated)
	wantStatus(t, s.postParts(part{"mark", "", elementBody}, voicePart("audio/wav", "a")), http.StatusUnsupportedMediaType)
	s.notify.Wait()
	if got := readFile(t, runs); got != "new_mark M-1: voice-1.webm voice-2.webm \n" {
		t.Errorf("notify runs = %q", got)
	}
}

func TestUnconfirmedCreateIs500WithoutNotify(t *testing.T) {
	for _, multi := range []bool{false, true} {
		t.Run(fmt.Sprintf("multipart=%v", multi), func(t *testing.T) {
			runs := filepath.Join(t.TempDir(), "runs")
			s := newTestServerWithNotify(t, &config.Notify{Command: notifyScript(t, runs, 0), Timeout: 5 * time.Second})
			setFailpoint(t, "publish-sync")
			var rec *httptest.ResponseRecorder
			if multi {
				rec = s.postParts(part{"mark", "", elementBody}, voicePart("audio/webm", "a"))
			} else {
				rec = s.post(elementBody)
			}
			if msg := wantError(t, rec, http.StatusInternalServerError); msg != "mark M-1 was saved but not confirmed on disk" {
				t.Errorf("message = %q", msg)
			}
			s.notify.Wait()
			if _, err := os.Stat(runs); !errors.Is(err, os.ErrNotExist) {
				t.Error("notify ran for an unconfirmed save")
			}
			marks.Failpoint = nil
			m, err := marks.New(s.dir).Get("M-1")
			if err != nil {
				t.Fatalf("the unconfirmed mark should stay: %v", err)
			}
			if multi && len(m.VoiceNotes) != 1 {
				t.Errorf("voice notes = %+v", m.VoiceNotes)
			}
		})
	}
}

func TestUploadSyncFailureSavesNothing(t *testing.T) {
	for _, step := range []string{"upload-sync", "upload-close"} {
		t.Run(step, func(t *testing.T) {
			s := newTestServer(t)
			steps := setFailpoint(t, step)
			wantError(t, s.postParts(part{"mark", "", elementBody}, voicePart("audio/webm", "a")), http.StatusInternalServerError)
			if slices.Contains(*steps, "write:.highest") {
				t.Errorf("Create was called: %v", *steps)
			}
			s.wantNothingSaved()
			if slices.Contains(s.markFiles(), ".highest") {
				t.Error(".highest was written")
			}
		})
	}
}

// slowServer starts the handler behind a real server with very short read
// and write timeouts, and returns its address.
func slowServer(t *testing.T, s *testServer) string {
	t.Helper()
	srv := httptest.NewUnstartedServer(s.handler)
	srv.Config.ReadTimeout = 300 * time.Millisecond
	srv.Config.WriteTimeout = 300 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

// slowPost sends the headers and half the body at once, then the rest after
// a pause longer than the server's timeouts. It returns the response status,
// or 0 if the server closed the connection without one.
func slowPost(t *testing.T, s *testServer, addr, path, body, contentType string) int {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: %s\r\nOrigin: %s\r\n%s: %s\r\nContent-Type: %s\r\nContent-Length: %d\r\nConnection: close\r\n\r\n",
		path, addr, origin, TokenHeader, s.token, contentType, len(body))
	half := len(body) / 2
	io.WriteString(conn, body[:half])
	time.Sleep(800 * time.Millisecond)
	io.WriteString(conn, body[half:]) // fails once the server has given up; the status says so
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestSlowMultipartUploadOutlastsServerTimeouts(t *testing.T) {
	s := newTestServer(t)
	addr := slowServer(t, s)
	body, ct := multipartBody(t, part{"mark", "", elementBody}, voicePart("audio/webm", strings.Repeat("a", 4096)))
	if status := slowPost(t, s, addr, "/marks", body, ct); status != http.StatusCreated {
		t.Fatalf("slow multipart upload: status %d, want 201", status)
	}
	// A JSON body keeps the server's own timeouts.
	if status := slowPost(t, s, addr, "/marks", elementBody, "application/json"); status == http.StatusCreated {
		t.Error("a slow JSON post outlasted the server's read timeout")
	}
	if n := len(s.markFiles()); n != 3 {
		t.Errorf("marks directory = %v, want only M-1", s.markFiles())
	}
}
