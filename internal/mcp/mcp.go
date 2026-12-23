// Package mcp offers the mark tools to agents as an MCP server. Serve speaks
// stdio: newline-delimited JSON-RPC 2.0 messages, one per line. Handle
// answers one message and is shared by stdio and the HTTP transport at /mcp.
package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"runtime/debug"
	"slices"

	"github.com/vacuumware/gmark/internal/config"
	"github.com/vacuumware/gmark/internal/marks"
)

// ProtocolVersion is the MCP version offered when the client asks for one
// this server does not support.
const ProtocolVersion = "2025-06-18"

// SupportedVersion reports whether this server speaks MCP version v.
func SupportedVersion(v string) bool {
	return supportedVersions[v]
}

// supportedVersions differ only in features gmark does not use, so the same
// replies are valid for all of them. 2025-03-26 is left out because it requires
// accepting JSON-RPC batches, which this server rejects.
var supportedVersions = map[string]bool{
	"2025-06-18": true,
	"2024-11-05": true,
}

// JSON-RPC error codes.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
)

const idPattern = "^M-[1-9][0-9]*$"

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolResult struct {
	Content []content `json:"content"`
	IsError bool      `json:"isError"`
}

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// idInput is the input schema of the tools that take one mark ID.
var idInput = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"id": map[string]any{
			"type":        "string",
			"pattern":     idPattern,
			"description": "Mark ID, such as M-7.",
		},
	},
	"required":             []string{"id"},
	"additionalProperties": false,
}

var tools = []tool{
	{
		Name:        "list_marks",
		Description: "List saved gmark marks, ordered by number. With url, list only the marks whose page URL equals it exactly.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{
					"type":        "string",
					"description": "Page URL without fragment, such as http://localhost:3000/pricing?plan=pro.",
				},
			},
			"additionalProperties": false,
		},
	},
	{
		Name:        "get_mark",
		Description: "Get one gmark mark by ID: page, element or box, viewport, screen, browser details, its voice notes with the absolute path of each audio file, and its previews.",
		InputSchema: idInput,
	},
	{
		Name:        "delete_mark",
		Description: "Delete one gmark mark by ID, with its voice notes and previews. Its number is never reused.",
		InputSchema: idInput,
	},
	{
		Name:        "propose_preview",
		Description: "Show a proposed visual change for a mark as a preview on the page, without changing code. css is added as a stylesheet; script runs once per page load. Previews stay until the mark is deleted. Use a new preview to change or undo an earlier one.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{
					"type":        "string",
					"pattern":     idPattern,
					"description": "Mark ID, such as M-7.",
				},
				"summary": map[string]any{
					"type":        "string",
					"description": "One line, at most 200 characters, shown in the mark's menu.",
				},
				"css": map[string]any{
					"type":        "string",
					"description": "A stylesheet added to the page. Prefer CSS where it is enough.",
				},
				"script": map[string]any{
					"type":        "string",
					"description": "JavaScript run once per page load. Wait for elements the page renders late.",
				},
			},
			"required":             []string{"id", "summary"},
			"additionalProperties": false,
		},
	},
}

// Server answers MCP requests using the mark store of one data directory.
type Server struct {
	dataDir string
	store   *marks.Store
}

// New returns a server for the data directory dataDir. It needs no token:
// the agent starts it as a local process, so the operating system user
// limits access.
func New(dataDir string) *Server {
	return &Server{dataDir: dataDir, store: marks.New(dataDir)}
}

// Serve reads messages from in and writes replies to out until in ends.
// Only JSON-RPC messages are written to out. It returns an error only when
// reading in or writing out fails.
func (s *Server) Serve(in io.Reader, out io.Writer) error {
	r := bufio.NewReader(in)
	w := bufio.NewWriter(out)
	for {
		line, readErr := r.ReadBytes('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return fmt.Errorf("cannot read stdin: %v", readErr)
		}
		if line = bytes.TrimSpace(line); len(line) > 0 {
			data, _, err := s.Handle(line)
			if err != nil {
				return err
			}
			if data != nil {
				if _, err := w.Write(append(data, '\n')); err != nil {
					return fmt.Errorf("cannot write stdout: %v", err)
				}
				if err := w.Flush(); err != nil {
					return fmt.Errorf("cannot write stdout: %v", err)
				}
			}
		}
		if readErr != nil {
			return nil
		}
	}
}

// Handle returns the encoded reply to one JSON-RPC message, or nil for
// notifications and for responses sent by the client. invalid reports that
// msg is not valid JSON or not a valid JSON-RPC request; the reply is then
// that JSON-RPC error. err is set only when the reply cannot be encoded.
func (s *Server) Handle(msg []byte) (reply []byte, invalid bool, err error) {
	r := s.handle(bytes.TrimSpace(msg))
	if r == nil {
		return nil, false, nil
	}
	data, err := marshal(r, "")
	if err != nil {
		return nil, false, fmt.Errorf("cannot encode reply: %v", err)
	}
	invalid = r.Error != nil && (r.Error.Code == codeParseError || r.Error.Code == codeInvalidRequest)
	return data, invalid, nil
}

