package marks

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProposeGivesScriptPreviewsAGUID(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	scripted, err := s.Propose("M-1", mustPreview(t, "Say hi", "", "document.title = 'hi';"))
	if err != nil {
		t.Fatal(err)
	}
	styled := mustPropose(t, s, "M-1")
	other, err := s.Propose("M-1", mustPreview(t, "Say hi again", "a{}", "document.title = 'hi';"))
	if err != nil {
		t.Fatal(err)
	}
	if !ValidGUID(scripted.GUID) || !ValidGUID(other.GUID) || scripted.GUID == other.GUID {
		t.Errorf("guids = %q, %q; want two different version 4 UUIDs", scripted.GUID, other.GUID)
	}
	if styled.GUID != "" {
		t.Errorf("CSS-only preview has guid %q", styled.GUID)
	}
	if data := readString(t, filepath.Join(s.FolderPath("M-1"), "preview-1.json")); !strings.Contains(data, `"guid": "`+scripted.GUID+`"`) {
		t.Errorf("preview-1.json = %s; want the guid", data)
	}
	if data := readString(t, filepath.Join(s.FolderPath("M-1"), "preview-2.json")); strings.Contains(data, "guid") {
		t.Errorf("preview-2.json = %s; want no guid", data)
	}
	m, err := s.Get("M-1")
	if err != nil || m.Previews[0].GUID != scripted.GUID || m.Previews[1].GUID != "" {
		t.Errorf("Get = %+v, %v", m, err)
	}
}

func TestPreviewScript(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	mustCreate(t, s, elementBody)
	p, err := s.Propose("M-2", mustPreview(t, "Say hi", "", "document.title = 'hi';"))
	if err != nil {
		t.Fatal(err)
	}
	if script, err := s.PreviewScript(p.GUID); err != nil || script != "document.title = 'hi';" {
		t.Errorf("PreviewScript = %q, %v", script, err)
	}
	for _, guid := range []string{"", "M-2", "../M-2", strings.ToUpper(p.GUID), "00000000-0000-4000-8000-000000000000"} {
		if _, err := s.PreviewScript(guid); !errors.Is(err, ErrNotFound) {
			t.Errorf("PreviewScript(%q) = %v, want ErrNotFound", guid, err)
		}
	}
	if err := s.Delete("M-2"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewScript(p.GUID); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete: PreviewScript = %v, want ErrNotFound", err)
	}
}

