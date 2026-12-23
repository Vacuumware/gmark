package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vacuumware/gmark/internal/marks"
)

func TestListReturnsPreviewsInOrder(t *testing.T) {
	s := newTestServer(t)
	wantStatus(t, s.post(elementBody), http.StatusCreated)
	wantStatus(t, s.post(elementBody), http.StatusCreated)
	store := marks.New(s.dir)
	for _, id := range []string{"M-2", "M-1"} {
		p, err := marks.NewPreview("Make it green", "#target { color: green; }", "", "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Propose(id, p); err != nil {
			t.Fatal(err)
		}
	}

	rec := s.list(pageURL)
	wantStatus(t, rec, http.StatusOK)
	var list []marks.Saved
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || len(list[0].Previews) != 1 || len(list[1].Previews) != 1 {
		t.Fatalf("list = %+v", list)
	}
	if list[0].Previews[0].Order != 2 || list[1].Previews[0].Order != 1 || list[0].Previews[0].CSS != "#target { color: green; }" {
		t.Errorf("previews = %+v, %+v", list[0].Previews, list[1].Previews)
	}
}

func proposeScript(t *testing.T, dir, id, script string) *marks.Preview {
	t.Helper()
	p, err := marks.NewPreview("Say hi", "", script, "")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := marks.New(dir).Propose(id, p)
	if err != nil {
		t.Fatal(err)
	}
	return stored
}

func TestPreviewScriptNeedsNoTokenOrOrigin(t *testing.T) {
	for name, s := range map[string]*testServer{"token": newTestServer(t), "no token": newNoTokenServer(t)} {
		wantStatus(t, s.post(elementBody), http.StatusCreated)
		p := proposeScript(t, s.dir, "M-1", "document.title = 'hi'; // last line")
		path := "/preview/" + p.GUID + ".js"
		for _, o := range []string{"", origin, "http://evil.example"} {
			rec := s.do(http.MethodGet, path, o, "", "")
			wantStatus(t, rec, http.StatusOK)
			hdr := rec.Header()
			if hdr.Get("Content-Type") != "text/javascript; charset=utf-8" || hdr.Get("Cache-Control") != "no-store" || hdr.Get("X-Content-Type-Options") != "nosniff" {
				t.Errorf("%s: headers = %v", name, hdr)
			}
			wantNoCORS(t, rec)
			want := "if (document.currentScript && document.currentScript.getAttribute(\"data-gmark-url\") === location.origin + location.pathname + location.search) {\n" +
				"(function () {\ndocument.title = 'hi'; // last line\n})();\n" +
				"document.currentScript.setAttribute(\"data-gmark-ran\", \"\");\n" +
				"} else if (document.currentScript) document.currentScript.setAttribute(\"data-gmark-skipped\", \"\");\n"
			if body := rec.Body.String(); body != want {
				t.Errorf("%s: body = %q, want %q", name, body, want)
			}
		}
		wantStatus(t, s.do(http.MethodHead, path, "", "", ""), http.StatusOK)
		wantError(t, s.do(http.MethodPost, path, "", "", ""), http.StatusMethodNotAllowed)
	}
}

func TestPreviewScriptNotFound(t *testing.T) {
	s := newTestServer(t)
	wantStatus(t, s.post(elementBody), http.StatusCreated)
	p := proposeScript(t, s.dir, "M-1", "1;")
	for _, path := range []string{
		"/preview/",
		"/preview/" + p.GUID,
		"/preview/" + p.GUID + ".json",
		"/preview/" + strings.ToUpper(p.GUID) + ".js",
		"/preview/M-1/1.js",
		"/preview/M-1.js",
		"/preview/x/" + p.GUID + ".js",
		"/preview/00000000-0000-4000-8000-000000000000.js",
	} {
		wantError(t, s.do(http.MethodGet, path, "", "", ""), http.StatusNotFound)
	}

	path := "/preview/" + p.GUID + ".js"
	wantStatus(t, s.do(http.MethodGet, path, "", "", ""), http.StatusOK)
	wantStatus(t, s.do(http.MethodDelete, "/marks/M-1", origin, s.token, ""), http.StatusNoContent)
	wantError(t, s.do(http.MethodGet, path, "", "", ""), http.StatusNotFound)
}

func TestListGivesOldScriptPreviewsAGUID(t *testing.T) {
	s := newTestServer(t)
	wantStatus(t, s.post(elementBody), http.StatusCreated)
	folder := marks.New(s.dir).FolderPath("M-1")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	old := `{"schema_version": 1, "number": 1, "order": 1, "created_at": "2026-12-23T10:00:00Z", "summary": "Old", "css": "", "script": "1;"}`
	if err := os.WriteFile(filepath.Join(folder, "preview-1.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := s.list(pageURL)
	wantStatus(t, rec, http.StatusOK)
	var list []marks.Saved
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	guid := list[0].Previews[0].GUID
	if !marks.ValidGUID(guid) {
		t.Fatalf("listed guid = %q", guid)
	}
	if data := readFile(t, filepath.Join(folder, "preview-1.json")); !strings.Contains(data, guid) {
		t.Errorf("preview file = %s; want the guid stored", data)
	}
	wantStatus(t, s.do(http.MethodGet, "/preview/"+guid+".js", "", "", ""), http.StatusOK)
}

func TestNoBrowserPathCreatesPreviews(t *testing.T) {
	for name, s := range map[string]*testServer{"token": newTestServer(t), "no token": newNoTokenServer(t)} {
		wantStatus(t, s.post(elementBody), http.StatusCreated)
		body := `{"summary":"x","css":"a{}","script":"alert(1)"}`
		for _, path := range []string{"/marks/M-1/preview", "/marks/M-1/previews", "/marks/M-1/preview/1"} {
			rec := s.send(http.MethodPost, path, origin, s.token, "application/json", strings.NewReader(body))
			if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s: POST %s = %d, want 404 or 405", name, path, rec.Code)
			}
		}
		m, err := marks.New(s.dir).Get("M-1")
		if err != nil || len(m.Previews) != 0 {
			t.Errorf("%s: M-1 = %+v, %v; want no previews", name, m, err)
		}
	}
}
