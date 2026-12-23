// Package config resolves the gmark data directory and loads config.json.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DefaultNotifyTimeout applies when notify.timeout is not set.
const DefaultNotifyTimeout = 10 * time.Second

// Config is the owner-edited configuration in <data>/config.json.
type Config struct {
	Listen  string
	Origins []string
	Notify  *Notify
	// RequireToken is true unless config.json sets "require_token": false.
	// When false, browser mark requests need only a listed origin.
	RequireToken bool
}

// Notify describes the optional command run when a new mark is saved.
type Notify struct {
	Command []string
	Timeout time.Duration
}

type fileConfig struct {
	Listen  string      `json:"listen"`
	Origins []string    `json:"origins"`
	Notify  *fileNotify `json:"notify"`
	// RequireToken is raw so that null is an error rather than "not set".
	RequireToken json.RawMessage `json:"require_token"`
}

type fileNotify struct {
	Command []string `json:"command"`
	Timeout string   `json:"timeout"`
}

// DataDir returns the absolute data directory: flagValue if set, else
// $XDG_DATA_HOME/gmark, else ~/.local/share/gmark.
func DataDir(flagValue string) (string, error) {
	dir := flagValue
	if dir == "" {
		// The XDG base directory spec says relative values are invalid and must be ignored.
		if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" && filepath.IsAbs(xdg) {
			dir = filepath.Join(xdg, "gmark")
		} else {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", fmt.Errorf("cannot find the home directory for the default data directory: %v", err)
			}
			dir = filepath.Join(home, ".local", "share", "gmark")
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("cannot resolve data directory %q: %v", dir, err)
	}
	return abs, nil
}

// ConfigPath returns the path of config.json in dataDir.
func ConfigPath(dataDir string) string { return filepath.Join(dataDir, "config.json") }

// TokenPath returns the path of the token file in dataDir.
func TokenPath(dataDir string) string { return filepath.Join(dataDir, "token") }

// MarksDir returns the directory holding mark files in dataDir.
func MarksDir(dataDir string) string { return filepath.Join(dataDir, "marks") }

// MarksLockPath returns the path of the lock file that serializes mark writes
// and deletes, and that reads wait on.
func MarksLockPath(dataDir string) string { return filepath.Join(dataDir, "marks.lock") }

// Load reads and validates <dataDir>/config.json.
func Load(dataDir string) (*Config, error) {
	path := ConfigPath(dataDir)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("config file not found: create %s", path)
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read config file: %v", err)
	}
	cfg, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("invalid config file %s: %v", path, err)
	}
	return cfg, nil
}

// Parse decodes and validates config.json contents. Unknown fields are errors.
func Parse(data []byte) (*Config, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var fc fileConfig
	if err := dec.Decode(&fc); err != nil {
		return nil, err
	}
	// More() reports false for a stray '}' or ']', so only io.EOF proves the input ended.
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, errors.New("unexpected data after the JSON object")
	}

	if fc.Listen == "" {
		return nil, errors.New(`"listen" is required`)
	}
	_, port, err := net.SplitHostPort(fc.Listen)
	if err != nil {
		return nil, fmt.Errorf(`"listen" must be host:port: %v`, err)
	}
	if !validPort(port) {
		return nil, fmt.Errorf(`"listen" %q: port must be a number from 1 to 65535`, fc.Listen)
	}
	if len(fc.Origins) == 0 {
		return nil, errors.New(`"origins" is required and must list at least one origin`)
	}
	for _, o := range fc.Origins {
		if err := checkOrigin(o); err != nil {
			return nil, err
		}
	}

	cfg := &Config{Listen: fc.Listen, Origins: fc.Origins, RequireToken: true}
	if fc.RequireToken != nil {
		switch string(fc.RequireToken) {
		case "true":
		case "false":
			cfg.RequireToken = false
		default:
			return nil, fmt.Errorf(`"require_token" must be true or false, got %s`, fc.RequireToken)
		}
	}
	if fc.Notify != nil {
		if len(fc.Notify.Command) == 0 || fc.Notify.Command[0] == "" {
			return nil, errors.New(`"notify.command" must name a program`)
		}
		timeout := DefaultNotifyTimeout
		if fc.Notify.Timeout != "" {
			d, err := time.ParseDuration(fc.Notify.Timeout)
			if err != nil || d <= 0 {
				return nil, fmt.Errorf(`"notify.timeout" must be a positive Go duration such as "10s", got %q`, fc.Notify.Timeout)
			}
			timeout = d
		}
		cfg.Notify = &Notify{Command: fc.Notify.Command, Timeout: timeout}
	}
	return cfg, nil
}

