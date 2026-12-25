package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vacuumware/gmark/internal/marks"
)

// newServerWithVoice returns a server whose store holds M-1 without voice
// notes and M-2 with two.
func newServerWithVoice(t *testing.T) (*Server, string) {
	t.Helper()
	s, dir := newServer(t, "http://localhost:3000/pricing")
	store := marks.New(dir)
	var uploads []marks.Upload
	for _, content := range []string{"first", "second"} {
		u, err := store.WriteUpload(strings.NewReader(content), ".webm")
		if err != nil {
			t.Fatal(err)
		}
		uploads = append(uploads, u)
	}
	m, err := marks.Decode([]byte(elementBody))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(*m, uploads...); err != nil {
		t.Fatal(err)
	}
	return s, dir
}

func TestGetMarkListsVoiceNotesWithAbsolutePaths(t *testing.T) {
	s, dir := newServerWithVoice(t)
	text, isErr := call(t, s, "get_mark", `{"id":"M-2"}`)
	if isErr {
		t.Fatalf("error: %q", text)
	}
	var got marks.Saved
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.VoiceNotes) != 2 || got.Previews == nil || len(got.Previews) != 0 {
		t.Fatalf("voice notes %+v, previews %#v", got.VoiceNotes, got.Previews)
	}
	for i, v := range got.VoiceNotes {
		want := filepath.Join(dir, "marks", "M-2", v.File)
		if !filepath.IsAbs(v.Path) || v.Path != want || v.Number != i+1 || v.Type != "audio/webm" {
			t.Errorf("voice note %d = %+v, want path %s", i+1, v, want)
		}
		data, err := os.ReadFile(v.Path)
		if err != nil || string(data) != []string{"first", "second"}[i] {
			t.Errorf("%s = %q, %v", v.Path, data, err)
		}
	}
}

func TestListMarksHasVoiceNotesAndPreviewsOnEveryMark(t *testing.T) {
	s, _ := newServerWithVoice(t)
	text, isErr := call(t, s, "list_marks", `{}`)
	if isErr {
		t.Fatalf("error: %q", text)
	}
	var list []map[string]any
	if err := json.Unmarshal([]byte(text), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d marks", len(list))
	}
	for _, m := range list {
		voice, ok1 := m["voice_notes"].([]any)
		previews, ok2 := m["previews"].([]any)
		if !ok1 || !ok2 || len(previews) != 0 {
			t.Errorf("%v: voice_notes %v, previews %v", m["id"], m["voice_notes"], m["previews"])
		}
		for _, v := range voice {
			if p, _ := v.(map[string]any)["path"].(string); !filepath.IsAbs(p) {
				t.Errorf("%v: voice note without absolute path: %v", m["id"], v)
			}
		}
	}
	if n := len(list[1]["voice_notes"].([]any)); n != 2 {
		t.Errorf("M-2 has %d voice notes, want 2", n)
	}
}

func TestVoiceNotesCarryCreatedAtFromTheirFile(t *testing.T) {
	s, dir := newServerWithVoice(t)
	for i, at := range []time.Time{
		time.Date(2026, 12, 24, 9, 30, 15, 900e6, time.UTC),
		time.Date(2026, 12, 24, 12, 31, 0, 0, time.FixedZone("UTC+3", 3*60*60)),
	} {
		if err := os.Chtimes(filepath.Join(dir, "marks", "M-2", fmt.Sprintf("voice-%d.webm", i+1)), at, at); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"2026-12-24T09:30:15Z", "2026-12-24T09:31:00Z"}

	got, isErr := call(t, s, "get_mark", `{"id":"M-2"}`)
	if isErr {
		t.Fatalf("get_mark error: %q", got)
	}
	listed, isErr := call(t, s, "list_marks", `{}`)
	if isErr {
		t.Fatalf("list_marks error: %q", listed)
	}
	var one map[string]any
	var list []map[string]any
	if err := json.Unmarshal([]byte(got), &one); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(listed), &list); err != nil || len(list) != 2 {
		t.Fatalf("list_marks = %s, %v", listed, err)
	}
	for name, m := range map[string]map[string]any{"get_mark": one, "list_marks": list[1]} {
		notes, _ := m["voice_notes"].([]any)
		if len(notes) != 2 {
			t.Fatalf("%s: voice_notes = %v", name, m["voice_notes"])
		}
		for i, n := range notes {
			note := n.(map[string]any)
			var keys []string
			for k := range note {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			if !slices.Equal(keys, []string{"bytes", "created_at", "file", "number", "path", "type"}) {
				t.Errorf("%s: voice note fields = %v", name, keys)
			}
			if note["created_at"] != want[i] {
				t.Errorf("%s: voice-%d created_at = %v, want %s", name, i+1, note["created_at"], want[i])
			}
		}
	}
}

func TestDeleteMarkRemovesItsFolder(t *testing.T) {
	s, dir := newServerWithVoice(t)
	store := marks.New(dir)
	u, err := store.WriteUpload(strings.NewReader("third"), ".ogg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddVoice("M-2", u); err != nil {
		t.Fatal(err)
	}
	preview := filepath.Join(dir, "marks", "M-2", "preview-1.json")
	if err := os.WriteFile(preview, []byte(`{"schema_version":1,"number":1,"order":1,"summary":"x","css":"a{}","script":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if text, isErr := call(t, s, "delete_mark", `{"id":"M-2"}`); isErr {
		t.Fatalf("error: %q", text)
	}
	if _, err := os.Stat(filepath.Join(dir, "marks", "M-2")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("folder M-2 still there: %v", err)
	}
}
