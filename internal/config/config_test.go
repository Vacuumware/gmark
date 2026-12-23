package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseValid(t *testing.T) {
	cfg, err := Parse([]byte(`{
		"listen": "100.64.0.1:7391",
		"origins": ["http://localhost:3000", "https://mydev.tailnet.ts.net", "http://[::1]:8080"],
		"notify": {"command": ["/bin/notify", "--flag"], "timeout": "3s"}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "100.64.0.1:7391" || len(cfg.Origins) != 3 {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if cfg.Notify == nil || cfg.Notify.Timeout != 3*time.Second || cfg.Notify.Command[1] != "--flag" {
		t.Fatalf("unexpected notify: %+v", cfg.Notify)
	}
}

func TestParseDefaults(t *testing.T) {
	cfg, err := Parse([]byte(`{"listen": ":7391", "origins": ["http://localhost:3000"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Notify != nil {
		t.Fatalf("notify should be nil, got %+v", cfg.Notify)
	}
	cfg, err = Parse([]byte(`{"listen": ":7391", "origins": ["http://localhost:3000"], "notify": {"command": ["x"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Notify.Timeout != DefaultNotifyTimeout {
		t.Fatalf("timeout = %v, want %v", cfg.Notify.Timeout, DefaultNotifyTimeout)
	}
}

func TestParseRequireToken(t *testing.T) {
	const ok = `"listen": ":7391", "origins": ["http://localhost:3000"]`
	cases := map[string]bool{
		`{` + ok + `}`:                          true,
		`{` + ok + `, "require_token": true}`:   true,
		`{` + ok + `, "require_token": false}`:  false,
		`{` + ok + `, "require_token":false }`:  false,
		`{"require_token": false, ` + ok + `}`:  false,
		`{` + ok + `, "require_token":  true }`: true,
	}
	for in, want := range cases {
		cfg, err := Parse([]byte(in))
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		if cfg.RequireToken != want {
			t.Errorf("%s: RequireToken = %v, want %v", in, cfg.RequireToken, want)
		}
	}

	for _, v := range []string{`"false"`, `"true"`, `null`, `0`, `1`, `[]`, `{}`, `"no"`} {
		_, err := Parse([]byte(`{` + ok + `, "require_token": ` + v + `}`))
		if err == nil || !strings.Contains(err.Error(), `"require_token" must be true or false`) {
			t.Errorf("require_token %s: err = %v", v, err)
		}
	}
}

func TestParseValidListen(t *testing.T) {
	for _, l := range []string{":7391", "127.0.0.1:1", "[::1]:65535", "localhost:7391"} {
		in := `{"listen": "` + l + `", "origins": ["http://localhost:3000"]}`
		if _, err := Parse([]byte(in + "\n")); err != nil {
			t.Errorf("listen %q: %v", l, err)
		}
	}
}

func TestParseInvalid(t *testing.T) {
	const ok = `"listen": ":7391", "origins": ["http://localhost:3000"]`
	cases := map[string]string{
		"not json":             `{`,
		"trailing data":        `{` + ok + `} {}`,
		"trailing brace":       `{` + ok + `}}`,
		"trailing bracket":     `{` + ok + `}]`,
		"trailing text":        `{` + ok + `} x`,
		"listen no port":       `{"listen": "127.0.0.1:", "origins": ["http://localhost:3000"]}`,
		"listen port zero":     `{"listen": "127.0.0.1:0", "origins": ["http://localhost:3000"]}`,
		"listen port too big":  `{"listen": "127.0.0.1:99999", "origins": ["http://localhost:3000"]}`,
		"listen port name":     `{"listen": "127.0.0.1:http", "origins": ["http://localhost:3000"]}`,
		"listen port negative": `{"listen": "127.0.0.1:-1", "origins": ["http://localhost:3000"]}`,
		"unknown field":        `{` + ok + `, "extra": 1}`,
		"unknown notify field": `{` + ok + `, "notify": {"command": ["x"], "shell": true}}`,
		"missing listen":       `{"origins": ["http://localhost:3000"]}`,
		"bad listen":           `{"listen": "localhost", "origins": ["http://localhost:3000"]}`,
		"missing origins":      `{"listen": ":7391"}`,
		"empty origins":        `{"listen": ":7391", "origins": []}`,
		"empty notify command": `{` + ok + `, "notify": {"command": []}}`,
		"bad notify timeout":   `{` + ok + `, "notify": {"command": ["x"], "timeout": "soon"}}`,
		"zero notify timeout":  `{` + ok + `, "notify": {"command": ["x"], "timeout": "0s"}}`,
		"null":                 `null`,
	}
	for name, in := range cases {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestParseCanonicalOrigins(t *testing.T) {
	good := []string{
		"http://127.0.0.1",
		"http://127.0.0.1:3000",
		"http://100.64.0.1:8080",
		"http://[::1]",
		"http://[::1]:8080",
		"http://[2001:db8::1:0:0:1]",
		"http://[::ffff:7f00:1]",
		"https://mydev.tailnet.ts.net",
		"http://my-host_1.local:5173",
		"http://xn--bcher-kva.example",
		"http://localhost.",
	}
	for _, o := range good {
		in := `{"listen": ":7391", "origins": ["` + o + `"]}`
		if _, err := Parse([]byte(in)); err != nil {
			t.Errorf("origin %q: %v", o, err)
		}
	}
}

func TestParseMalformedOrigins(t *testing.T) {
	bad := []string{
		"",
		"localhost:3000",
		"ftp://localhost",
		"http://",
		"http://:3000",
		"http://localhost:3000/",
		"http://localhost:3000/app",
		"http://localhost:3000?x=1",
		"http://localhost:3000#x",
		"http://user@localhost:3000",
		"http://LocalHost:3000",
		"HTTP://localhost:3000",
		"http://localhost:",
		"http://localhost:0",
		"http://localhost:99999",
		"http://localhost:03000",
		"http://localhost:80",
		"https://localhost:443",
		" http://localhost:3000",
		// Hosts that browsers serialize differently in the Origin header.
		"http://127.1",
		"http://127.1:3000",
		"http://2130706433",
		"http://0x7f.0.0.1",
		"http://127.000.0.1",
		"http://0127.0.0.1",
		"http://127.0.0.1.",
		"http://example.123",
		"http://[0:0:0:0:0:0:0:1]",
		"http://[0:0::1]:8080",
		"http://[::ffff:127.0.0.1]",
		"http://[::ffff:7f00:1%25eth0]",
		"http://[fe80::1%25eth0]",
		"http://[2001:db8:0:0:1:0:0:1]",
		"http://[127.0.0.1]",
		"http://bücher.example",
		"http://my%20host",
	}
	for _, o := range bad {
		in := `{"listen": ":7391", "origins": ["http://ok.test", "` + o + `"]}`
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("origin %q: expected error", o)
		}
	}
}

func TestLoadMissingConfigNamesPath(t *testing.T) {
	dir := t.TempDir()
	_, err := Load(dir)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), filepath.Join(dir, "config.json")) {
		t.Fatalf("error does not name the path: %v", err)
	}
}

func TestLoadInvalidConfigNamesPath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(ConfigPath(dir), []byte(`{"listen": ":1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), ConfigPath(dir)) {
		t.Fatalf("expected error naming the path, got %v", err)
	}
}

func TestDataDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	t.Setenv("XDG_DATA_HOME", "")
	got, err := DataDir("")
	if err != nil || got != filepath.Join(home, ".local", "share", "gmark") {
		t.Fatalf("default: got %q, %v", got, err)
	}

	t.Setenv("XDG_DATA_HOME", "relative/path")
	got, err = DataDir("")
	if err != nil || got != filepath.Join(home, ".local", "share", "gmark") {
		t.Fatalf("relative XDG_DATA_HOME should be ignored: got %q, %v", got, err)
	}

	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)
	got, err = DataDir("")
	if err != nil || got != filepath.Join(xdg, "gmark") {
		t.Fatalf("xdg: got %q, %v", got, err)
	}

	flagDir := t.TempDir()
	got, err = DataDir(flagDir)
	if err != nil || got != flagDir {
		t.Fatalf("flag: got %q, %v", got, err)
	}

	got, err = DataDir("rel")
	if err != nil || !filepath.IsAbs(got) {
		t.Fatalf("relative flag should become absolute: got %q, %v", got, err)
	}
}
