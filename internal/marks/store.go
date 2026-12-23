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

// ErrUnconfirmed is wrapped by errors for a change that took effect but whose
// directory fsync failed, so it may not survive a power loss. The change is
// left in place.
var ErrUnconfirmed = errors.New("not confirmed on disk")

// ErrInvalidID is returned for an ID that is not M-<n> with n a positive
// decimal integer without leading zeros.
var ErrInvalidID = errors.New("invalid mark ID")

const highestName = ".highest"

// Store reads and writes mark files in <data>/marks, and each mark's voice
// notes and previews in the folder <data>/marks/M-<n>/. Writes and deletes
// take an exclusive flock on <data>/marks.lock, opened anew for each
// operation, so goroutines in one process and separate processes are
// serialized alike. Get and List take a shared flock on the same file, so a
// reader never sees a preview without every preview proposed before it, and
// a page that applies previews as they come ends up as a reloaded page does.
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

// FolderPath returns the path of the folder holding a mark's voice notes.
func (s *Store) FolderPath(id string) string { return filepath.Join(s.dir, id) }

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

// folderNumber returns the mark number for a folder named M-<n>.
func folderNumber(name string) (int, bool) {
	if !strings.HasPrefix(name, "M-") {
		return 0, false
	}
	return parseNumber(strings.TrimPrefix(name, "M-"))
}

// Create saves m as a new mark, with the voice notes written by WriteUpload,
// in order. m must come from Decode. Create sets schema_version, id, number,
// and created_at, and returns the saved mark.
//
// The voice notes are moved into the mark's folder before the mark file is
// written, so a reader never sees the mark without them. A failure before
// the mark file is renamed into place undoes the work and saves nothing.
// After that only the final directory fsync can fail; then Create returns
// the saved mark together with an error wrapping ErrUnconfirmed. The upload
// files are gone when Create returns, whatever the result.
func (s *Store) Create(m Mark, voices ...Upload) (*Saved, error) {
	defer func() {
		for _, v := range voices {
			os.Remove(v.Path) // already gone once moved into the folder
		}
	}()
	var saved *Saved
	err := s.withLock(func() error {
		if err := os.MkdirAll(s.dir, 0o700); err != nil {
			return fmt.Errorf("cannot create marks directory: %v", err)
		}
		top, err := s.highestUsedNumber()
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

		// The folder only exists here if it was made by hand during this
		// request; its files must never be mixed into a new mark.
		folder := s.FolderPath(m.ID)
		if err := failpoint("folder-check"); err != nil {
			return err
		}
		if _, err := os.Lstat(folder); err == nil {
			return fmt.Errorf("cannot save mark %s: folder %s already exists", m.ID, folder)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("cannot check folder %s: %v", folder, err)
		}

		var moved []string
		undo := func(cause error) error {
			if len(voices) == 0 {
				return cause
			}
			if err := s.removeNewFolder(folder, moved); err != nil {
				return fmt.Errorf("%v; cleanup failed and folder %s was left: %v", cause, folder, err)
			}
			return cause
		}
		if len(voices) > 0 {
			if err := os.Mkdir(folder, 0o700); err != nil {
				return fmt.Errorf("cannot create folder %s: %v", folder, err)
			}
			for i, v := range voices {
				name := voiceName(i+1, v.Ext)
				err := failpoint("voice-rename")
				if err == nil {
					err = os.Rename(v.Path, filepath.Join(folder, name))
				}
				if err != nil {
					return undo(fmt.Errorf("cannot move voice note into %s: %v", folder, err))
				}
				moved = append(moved, name)
			}
			if err := syncDir(folder); err != nil {
				return undo(err)
			}
		}

		// The saved mark is built before publication, so once the mark file
		// is in place only the final fsync can still fail.
		var built *Saved
		err = failpoint("read-back")
		if err == nil {
			built, err = s.withAttachments(&m)
		}
		if err != nil {
			return undo(err)
		}
		if err := s.replaceFile(s.dir, tempName(m.ID+".json"), m.ID+".json", append(data, '\n')); err != nil {
			return undo(err)
		}
		saved = built
		// The mark is published. This fsync of marks/ also makes the entry of
		// a new folder durable.
		err = failpoint("publish-sync")
		if err == nil {
			err = syncDir(s.dir)
		}
		if err != nil {
			return fmt.Errorf("mark %s was saved but %w: %v", m.ID, ErrUnconfirmed, err)
		}
		return nil
	})
	if err != nil && saved == nil {
		return nil, err
	}
	return saved, err
}

// removeNewFolder removes the named files from a folder Create made, then
// the folder itself. It never removes recursively, so files it did not put
// there are kept.
func (s *Store) removeNewFolder(folder string, names []string) error {
	if err := failpoint("cleanup"); err != nil {
		return err
	}
	for _, name := range names {
		if err := os.Remove(filepath.Join(folder, name)); err != nil {
			return err
		}
	}
	return os.Remove(folder)
}

// Get returns the mark with the given ID, with its voice notes and previews.
// It reads under the lock (see Store).
func (s *Store) Get(id string) (*Saved, error) {
	if _, err := ParseID(id); err != nil {
		return nil, err
	}
	if _, err := os.Stat(s.dir); errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	list, err := s.readWithGUIDs(func() ([]*Saved, error) {
		m, err := s.read(id + ".json")
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		if err != nil {
			return nil, err
		}
		saved, err := s.withAttachments(m)
		if err != nil {
			return nil, err
		}
		return []*Saved{saved}, nil
	})
	if err != nil {
		return nil, err
	}
	return list[0], nil
}

