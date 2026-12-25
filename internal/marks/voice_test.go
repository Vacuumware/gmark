package marks

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// setFailpoint records every step in steps and fails the steps in fail.
// It is cleared when the test ends.
func setFailpoint(t *testing.T, fail ...string) *[]string {
	t.Helper()
	var steps []string
	Failpoint = func(step string) error {
		steps = append(steps, step)
		if slices.Contains(fail, step) {
			return errors.New("injected failure at " + step)
		}
		return nil
	}
	t.Cleanup(func() { Failpoint = nil })
	return &steps
}

func mustUpload(t *testing.T, s *Store, content, ext string) Upload {
	t.Helper()
	u, err := s.WriteUpload(strings.NewReader(content), ext)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// uploadFiles returns the names of .upload-* files left in the marks directory.
func uploadFiles(t *testing.T, s *Store) []string {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(s.Dir(), ".upload-*"))
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func readString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// noTimes checks that each note's created_at is UTC RFC 3339 in whole
// seconds, and returns a copy of notes without it, for comparing the rest.
func noTimes(t *testing.T, notes []VoiceNote) []VoiceNote {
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

func TestVoiceExt(t *testing.T) {
	for in, want := range map[string]string{
		"audio/webm":             ".webm",
		"audio/webm;codecs=opus": ".webm",
		"Audio/WebM":             ".webm",
		"audio/ogg; codecs=opus": ".ogg",
		"audio/mp4":              ".m4a",
		"audio/wav":              "",
		"video/webm":             "",
		"":                       "",
		"audio/webm;;":           "",
	} {
		got, ok := VoiceExt(in)
		if got != want || ok != (want != "") {
			t.Errorf("VoiceExt(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

func TestCreateWithVoiceNotes(t *testing.T) {
	s := newStore(t)
	a := mustUpload(t, s, "first audio", ".webm")
	b := mustUpload(t, s, "second", ".ogg")
	saved, err := s.Create(decoded(t, elementBody), a, b)
	if err != nil {
		t.Fatal(err)
	}
	want := []VoiceNote{
		{Number: 1, File: "voice-1.webm", Type: "audio/webm", Bytes: 11},
		{Number: 2, File: "voice-2.ogg", Type: "audio/ogg", Bytes: 6},
	}
	if !reflect.DeepEqual(noTimes(t, saved.VoiceNotes), want) {
		t.Errorf("voice notes = %+v, want %+v", saved.VoiceNotes, want)
	}
	if saved.Previews == nil || len(saved.Previews) != 0 {
		t.Errorf("previews = %#v, want an empty list", saved.Previews)
	}
	folder := s.FolderPath("M-1")
	if got := readString(t, filepath.Join(folder, "voice-1.webm")); got != "first audio" {
		t.Errorf("voice-1.webm = %q", got)
	}
	if got := readString(t, filepath.Join(folder, "voice-2.ogg")); got != "second" {
		t.Errorf("voice-2.ogg = %q", got)
	}
	if left := uploadFiles(t, s); len(left) != 0 {
		t.Errorf("upload files left: %v", left)
	}
	got, err := s.Get("M-1")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, saved) {
		t.Errorf("Get = %+v, want %+v", got, saved)
	}
	list, err := s.List("")
	if err != nil || len(list) != 1 || !reflect.DeepEqual(list[0], saved) {
		t.Errorf("List = %+v, %v", list, err)
	}
}

func TestMarkFilesNeverListAttachments(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	if _, err := s.Create(decoded(t, boxBody), mustUpload(t, s, "x", ".m4a")); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"M-1", "M-2"} {
		data := readString(t, s.Path(id))
		if strings.Contains(data, "voice_notes") || strings.Contains(data, "previews") {
			t.Errorf("%s.json lists attachments:\n%s", id, data)
		}
	}
	m, err := s.Get("M-1")
	if err != nil {
		t.Fatal(err)
	}
	if m.VoiceNotes == nil || len(m.VoiceNotes) != 0 || m.Previews == nil || len(m.Previews) != 0 {
		t.Errorf("a mark without a folder should have empty lists: %#v %#v", m.VoiceNotes, m.Previews)
	}
}

func TestCreateMovesVoiceNotesBeforePublishing(t *testing.T) {
	s := newStore(t)
	a := mustUpload(t, s, "a", ".webm")
	b := mustUpload(t, s, "b", ".webm")
	var folderAtPublish []string
	steps := setFailpoint(t)
	Failpoint = func(step string) error {
		*steps = append(*steps, step)
		if step == "write:M-1.json" {
			entries, _ := os.ReadDir(s.FolderPath("M-1"))
			for _, e := range entries {
				folderAtPublish = append(folderAtPublish, e.Name())
			}
		}
		return nil
	}
	if _, err := s.Create(decoded(t, elementBody), a, b); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(folderAtPublish, []string{"voice-1.webm", "voice-2.webm"}) {
		t.Errorf("folder when the mark file was written: %v", folderAtPublish)
	}
	want := []string{"write:.highest", "folder-check", "voice-rename", "voice-rename", "read-back", "write:M-1.json", "publish-sync"}
	if !reflect.DeepEqual(*steps, want) {
		t.Errorf("steps = %v, want %v", *steps, want)
	}
}

func TestUploadIsSyncedAndClosedBeforeItIsMoved(t *testing.T) {
	s := newStore(t)
	steps := setFailpoint(t)
	u := mustUpload(t, s, "a", ".webm")
	if _, err := s.Create(decoded(t, elementBody), u); err != nil {
		t.Fatal(err)
	}
	i, j := slices.Index(*steps, "upload-sync"), slices.Index(*steps, "upload-close")
	k := slices.Index(*steps, "voice-rename")
	if i < 0 || j < i || k < j {
		t.Errorf("steps = %v, want upload-sync, upload-close, then voice-rename", *steps)
	}
}

func TestUploadSyncOrCloseFailureSavesNothing(t *testing.T) {
	for _, step := range []string{"upload-sync", "upload-close"} {
		t.Run(step, func(t *testing.T) {
			s := newStore(t)
			setFailpoint(t, step)
			if _, err := s.WriteUpload(strings.NewReader("audio"), ".webm"); err == nil {
				t.Fatal("WriteUpload succeeded")
			}
			if left := uploadFiles(t, s); len(left) != 0 {
				t.Errorf("upload files left: %v", left)
			}
		})
	}
}

func TestWriteUploadLimits(t *testing.T) {
	s := newStore(t)
	if _, err := s.WriteUpload(strings.NewReader(""), ".webm"); !errors.Is(err, ErrVoiceEmpty) {
		t.Errorf("empty: %v, want ErrVoiceEmpty", err)
	}
	if _, err := s.WriteUpload(io.LimitReader(zeros{}, MaxVoiceBytes+1), ".webm"); !errors.Is(err, ErrVoiceTooLarge) {
		t.Errorf("too large: %v, want ErrVoiceTooLarge", err)
	}
	if left := uploadFiles(t, s); len(left) != 0 {
		t.Errorf("upload files left: %v", left)
	}
	u, err := s.WriteUpload(io.LimitReader(zeros{}, MaxVoiceBytes), ".webm")
	if err != nil {
		t.Fatalf("exactly 50 MiB: %v", err)
	}
	if info, err := os.Stat(u.Path); err != nil || info.Size() != MaxVoiceBytes {
		t.Errorf("upload file: %v, %v", info, err)
	}
	os.Remove(u.Path)
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestNewUploadCreatesMissingMarksDir(t *testing.T) {
	s := New(t.TempDir())
	u, err := s.WriteUpload(strings.NewReader("a"), ".webm")
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(s.Dir()); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("marks dir: %v, %v", info, err)
	}
	saved, err := s.Create(decoded(t, elementBody), u)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ID != "M-1" || len(saved.VoiceNotes) != 1 {
		t.Errorf("saved = %+v", saved)
	}
}

// makeOrphan makes the folder M-<n>/ with a voice note and a preview, but no
// mark file.
func makeOrphan(t *testing.T, s *Store, id string) {
	t.Helper()
	folder := s.FolderPath(id)
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"voice-1.webm": "old audio", "preview-1.json": "{}"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOrphanFolderNumberIsNeverReused(t *testing.T) {
	t.Run("without voice notes", func(t *testing.T) {
		s := newStore(t)
		mustCreate(t, s, elementBody)
		makeOrphan(t, s, "M-5")
		m := mustCreate(t, s, elementBody)
		if m.ID != "M-6" || len(m.VoiceNotes) != 0 || len(m.Previews) != 0 {
			t.Errorf("new mark = %s with %v %v, want M-6 with nothing", m.ID, m.VoiceNotes, m.Previews)
		}
		list, err := s.List("")
		if err != nil || ids(list) != "M-1,M-6" {
			t.Errorf("List = %s, %v", ids(list), err)
		}
		if _, err := s.Get("M-5"); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get(M-5) = %v, want ErrNotFound", err)
		}
	})
	t.Run("with voice notes", func(t *testing.T) {
		s := newStore(t)
		mustCreate(t, s, elementBody)
		makeOrphan(t, s, "M-5")
		m, err := s.Create(decoded(t, elementBody), mustUpload(t, s, "new one", ".webm"), mustUpload(t, s, "new two", ".webm"))
		if err != nil {
			t.Fatal(err)
		}
		want := []VoiceNote{
			{Number: 1, File: "voice-1.webm", Type: "audio/webm", Bytes: 7},
			{Number: 2, File: "voice-2.webm", Type: "audio/webm", Bytes: 7},
		}
		if m.ID != "M-6" || !reflect.DeepEqual(noTimes(t, m.VoiceNotes), want) || len(m.Previews) != 0 {
			t.Errorf("new mark = %s with %+v %v", m.ID, m.VoiceNotes, m.Previews)
		}
		for i, name := range []string{"voice-1.webm", "voice-2.webm"} {
			if got := readString(t, filepath.Join(s.FolderPath("M-6"), name)); got != []string{"new one", "new two"}[i] {
				t.Errorf("%s = %q", name, got)
			}
		}
		if got := readString(t, filepath.Join(s.FolderPath("M-5"), "voice-1.webm")); got != "old audio" {
			t.Errorf("orphan folder changed: %q", got)
		}
	})
}

func TestCreateRefusesAFolderThatAppears(t *testing.T) {
	s := newStore(t)
	u := mustUpload(t, s, "a", ".webm")
	Failpoint = func(step string) error {
		if step == "folder-check" {
			makeOrphan(t, s, "M-1")
		}
		return nil
	}
	t.Cleanup(func() { Failpoint = nil })
	if _, err := s.Create(decoded(t, elementBody), u); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("Create error = %v, want one about the existing folder", err)
	}
	Failpoint = nil
	if exists(s.Path("M-1")) {
		t.Error("M-1.json was written")
	}
	if got := readString(t, filepath.Join(s.FolderPath("M-1"), "voice-1.webm")); got != "old audio" {
		t.Errorf("existing folder changed: %q", got)
	}
	if left := uploadFiles(t, s); len(left) != 0 {
		t.Errorf("upload files left: %v", left)
	}
	if m := mustCreate(t, s, elementBody); m.ID != "M-2" {
		t.Errorf("next mark = %s, want M-2", m.ID)
	}
}

func TestCreateFailureBeforePublishSavesNothing(t *testing.T) {
	for _, step := range []string{"voice-rename#2", "read-back", "write:M-1.json"} {
		t.Run(step, func(t *testing.T) {
			s := newStore(t)
			a := mustUpload(t, s, "a", ".webm")
			b := mustUpload(t, s, "b", ".webm")
			renames := 0
			Failpoint = func(got string) error {
				if got == "voice-rename" {
					renames++
					got += "#" + string(rune('0'+renames))
				}
				if got == step {
					return errors.New("injected")
				}
				return nil
			}
			t.Cleanup(func() { Failpoint = nil })
			if m, err := s.Create(decoded(t, elementBody), a, b); err == nil || m != nil {
				t.Fatalf("Create = %v, %v; want an error", m, err)
			}
			Failpoint = nil
			if exists(s.Path("M-1")) || exists(s.FolderPath("M-1")) {
				t.Error("M-1.json or M-1/ was left")
			}
			if left := uploadFiles(t, s); len(left) != 0 {
				t.Errorf("upload files left: %v", left)
			}
			if exists(filepath.Join(s.Dir(), ".M-1.json.tmp")) {
				t.Error("temporary mark file was left")
			}
			if m := mustCreate(t, s, elementBody); m.ID != "M-2" {
				t.Errorf("next mark = %s, want M-2", m.ID)
			}
		})
	}
}

func TestCreateCleanupFailureNamesTheFolder(t *testing.T) {
	s := newStore(t)
	u := mustUpload(t, s, "a", ".webm")
	setFailpoint(t, "write:M-1.json", "cleanup")
	_, err := s.Create(decoded(t, elementBody), u)
	if err == nil || !strings.Contains(err.Error(), s.FolderPath("M-1")) {
		t.Fatalf("Create error = %v, want one naming the folder", err)
	}
	Failpoint = nil
	if !exists(s.FolderPath("M-1")) {
		t.Fatal("folder should have been left")
	}
	if _, err := s.Get("M-1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get(M-1) = %v, want ErrNotFound", err)
	}
	list, err := s.List("")
	if err != nil || len(list) != 0 {
		t.Errorf("List = %s, %v; want nothing", ids(list), err)
	}
	if m := mustCreate(t, s, elementBody); m.ID != "M-2" {
		t.Errorf("next mark = %s, want M-2", m.ID)
	}
}

func TestCreateUnconfirmedAfterPublish(t *testing.T) {
	s := newStore(t)
	u := mustUpload(t, s, "audio", ".webm")
	setFailpoint(t, "publish-sync")
	saved, err := s.Create(decoded(t, elementBody), u)
	if !errors.Is(err, ErrUnconfirmed) || !strings.Contains(err.Error(), "mark M-1 was saved but not confirmed on disk") {
		t.Fatalf("Create error = %v, want ErrUnconfirmed naming M-1", err)
	}
	if saved == nil || saved.ID != "M-1" || len(saved.VoiceNotes) != 1 {
		t.Fatalf("saved = %+v, want M-1 with its voice note", saved)
	}
	Failpoint = nil
	got, err := s.Get("M-1")
	if err != nil || len(got.VoiceNotes) != 1 {
		t.Errorf("Get = %+v, %v", got, err)
	}
}

// Once the mark file is published, a failing step must not lose the saved
// mark, so the only step left after publication is the final fsync.
func TestCreateOnlySyncsAfterPublish(t *testing.T) {
	s := newStore(t)
	u := mustUpload(t, s, "audio", ".webm")
	var steps []string
	Failpoint = func(step string) error {
		steps = append(steps, step)
		return nil
	}
	t.Cleanup(func() { Failpoint = nil })
	if _, err := s.Create(decoded(t, elementBody), u); err != nil {
		t.Fatal(err)
	}
	for i, step := range steps {
		if step == "write:M-1.json" {
			if after := steps[i+1:]; len(after) != 1 || after[0] != "publish-sync" {
				t.Fatalf("steps after publication = %v, want [publish-sync]", after)
			}
			return
		}
	}
	t.Fatalf("steps = %v, want write:M-1.json", steps)
}

func TestFolderIgnoresOtherFiles(t *testing.T) {
	s := newStore(t)
	if _, err := s.Create(decoded(t, elementBody), mustUpload(t, s, "a", ".webm")); err != nil {
		t.Fatal(err)
	}
	folder := s.FolderPath("M-1")
	for _, name := range []string{"voice-01.webm", "voice-0.webm", "voice-2.wav", "voice-x.ogg", ".upload-1", "voice-3.webm.tmp", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(folder, "voice-4.webm"), 0o700); err != nil {
		t.Fatal(err)
	}
	m, err := s.Get("M-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.VoiceNotes) != 1 || m.VoiceNotes[0].File != "voice-1.webm" {
		t.Errorf("voice notes = %+v", m.VoiceNotes)
	}
}

func TestUploadFilesInMarksDirAreIgnored(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	writeMarksFile(t, s, ".upload-123", "partial audio")
	list, err := s.List("")
	if err != nil || ids(list) != "M-1" {
		t.Errorf("List = %s, %v", ids(list), err)
	}
	if m := mustCreate(t, s, elementBody); m.ID != "M-2" {
		t.Errorf("next mark = %s, want M-2", m.ID)
	}
	if !exists(filepath.Join(s.Dir(), ".upload-123")) {
		t.Error("an upload file left by a crash must not be removed")
	}
}

func TestDeleteRemovesMarkFileThenFolder(t *testing.T) {
	s := newStore(t)
	if _, err := s.Create(decoded(t, elementBody), mustUpload(t, s, "a", ".webm")); err != nil {
		t.Fatal(err)
	}
	var markGoneAtFolderRemoval bool
	steps := setFailpoint(t)
	Failpoint = func(step string) error {
		*steps = append(*steps, step)
		if step == "delete-folder" {
			markGoneAtFolderRemoval = !exists(s.Path("M-1"))
		}
		return nil
	}
	if err := s.Delete("M-1"); err != nil {
		t.Fatal(err)
	}
	if !markGoneAtFolderRemoval {
		t.Error("the folder was removed before the mark file")
	}
	if !reflect.DeepEqual(*steps, []string{"delete-sync", "delete-folder"}) {
		t.Errorf("steps = %v", *steps)
	}
	if exists(s.Path("M-1")) || exists(s.FolderPath("M-1")) {
		t.Error("M-1.json or M-1/ is still there")
	}
}

func TestDeleteUnconfirmedKeepsFolder(t *testing.T) {
	s := newStore(t)
	if _, err := s.Create(decoded(t, elementBody), mustUpload(t, s, "a", ".webm"), mustUpload(t, s, "b", ".ogg")); err != nil {
		t.Fatal(err)
	}
	markFile := readString(t, s.Path("M-1"))
	setFailpoint(t, "delete-sync")
	err := s.Delete("M-1")
	if !errors.Is(err, ErrUnconfirmed) || !strings.Contains(err.Error(), "mark M-1 was deleted but not confirmed on disk; its folder M-1/ was kept") {
		t.Fatalf("Delete error = %v", err)
	}
	Failpoint = nil
	for _, name := range []string{"voice-1.webm", "voice-2.ogg"} {
		if !exists(filepath.Join(s.FolderPath("M-1"), name)) {
			t.Errorf("%s was removed", name)
		}
	}
	if _, err := s.Get("M-1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get(M-1) = %v, want ErrNotFound", err)
	}
	// A crash that brings the mark file back brings the whole mark back.
	writeMarksFile(t, s, "M-1.json", markFile)
	m, err := s.Get("M-1")
	if err != nil || len(m.VoiceNotes) != 2 {
		t.Errorf("restored mark = %+v, %v", m, err)
	}
}

func TestCreateWithoutVoiceNotesMakesNoFolder(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	if exists(s.FolderPath("M-1")) {
		t.Error("a mark without voice notes got a folder")
	}
}

func TestAddVoiceNumbersNotesPerMark(t *testing.T) {
	s := newStore(t)
	if _, err := s.Create(decoded(t, elementBody), mustUpload(t, s, "a", ".webm")); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, s, elementBody)

	saved, err := s.AddVoice("M-1", mustUpload(t, s, "second", ".ogg"))
	if err != nil {
		t.Fatal(err)
	}
	want := []VoiceNote{
		{Number: 1, File: "voice-1.webm", Type: "audio/webm", Bytes: 1},
		{Number: 2, File: "voice-2.ogg", Type: "audio/ogg", Bytes: 6},
	}
	if saved.ID != "M-1" || !reflect.DeepEqual(noTimes(t, saved.VoiceNotes), want) || saved.Previews == nil {
		t.Errorf("AddVoice = %+v", saved)
	}
	// M-2 has no folder yet; its first note is voice-1.
	saved, err = s.AddVoice("M-2", mustUpload(t, s, "x", ".m4a"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []VoiceNote{{Number: 1, File: "voice-1.m4a", Type: "audio/mp4", Bytes: 1}}; !reflect.DeepEqual(noTimes(t, saved.VoiceNotes), want) {
		t.Errorf("M-2 voice notes = %+v", saved.VoiceNotes)
	}
	if got := readString(t, filepath.Join(s.FolderPath("M-1"), "voice-2.ogg")); got != "second" {
		t.Errorf("voice-2.ogg = %q", got)
	}
	if left := uploadFiles(t, s); len(left) != 0 {
		t.Errorf("upload files left: %v", left)
	}
	got, err := s.Get("M-1")
	if err != nil || len(got.VoiceNotes) != 2 {
		t.Errorf("Get = %+v, %v", got, err)
	}
}

func TestAddVoiceOnMissingMarkChangesNothing(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	makeOrphan(t, s, "M-5")
	before, err := os.ReadDir(s.FolderPath("M-5"))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"M-2", "M-5"} {
		if _, err := s.AddVoice(id, mustUpload(t, s, "a", ".webm")); !errors.Is(err, ErrNotFound) {
			t.Errorf("AddVoice(%s) = %v, want ErrNotFound", id, err)
		}
	}
	if exists(s.FolderPath("M-2")) {
		t.Error("a folder was made for a missing mark")
	}
	after, err := os.ReadDir(s.FolderPath("M-5"))
	if err != nil || len(after) != len(before) {
		t.Errorf("orphan folder changed: %v -> %v, %v", before, after, err)
	}
	if _, err := s.AddVoice("M-01", mustUpload(t, s, "a", ".webm")); !errors.Is(err, ErrInvalidID) {
		t.Errorf("AddVoice(M-01) = %v, want ErrInvalidID", err)
	}
	if left := uploadFiles(t, s); len(left) != 0 {
		t.Errorf("upload files left: %v", left)
	}
}

func TestAddVoiceAlwaysSyncsFolderThenMarks(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	for i := 0; i < 2; i++ { // the first call creates the folder, the second finds it
		u := mustUpload(t, s, "a", ".webm")
		steps := setFailpoint(t)
		if _, err := s.AddVoice("M-1", u); err != nil {
			t.Fatal(err)
		}
		if want := []string{"voice-rename", "folder-sync", "marks-sync"}; !reflect.DeepEqual(*steps, want) {
			t.Errorf("call %d: steps = %v, want %v", i+1, *steps, want)
		}
		Failpoint = nil
	}
}

func TestAddVoiceRenameFailureChangesNothing(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	u := mustUpload(t, s, "a", ".webm")
	setFailpoint(t, "voice-rename")
	if _, err := s.AddVoice("M-1", u); err == nil || errors.Is(err, ErrUnconfirmed) {
		t.Fatalf("AddVoice error = %v", err)
	}
	if exists(s.FolderPath("M-1")) {
		t.Error("the folder AddVoice made was left")
	}
	if left := uploadFiles(t, s); len(left) != 0 {
		t.Errorf("upload files left: %v", left)
	}
}

func TestAddVoiceUnconfirmedKeepsTheNote(t *testing.T) {
	for _, step := range []string{"folder-sync", "marks-sync"} {
		t.Run(step, func(t *testing.T) {
			s := newStore(t)
			mustCreate(t, s, elementBody)
			u := mustUpload(t, s, "a", ".webm")
			setFailpoint(t, step)
			_, err := s.AddVoice("M-1", u)
			if !errors.Is(err, ErrUnconfirmed) || !strings.Contains(err.Error(), "voice note M-1/voice-1.webm was saved but not confirmed on disk") {
				t.Fatalf("AddVoice error = %v", err)
			}
			// A second call still fails while the fsync fails.
			if _, err := s.AddVoice("M-1", mustUpload(t, s, "b", ".webm")); !errors.Is(err, ErrUnconfirmed) {
				t.Errorf("second AddVoice with the hook set = %v, want ErrUnconfirmed", err)
			}
			Failpoint = nil
			m, err := s.Get("M-1")
			if err != nil || len(m.VoiceNotes) != 2 {
				t.Fatalf("Get = %+v, %v", m, err)
			}
			steps := setFailpoint(t)
			if _, err := s.AddVoice("M-1", mustUpload(t, s, "c", ".webm")); err != nil {
				t.Fatalf("AddVoice after the hook was cleared: %v", err)
			}
			if !slices.Contains(*steps, "marks-sync") {
				t.Errorf("steps = %v, want a sync of marks/", *steps)
			}
		})
	}
}

func TestVoiceFile(t *testing.T) {
	s := newStore(t)
	if _, err := s.Create(decoded(t, elementBody), mustUpload(t, s, "a", ".webm"), mustUpload(t, s, "b", ".m4a")); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, s, elementBody)
	makeOrphan(t, s, "M-9")

	path, mt, err := s.VoiceFile("M-1", 2)
	if err != nil || path != filepath.Join(s.FolderPath("M-1"), "voice-2.m4a") || mt != "audio/mp4" {
		t.Errorf("VoiceFile(M-1, 2) = %q, %q, %v", path, mt, err)
	}
	for _, tc := range []struct {
		id string
		k  int
	}{{"M-1", 3}, {"M-1", 0}, {"M-2", 1}, {"M-3", 1}, {"M-9", 1}} {
		if _, _, err := s.VoiceFile(tc.id, tc.k); !errors.Is(err, ErrNotFound) {
			t.Errorf("VoiceFile(%s, %d) = %v, want ErrNotFound", tc.id, tc.k, err)
		}
	}
}

