package marks

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/vacuumware/gmark/internal/config"
)

// ErrNotFound is returned when a mark does not exist.
var ErrNotFound = errors.New("mark not found")

// ErrInvalidID is returned for an ID that is not M-<n> with n a positive
// decimal integer without leading zeros.
var ErrInvalidID = errors.New("invalid mark ID")

const highestName = ".highest"

// Store reads and writes mark files in <data>/marks. Writes and deletes take
// an exclusive flock on <data>/marks.lock, opened anew for each operation, so
// goroutines in one process and separate processes are serialized alike.
// Reads need no lock because files are replaced atomically.
type Store struct {
	dir      string
	lockPath string
}

// New returns the store for the data directory dataDir.
func New(dataDir string) *Store {
	return &Store{dir: config.MarksDir(dataDir), lockPath: config.MarksLockPath(dataDir)}
}

// Dir returns the directory holding the mark files.
func (s *Store) Dir() string { return s.dir }

// Path returns the file path of the mark with the given ID.
func (s *Store) Path(id string) string { return filepath.Join(s.dir, id+".json") }

// ParseID returns the number in an ID of the form M-<n>.
func ParseID(id string) (int, error) {
	n, ok := parseNumber(strings.TrimPrefix(id, "M-"))
	if !ok || !strings.HasPrefix(id, "M-") {
		return 0, fmt.Errorf("%w %q: want M-<n>, such as M-7", ErrInvalidID, id)
	}
	return n, nil
}

// parseNumber accepts a positive decimal integer without sign or leading zeros.
func parseNumber(s string) (int, bool) {
	if s == "" || s[0] < '1' || s[0] > '9' || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// fileNumber returns the mark number for a file named M-<n>.json.
func fileNumber(name string) (int, bool) {
	if !strings.HasPrefix(name, "M-") || !strings.HasSuffix(name, ".json") {
		return 0, false
	}
	return parseNumber(strings.TrimSuffix(strings.TrimPrefix(name, "M-"), ".json"))
}

// Create saves m as a new mark. m must come from Decode. Create sets
// schema_version, id, number, and created_at, and returns the saved mark.
func (s *Store) Create(m Mark) (*Mark, error) {
	err := s.withLock(func() error {
		if err := os.MkdirAll(s.dir, 0o700); err != nil {
			return fmt.Errorf("cannot create marks directory: %v", err)
		}
		top, err := s.highestFileNumber()
		if err != nil {
			return err
		}
		highest, _, err := s.readHighest()
		if err != nil {
			return err
		}
		top = max(top, highest)
		if top == math.MaxInt {
			return errors.New("no mark numbers left")
		}
		n := top + 1

		// .highest is written first, so a crash before the mark file is
		// written skips the number instead of ever reusing it.
		if err := s.writeHighest(n); err != nil {
			return err
		}
		m.SchemaVersion = SchemaVersion
		m.Number = n
		m.ID = "M-" + strconv.Itoa(n)
		m.CreatedAt = time.Now().UTC().Format(time.RFC3339)
		data, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return fmt.Errorf("cannot encode mark: %v", err)
		}
		return s.writeFile(m.ID+".json", append(data, '\n'))
	})
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// Get returns the mark with the given ID.
func (s *Store) Get(id string) (*Mark, error) {
	if _, err := ParseID(id); err != nil {
		return nil, err
	}
	m, err := s.read(id + ".json")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return m, err
}

// List returns the marks whose url equals url exactly, or all marks if url
// is empty, ordered by number.
func (s *Store) List(url string) ([]*Mark, error) {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return []*Mark{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read marks directory: %v", err)
	}
	type numbered struct {
		n    int
		name string
	}
	var files []numbered
	for _, e := range entries {
		if n, ok := fileNumber(e.Name()); ok {
			files = append(files, numbered{n, e.Name()})
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].n < files[j].n })

	list := []*Mark{}
	for _, f := range files {
		m, err := s.read(f.name)
		if errors.Is(err, fs.ErrNotExist) {
			continue // deleted after the directory was read
		}
		if err != nil {
			return nil, err
		}
		if url == "" || m.URL == url {
			list = append(list, m)
		}
	}
	return list, nil
}

// Delete removes the mark with the given ID. It first raises .highest to at
// least the mark's number, so the number is never reused.
func (s *Store) Delete(id string) error {
	n, err := ParseID(id)
	if err != nil {
		return err
	}
	return s.withLock(func() error {
		path := s.Path(id)
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w: %s", ErrNotFound, id)
		} else if err != nil {
			return fmt.Errorf("cannot check mark file %s: %v", path, err)
		}
		highest, _, err := s.readHighest()
		if err != nil {
			return err
		}
		if highest < n {
			if err := s.writeHighest(n); err != nil {
				return err
			}
		}
		if err := os.Remove(path); err != nil {
			return fmt.Errorf("cannot delete mark file: %v", err)
		}
		return syncDir(s.dir)
	})
}

// read loads one mark file. A missing file returns an error wrapping
// fs.ErrNotExist; any other failure names the file so the owner can fix it.
func (s *Store) read(name string) (*Mark, error) {
	path := filepath.Join(s.dir, name)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read mark file %s: %v", path, err)
	}
	var m Mark
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("cannot parse mark file %s: %v", path, err)
	}
	return &m, nil
}

// highestFileNumber returns the highest number among M-<n>.json file names, or 0.
func (s *Store) highestFileNumber() (int, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return 0, fmt.Errorf("cannot read marks directory: %v", err)
	}
	top := 0
	for _, e := range entries {
		if n, ok := fileNumber(e.Name()); ok {
			top = max(top, n)
		}
	}
	return top, nil
}

// readHighest returns the number in .highest, or 0 and false if the file is
// missing. A file that does not hold a single positive integer is an error;
// nothing is guessed.
func (s *Store) readHighest() (int, bool, error) {
	path := filepath.Join(s.dir, highestName)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("cannot read %s: %v", path, err)
	}
	n, ok := parseNumber(strings.TrimSpace(string(data)))
	if !ok {
		return 0, false, fmt.Errorf("%s does not hold a single positive integer; fix or remove it by hand", path)
	}
	return n, true, nil
}

func (s *Store) writeHighest(n int) error {
	return s.writeFile(highestName, []byte(strconv.Itoa(n)+"\n"))
}

// writeFile replaces name in the marks directory atomically: it writes
// .<name>.tmp, fsyncs it, renames it over name, and fsyncs the directory.
// Callers hold the lock, so the fixed temporary name is never shared; a
// temporary file left by a crash is simply replaced.
func (s *Store) writeFile(name string, data []byte) error {
	tmp := filepath.Join(s.dir, "."+strings.TrimPrefix(name, ".")+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("cannot create temporary file: %v", err)
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("cannot write temporary file %s: %v", tmp, err)
	}
	if err := os.Rename(tmp, filepath.Join(s.dir, name)); err != nil {
		return fmt.Errorf("cannot replace %s: %v", name, err)
	}
	return syncDir(s.dir)
}

// withLock runs fn while holding an exclusive flock on the lock file.
// Closing the file releases the lock.
func (s *Store) withLock(fn func() error) error {
	f, err := os.OpenFile(s.lockPath, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("cannot open lock file: %v", err)
	}
	defer f.Close()
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("cannot lock %s: %v", s.lockPath, err)
	}
	return fn()
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("cannot open %s to sync it: %v", dir, err)
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("cannot sync %s: %v", dir, err)
	}
	return nil
}
