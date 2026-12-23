// Package httpapi serves the overlay script and the /marks endpoints, with
// the origin check, and the token check unless require_token is false, in
// front of every request under /marks, voice note audio included. It serves
// preview scripts at /preview/<guid>.js without either check, as it serves
// the overlay script. It also serves the MCP tools at /mcp, which always
// requires the token.
package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/vacuumware/gmark/internal/config"
	"github.com/vacuumware/gmark/internal/marks"
	"github.com/vacuumware/gmark/internal/mcp"
	"github.com/vacuumware/gmark/internal/notify"
)

// MaxMCPBodySize is the largest accepted POST /mcp body, in bytes.
const MaxMCPBodySize = 1 << 20

// MCPVersionHeader names the MCP protocol version a client negotiated.
const MCPVersionHeader = "MCP-Protocol-Version"

// MaxBodySize is the largest accepted POST /marks JSON body, and the largest
// mark part of a multipart body, in bytes.
const MaxBodySize = 64 << 10

// MaxVoiceNotes is the most voice notes one POST /marks may carry.
const MaxVoiceNotes = 10

// UploadTimeout replaces the server's read and write timeouts for requests
// that carry voice notes.
const UploadTimeout = 10 * time.Minute

// TokenHeader is the request header that carries the token.
const TokenHeader = "X-Gmark-Token"

type handler struct {
	dataDir      string
	origins      map[string]bool
	requireToken bool
	store        *marks.Store
	mcp          *mcp.Server
	script       []byte
	notify       *notify.Notifier
	log          *log.Logger
}

// New returns the HTTP handler for the data directory dataDir. Mark requests
// are accepted only from the exact origins listed. When requireToken is
// true they also need the current token; when false the token header is
// ignored. script is served at /gmark.js. The token file is read on every
// mark request, so a rotated token takes effect without a restart. notifier
// is started for every mark created through POST /marks and every voice note
// added through POST /marks/M-<n>/voice; nil means no notify command is
// configured.
func New(dataDir string, origins []string, requireToken bool, script []byte, notifier *notify.Notifier, logger *log.Logger) http.Handler {
	allowed := make(map[string]bool, len(origins))
	for _, o := range origins {
		allowed[o] = true
	}
	return &handler{
		dataDir:      dataDir,
		origins:      allowed,
		requireToken: requireToken,
		store:        marks.New(dataDir),
		mcp:          mcp.New(dataDir),
		script:       script,
		notify:       notifier,
		log:          logger,
	}
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/gmark.js":
		h.serveScript(w, r)
	case strings.HasPrefix(r.URL.Path, "/preview/"):
		h.servePreviewScript(w, r)
	case r.URL.Path == "/marks" || strings.HasPrefix(r.URL.Path, "/marks/"):
		h.serveMarks(w, r)
	case r.URL.Path == "/mcp":
		h.serveMCP(w, r)
	default:
		writeError(w, http.StatusNotFound, "not found")
	}
}

// serveScript needs no token: a <script> tag cannot send headers, and the
// script holds no secrets.
func (h *handler) serveScript(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(h.script)
}

// servePreviewScript serves the script of one preview at
// /preview/<guid>.js, so the overlay can run it from a <script src> on pages
// whose Content-Security-Policy blocks eval but allows the gmark origin.
// Like /gmark.js it needs no token and has no origin check: a <script src>
// cannot send headers, and a classic script request may send no Origin.
// The guid is random and is given out only with the mark's previews, which
// need the token when it is required. An unknown or malformed guid, or one
// whose mark was deleted, is a 404.
//
// The script runs as the body of a function, as the proposal describes it,
// and only while the page URL without its fragment is the one the overlay
// put in the script element's data-gmark-url. Otherwise the element is
// marked data-gmark-skipped: the page navigated while the script was
// downloading, and the browser runs a loaded script before the overlay
// hears of it. Once the body has finished without an error the element is
// marked data-gmark-ran. A script error, from a cross-origin file, reaches
// the page only as "Script error.", so a missing mark is how the overlay
// tells that the preview failed.
func (h *handler) servePreviewScript(w http.ResponseWriter, r *http.Request) {
	guid, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/preview/"), ".js")
	if !ok || !marks.ValidGUID(guid) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET, HEAD")
		return
	}
	script, err := h.store.PreviewScript(guid)
	if errors.Is(err, marks.ErrNotFound) {
		writeError(w, http.StatusNotFound, "preview not found")
		return
	}
	if err != nil {
		h.log.Printf("cannot read preview: %v", err)
		writeError(w, http.StatusInternalServerError, "cannot read preview")
		return
	}
	hdr := w.Header()
	hdr.Set("Content-Type", "text/javascript; charset=utf-8")
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("X-Content-Type-Options", "nosniff")
	io.WriteString(w, previewScriptFile(script))
}

