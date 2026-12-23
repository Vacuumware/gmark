// Package examples tests the example notify scripts by running them with stub
// curl and openssl commands that record what they were given.
package examples

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	newMarkJSON   = `{"source":"gmark","event":"new_mark","id":"M-8","message":"gmark: new mark M-8. Check it via MCP."}`
	voiceNoteJSON = `{"source":"gmark","event":"voice_note","id":"M-8","message":"gmark: new voice note on M-8. Check it via MCP."}`

	testURL    = "https://example.invalid/hook"
	testSecret = "s3cret-value-for-tests"
	stubDigest = "0123456789abcdef"
)

// stubs writes curl and openssl stubs into a new directory and returns it.
// Each stub saves its arguments (one per line) and its stdin as
// <name>.args and <name>.stdin in that directory.
func stubs(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	record := `printf '%s\n' "$@" >"$STUB_DIR/NAME.args"
cat >"$STUB_DIR/NAME.stdin"
`
	write := func(name, extra string) {
		script := "#!/bin/sh\n" + strings.ReplaceAll(record, "NAME", name) + extra
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("curl", "")
	write("openssl", "echo '"+stubDigest+" *stdin'\n")
	return dir
}

type result struct {
	stubDir string
	started time.Time
	output  string
	err     error
}

// run runs the named example script with only PATH, HOME, STUB_DIR, and env
// in its environment.
func run(t *testing.T, script string, env ...string) result {
	t.Helper()
	dir := stubs(t)
	cmd := exec.Command("./" + script)
	cmd.Env = append([]string{
		"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
		"STUB_DIR=" + dir,
	}, env...)
	started := time.Now()
	out, err := cmd.CombinedOutput()
	return result{stubDir: dir, started: started, output: string(out), err: err}
}

func (r result) recorded(t *testing.T, name string) (string, bool) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.stubDir, name))
	if os.IsNotExist(err) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b), true
}

func (r result) curlArgs(t *testing.T) []string {
	t.Helper()
	args, ok := r.recorded(t, "curl.args")
	if !ok {
		t.Fatalf("curl was not run; output: %s", r.output)
	}
	return strings.Split(strings.TrimSuffix(args, "\n"), "\n")
}

func hasArgPair(args []string, flag, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}

func TestScriptsPassSyntaxCheck(t *testing.T) {
	for _, script := range []string{"gmark-notify", "gmark-notify-grokbot"} {
		if out, err := exec.Command("sh", "-n", script).CombinedOutput(); err != nil {
			t.Errorf("sh -n %s: %v\n%s", script, err, out)
		}
		info, err := os.Stat(script)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&0o111 == 0 {
			t.Errorf("%s is not executable", script)
		}
	}
}

func TestGenericPostsMessage(t *testing.T) {
	for _, tc := range []struct{ event, want string }{
		{"new_mark", newMarkJSON},
		{"voice_note", voiceNoteJSON},
	} {
		r := run(t, "gmark-notify", "GMARK_EVENT="+tc.event, "GMARK_MARK_ID=M-8",
			"GMARK_MARK_FILE=/data/marks/M-8.json", "GMARK_NOTIFY_WEBHOOK="+testURL)
		if r.err != nil {
			t.Fatalf("%s: %v\n%s", tc.event, r.err, r.output)
		}
		body, _ := r.recorded(t, "curl.stdin")
		if body != tc.want {
			t.Errorf("%s: body = %s, want %s", tc.event, body, tc.want)
		}
		args := r.curlArgs(t)
		if !hasArgPair(args, "-H", "Content-Type: application/json") {
			t.Errorf("%s: no JSON content type in curl args %q", tc.event, args)
		}
		if args[len(args)-1] != testURL {
			t.Errorf("%s: curl URL = %q, want %q", tc.event, args[len(args)-1], testURL)
		}
	}
}

func TestGenericNeedsWebhook(t *testing.T) {
	r := run(t, "gmark-notify", "GMARK_EVENT=new_mark", "GMARK_MARK_ID=M-8")
	if r.err == nil {
		t.Fatal("ran without GMARK_NOTIFY_WEBHOOK")
	}
	if !strings.Contains(r.output, "GMARK_NOTIFY_WEBHOOK is not set") {
		t.Errorf("output %q does not name GMARK_NOTIFY_WEBHOOK", r.output)
	}
	if _, ok := r.recorded(t, "curl.args"); ok {
		t.Error("curl was run")
	}
}

func grokbotEnv(event string) []string {
	return []string{"GMARK_EVENT=" + event, "GMARK_MARK_ID=M-8",
		"GMARK_GROKBOT_URL=" + testURL, "GMARK_GROKBOT_SECRET=" + testSecret}
}