// handle returns the reply to one message, or nil for notifications and
// for responses sent by the client.
func (s *Server) handle(line []byte) *response {
	if len(line) == 0 {
		return errorReply(nil, codeParseError, "invalid JSON")
	}
	if line[0] != '{' {
		if json.Valid(line) {
			return errorReply(nil, codeInvalidRequest, "expected a single JSON-RPC request object")
		}
		return errorReply(nil, codeParseError, "invalid JSON")
	}
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		if json.Valid(line) {
			return errorReply(nil, codeInvalidRequest, "invalid JSON-RPC request")
		}
		return errorReply(nil, codeParseError, "invalid JSON")
	}
	hasID := req.ID != nil
	if hasID && !validID(req.ID) {
		return errorReply(nil, codeInvalidRequest, "invalid JSON-RPC request: id must be a string or number")
	}
	if req.JSONRPC != "2.0" {
		return errorReply(req.ID, codeInvalidRequest, `invalid JSON-RPC request: "jsonrpc" must be "2.0"`)
	}
	if msg := invalidFields(req); msg != "" {
		return errorReply(req.ID, codeInvalidRequest, "invalid JSON-RPC request: "+msg)
	}
	switch {
	case req.Method != "" && !hasID && req.Result == nil && req.Error == nil:
		// Notifications are never answered.
		return nil
	case req.Method == "" && hasID && (req.Result != nil) != (req.Error != nil) && req.Params == nil:
		// Responses from the client are never answered.
		return nil
	case req.Method == "" || !hasID || req.Result != nil || req.Error != nil:
		return errorReply(req.ID, codeInvalidRequest, "invalid JSON-RPC request")
	}

	switch req.Method {
	case "initialize":
		return s.initialize(req)
	case "ping":
		return resultReply(req.ID, struct{}{})
	case "tools/list":
		return resultReply(req.ID, map[string]any{"tools": tools})
	case "tools/call":
		return s.callTool(req)
	default:
		return errorReply(req.ID, codeMethodNotFound, "method not found: "+req.Method)
	}
}

// invalidFields describes the first field present with a JSON type that
// JSON-RPC and MCP do not allow, or returns "" when all are valid.
func invalidFields(req request) string {
	if req.Params != nil && !isObject(req.Params) && req.Params[0] != '[' {
		return "params must be an object or array"
	}
	if req.Result != nil && !isObject(req.Result) {
		return "result must be an object"
	}
	if req.Error != nil {
		var e struct {
			Code    *int    `json:"code"`
			Message *string `json:"message"`
		}
		if !isObject(req.Error) || json.Unmarshal(req.Error, &e) != nil || e.Code == nil || e.Message == nil {
			return "error must be an object with an integer code and a string message"
		}
	}
	return ""
}

// isObject reports whether raw, a decoded JSON value, is an object.
func isObject(raw json.RawMessage) bool {
	return raw[0] == '{'
}

// validID accepts a string or a number, as MCP requires.
func validID(id json.RawMessage) bool {
	var v any
	if err := json.Unmarshal(id, &v); err != nil {
		return false
	}
	switch v.(type) {
	case string, float64:
		return true
	}
	return false
}

func (s *Server) initialize(req request) *response {
	var params struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if len(req.Params) > 0 {
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return errorReply(req.ID, codeInvalidParams, "invalid initialize params")
		}
	}
	version := ProtocolVersion
	if supportedVersions[params.ProtocolVersion] {
		version = params.ProtocolVersion
	}
	return resultReply(req.ID, map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]any{}},
		"serverInfo":      map[string]any{"name": "gmark", "version": buildVersion()},
	})
}

func buildVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}
	return "(devel)"
}

func (s *Server) callTool(req request) *response {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
		return errorReply(req.ID, codeInvalidParams, `tools/call needs a "name"`)
	}
	var result toolResult
	switch params.Name {
	case "list_marks":
		result = s.listMarks(params.Arguments)
	case "get_mark":
		result = s.getMark(params.Arguments)
	case "delete_mark":
		result = s.deleteMark(params.Arguments)
	case "propose_preview":
		result = s.proposePreview(params.Arguments)
	default:
		return errorReply(req.ID, codeInvalidParams, "unknown tool: "+params.Name)
	}
	return resultReply(req.ID, result)
}

func (s *Server) listMarks(args json.RawMessage) toolResult {
	var a struct {
		URL *string `json:"url"`
	}
	if err := decodeArgs(args, &a, "url"); err != nil {
		return toolError(err.Error())
	}
	url := ""
	if a.URL != nil {
		if *a.URL == "" {
			return toolError(`argument "url" must not be empty; leave it out to list all marks`)
		}
		url = *a.URL
	}
	list, err := s.store.List(url)
	if err != nil {
		return toolError(err.Error())
	}
	for _, m := range list {
		if err := s.addPaths(m); err != nil {
			return toolError(err.Error())
		}
	}
	return jsonResult(list)
}