// checkOrigin accepts only origins written exactly as browsers send them in
// the Origin header, because origins are compared as plain strings.
func checkOrigin(o string) error {
	bad := func(why string) error {
		return fmt.Errorf("origin %q: %s; write it as scheme://host[:port]", o, why)
	}
	u, err := url.Parse(o)
	if err != nil {
		return bad("not a valid URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return bad("scheme must be http or https")
	}
	if u.Host == "" || u.Hostname() == "" {
		return bad("host is missing")
	}
	if o != u.Scheme+"://"+u.Host {
		return bad("no path, trailing slash, query, fragment, or user info allowed")
	}
	if u.Host != strings.ToLower(u.Host) {
		return bad("host must be lower case, as browsers send it")
	}
	if why := checkHost(u.Hostname(), strings.HasPrefix(u.Host, "[")); why != "" {
		return bad(why)
	}
	if port := u.Port(); port != "" || strings.HasSuffix(u.Host, ":") {
		if !validPort(port) {
			return bad("port must be a number from 1 to 65535")
		}
		if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
			return bad("leave out the default port, as browsers do")
		}
	}
	return nil
}

// checkHost rejects host spellings that browsers rewrite before sending the
// Origin header (WHATWG URL host serialization), returning why, or "" if the
// host is already canonical.
func checkHost(host string, bracketed bool) string {
	if bracketed {
		// Browsers never use the dotted IPv4 tail and drop zone IDs.
		addr, err := netip.ParseAddr(host)
		if err != nil || !addr.Is6() || addr.Zone() != "" || strings.Contains(host, ".") {
			return "IPv6 address must be a plain IPv6 address in brackets"
		}
		want := addr.String()
		if addr.Is4In6() {
			// netip writes these as ::ffff:a.b.c.d; browsers use hex pieces.
			b := addr.As16()
			want = fmt.Sprintf("::ffff:%x:%x", uint16(b[12])<<8|uint16(b[13]), uint16(b[14])<<8|uint16(b[15]))
		}
		if want != host {
			return fmt.Sprintf("write the IPv6 address as [%s], as browsers do", want)
		}
		return ""
	}
	for _, r := range host {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.' || r == '_') {
			return "host may contain only a-z, 0-9, '-', '_' and '.'; write international names in punycode"
		}
	}
	// Browsers treat a host whose last label is a number as an IPv4 address,
	// so forms like 127.1, 0x7f.0.0.1, or 2130706433 become dotted decimal.
	if endsInNumber(host) {
		addr, err := netip.ParseAddr(host)
		if err != nil || !addr.Is4() || addr.String() != host {
			return "IPv4 address must be written as four decimal numbers, such as 127.0.0.1"
		}
	}
	return ""
}

// endsInNumber reports whether the last label of host, ignoring one trailing
// dot, is all decimal digits or a 0x hexadecimal number.
func endsInNumber(host string) bool {
	host = strings.TrimSuffix(host, ".")
	last := host[strings.LastIndex(host, ".")+1:]
	if last == "" {
		return false
	}
	if strings.HasPrefix(last, "0x") {
		last = last[2:]
		return strings.Trim(last, "0123456789abcdef") == ""
	}
	return strings.Trim(last, "0123456789") == ""
}

// validPort accepts a decimal port from 1 to 65535 with no sign or leading zeros.
func validPort(port string) bool {
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535 && strconv.Itoa(n) == port
}
