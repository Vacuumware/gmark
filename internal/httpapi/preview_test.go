package httpapi

import (
	"encoding/json"
	"net/http"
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
