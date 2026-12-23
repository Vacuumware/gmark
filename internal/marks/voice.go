package marks

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// MaxVoiceBytes is the largest voice note accepted, in bytes (50 MiB).
const MaxVoiceBytes = 50 << 20

// ErrVoiceTooLarge and ErrVoiceEmpty are returned by WriteUpload.
var (
	ErrVoiceTooLarge = errors.New("voice note is larger than 50 MiB")
	ErrVoiceEmpty    = errors.New("voice note is empty")
)

// voiceTypes maps the media types browsers record to file extensions.
var voiceTypes = []struct{ mediaType, ext string }{
	{"audio/webm", ".webm"},
	{"audio/ogg", ".ogg"},
	{"audio/mp4", ".m4a"},
}

// VoiceExt returns the file extension for a voice note's media type.
// Parameters such as ";codecs=opus" are ignored.
func VoiceExt(contentType string) (string, bool) {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", false
	}
	for _, v := range voiceTypes {
		if v.mediaType == mt {
			return v.ext, true
		}
	}
	return "", false
}

// voiceType returns the media type for a voice note's file extension.
func voiceType(ext string) (string, bool) {
	for _, v := range voiceTypes {
		if v.ext == ext {
			return v.mediaType, true
		}
	}
	return "", false
}

// Saved is a mark as returned to clients: the mark file plus the voice notes
// and previews read from the mark's folder. The folder is the only record of
// them; they are never written into the mark file.
type Saved struct {
	Mark
	VoiceNotes []VoiceNote `json:"voice_notes"`
	Previews   []Preview   `json:"previews"`
}

// VoiceNote describes one voice-<k>.<ext> file in a mark's folder. Path is
// set only for local agents (MCP), never in responses to browsers.
type VoiceNote struct {
	Number int    `json:"number"`
	File   string `json:"file"`
	Type   string `json:"type"`
	Bytes  int64  `json:"bytes"`
	Path   string `json:"path,omitempty"`
}

// Preview is one change proposed by an agent for a mark.
type Preview struct {
	SchemaVersion int    `json:"schema_version"`
	Number        int    `json:"number"`
	Order         int    `json:"order"`
	CreatedAt     string `json:"created_at"`
	Summary       string `json:"summary"`
	CSS           string `json:"css"`
	Script        string `json:"script"`
}

// Upload is a voice note written to a temporary file in the marks directory
// and synced, ready to be handed to Create.
type Upload struct {
	Path string
	Ext  string
}

// Failpoint lets tests observe named steps of a write, and fail one by
// returning an error. It is nil outside tests.
var Failpoint func(step string) error

func failpoint(step string) error {
	if Failpoint == nil {
		return nil
	}
	return Failpoint(step)
}

// NewUpload creates a temporary upload file marks/.upload-*, creating the
// marks directory first if it is missing.
func (s *Store) NewUpload() (*os.File, error) {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return nil, fmt.Errorf("cannot create marks directory: %v", err)
	}
	f, err := os.CreateTemp(s.dir, ".upload-*")
	if err != nil {
		return nil, fmt.Errorf("cannot create upload file: %v", err)
	}
	return f, nil
}

// WriteUpload copies one voice note from r into a new upload file, then
// fsyncs and closes it. It accepts 1 byte to MaxVoiceBytes. On any failure
// the upload file is removed.
func (s *Store) WriteUpload(r io.Reader, ext string) (Upload, error) {
	f, err := s.NewUpload()
	if err != nil {
		return Upload{}, err
	}
	n, err := io.Copy(f, io.LimitReader(r, MaxVoiceBytes+1))
	switch {
	case err != nil:
		err = fmt.Errorf("cannot write upload file: %w", err)
	case n > MaxVoiceBytes:
		err = ErrVoiceTooLarge
	case n == 0:
		err = ErrVoiceEmpty
	}
	if err == nil {
		if err = failpoint("upload-sync"); err == nil {
			err = f.Sync()
		}
		if err != nil {
			err = fmt.Errorf("cannot sync upload file: %v", err)
		}
	}
	cerr := failpoint("upload-close")
	if closeErr := f.Close(); cerr == nil {
		cerr = closeErr
	}
	if err == nil && cerr != nil {
		err = fmt.Errorf("cannot close upload file: %v", cerr)
	}
	if err != nil {
		os.Remove(f.Name())
		return Upload{}, err
	}
	return Upload{Path: f.Name(), Ext: ext}, nil
}

// voiceName returns the file name of voice note k.
func voiceName(k int, ext string) string { return fmt.Sprintf("voice-%d%s", k, ext) }

// voiceNumber returns k for a file named voice-<k>.<ext> with a known ext.
func voiceNumber(name string) (int, string, bool) {
	ext := filepath.Ext(name)
	mt, ok := voiceType(ext)
	if !ok || !strings.HasPrefix(name, "voice-") {
		return 0, "", false
	}
	k, ok := parseNumber(strings.TrimSuffix(strings.TrimPrefix(name, "voice-"), ext))
	return k, mt, ok
}

// withAttachments returns m with the voice notes and previews in its folder.
// A mark without a folder has empty lists.
func (s *Store) withAttachments(m *Mark) (*Saved, error) {
	saved := &Saved{Mark: *m, VoiceNotes: []VoiceNote{}, Previews: []Preview{}}
	folder := s.FolderPath(m.ID)
	entries, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return saved, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read mark folder %s: %v", folder, err)
	}
	for _, e := range entries {
		k, mt, ok := voiceNumber(e.Name())
		if !ok || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue // removed with its mark after the folder was read
		}
		if err != nil {
			return nil, fmt.Errorf("cannot read %s: %v", filepath.Join(folder, e.Name()), err)
		}
		saved.VoiceNotes = append(saved.VoiceNotes, VoiceNote{Number: k, File: e.Name(), Type: mt, Bytes: info.Size()})
	}
	sort.Slice(saved.VoiceNotes, func(i, j int) bool { return saved.VoiceNotes[i].Number < saved.VoiceNotes[j].Number })
	return saved, nil
}