func TestPreviewScriptIgnoresOrphanFolders(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	p, err := s.Propose("M-1", mustPreview(t, "Say hi", "", "1;"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(s.Path("M-1")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewScript(p.GUID); !errors.Is(err, ErrNotFound) {
		t.Errorf("PreviewScript = %v, want ErrNotFound", err)
	}
}

// writeOldPreview writes a script preview as it was stored before guids.
func writeOldPreview(t *testing.T, s *Store, id string, k int, script string) string {
	t.Helper()
	folder := s.FolderPath(id)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, previewName(k))
	content := `{"schema_version": 1, "number": 1, "order": 1, "created_at": "2026-12-23T10:00:00Z", "summary": "Old", "css": "", "script": ` + `"` + script + `"}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOldScriptPreviewGetsAGUIDWhenListed(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	path := writeOldPreview(t, s, "M-1", 1, "1;")

	list, err := s.List("")
	if err != nil {
		t.Fatal(err)
	}
	guid := list[0].Previews[0].GUID
	if !ValidGUID(guid) {
		t.Fatalf("listed guid = %q", guid)
	}
	data := readString(t, path)
	for _, field := range []string{`"guid": "` + guid + `"`, `"summary": "Old"`, `"order": 1`, `"created_at": "2026-12-23T10:00:00Z"`, `"script": "1;"`} {
		if !strings.Contains(data, field) {
			t.Errorf("preview file %s lacks %s", data, field)
		}
	}
	if exists(filepath.Join(s.FolderPath("M-1"), previewTempName)) {
		t.Error("temporary preview file left behind")
	}
	m, err := s.Get("M-1")
	if err != nil || m.Previews[0].GUID != guid {
		t.Errorf("Get = %+v, %v; want the stored guid %s", m, err, guid)
	}
	if script, err := s.PreviewScript(guid); err != nil || script != "1;" {
		t.Errorf("PreviewScript = %q, %v", script, err)
	}
}

func TestOldScriptPreviewGetsAGUIDFromGet(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	path := writeOldPreview(t, s, "M-1", 1, "1;")
	m, err := s.Get("M-1")
	if err != nil || !ValidGUID(m.Previews[0].GUID) || !strings.Contains(readString(t, path), m.Previews[0].GUID) {
		t.Errorf("Get = %+v, %v; want a stored guid", m, err)
	}
}

func TestReadOnlyDataDirectoryStillLists(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	s := newStore(t)
	mustCreate(t, s, elementBody)
	path := writeOldPreview(t, s, "M-1", 1, "1;")
	dataDir := filepath.Dir(s.Dir())
	readOnly := []string{s.FolderPath("M-1"), s.Dir(), dataDir}
	for _, p := range append([]string{s.lockPath}, readOnly...) {
		if err := os.Chmod(p, 0o500); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, p := range append([]string{s.lockPath}, readOnly...) {
			os.Chmod(p, 0o700)
		}
	})

	list, err := s.List("")
	if err != nil || len(list) != 1 || len(list[0].Previews) != 1 || list[0].Previews[0].GUID != "" {
		t.Fatalf("read-only List = %+v, %v; want the preview without a guid", list, err)
	}
	if m, err := s.Get("M-1"); err != nil || m.Previews[0].GUID != "" {
		t.Errorf("read-only Get = %+v, %v", m, err)
	}

	for _, p := range append([]string{s.lockPath}, readOnly...) {
		if err := os.Chmod(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	list, err = s.List("")
	if err != nil || !ValidGUID(list[0].Previews[0].GUID) || !strings.Contains(readString(t, path), list[0].Previews[0].GUID) {
		t.Errorf("writable again: List = %+v, %v; want a stored guid", list, err)
	}
}

func TestReadOnlyDataDirectoryWithoutLockFileStillLists(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	s := newStore(t)
	mustCreate(t, s, elementBody)
	mustCreate(t, s, elementBody)
	path := writeOldPreview(t, s, "M-1", 1, "1;")
	if err := os.Remove(s.lockPath); err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Dir(s.Dir())
	readOnly := []string{s.FolderPath("M-1"), s.Dir(), dataDir}
	for _, p := range readOnly {
		if err := os.Chmod(p, 0o500); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, p := range readOnly {
			os.Chmod(p, 0o700)
		}
	})

	list, err := s.List("")
	if err != nil || len(list) != 2 || len(list[0].Previews) != 1 || list[0].Previews[0].GUID != "" {
		t.Fatalf("read-only List = %+v, %v; want both marks and the preview without a guid", list, err)
	}
	if m, err := s.Get("M-1"); err != nil || len(m.Previews) != 1 || m.Previews[0].GUID != "" {
		t.Errorf("read-only Get = %+v, %v; want the preview without a guid", m, err)
	}
	if exists(s.lockPath) {
		t.Error("marks.lock was created in the read-only data directory")
	}
	if strings.Contains(readString(t, path), "guid") {
		t.Error("a guid was stored in the read-only data directory")
	}

	for _, p := range readOnly {
		if err := os.Chmod(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	list, err = s.List("")
	if err != nil || !ValidGUID(list[0].Previews[0].GUID) || !strings.Contains(readString(t, path), list[0].Previews[0].GUID) {
		t.Errorf("writable again: List = %+v, %v; want a stored guid", list, err)
	}
}

func TestReadWaitsForWriterWhenLockFileExists(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	held := make(chan struct{})
	release := make(chan struct{})
	go s.withLock(func() error {
		close(held)
		<-release
		return nil
	})
	<-held
	done := make(chan struct{})
	go func() {
		s.List("")
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("List did not wait for the writer")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	<-done
}

func TestValidGUID(t *testing.T) {
	for i := 0; i < 100; i++ {
		g, err := newGUID()
		if err != nil || !ValidGUID(g) {
			t.Fatalf("newGUID = %q, %v", g, err)
		}
	}
	for _, g := range []string{
		"",
		"0123456789abcdef0123456789abcdef",
		"01234567-89ab-3def-8123-456789abcdef", // version 3
		"01234567-89ab-4def-c123-456789abcdef", // wrong variant
		"01234567-89AB-4DEF-8123-456789ABCDEF", // upper case
		"01234567-89ab-4def-8123-456789abcdef.js",
		"01234567_89ab_4def_8123_456789abcdef",
	} {
		if ValidGUID(g) {
			t.Errorf("ValidGUID(%q) = true", g)
		}
	}
	if !ValidGUID("01234567-89ab-4def-8123-456789abcdef") {
		t.Error("valid guid refused")
	}
}