// List returns the marks whose url equals url exactly, or all marks if url
// is empty, ordered by number, each with its voice notes and previews.
// Folders without a mark file are ignored. It reads under the lock (see
// Store).
func (s *Store) List(url string) ([]*Saved, error) {
	if _, err := os.Stat(s.dir); errors.Is(err, fs.ErrNotExist) {
		return []*Saved{}, nil
	}
	return s.readWithGUIDs(func() ([]*Saved, error) { return s.list(url) })
}

// readWithGUIDs runs read under the shared lock. If the result holds a
// script preview without a guid, it runs read again under the exclusive
// lock and stores the missing guids (assignGUIDs). If that cannot be done,
// as in a read-only data directory, the first result is returned as it is.
func (s *Store) readWithGUIDs(read func() ([]*Saved, error)) ([]*Saved, error) {
	var list []*Saved
	err := s.withReadLock(func() error {
		var err error
		list, err = read()
		return err
	})
	if err != nil || !missingGUID(list) {
		return list, err
	}
	s.withLock(func() error {
		fresh, err := read()
		if err != nil {
			return err
		}
		s.assignGUIDs(fresh)
		list = fresh
		return nil
	})
	return list, nil
}

func (s *Store) list(url string) ([]*Saved, error) {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return []*Saved{}, nil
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

	list := []*Saved{}
	for _, f := range files {
		m, err := s.read(f.name)
		if errors.Is(err, fs.ErrNotExist) {
			continue // deleted after the directory was read
		}
		if err != nil {
			return nil, err
		}
		if url != "" && m.URL != url {
			continue
		}
		saved, err := s.withAttachments(m)
		if err != nil {
			return nil, err
		}
		list = append(list, saved)
	}
	return list, nil
}

// Delete removes the mark with the given ID, then its folder with all its
// voice notes and previews. It first raises .highest to at least the mark's
// number, so the number is never reused. The folder is removed only once the
// removal of the mark file is confirmed on disk, so a crash can never bring
// back a mark that lost some of its voice notes or previews. HTTP and MCP
// deletes both call it.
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
		err = failpoint("delete-sync")
		if err == nil {
			err = syncDir(s.dir)
		}
		if err != nil {
			return fmt.Errorf("mark %s was deleted but %w; its folder %s/ was kept: %v", id, ErrUnconfirmed, id, err)
		}

		folder := s.FolderPath(id)
		if _, err := os.Lstat(folder); errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		err = failpoint("delete-folder")
		if err == nil {
			err = os.RemoveAll(folder)
		}
		if err == nil {
			err = syncDir(s.dir)
		}
		if err != nil {
			return fmt.Errorf("mark %s was deleted, but its folder %s could not be removed: %v", id, folder, err)
		}
		return nil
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

// highestUsedNumber returns the highest number among M-<n>.json file names
// and M-<n>/ folder names, or 0. Counting folders means a folder left
// without its mark is never given to a new mark.
func (s *Store) highestUsedNumber() (int, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return 0, fmt.Errorf("cannot read marks directory: %v", err)
	}
	top := 0
	for _, e := range entries {
		if n, ok := fileNumber(e.Name()); ok {
			top = max(top, n)
		}
		if n, ok := folderNumber(e.Name()); ok && e.IsDir() {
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
	if err := s.replaceFile(s.dir, tempName(highestName), highestName, []byte(strconv.Itoa(n)+"\n")); err != nil {
		return err
	}
	return syncDir(s.dir)
}

// tempName returns .<name>.tmp, the temporary file used to write name.
func tempName(name string) string { return "." + strings.TrimPrefix(name, ".") + ".tmp" }

// replaceFile replaces name in dir atomically: it writes the temporary file
// tmpName in dir, fsyncs it, and renames it over name. The caller fsyncs dir.
// Callers hold the lock, so the fixed temporary name is never shared; a
// temporary file left by a crash is simply replaced.
func (s *Store) replaceFile(dir, tmpName, name string, data []byte) error {
	tmp := filepath.Join(dir, tmpName)
	if err := failpoint("write:" + name); err != nil {
		return fmt.Errorf("cannot write temporary file %s: %v", tmp, err)
	}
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
		os.Remove(tmp)
		return fmt.Errorf("cannot write temporary file %s: %v", tmp, err)
	}
	if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("cannot replace %s: %v", name, err)
	}
	return nil
}

// withLock runs fn while holding an exclusive flock on the lock file.
func (s *Store) withLock(fn func() error) error { return s.lock(syscall.LOCK_EX, fn) }

// withReadLock runs fn while holding a shared flock on the lock file, so
// readers wait for any writer but not for each other.
func (s *Store) withReadLock(fn func() error) error { return s.lock(syscall.LOCK_SH, fn) }

// lock runs fn while holding a flock of kind how on the lock file. Closing
// the file releases the lock.
func (s *Store) lock(how int, fn func() error) error {
	f, err := os.OpenFile(s.lockPath, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil && how == syscall.LOCK_SH {
		// A shared lock needs only read access, so marks can still be read
		// from a read-only data directory.
		ro, roErr := os.Open(s.lockPath)
		if roErr == nil {
			f, err = ro, nil
		} else if errors.Is(roErr, fs.ErrNotExist) && notWritable(err) {
			// No lock file and none can be created: no writer can hold the
			// lock or write marks here, so the read runs without it.
			return fn()
		}
	}
	if err != nil {
		return fmt.Errorf("cannot open lock file: %v", err)
	}
	defer f.Close()
	for {
		err = syscall.Flock(int(f.Fd()), how)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("cannot lock %s: %v", s.lockPath, err)
	}
	return fn()
}

// notWritable reports whether err means a file could not be created because
// its location is read-only or not writable by this process.
func notWritable(err error) bool {
	return errors.Is(err, syscall.EROFS) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM)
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