// previewScriptFile wraps a preview script as servePreviewScript describes.
// The newline before the closing brace ends a last line that is a //
// comment.
func previewScriptFile(script string) string {
	return previewScriptHead + script + previewScriptTail
}

const (
	previewScriptHead = "if (document.currentScript && document.currentScript.getAttribute(\"data-gmark-url\") === location.origin + location.pathname + location.search) {\n" +
		"(function () {\n"
	previewScriptTail = "\n})();\n" +
		"document.currentScript.setAttribute(\"data-gmark-ran\", \"\");\n" +
		"} else if (document.currentScript) document.currentScript.setAttribute(\"data-gmark-skipped\", \"\");\n"
)

// serveMarks checks, in order: origin (403 without CORS headers), preflight
// (204), token if required (401 with CORS headers, so the overlay can read
// the status), then handles the request. Every path under /marks goes
// through these checks, so an unknown path is a 404 only after them.
func (h *handler) serveMarks(w http.ResponseWriter, r *http.Request) {
	origins := r.Header.Values("Origin")
	if len(origins) != 1 || !h.origins[origins[0]] {
		writeError(w, http.StatusForbidden, "origin not allowed")
		return
	}
	hdr := w.Header()
	hdr.Set("Access-Control-Allow-Origin", origins[0])
	hdr.Add("Vary", "Origin")
	hdr.Set("Access-Control-Allow-Methods", "GET, POST, DELETE")
	hdr.Set("Access-Control-Allow-Headers", TokenHeader+", Content-Type")

	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	isCreate := r.URL.Path == "/marks" && r.Method == http.MethodPost
	var token string
	if h.requireToken {
		var ok bool
		token, ok = h.checkToken(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "missing or wrong token")
			return
		}
	} else if isCreate {
		var ok bool
		token, ok = h.tokenForBodyCheck()
		if !ok {
			writeError(w, http.StatusInternalServerError, "cannot read the token file to check the body")
			return
		}
	}

	if r.URL.Path == "/marks" {
		switch r.Method {
		case http.MethodGet:
			h.listMarks(w, r)
		case http.MethodPost:
			h.createMark(w, r, token)
		default:
			methodNotAllowed(w, "GET, POST, OPTIONS")
		}
		return
	}
	h.serveMark(w, r)
}

// serveMark handles the paths of one saved mark:
//
//	DELETE /marks/M-<n>
//	POST   /marks/M-<n>/voice
//	GET    /marks/M-<n>/voice/<k>
//
// An ID that is not M-<n>, or a voice number that is not a positive
// integer without leading zeros, is a 404.
func (h *handler) serveMark(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/marks/"), "/")
	if _, err := marks.ParseID(parts[0]); err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	id := parts[0]
	switch {
	case len(parts) == 1:
		if r.Method != http.MethodDelete {
			methodNotAllowed(w, "DELETE, OPTIONS")
			return
		}
		h.deleteMark(w, id)
	case len(parts) == 2 && parts[1] == "voice":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST, OPTIONS")
			return
		}
		h.addVoice(w, r, id)
	case len(parts) == 3 && parts[1] == "voice":
		k, err := strconv.Atoi(parts[2])
		if err != nil || k < 1 || strconv.Itoa(k) != parts[2] {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET, OPTIONS")
			return
		}
		h.serveVoice(w, r, id, k)
	default:
		writeError(w, http.StatusNotFound, "not found")
	}
}

