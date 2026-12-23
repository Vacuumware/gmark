package marks

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func mustPreview(t *testing.T, summary, css, script string) Preview {
	t.Helper()
	p, err := NewPreview(summary, css, script, "")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func mustPropose(t *testing.T, s *Store, id string) *Preview {
	t.Helper()
	p, err := s.Propose(id, mustPreview(t, "Make it green", "a { color: green; }", ""))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestNewPreview(t *testing.T) {
	const token = "tok"
	for name, tc := range map[string][3]string{
		"empty summary":   {"", "a{}", ""},
		"long summary":    {strings.Repeat("é", 201), "a{}", ""},
		"newline":         {"a\nb", "a{}", ""},
		"carriage return": {"a\rb", "a{}", ""},
		"line separator":  {"a\u2028b", "a{}", ""},
		"nothing to show": {"x", "", ""},
		"too large":       {"x", strings.Repeat("a", MaxPreviewBytes), ";"},
		"token":           {"x", "", "var t = 'tok'"},
	} {
		if _, err := NewPreview(tc[0], tc[1], tc[2], token); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	p, err := NewPreview(strings.Repeat("é", 200), strings.Repeat("a", MaxPreviewBytes-1), ";", token)
	if err != nil || p.Summary == "" || p.Number != 0 || p.Order != 0 {
		t.Errorf("proposal at the limits = %+v, %v", p, err)
	}
}

func TestProposeNumbersPerMarkAndOrdersAcrossMarks(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	mustCreate(t, s, elementBody)
	mustCreate(t, s, elementBody)
	var got [][2]int
	for _, id := range []string{"M-2", "M-1", "M-2"} {
		p := mustPropose(t, s, id)
		got = append(got, [2]int{p.Number, p.Order})
		if p.SchemaVersion != 1 || p.CreatedAt == "" {
			t.Errorf("proposal = %+v", p)
		}
	}
	if want := [][2]int{{1, 1}, {1, 2}, {2, 3}}; !reflect.DeepEqual(got, want) {
		t.Errorf("number, order = %v, want %v", got, want)
	}

	m, err := s.Get("M-2")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Previews) != 2 || m.Previews[0].Order != 1 || m.Previews[1].Order != 3 || m.Previews[1].Number != 2 {
		t.Errorf("M-2 previews = %+v", m.Previews)
	}
	data := readString(t, filepath.Join(s.FolderPath("M-2"), "preview-2.json"))
	for _, field := range []string{`"schema_version": 1`, `"number": 2`, `"order": 3`, `"summary": "Make it green"`, `"css": "a { color: green; }"`, `"script": ""`} {
		if !strings.Contains(data, field) {
			t.Errorf("preview-2.json has no %s: %s", field, data)
		}
	}

	// Deleting the mark with the highest order: the next one is still above
	// every remaining proposal.
	if err := s.Delete("M-2"); err != nil {
		t.Fatal(err)
	}
	if p := mustPropose(t, s, "M-3"); p.Number != 1 || p.Order <= 2 {
		t.Errorf("after delete: %+v", p)
	}
}

func TestProposeWritesThroughATempFileInTheMarkFolder(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	mustPropose(t, s, "M-1")
	folder := s.FolderPath("M-1")
	for _, dir := range []string{s.Dir(), folder} {
		tmps, _ := filepath.Glob(filepath.Join(dir, ".*.tmp"))
		if len(tmps) != 0 {
			t.Errorf("temporary files left in %s: %v", dir, tmps)
		}
	}

	// A directory in the way of the temporary file shows where it is written.
	tmp := filepath.Join(folder, ".preview.tmp")
	if err := os.Mkdir(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := s.Propose("M-1", mustPreview(t, "x", "a{}", ""))
	if err == nil || errors.Is(err, ErrUnconfirmed) || !strings.Contains(err.Error(), tmp) {
		t.Fatalf("Propose error = %v, want one naming %s", err, tmp)
	}
	if exists(filepath.Join(folder, "preview-2.json")) {
		t.Error("a failed write left preview-2.json")
	}
}

func TestProposeAlwaysSyncsFolderThenMarks(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	for i := 1; i <= 2; i++ { // the first call creates the folder, the second finds it
		steps := setFailpoint(t)
		mustPropose(t, s, "M-1")
		want := []string{"write:preview-" + string(rune('0'+i)) + ".json", "folder-sync", "marks-sync"}
		if !reflect.DeepEqual(*steps, want) {
			t.Errorf("call %d: steps = %v, want %v", i, *steps, want)
		}
		Failpoint = nil
	}
}

func TestProposeUnconfirmedKeepsThePreview(t *testing.T) {
	for _, step := range []string{"folder-sync", "marks-sync"} {
		t.Run(step, func(t *testing.T) {
			s := newStore(t)
			mustCreate(t, s, elementBody)
			setFailpoint(t, step)
			_, err := s.Propose("M-1", mustPreview(t, "x", "a{}", ""))
			if !errors.Is(err, ErrUnconfirmed) || !strings.Contains(err.Error(), "preview M-1/1 was saved but not confirmed on disk") {
				t.Fatalf("Propose error = %v", err)
			}
			if _, err := s.Propose("M-1", mustPreview(t, "y", "a{}", "")); !errors.Is(err, ErrUnconfirmed) {
				t.Errorf("second Propose with the hook set = %v, want ErrUnconfirmed", err)
			}
			Failpoint = nil
			m, err := s.Get("M-1")
			if err != nil || len(m.Previews) != 2 {
				t.Fatalf("Get = %+v, %v", m, err)
			}
			steps := setFailpoint(t)
			if p := mustPropose(t, s, "M-1"); p.Number != 3 || p.Order != 3 {
				t.Errorf("third proposal = %+v", p)
			}
			if !slices.Contains(*steps, "marks-sync") {
				t.Errorf("steps = %v, want a sync of marks/", *steps)
			}
		})
	}
}

func TestProposeAfterUnconfirmedVoiceNoteSyncsMarks(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	setFailpoint(t, "marks-sync")
	if _, err := s.AddVoice("M-1", mustUpload(t, s, "a", ".webm")); !errors.Is(err, ErrUnconfirmed) {
		t.Fatalf("AddVoice error = %v", err)
	}
	steps := setFailpoint(t)
	mustPropose(t, s, "M-1")
	if want := []string{"write:preview-1.json", "folder-sync", "marks-sync"}; !reflect.DeepEqual(*steps, want) {
		t.Errorf("steps = %v, want %v", *steps, want)
	}
}

func TestProposeOnMissingMarkChangesNothing(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	if _, err := s.Propose("M-2", mustPreview(t, "x", "a{}", "")); !errors.Is(err, ErrNotFound) {
		t.Errorf("Propose(M-2) = %v, want ErrNotFound", err)
	}
	makeOrphan(t, s, "M-9")
	before, err := os.ReadDir(s.FolderPath("M-9"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Propose("M-9", mustPreview(t, "x", "a{}", "")); !errors.Is(err, ErrNotFound) {
		t.Errorf("Propose(orphan M-9) = %v, want ErrNotFound", err)
	}
	after, _ := os.ReadDir(s.FolderPath("M-9"))
	if len(after) != len(before) {
		t.Errorf("orphan folder changed: %v -> %v", before, after)
	}
	if exists(s.FolderPath("M-2")) {
		t.Error("M-2/ was created")
	}
	if _, err := s.Propose("M-01", mustPreview(t, "x", "a{}", "")); !errors.Is(err, ErrInvalidID) {
		t.Errorf("Propose(M-01) = %v, want ErrInvalidID", err)
	}
}

func TestProposeWriteFailureRemovesTheFolderItMade(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	setFailpoint(t, "write:preview-1.json")
	if _, err := s.Propose("M-1", mustPreview(t, "x", "a{}", "")); err == nil || errors.Is(err, ErrUnconfirmed) {
		t.Fatalf("Propose error = %v", err)
	}
	if exists(s.FolderPath("M-1")) {
		t.Error("the folder Propose made was left")
	}
}

func TestProposeOrderCountsBrokenPreviewAsError(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	mustCreate(t, s, elementBody)
	folder := s.FolderPath("M-2")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(folder, "preview-1.json")
	if err := os.WriteFile(bad, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Propose("M-1", mustPreview(t, "x", "a{}", "")); err == nil || !strings.Contains(err.Error(), bad) {
		t.Errorf("Propose error = %v, want one naming %s", err, bad)
	}
}

func TestReadsWaitForAWriter(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	locked := make(chan struct{})
	release := make(chan struct{})
	go s.withLock(func() error {
		close(locked)
		<-release
		return nil
	})
	<-locked
	listed := make(chan error, 1)
	got := make(chan error, 1)
	go func() {
		_, err := s.List("")
		listed <- err
	}()
	go func() {
		_, err := s.Get("M-1")
		got <- err
	}()
	select {
	case <-listed:
		t.Fatal("List returned while a writer held the lock")
	case <-got:
		t.Fatal("Get returned while a writer held the lock")
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	for _, ch := range []chan error{listed, got} {
		select {
		case err := <-ch:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a read did not finish after the lock was released")
		}
	}
}

func TestReadsDoNotWaitForEachOther(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	locked := make(chan struct{})
	release := make(chan struct{})
	go s.withReadLock(func() error {
		close(locked)
		<-release
		return nil
	})
	<-locked
	defer close(release)
	done := make(chan error, 1)
	go func() {
		_, err := s.List("")
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("List waited for another reader")
	}
}

func TestReadsWithoutMarksDirTakeNoLock(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if list, err := s.List(""); err != nil || len(list) != 0 {
		t.Errorf("List = %v, %v", list, err)
	}
	if _, err := s.Get("M-1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get = %v, want ErrNotFound", err)
	}
	if exists(filepath.Join(dir, "marks.lock")) {
		t.Error("a read without a marks directory created the lock file")
	}
}