func checkGrokbotPost(t *testing.T, r result, want string) {
	t.Helper()
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.output)
	}
	body, _ := r.recorded(t, "curl.stdin")
	if body != want {
		t.Errorf("body = %s, want %s", body, want)
	}
	signed, _ := r.recorded(t, "openssl.stdin")
	timestamp, signedBody, ok := strings.Cut(signed, ".")
	if !ok || !regexp.MustCompile(`^[0-9]+$`).MatchString(timestamp) || signedBody != body {
		t.Fatalf("signed input %q is not <unix seconds>.<body> for body %q", signed, body)
	}
	if ts, _ := strconv.ParseInt(timestamp, 10, 64); ts < r.started.Unix() || ts > time.Now().Unix() {
		t.Errorf("signed timestamp %s is not the current Unix time", timestamp)
	}
	opensslArgs, _ := r.recorded(t, "openssl.args")
	if !strings.Contains(opensslArgs, "-sha256\n") || !strings.Contains(opensslArgs, "-hmac\n"+testSecret+"\n") {
		t.Errorf("openssl not asked for HMAC-SHA256 with the secret: %q", opensslArgs)
	}
	args := r.curlArgs(t)
	if !hasArgPair(args, "-H", "Content-Type: application/json") {
		t.Errorf("no JSON content type in curl args %q", args)
	}
	if !hasArgPair(args, "-H", "X-Gitomat-Signature: t="+timestamp+",v1="+stubDigest) {
		t.Errorf("no X-Gitomat-Signature header with t=%s,v1=%s in curl args %q", timestamp, stubDigest, args)
	}
	if args[len(args)-1] != testURL {
		t.Errorf("curl URL = %q, want %q", args[len(args)-1], testURL)
	}
	if strings.Contains(strings.Join(args, "\n"), testSecret) {
		t.Error("secret passed to curl")
	}
	if strings.Contains(r.output, testSecret) || strings.Contains(r.output, stubDigest) {
		t.Errorf("output shows the secret or signature: %q", r.output)
	}
}

func TestGrokbotPostsSignedMessage(t *testing.T) {
	checkGrokbotPost(t, run(t, "gmark-notify-grokbot", grokbotEnv("new_mark")...), newMarkJSON)
	checkGrokbotPost(t, run(t, "gmark-notify-grokbot", grokbotEnv("voice_note")...), voiceNoteJSON)
}