// serveMCP offers the MCP tools over Streamable HTTP, answered by the same
// handler as stdio. It is stateless and has no server-to-client stream, so
// only POST is served and Mcp-Session-Id is never sent. Checks, in order:
// no Origin header at all, even a listed one, because MCP clients are not
// browsers and this blocks web pages and DNS rebinding (403, no CORS
// headers); the token is always required, even when require_token is false
// (401); POST only (405); at most 1 MiB (413); a supported
// MCP-Protocol-Version header, if present (400).
func (h *handler) serveMCP(w http.ResponseWriter, r *http.Request) {
	if _, ok := r.Header["Origin"]; ok {
		writeError(w, http.StatusForbidden, "origin not allowed")
		return
	}
	if _, ok := h.checkToken(r); !ok {
		writeError(w, http.StatusUnauthorized, "missing or wrong token")
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxMCPBodySize))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "body is larger than 1 MiB")
			return
		}
		writeError(w, http.StatusBadRequest, "cannot read body")
		return
	}
	if v := r.Header.Values(MCPVersionHeader); len(v) > 0 && (len(v) != 1 || !mcp.SupportedVersion(v[0])) {
		writeError(w, http.StatusBadRequest, "unsupported "+MCPVersionHeader)
		return
	}
	reply, invalid, err := h.mcp.Handle(body)
	if err != nil {
		h.log.Printf("mcp: %v", err)
		writeError(w, http.StatusInternalServerError, "cannot encode reply")
		return
	}
	if reply == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	status := http.StatusOK
	if invalid {
		status = http.StatusBadRequest
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(append(reply, '\n'))
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeError(w, http.StatusMethodNotAllowed, "method not allowed")
}

// deleteMark calls the same Delete as the MCP tool delete_mark, which also
// removes the mark's voice notes and previews. Error replies never include
// filesystem paths; the full error is logged.
func (h *handler) deleteMark(w http.ResponseWriter, id string) {
	err := h.store.Delete(id)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, marks.ErrNotFound):
		writeError(w, http.StatusNotFound, "mark not found")
	case errors.Is(err, marks.ErrUnconfirmed):
		h.log.Printf("%v", err)
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("mark %s was deleted but not confirmed on disk", id))
	default:
		h.log.Printf("cannot delete mark: %v", err)
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("cannot delete mark %s", id))
	}
}

// addVoice streams the body, the raw audio, to a synced upload file and
// adds it to the mark. The mark is checked before the body is read, and
// again by AddVoice under the store lock. Notify runs only once the note is
// confirmed on disk.
func (h *handler) addVoice(w http.ResponseWriter, r *http.Request, id string) {
	extendDeadlines(w, true)
	if _, err := h.store.Get(id); errors.Is(err, marks.ErrNotFound) {
		writeError(w, http.StatusNotFound, "mark not found")
		return
	} else if err != nil {
		h.log.Printf("cannot read mark: %v", err)
		writeError(w, http.StatusInternalServerError, "cannot read mark")
		return
	}
	ext, ok := marks.VoiceExt(r.Header.Get("Content-Type"))
	if !ok {
		writeError(w, http.StatusUnsupportedMediaType, "voice notes must be audio/webm, audio/ogg, or audio/mp4")
		return
	}
	u, ok := h.writeUpload(w, r.Body, ext)
	if !ok {
		return
	}
	saved, err := h.store.AddVoice(id, u)
	switch {
	case err == nil:
		h.startNotify(notify.VoiceNote, id)
		writeJSON(w, http.StatusCreated, saved)
	case errors.Is(err, marks.ErrNotFound):
		writeError(w, http.StatusNotFound, "mark not found")
	case errors.Is(err, marks.ErrUnconfirmed):
		h.log.Printf("%v", err)
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("a voice note on %s was saved but not confirmed on disk", id))
	default:
		h.log.Printf("cannot save voice note: %v", err)
		writeError(w, http.StatusInternalServerError, "cannot save voice note")
	}
}