func (s *Server) getMark(args json.RawMessage) toolResult {
	id, err := idArg(args)
	if err != nil {
		return toolError(err.Error())
	}
	m, err := s.store.Get(id)
	if err != nil {
		return toolError(storeMessage(id, err))
	}
	if err := s.addPaths(m); err != nil {
		return toolError(err.Error())
	}
	return jsonResult(m)
}

// addPaths sets the absolute path of each voice note, so a local agent can
// open the audio. Only MCP results carry paths.
func (s *Server) addPaths(m *marks.Saved) error {
	for i := range m.VoiceNotes {
		path, err := filepath.Abs(filepath.Join(s.store.FolderPath(m.ID), m.VoiceNotes[i].File))
		if err != nil {
			return fmt.Errorf("cannot resolve the path of %s/%s: %v", m.ID, m.VoiceNotes[i].File, err)
		}
		m.VoiceNotes[i].Path = path
	}
	return nil
}

func (s *Server) deleteMark(args json.RawMessage) toolResult {
	id, err := idArg(args)
	if err != nil {
		return toolError(err.Error())
	}
	if err := s.store.Delete(id); err != nil {
		return toolError(storeMessage(id, err))
	}
	return toolResult{Content: []content{{Type: "text", Text: "Deleted mark " + id + "."}}}
}

// proposePreview stores a preview for a mark. Proposals are made only here,
// never through a browser endpoint.
func (s *Server) proposePreview(args json.RawMessage) toolResult {
	var a struct {
		ID      *string `json:"id"`
		Summary *string `json:"summary"`
		CSS     string  `json:"css"`
		Script  string  `json:"script"`
	}
	if err := decodeArgs(args, &a, "id", "summary", "css", "script"); err != nil {
		return toolError(err.Error())
	}
	if a.ID == nil {
		return toolError(`missing argument "id", such as "M-7"`)
	}
	if _, err := marks.ParseID(*a.ID); err != nil {
		return toolError(err.Error())
	}
	if a.Summary == nil {
		return toolError(`missing argument "summary"`)
	}
	token, err := s.tokenForCheck()
	if err != nil {
		return toolError(err.Error())
	}
	p, err := marks.NewPreview(*a.Summary, a.CSS, a.Script, token)
	if err != nil {
		return toolError(err.Error())
	}
	stored, err := s.store.Propose(*a.ID, p)
	if err != nil {
		return toolError(storeMessage(*a.ID, err))
	}
	return jsonResult(stored)
}

// tokenForCheck returns the current token, so a proposal containing it can
// be refused. A missing token file means there is nothing to check; any
// other problem with it refuses the proposal, because it cannot be checked.
func (s *Server) tokenForCheck() (string, error) {
	token, err := config.ReadToken(s.dataDir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		// ReadToken errors never include the token value.
		return "", fmt.Errorf("cannot check the proposal for the token: %v", err)
	}
	return token, nil
}

func idArg(args json.RawMessage) (string, error) {
	var a struct {
		ID *string `json:"id"`
	}
	if err := decodeArgs(args, &a, "id"); err != nil {
		return "", err
	}
	if a.ID == nil {
		return "", errors.New(`missing argument "id", such as "M-7"`)
	}
	if _, err := marks.ParseID(*a.ID); err != nil {
		return "", err
	}
	return *a.ID, nil
}

// decodeArgs decodes tool arguments into v, accepting only the argument
// names given, matched exactly. The names are checked before decoding into v
// because encoding/json matches struct fields case-insensitively. An argument
// given as null is rejected, so it is never mistaken for one left out. Missing
// arguments are the same as an empty object.
func decodeArgs(args json.RawMessage, v any, names ...string) error {
	if len(args) == 0 || string(args) == "null" {
		return nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(args, &fields); err != nil {
		return errors.New("invalid arguments: expected a JSON object")
	}
	for name, value := range fields {
		if !slices.Contains(names, name) {
			return fmt.Errorf("invalid arguments: unknown argument %q", name)
		}
		if string(value) == "null" {
			return fmt.Errorf("invalid arguments: %q must be a string, not null", name)
		}
	}
	if err := json.Unmarshal(args, v); err != nil {
		return fmt.Errorf("invalid arguments: %v", err)
	}
	return nil
}

func storeMessage(id string, err error) string {
	if errors.Is(err, marks.ErrNotFound) {
		return "Mark " + id + " not found."
	}
	return err.Error()
}

func jsonResult(v any) toolResult {
	data, err := marshal(v, "  ")
	if err != nil {
		return toolError("cannot encode marks: " + err.Error())
	}
	return toolResult{Content: []content{{Type: "text", Text: string(data)}}}
}

func toolError(msg string) toolResult {
	return toolResult{Content: []content{{Type: "text", Text: msg}}, IsError: true}
}

func resultReply(id json.RawMessage, result any) *response {
	return &response{JSONRPC: "2.0", ID: id, Result: result}
}

func errorReply(id json.RawMessage, code int, msg string) *response {
	if id == nil {
		id = json.RawMessage("null")
	}
	return &response{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}}
}

// marshal encodes v without escaping <, >, and &, so HTML snippets in marks
// stay readable for agents.
func marshal(v any, indent string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", indent)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