// With the real openssl, the header carries HMAC-SHA256 of "<t>.<body>".
func TestGrokbotRealSignature(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl not installed")
	}
	dir := stubs(t)
	if err := os.Remove(filepath.Join(dir, "openssl")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("./gmark-notify-grokbot")
	cmd.Env = append([]string{"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + t.TempDir(), "STUB_DIR=" + dir}, grokbotEnv("new_mark")...)
	out, err := cmd.CombinedOutput()
	r := result{stubDir: dir, output: string(out), err: err}
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	header := regexp.MustCompile(`^X-Gitomat-Signature: t=([0-9]+),v1=([0-9a-f]{64})$`)
	for _, arg := range r.curlArgs(t) {
		if m := header.FindStringSubmatch(arg); m != nil {
			mac := hmac.New(sha256.New, []byte(testSecret))
			mac.Write([]byte(m[1] + "." + newMarkJSON))
			if want := hex.EncodeToString(mac.Sum(nil)); m[2] != want {
				t.Errorf("v1 = %s, want %s", m[2], want)
			}
			return
		}
	}
	t.Errorf("no X-Gitomat-Signature header in curl args %q", r.curlArgs(t))
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "grokbot.env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGrokbotReadsConfigFile(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	config := writeConfig(t, "# grokbot\n"+
		"GMARK_GROKBOT_URL="+testURL+"\n"+
		"touch "+marker+"\n"+
		"GMARK_GROKBOT_SECRET="+testSecret)
	r := run(t, "gmark-notify-grokbot", "GMARK_EVENT=new_mark", "GMARK_MARK_ID=M-8", "GMARK_GROKBOT_CONFIG="+config)
	checkGrokbotPost(t, r, newMarkJSON)
	if _, err := os.Stat(marker); err == nil {
		t.Error("config file was run as shell code")
	}
}

func TestGrokbotEnvironmentWinsOverConfigFile(t *testing.T) {
	config := writeConfig(t, "GMARK_GROKBOT_URL=https://example.invalid/other\nGMARK_GROKBOT_SECRET=other\n")
	r := run(t, "gmark-notify-grokbot", append(grokbotEnv("new_mark"), "GMARK_GROKBOT_CONFIG="+config)...)
	checkGrokbotPost(t, r, newMarkJSON)
}

func TestGrokbotDefaultConfigFile(t *testing.T) {
	dir := stubs(t)
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".config", "gmark"), 0o700); err != nil {
		t.Fatal(err)
	}
	content := "GMARK_GROKBOT_URL=" + testURL + "\nGMARK_GROKBOT_SECRET=" + testSecret + "\n"
	if err := os.WriteFile(filepath.Join(home, ".config", "gmark", "grokbot.env"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("./gmark-notify-grokbot")
	cmd.Env = []string{"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + home, "STUB_DIR=" + dir, "GMARK_EVENT=new_mark", "GMARK_MARK_ID=M-8"}
	started := time.Now()
	out, err := cmd.CombinedOutput()
	checkGrokbotPost(t, result{stubDir: dir, started: started, output: string(out), err: err}, newMarkJSON)
}

func TestGrokbotMissingValues(t *testing.T) {
	for _, tc := range []struct {
		name    string
		env     []string
		missing string
	}{
		{"no url", []string{"GMARK_GROKBOT_SECRET=" + testSecret}, "GMARK_GROKBOT_URL"},
		{"no secret", []string{"GMARK_GROKBOT_URL=" + testURL}, "GMARK_GROKBOT_SECRET"},
		{"no secret in config", []string{"GMARK_GROKBOT_CONFIG=" + writeConfig(t, "GMARK_GROKBOT_URL="+testURL+"\n")}, "GMARK_GROKBOT_SECRET"},
	} {
		r := run(t, "gmark-notify-grokbot", append([]string{"GMARK_EVENT=new_mark", "GMARK_MARK_ID=M-8"}, tc.env...)...)
		if r.err == nil {
			t.Errorf("%s: succeeded", tc.name)
			continue
		}
		if !strings.Contains(r.output, tc.missing+" is not set") {
			t.Errorf("%s: output %q does not name %s", tc.name, r.output, tc.missing)
		}
		if strings.Contains(r.output, testSecret) {
			t.Errorf("%s: output shows the secret", tc.name)
		}
		if _, ok := r.recorded(t, "curl.args"); ok {
			t.Errorf("%s: curl was run", tc.name)
		}
	}
}

func TestScriptsRejectBadInput(t *testing.T) {
	bad := []struct{ event, id string }{
		{"", "M-8"},
		{"delete", "M-8"},
		{"new_mark", ""},
		{"new_mark", "M-"},
		{"new_mark", "M-0"},
		{"new_mark", "M-07"},
		{"new_mark", "M-8x"},
		{"new_mark", "8"},
		{"new_mark", `M-8","x":"y`},
		{"new_mark", "M-8\nM-9"},
	}
	for _, script := range []string{"gmark-notify", "gmark-notify-grokbot"} {
		for _, tc := range bad {
			r := run(t, script, "GMARK_EVENT="+tc.event, "GMARK_MARK_ID="+tc.id,
				"GMARK_NOTIFY_WEBHOOK="+testURL, "GMARK_GROKBOT_URL="+testURL, "GMARK_GROKBOT_SECRET="+testSecret)
			if r.err == nil {
				t.Errorf("%s accepted event %q id %q", script, tc.event, tc.id)
			}
			if _, ok := r.recorded(t, "curl.args"); ok {
				t.Errorf("%s ran curl for event %q id %q", script, tc.event, tc.id)
			}
		}
	}
}

// The scripts read nothing from the mark file, so page details in it never
// reach the message.
func TestMessageLeavesOutPageDetails(t *testing.T) {
	markFile := filepath.Join(t.TempDir(), "M-8.json")
	mark := `{"id":"M-8","page":{"url":"http://localhost:3000/secret-page","title":"Secret Title"},"target":{"text":"Marked Text"}}`
	if err := os.WriteFile(markFile, []byte(mark), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, script := range []string{"gmark-notify", "gmark-notify-grokbot"} {
		r := run(t, script, "GMARK_EVENT=new_mark", "GMARK_MARK_ID=M-8", "GMARK_MARK_FILE="+markFile,
			"GMARK_NOTIFY_WEBHOOK="+testURL, "GMARK_GROKBOT_URL="+testURL, "GMARK_GROKBOT_SECRET="+testSecret)
		if r.err != nil {
			t.Fatalf("%s: %v\n%s", script, r.err, r.output)
		}
		body, _ := r.recorded(t, "curl.stdin")
		args, _ := r.recorded(t, "curl.args")
		for _, s := range []string{"secret-page", "Secret Title", "Marked Text", markFile} {
			if strings.Contains(body+args, s) {
				t.Errorf("%s sent %q", script, s)
			}
		}
	}
}

// Docs and examples use placeholder addresses only.
func TestNoRealAddresses(t *testing.T) {
	allowed := map[string]bool{"example.invalid": true, "localhost": true, "127.0.0.1": true, "100.64.0.1": true}
	urlPattern := regexp.MustCompile(`https?://([^/:\s"'<>)]+)`)
	for _, file := range []string{"gmark-notify", "gmark-notify-grokbot", "../AGENTS-SETUP.md"} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range urlPattern.FindAllStringSubmatch(string(b), -1) {
			if !allowed[m[1]] {
				t.Errorf("%s contains address %s", file, m[0])
			}
		}
	}
}