// writeUpload writes one voice note to a synced upload file. On failure it
// sends the error reply and returns false.
func (h *handler) writeUpload(w http.ResponseWriter, body io.Reader, ext string) (marks.Upload, bool) {
	u, err := h.store.WriteUpload(body, ext)
	switch {
	case err == nil:
		return u, true
	case errors.Is(err, marks.ErrVoiceTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "voice note is larger than 50 MiB")
	case errors.Is(err, marks.ErrVoiceEmpty):
		writeError(w, http.StatusBadRequest, "voice note is empty")
	default:
		h.log.Printf("cannot store voice note: %v", err)
		writeError(w, http.StatusInternalServerError, "cannot store voice note")
	}
	return marks.Upload{}, false
}

// serveVoice streams one voice note. The file is opened once VoiceFile
// returns, so the audio is sent without holding the store lock.
func (h *handler) serveVoice(w http.ResponseWriter, r *http.Request, id string, k int) {
	extendDeadlines(w, false)
	path, mediaType, err := h.store.VoiceFile(id, k)
	var f *os.File
	if err == nil {
		f, err = os.Open(path)
	}
	if errors.Is(err, marks.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		writeError(w, http.StatusNotFound, "voice note not found")
		return
	}
	if err != nil {
		h.log.Printf("cannot read voice note: %v", err)
		writeError(w, http.StatusInternalServerError, "cannot read voice note")
		return
	}
	defer f.Close()
	hdr := w.Header()
	hdr.Set("Content-Type", mediaType)
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", time.Time{}, f)
}

// checkToken reads the current token from the token file and compares it
// with the request header in constant time. It returns the current token.
// A missing or invalid token file rejects every request.
func (h *handler) checkToken(r *http.Request) (string, bool) {
	current, err := config.ReadToken(h.dataDir)
	if err != nil {
		// ReadToken errors never include the token value.
		h.log.Printf("rejecting request: %v", err)
		return "", false
	}
	sent := r.Header.Get(TokenHeader)
	if sent == "" || !config.TokenEqual(sent, current) {
		return "", false
	}
	return current, true
}

// tokenForBodyCheck returns the current token when require_token is false,
// so POST /marks can still refuse bodies that contain it. Only a missing
// token file means there is no token to refuse ("", true). Any other problem
// with the token file returns false, because the body cannot be checked.
func (h *handler) tokenForBodyCheck() (string, bool) {
	current, err := config.ReadToken(h.dataDir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", true
	}
	if err != nil {
		// ReadToken errors never include the token value.
		h.log.Printf("rejecting mark: %v", err)
		return "", false
	}
	return current, true
}

// createMark saves a mark sent as JSON, or as multipart/form-data with the
// mark first and then its voice notes.
func (h *handler) createMark(w http.ResponseWriter, r *http.Request, token string) {
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt == "multipart/form-data" {
		h.createMarkWithVoice(w, r, token)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodySize))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "body is larger than 64 KiB")
			return
		}
		writeError(w, http.StatusBadRequest, "cannot read body")
		return
	}
	m, status, msg := decodeMark(body, token)
	if m == nil {
		writeError(w, status, msg)
		return
	}
	h.saveMark(w, *m)
}

// createMarkWithVoice reads the multipart body as a stream. The mark part is
// checked before any audio is read, and each voice part goes straight to a
// synced upload file, so audio is never held in memory.
func (h *handler) createMarkWithVoice(w http.ResponseWriter, r *http.Request, token string) {
	extendDeadlines(w, true)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "cannot read multipart body")
		return
	}
	part, err := mr.NextPart()
	if err != nil || part.FormName() != "mark" {
		writeError(w, http.StatusBadRequest, `the first part must be named "mark"`)
		return
	}
	body, err := io.ReadAll(io.LimitReader(part, MaxBodySize+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "cannot read the mark part")
		return
	}
	if len(body) > MaxBodySize {
		writeError(w, http.StatusRequestEntityTooLarge, "the mark part is larger than 64 KiB")
		return
	}
	m, status, msg := decodeMark(body, token)
	if m == nil {
		writeError(w, status, msg)
		return
	}

	var uploads []marks.Upload
	defer func() {
		for _, u := range uploads {
			os.Remove(u.Path) // Create has already moved or removed saved ones
		}
	}()
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, "cannot read multipart body")
			return
		}
		if part.FormName() != "voice" {
			writeError(w, http.StatusBadRequest, `parts after "mark" must be named "voice"`)
			return
		}
		if len(uploads) == MaxVoiceNotes {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("a mark can be saved with at most %d voice notes", MaxVoiceNotes))
			return
		}
		ext, ok := marks.VoiceExt(part.Header.Get("Content-Type"))
		if !ok {
			writeError(w, http.StatusUnsupportedMediaType, "voice notes must be audio/webm, audio/ogg, or audio/mp4")
			return
		}
		u, ok := h.writeUpload(w, part, ext)
		if !ok {
			return
		}
		uploads = append(uploads, u)
	}
	if len(uploads) == 0 {
		writeError(w, http.StatusBadRequest, `a multipart body needs at least one "voice" part`)
		return
	}
	h.saveMark(w, *m, uploads...)
}

