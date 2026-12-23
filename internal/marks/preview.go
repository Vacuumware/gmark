package marks

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxSummaryLength is the longest preview summary, in Unicode code points.
const MaxSummaryLength = 200

// MaxPreviewBytes is the largest size of a preview's css and script
// together, in bytes of UTF-8.
const MaxPreviewBytes = 64 << 10

const (
	previewTempName = ".preview.tmp"
	lineBreaks      = "\r\n\v\f\u0085\u2028\u2029"
)

// Preview is one change proposed by an agent for a mark, stored as
// M-<n>/preview-<k>.json. Number counts proposals within the mark; Order is
// the proposal's place among all proposals in the store, and previews are
// applied by it.
type Preview struct {
	SchemaVersion int    `json:"schema_version"`
	Number        int    `json:"number"`
	Order         int    `json:"order"`
	CreatedAt     string `json:"created_at"`
	Summary       string `json:"summary"`
	CSS           string `json:"css"`
	Script        string `json:"script"`
}

// NewPreview validates a proposal and returns it without the fields Propose
// sets. A proposal that contains token in any field is refused; an empty
// token means there is none to check.
func NewPreview(summary, css, script, token string) (Preview, error) {
	n := utf8.RuneCountInString(summary)
	switch {
	case n == 0:
		return Preview{}, errors.New(`"summary" is required and must not be empty`)
	case n > MaxSummaryLength:
		return Preview{}, fmt.Errorf(`"summary" is longer than %d characters`, MaxSummaryLength)
	case strings.ContainsAny(summary, lineBreaks):
		return Preview{}, errors.New(`"summary" must be one line, without line breaks`)
	case css == "" && script == "":
		return Preview{}, errors.New(`at least one of "css" and "script" must not be empty`)
	case len(css)+len(script) > MaxPreviewBytes:
		return Preview{}, fmt.Errorf(`"css" and "script" together are larger than %d bytes`, MaxPreviewBytes)
	}
	if token != "" {
		for _, field := range []string{summary, css, script} {
			if strings.Contains(field, token) {
				return Preview{}, errors.New("a proposal must not contain the gmark token")
			}
		}
	}
	return Preview{Summary: summary, CSS: css, Script: script}, nil
}

// Propose stores p, which must come from NewPreview, as the next
// preview-<k>.json of a saved mark. It sets schema_version, number, order,
// and created_at, and returns the stored preview. A missing mark returns
// ErrNotFound and changes nothing, as does any failure before the preview
// file is renamed into place. After that the mark's folder and then the
// marks directory are fsynced on every call, as in AddVoice; if either
// fsync fails, the preview stays and the error wraps ErrUnconfirmed.
func (s *Store) Propose(id string, p Preview) (*Preview, error) {
	if _, err := ParseID(id); err != nil {
		return nil, err
	}
	var stored *Preview
	err := s.withLock(func() error {
		if _, err := os.Lstat(s.Path(id)); errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w: %s", ErrNotFound, id)
		} else if err != nil {
			return fmt.Errorf("cannot check mark file %s: %v", s.Path(id), err)
		}
		order, err := s.highestOrder()
		if err != nil {
			return err
		}
		folder := s.FolderPath(id)
		created := false
		if err := os.Mkdir(folder, 0o700); err == nil {
			created = true
		} else if !errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("cannot create folder %s: %v", folder, err)
		}
		k, err := nextPreviewNumber(folder)
		if err == nil {
			p.SchemaVersion = SchemaVersion
			p.Number = k
			p.Order = order + 1
			p.CreatedAt = time.Now().UTC().Format(time.RFC3339)
			var data []byte
			data, err = json.MarshalIndent(p, "", "  ")
			if err == nil {
				err = s.replaceFile(folder, previewTempName, previewName(k), append(data, '\n'))
			}
		}
		if err != nil {
			if created {
				os.Remove(folder) // never recursive: only an empty folder goes
			}
			return fmt.Errorf("cannot add preview to %s: %v", id, err)
		}
		stored = &p
		err = failpoint("folder-sync")
		if err == nil {
			err = syncDir(folder)
		}
		if err == nil {
			err = failpoint("marks-sync")
		}
		if err == nil {
			err = syncDir(s.dir)
		}
		if err != nil {
			return fmt.Errorf("preview %s/%d was saved but %w: %v", id, k, ErrUnconfirmed, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return stored, nil
}

// highestOrder returns the highest order in any preview file in any mark
// folder, or 0. Callers hold the lock.
func (s *Store) highestOrder() (int, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return 0, fmt.Errorf("cannot read marks directory: %v", err)
	}
	top := 0
	for _, e := range entries {
		if _, ok := folderNumber(e.Name()); !ok || !e.IsDir() {
			continue
		}
		folder := filepath.Join(s.dir, e.Name())
		files, err := os.ReadDir(folder)
		if err != nil {
			return 0, fmt.Errorf("cannot read mark folder %s: %v", folder, err)
		}
		for _, f := range files {
			if _, ok := previewNumber(f.Name()); !ok || !f.Type().IsRegular() {
				continue
			}
			p, err := readPreview(filepath.Join(folder, f.Name()))
			if err != nil {
				return 0, err
			}
			top = max(top, p.Order)
		}
	}
	return top, nil
}

// nextPreviewNumber returns 1 plus the highest preview number in folder.
func nextPreviewNumber(folder string) (int, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return 0, err
	}
	top := 0
	for _, e := range entries {
		if k, ok := previewNumber(e.Name()); ok {
			top = max(top, k)
		}
	}
	return top + 1, nil
}

// previewName returns the file name of preview k.
func previewName(k int) string { return fmt.Sprintf("preview-%d.json", k) }

// previewNumber returns k for a file named preview-<k>.json.
func previewNumber(name string) (int, bool) {
	rest, ok := strings.CutPrefix(name, "preview-")
	if !ok {
		return 0, false
	}
	if rest, ok = strings.CutSuffix(rest, ".json"); !ok {
		return 0, false
	}
	return parseNumber(rest)
}

// readPreview loads one preview file. A missing file returns an error
// wrapping fs.ErrNotExist; any other failure names the file.
func readPreview(path string) (Preview, error) {
	var p Preview
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return p, err
	}
	if err != nil {
		return p, fmt.Errorf("cannot read preview file %s: %v", path, err)
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return p, fmt.Errorf("cannot parse preview file %s: %v", path, err)
	}
	return p, nil
}