func TestDeleteRemovesVoiceNotesAndPreviews(t *testing.T) {
	s := newStore(t)
	if _, err := s.Create(decoded(t, elementBody), mustUpload(t, s, "a", ".webm")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddVoice("M-1", mustUpload(t, s, "b", ".webm")); err != nil {
		t.Fatal(err)
	}
	preview := filepath.Join(s.FolderPath("M-1"), "preview-1.json")
	if err := os.WriteFile(preview, []byte(`{"schema_version":1,"number":1,"order":1,"summary":"x","css":"a{}","script":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("M-1"); err != nil {
		t.Fatal(err)
	}
	if exists(s.Path("M-1")) || exists(s.FolderPath("M-1")) {
		t.Error("M-1.json or M-1/ is still there")
	}
}

func TestReadsReturnPreviewsByNumber(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	folder := s.FolderPath("M-1")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"preview-2.json":  `{"schema_version":1,"number":2,"order":7,"created_at":"2026-12-23T10:01:00Z","summary":"Make it red","css":"","script":"document.title='x'"}`,
		"preview-1.json":  `{"schema_version":1,"number":1,"order":3,"created_at":"2026-12-23T10:00:00Z","summary":"Make it green","css":"a{color:green}","script":""}`,
		"preview-01.json": `not json`,
		".preview.tmp":    `not json`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want := []Preview{
		{SchemaVersion: 1, Number: 1, Order: 3, CreatedAt: "2026-12-23T10:00:00Z", Summary: "Make it green", CSS: "a{color:green}"},
		{SchemaVersion: 1, Number: 2, Order: 7, CreatedAt: "2026-12-23T10:01:00Z", Summary: "Make it red", Script: "document.title='x'"},
	}
	m, err := s.Get("M-1")
	if err != nil {
		t.Fatal(err)
	}
	// preview-2 has a script and no guid, so the read stores a new one.
	if len(m.Previews) != 2 || !ValidGUID(m.Previews[1].GUID) {
		t.Fatalf("Get previews = %+v, want a guid on the script preview", m.Previews)
	}
	want[1].GUID = m.Previews[1].GUID
	if !reflect.DeepEqual(m.Previews, want) {
		t.Errorf("Get previews = %+v, want %+v", m.Previews, want)
	}
	list, err := s.List("")
	if err != nil || len(list) != 1 || !reflect.DeepEqual(list[0].Previews, want) {
		t.Errorf("List = %+v, %v", list, err)
	}
}

func TestBadPreviewFileFailsTheReadAndNamesIt(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	folder := s.FolderPath("M-1")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(folder, "preview-1.json")
	if err := os.WriteFile(bad, []byte(`{"summary":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("M-1"); err == nil || !strings.Contains(err.Error(), bad) {
		t.Errorf("Get error = %v, want one naming %s", err, bad)
	}
	if _, err := s.List(""); err == nil || !strings.Contains(err.Error(), bad) {
		t.Errorf("List error = %v, want one naming %s", err, bad)
	}
}

// fileStates returns each file in folder with its modification time and
// contents, to check that a read changed nothing.
func fileStates(t *testing.T, folder string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]string{}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		states[e.Name()] = info.ModTime().String() + " " + readString(t, filepath.Join(folder, e.Name()))
	}
	return states
}

func setTime(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestVoiceNoteCreatedAtIsItsFileTime(t *testing.T) {
	s := newStore(t)
	if _, err := s.Create(decoded(t, elementBody), mustUpload(t, s, "a", ".webm"), mustUpload(t, s, "b", ".ogg")); err != nil {
		t.Fatal(err)
	}
	folder := s.FolderPath("M-1")
	setTime(t, filepath.Join(folder, "voice-1.webm"), time.Date(2026, 12, 24, 11, 30, 15, 789e6, time.FixedZone("UTC+2", 2*60*60)))
	setTime(t, filepath.Join(folder, "voice-2.ogg"), time.Date(2026, 12, 24, 9, 31, 0, 0, time.UTC))
	before := fileStates(t, folder)
	markFile := readString(t, s.Path("M-1"))

	want := []string{"2026-12-24T09:30:15Z", "2026-12-24T09:31:00Z"}
	m, err := s.Get("M-1")
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.List("")
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %v, %v", list, err)
	}
	for _, got := range [][]VoiceNote{m.VoiceNotes, list[0].VoiceNotes} {
		if len(got) != 2 || got[0].CreatedAt != want[0] || got[1].CreatedAt != want[1] {
			t.Errorf("voice notes = %+v, want created_at %v", got, want)
		}
	}
	if after := fileStates(t, folder); !reflect.DeepEqual(after, before) {
		t.Errorf("reading changed the folder:\nbefore %v\nafter  %v", before, after)
	}
	if readString(t, s.Path("M-1")) != markFile {
		t.Error("reading changed the mark file")
	}
}

func TestPreviewWithoutUsableCreatedAtUsesItsFileTime(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	folder := s.FolderPath("M-1")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	files := []string{
		`{"schema_version":1,"number":1,"order":1,"summary":"none","css":"a{}","script":""}`,
		`{"schema_version":1,"number":2,"order":2,"created_at":"yesterday","summary":"bad","css":"a{}","script":""}`,
		`{"schema_version":1,"number":3,"order":3,"created_at":"2026-12-24T08:00:00Z","summary":"good","css":"a{}","script":""}`,
		`{"schema_version":1,"number":4,"order":4,"summary":"script","css":"","script":"document.title='x'"}`,
	}
	for i, content := range files {
		path := filepath.Join(folder, previewName(i+1))
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		setTime(t, path, time.Date(2026, 12, 24, 10, i, 30, 500e6, time.UTC))
	}
	before := fileStates(t, folder)

	m, err := s.Get("M-1")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"2026-12-24T10:00:30Z", "2026-12-24T10:01:30Z", "2026-12-24T08:00:00Z", "2026-12-24T10:03:30Z"}
	if len(m.Previews) != 4 {
		t.Fatalf("previews = %+v", m.Previews)
	}
	for i, p := range m.Previews {
		if p.CreatedAt != want[i] {
			t.Errorf("preview %d created_at = %q, want %q", p.Number, p.CreatedAt, want[i])
		}
	}

	// The CSS previews are untouched. The script preview gets only its guid
	// stored; no time is written into it.
	after := fileStates(t, folder)
	for _, name := range []string{"preview-1.json", "preview-2.json", "preview-3.json"} {
		if after[name] != before[name] {
			t.Errorf("%s changed: %s", name, after[name])
		}
	}
	stored, err := readPreview(filepath.Join(folder, "preview-4.json"))
	if err != nil {
		t.Fatal(err)
	}
	if stored.CreatedAt != "" || stored.GUID != m.Previews[3].GUID || !ValidGUID(stored.GUID) {
		t.Errorf("preview-4.json = %+v, want only a guid added", stored)
	}

	// Storing the guid keeps the file's modification time, so later reads
	// give the same created_at as the first.
	for range 2 {
		again, err := s.Get("M-1")
		if err != nil {
			t.Fatal(err)
		}
		for i, p := range again.Previews {
			if p.CreatedAt != want[i] {
				t.Errorf("later read: preview %d created_at = %q, want %q", p.Number, p.CreatedAt, want[i])
			}
		}
	}
}