// decodeMark validates a mark body and refuses one that contains the token.
// On failure it returns nil with the status and message to send.
func decodeMark(body []byte, token string) (*marks.Mark, int, string) {
	m, err := marks.Decode(body)
	if err != nil {
		return nil, http.StatusBadRequest, err.Error()
	}
	if token != "" && containsToken(body, token) {
		return nil, http.StatusBadRequest, "body must not contain the gmark token"
	}
	return m, 0, ""
}

// saveMark creates the mark and runs notify once it is confirmed on disk. A
// mark that was saved but not confirmed gets a 500 that names it, and no
// notify.
func (h *handler) saveMark(w http.ResponseWriter, m marks.Mark, voices ...marks.Upload) {
	saved, err := h.store.Create(m, voices...)
	if errors.Is(err, marks.ErrUnconfirmed) && saved != nil {
		h.log.Printf("%v", err)
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("mark %s was saved but not confirmed on disk", saved.ID))
		return
	}
	if err != nil {
		h.log.Printf("cannot save mark: %v", err)
		writeError(w, http.StatusInternalServerError, "cannot save mark")
		return
	}
	h.startNotify(notify.NewMark, saved.ID)
	writeJSON(w, http.StatusCreated, saved)
}

// extendDeadlines gives a voice upload or download UploadTimeout from now,
// so a long voice note can cross a slow phone connection. The server's
// write deadline starts when the request headers are read, so an upload
// extends both deadlines or its reply would fail.
func extendDeadlines(w http.ResponseWriter, read bool) {
	rc := http.NewResponseController(w)
	deadline := time.Now().Add(UploadTimeout)
	// Errors mean the writer has no deadlines to extend, as in tests with
	// httptest.ResponseRecorder.
	if read {
		_ = rc.SetReadDeadline(deadline)
	}
	_ = rc.SetWriteDeadline(deadline)
}

func (h *handler) startNotify(event notify.Event, id string) {
	if h.notify == nil {
		return
	}
	file, err := filepath.Abs(h.store.Path(id))
	if err != nil {
		h.log.Printf("notify command for %s on %s not run: %v", event, id, err)
		return
	}
	h.notify.Start(event, id, file)
}

func (h *handler) listMarks(w http.ResponseWriter, r *http.Request) {
	url := r.URL.Query().Get("url")
	if url == "" {
		writeError(w, http.StatusBadRequest, `"url" query parameter is required`)
		return
	}
	list, err := h.store.List(url)
	if err != nil {
		h.log.Printf("cannot list marks: %v", err)
		writeError(w, http.StatusInternalServerError, "cannot list marks")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// containsToken reports whether any string in the JSON body, after decoding
// escapes, contains token. body must already be valid JSON.
func containsToken(body []byte, token string) bool {
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return true
	}
	var walk func(any) bool
	walk = func(v any) bool {
		switch v := v.(type) {
		case string:
			return strings.Contains(v, token)
		case []any:
			for _, item := range v {
				if walk(item) {
					return true
				}
			}
		case map[string]any:
			for k, item := range v {
				if strings.Contains(k, token) || walk(item) {
					return true
				}
			}
		}
		return false
	}
	return walk(v)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		status = http.StatusInternalServerError
		data = []byte(`{"error":"cannot encode response"}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(append(data, '\n'))
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
