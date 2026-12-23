package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vacuumware/gmark/internal/config"
	"github.com/vacuumware/gmark/internal/marks"
)

func proposed(t *testing.T, text string) marks.Preview {
	t.Helper()
	var p marks.Preview
	if err := json.Unmarshal([]byte(text), &p); err != nil {
		t.Fatalf("not a preview: %q", text)
	}
	return p
}

func TestProposePreviewStoresNumberAndOrder(t *testing.T) {
	s, dir := newServer(t, "http://localhost:3000/a", "http://localhost:3000/a")

	text, isErr := call(t, s, "propose_preview", `{"id":"M-2","summary":"Make it green","css":"button { background: green; }"}`)
	if isErr {
		t.Fatal(text)
	}
	p := proposed(t, text)
	if p.SchemaVersion != 1 || p.Number != 1 || p.Order != 1 || p.Summary != "Make it green" || p.CSS != "button { background: green; }" || p.Script != "" || p.CreatedAt == "" {
		t.Errorf("first proposal = %+v", p)
	}
	text, _ = call(t, s, "propose_preview", `{"id":"M-1","summary":"Make it red","script":"document.body.dataset.x = 1"}`)
	if p := proposed(t, text); p.Number != 1 || p.Order != 2 || p.Script == "" {
		t.Errorf("second proposal = %+v", p)
	}
	text, _ = call(t, s, "propose_preview", `{"id":"M-2","summary":"Undo","css":"a{}","script":"1"}`)
	if p := proposed(t, text); p.Number != 2 || p.Order != 3 {
		t.Errorf("third proposal = %+v", p)
	}
	if _, err := os.Stat(filepath.Join(config.MarksDir(dir), "M-2", "preview-2.json")); err != nil {
		t.Error(err)
	}

	text, _ = call(t, s, "get_mark", `{"id":"M-2"}`)
	var m marks.Saved
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Previews) != 2 || m.Previews[0].Order != 1 || m.Previews[1].Order != 3 {
		t.Errorf("get_mark previews = %+v", m.Previews)
	}
}

func TestScriptPreviewGUIDInEveryListing(t *testing.T) {
	s, _ := newServer(t, "http://localhost:3000/a")
	text, isErr := call(t, s, "propose_preview", `{"id":"M-1","summary":"Say hi","script":"document.title = 'hi'"}`)
	if isErr {
		t.Fatal(text)
	}
	guid := proposed(t, text).GUID
	if !marks.ValidGUID(guid) {
		t.Fatalf("propose_preview guid = %q", guid)
	}
	call(t, s, "propose_preview", `{"id":"M-1","summary":"Green","css":"a{}"}`)

	text, _ = call(t, s, "get_mark", `{"id":"M-1"}`)
	var m marks.Saved
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		t.Fatal(err)
	}
	if m.Previews[0].GUID != guid || m.Previews[1].GUID != "" {
		t.Errorf("get_mark previews = %+v", m.Previews)
	}
	text, _ = call(t, s, "list_marks", `{}`)
	var list []marks.Saved
	if err := json.Unmarshal([]byte(text), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Previews[0].GUID != guid {
		t.Errorf("list_marks = %s; want guid %s", text, guid)
	}
}

func TestProposePreviewRejectsInvalidProposals(t *testing.T) {
	s, dir := newServer(t, "http://localhost:3000/a")
	token, err := config.EnsureToken(dir)
	if err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("a", marks.MaxPreviewBytes/2)
	for name, args := range map[string]string{
		"missing id":         `{"summary":"x","css":"a{}"}`,
		"bad id":             `{"id":"M-01","summary":"x","css":"a{}"}`,
		"missing summary":    `{"id":"M-1","css":"a{}"}`,
		"empty summary":      `{"id":"M-1","summary":"","css":"a{}"}`,
		"long summary":       `{"id":"M-1","summary":"` + strings.Repeat("é", 201) + `","css":"a{}"}`,
		"line break":         `{"id":"M-1","summary":"one\ntwo","css":"a{}"}`,
		"carriage return":    `{"id":"M-1","summary":"one\rtwo","css":"a{}"}`,
		"nothing to show":    `{"id":"M-1","summary":"x"}`,
		"empty css, script":  `{"id":"M-1","summary":"x","css":"","script":""}`,
		"over 64 KiB":        `{"id":"M-1","summary":"x","css":"` + big + `","script":"` + big + `;"}`,
		"token in summary":   `{"id":"M-1","summary":"x ` + token + `","css":"a{}"}`,
		"token in css":       `{"id":"M-1","summary":"x","css":"/*` + token + `*/"}`,
		"token in script":    `{"id":"M-1","summary":"x","script":"var t='` + token + `'"}`,
		"unknown argument":   `{"id":"M-1","summary":"x","css":"a{}","html":"<b>"}`,
		"argument case":      `{"id":"M-1","Summary":"x","css":"a{}"}`,
		"null css":           `{"id":"M-1","summary":"x","css":null,"script":"1"}`,
		"css not a string":   `{"id":"M-1","summary":"x","css":5}`,
		"missing mark":       `{"id":"M-9","summary":"x","css":"a{}"}`,
		"arguments not JSON": `[1]`,
	} {
		text, isErr := call(t, s, "propose_preview", args)
		if !isErr {
			t.Errorf("%s: accepted: %s", name, text)
		}
		if strings.Contains(text, token) {
			t.Errorf("%s: the error shows the token: %s", name, text)
		}
	}
	if text, _ := call(t, s, "propose_preview", `{"id":"M-9","summary":"x","css":"a{}"}`); text != "Mark M-9 not found." {
		t.Errorf("missing mark message = %q", text)
	}
	if _, err := os.Stat(filepath.Join(config.MarksDir(dir), "M-1")); !os.IsNotExist(err) {
		t.Errorf("a rejected proposal left the folder M-1/: %v", err)
	}

	// Exactly 64 KiB together and 200 code points are accepted.
	exact := `{"id":"M-1","summary":"` + strings.Repeat("é", 200) + `","css":"` + big + `","script":"` + big + `"}`
	if text, isErr := call(t, s, "propose_preview", exact); isErr {
		t.Errorf("proposal at the limits: %s", text)
	}
}

func TestProposePreviewWithBrokenTokenFileIsRefused(t *testing.T) {
	s, dir := newServer(t, "http://localhost:3000/a")
	if err := os.WriteFile(config.TokenPath(dir), []byte("not a token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if text, isErr := call(t, s, "propose_preview", `{"id":"M-1","summary":"x","css":"a{}"}`); !isErr {
		t.Errorf("accepted with a broken token file: %s", text)
	}
	// Without a token file there is nothing to check.
	if err := os.Remove(config.TokenPath(dir)); err != nil {
		t.Fatal(err)
	}
	if text, isErr := call(t, s, "propose_preview", `{"id":"M-1","summary":"x","css":"a{}"}`); isErr {
		t.Errorf("refused without a token file: %s", text)
	}
}

func TestDeleteMarkRemovesItsPreviews(t *testing.T) {
	s, dir := newServer(t, "http://localhost:3000/a")
	if text, isErr := call(t, s, "propose_preview", `{"id":"M-1","summary":"x","css":"a{}"}`); isErr {
		t.Fatal(text)
	}
	if text, isErr := call(t, s, "delete_mark", `{"id":"M-1"}`); isErr {
		t.Fatal(text)
	}
	if _, err := os.Stat(filepath.Join(config.MarksDir(dir), "M-1")); !os.IsNotExist(err) {
		t.Errorf("M-1/ is still there: %v", err)
	}
}
