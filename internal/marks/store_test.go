package marks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Environment variables that turn the test binary into a helper process that
// creates marks, used to test locking across processes.
const (
	helperDirEnv   = "GMARK_MARKS_HELPER_DIR"
	helperCountEnv = "GMARK_MARKS_HELPER_COUNT"
)

func TestMain(m *testing.M) {
	if dir := os.Getenv(helperDirEnv); dir != "" {
		count, _ := strconv.Atoi(os.Getenv(helperCountEnv))
		if err := createMany(New(dir), count); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func createMany(s *Store, count int) error {
	m, err := Decode([]byte(elementBody))
	if err != nil {
		return err
	}
	for i := 0; i < count; i++ {
		if _, err := s.Create(*m); err != nil {
			return err
		}
	}
	return nil
}

func newStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "marks"), 0o700); err != nil {
		t.Fatal(err)
	}
	return New(dir)
}

func decoded(t *testing.T, body string) Mark {
	t.Helper()
	m, err := Decode([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return *m
}

func mustCreate(t *testing.T, s *Store, body string) *Saved {
	t.Helper()
	m, err := s.Create(decoded(t, body))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func writeMarksFile(t *testing.T, s *Store, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.Dir(), name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readHighestFile(t *testing.T, s *Store) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.Dir(), ".highest"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func ids(list []*Saved) string {
	var out []string
	for _, m := range list {
		out = append(out, m.ID)
	}
	return strings.Join(out, ",")
}

func TestCreateSetsServerFields(t *testing.T) {
	s := newStore(t)
	before := time.Now().UTC().Truncate(time.Second)
	m := mustCreate(t, s, elementBody)
	if m.SchemaVersion != 1 || m.ID != "M-1" || m.Number != 1 {
		t.Fatalf("server fields = %d %q %d", m.SchemaVersion, m.ID, m.Number)
	}
	created, err := time.Parse(time.RFC3339, m.CreatedAt)
	if err != nil || !strings.HasSuffix(m.CreatedAt, "Z") || created.Before(before) {
		t.Errorf("created_at %q is not a current UTC RFC 3339 time", m.CreatedAt)
	}
	if got := readHighestFile(t, s); got != "1\n" {
		t.Errorf(".highest = %q, want 1", got)
	}
}

func TestMarkFileIsPrettyJSONMatchingTheMark(t *testing.T) {
	s := newStore(t)
	m := mustCreate(t, s, elementBody)
	data, err := os.ReadFile(s.Path("M-1"))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.MarshalIndent(m.Mark, "", "  ")
	if !bytes.Equal(data, append(want, '\n')) {
		t.Errorf("mark file is not the pretty-printed mark:\n%s", data)
	}
	if !strings.HasPrefix(string(data), "{\n  \"schema_version\": 1,\n  \"id\": \"M-1\",") {
		t.Errorf("unexpected file start:\n%s", data)
	}
	info, err := os.Stat(s.Path("M-1"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mark file mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestCreateCreatesMissingMarksDir(t *testing.T) {
	s := New(t.TempDir())
	if _, err := s.Create(decoded(t, elementBody)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.Path("M-1")); err != nil {
		t.Fatal(err)
	}
}

func TestGet(t *testing.T) {
	s := newStore(t)
	created := mustCreate(t, s, boxBody)
	got, err := s.Get("M-1")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(created)
	b, _ := json.Marshal(got)
	if !bytes.Equal(a, b) {
		t.Errorf("Get returned\n%s\nwant\n%s", b, a)
	}
	if _, err := s.Get("M-2"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get(M-2) error = %v, want ErrNotFound", err)
	}
}

func TestInvalidIDs(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	for _, id := range []string{"", "M-", "M-0", "M-01", "m-1", "M-+1", "M--1", "M-1x", "1", "M-1.json", "../M-1", "M-99999999999999999999"} {
		if _, err := s.Get(id); !errors.Is(err, ErrInvalidID) {
			t.Errorf("Get(%q) error = %v, want ErrInvalidID", id, err)
		}
		if err := s.Delete(id); !errors.Is(err, ErrInvalidID) {
			t.Errorf("Delete(%q) error = %v, want ErrInvalidID", id, err)
		}
	}
	if n, err := ParseID("M-123"); err != nil || n != 123 {
		t.Errorf("ParseID(M-123) = %d, %v", n, err)
	}
}

func TestListFiltersByExactURLInNumberOrder(t *testing.T) {
	s := newStore(t)
	for i := 0; i < 11; i++ {
		body := elementBody
		if i%2 == 1 {
			body = boxBody
		}
		mustCreate(t, s, body)
	}
	all, err := s.List("")
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(all); got != "M-1,M-2,M-3,M-4,M-5,M-6,M-7,M-8,M-9,M-10,M-11" {
		t.Errorf("List() = %s", got)
	}
	box, err := s.List("https://dev.example.ts.net/")
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(box); got != "M-2,M-4,M-6,M-8,M-10" {
		t.Errorf("List(box url) = %s", got)
	}
	for _, url := range []string{"https://dev.example.ts.net", "https://dev.example.ts.net/?", "http://localhost:3000/pricing"} {
		list, err := s.List(url)
		if err != nil {
			t.Fatal(err)
		}
		if list == nil || len(list) != 0 {
			t.Errorf("List(%q) = %s, want an empty list", url, ids(list))
		}
	}
}

func TestListWithoutMarksDir(t *testing.T) {
	list, err := New(t.TempDir()).List("")
	if err != nil || list == nil || len(list) != 0 {
		t.Errorf("List() = %v, %v; want empty list", list, err)
	}
}

func TestIDsIncreaseAndAreNeverReused(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	mustCreate(t, s, elementBody)
	mustCreate(t, s, elementBody)
	if err := s.Delete("M-3"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("M-1"); err != nil {
		t.Fatal(err)
	}
	if m := mustCreate(t, s, elementBody); m.ID != "M-4" {
		t.Errorf("next ID = %s, want M-4", m.ID)
	}
	all, _ := s.List("")
	if got := ids(all); got != "M-2,M-4" {
		t.Errorf("List() = %s", got)
	}
}

func TestReadersIgnoreOtherFilesAndKeepTempFiles(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	others := []string{".M-90.json.tmp", ".highest.tmp", "M-0.json", "M-05.json", "M-x.json", "M-7.json.bak", "notes.txt"}
	for _, name := range others {
		writeMarksFile(t, s, name, "not json")
	}
	list, err := s.List("")
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(list); got != "M-1" {
		t.Errorf("List() = %s, want M-1", got)
	}
	// M-05.json must not count as number 5.
	if m := mustCreate(t, s, elementBody); m.ID != "M-2" {
		t.Errorf("next ID = %s, want M-2", m.ID)
	}
	if err := s.Delete("M-1"); err != nil {
		t.Fatal(err)
	}
	for _, name := range others {
		if name == ".highest.tmp" {
			continue // the store's own temporary path; replaced by the next write
		}
		if _, err := os.Stat(filepath.Join(s.Dir(), name)); err != nil {
			t.Errorf("%s was removed: %v", name, err)
		}
	}
}

func TestUnparsableMarkFileIsReported(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	writeMarksFile(t, s, "M-2.json", "{ broken")
	_, err := s.List("")
	if err == nil || !strings.Contains(err.Error(), filepath.Join(s.Dir(), "M-2.json")) {
		t.Errorf("List error = %v, want one naming M-2.json", err)
	}
	_, err = s.Get("M-2")
	if err == nil || errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "M-2.json") {
		t.Errorf("Get error = %v, want one naming M-2.json", err)
	}
}

func TestDeleteMissingMarkChangesNothing(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	if err := os.Remove(filepath.Join(s.Dir(), ".highest")); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("M-7"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete(M-7) error = %v, want ErrNotFound", err)
	}
	entries, err := os.ReadDir(s.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "M-1.json" {
		t.Errorf("marks dir changed: %v", entries)
	}
}

func TestDeleteWhenHighestMissingKeepsNumber(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	mustCreate(t, s, elementBody)
	if err := os.Remove(filepath.Join(s.Dir(), ".highest")); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("M-2"); err != nil {
		t.Fatal(err)
	}
	if got := readHighestFile(t, s); got != "2\n" {
		t.Errorf(".highest = %q, want 2", got)
	}
	if m := mustCreate(t, s, elementBody); m.ID != "M-3" {
		t.Errorf("next ID = %s, want M-3", m.ID)
	}
}

func TestDeleteDoesNotLowerHighest(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	mustCreate(t, s, elementBody)
	if err := s.Delete("M-1"); err != nil {
		t.Fatal(err)
	}
	if got := readHighestFile(t, s); got != "2\n" {
		t.Errorf(".highest = %q, want 2", got)
	}
}

func TestCrashBetweenHighestAndMarkFileLeavesGap(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	mustCreate(t, s, elementBody)
	// A crash after .highest was raised to 3 but before M-3.json was renamed
	// into place leaves .highest at 3 and possibly a temporary file.
	writeMarksFile(t, s, ".highest", "3\n")
	writeMarksFile(t, s, ".M-3.json.tmp", `{"partial`)
	if err := s.Delete("M-2"); err != nil {
		t.Fatal(err)
	}
	if m := mustCreate(t, s, elementBody); m.ID != "M-4" {
		t.Errorf("next ID = %s, want M-4", m.ID)
	}
	list, err := s.List("")
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(list); got != "M-1,M-4" {
		t.Errorf("List() = %s, want M-1,M-4", got)
	}
}

func TestMalformedHighestFails(t *testing.T) {
	for _, content := range []string{"", "\n", "abc", "0", "-3", "03", "1 2", "1.5", "99999999999999999999"} {
		t.Run(strconv.Quote(content), func(t *testing.T) {
			s := newStore(t)
			mustCreate(t, s, elementBody)
			writeMarksFile(t, s, ".highest", content)
			if _, err := s.Create(decoded(t, elementBody)); err == nil || !strings.Contains(err.Error(), ".highest") {
				t.Errorf("Create error = %v, want one naming .highest", err)
			}
			if err := s.Delete("M-1"); err == nil || !strings.Contains(err.Error(), ".highest") {
				t.Errorf("Delete error = %v, want one naming .highest", err)
			}
			if _, err := os.Stat(s.Path("M-1")); err != nil {
				t.Errorf("M-1 should still exist: %v", err)
			}
			if _, err := os.Stat(s.Path("M-2")); err == nil {
				t.Error("M-2 should not have been created")
			}
			if got := readHighestFile(t, s); got != content {
				t.Errorf(".highest changed to %q", got)
			}
		})
	}
}

func TestHighestAboveFilesIsUsed(t *testing.T) {
	s := newStore(t)
	writeMarksFile(t, s, ".highest", "41\n")
	if m := mustCreate(t, s, elementBody); m.ID != "M-42" {
		t.Errorf("next ID = %s, want M-42", m.ID)
	}
}

func TestFilesAboveHighestAreUsed(t *testing.T) {
	s := newStore(t)
	mustCreate(t, s, elementBody)
	data, err := os.ReadFile(s.Path("M-1"))
	if err != nil {
		t.Fatal(err)
	}
	writeMarksFile(t, s, "M-9.json", string(data))
	if m := mustCreate(t, s, elementBody); m.ID != "M-10" {
		t.Errorf("next ID = %s, want M-10", m.ID)
	}
}

// checkNumbers asserts that the marks are exactly M-1 .. M-want.
func checkNumbers(t *testing.T, s *Store, want int) {
	t.Helper()
	list, err := s.List("")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != want {
		t.Fatalf("got %d marks, want %d", len(list), want)
	}
	for i, m := range list {
		if m.Number != i+1 || m.ID != "M-"+strconv.Itoa(i+1) {
			t.Fatalf("mark %d is %s", i+1, m.ID)
		}
	}
}

func TestConcurrentCreatesGetDistinctNumbers(t *testing.T) {
	s := newStore(t)
	const workers, each = 8, 10
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Each goroutine has its own Store, as separate requests would.
			if err := createMany(New(filepath.Dir(s.Dir())), each); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	checkNumbers(t, s, workers*each)
}

func TestConcurrentCreatesAcrossProcesses(t *testing.T) {
	s := newStore(t)
	dataDir := filepath.Dir(s.Dir())
	const procs, goroutines, each = 2, 4, 15

	var cmds []*exec.Cmd
	var outputs []*bytes.Buffer
	for i := 0; i < procs; i++ {
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		cmd.Env = append(os.Environ(), helperDirEnv+"="+dataDir, helperCountEnv+"="+strconv.Itoa(each))
		out := &bytes.Buffer{}
		cmd.Stdout, cmd.Stderr = out, out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		cmds, outputs = append(cmds, cmd), append(outputs, out)
	}

	var wg sync.WaitGroup
	errs := make(chan error, goroutines)
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := createMany(New(dataDir), each); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	for i, cmd := range cmds {
		if err := cmd.Wait(); err != nil {
			t.Errorf("helper process failed: %v\n%s", err, outputs[i])
		}
	}
	if t.Failed() {
		t.FailNow()
	}
	checkNumbers(t, s, (procs+goroutines)*each)
}

func TestListSkipsMarksDeletedDuringListing(t *testing.T) {
	s := newStore(t)
	const n = 100
	for i := 0; i < n; i++ {
		mustCreate(t, s, elementBody)
	}
	done := make(chan error, 1)
	go func() {
		for i := 1; i <= n; i++ {
			if err := s.Delete("M-" + strconv.Itoa(i)); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			return
		default:
		}
		if _, err := s.List(""); err != nil {
			t.Errorf("List during deletes: %v", err)
			<-done
			return
		}
	}
}
