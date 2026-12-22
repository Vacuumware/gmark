package config

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// TokenLength is the length of an encoded token: 32 bytes, unpadded base64url.
const TokenLength = 43

var tokenEncoding = base64.RawURLEncoding.Strict()

// NewToken returns a fresh random token.
func NewToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("cannot generate token: %v", err)
	}
	return tokenEncoding.EncodeToString(b), nil
}

// ValidToken reports whether s is a 43-character base64url token.
func ValidToken(s string) bool {
	if len(s) != TokenLength {
		return false
	}
	b, err := tokenEncoding.DecodeString(s)
	return err == nil && len(b) == 32
}

// TokenEqual compares two tokens in constant time.
func TokenEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// ReadToken reads and validates <dataDir>/token. Errors never include the token value.
func ReadToken(dataDir string) (string, error) {
	path := TokenPath(dataDir)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("cannot read token file: %w", err)
	}
	tok := strings.TrimSuffix(string(data), "\n")
	if !ValidToken(tok) {
		return "", fmt.Errorf("token file %s does not hold a valid token; run gmark token rotate", path)
	}
	return tok, nil
}

// EnsureToken returns the stored token, creating it first if it is missing.
// A new token is written completely to a temporary file and published with
// os.Link, which fails if the token already exists, so concurrent creators
// all end up with the same token and no reader sees a partial file.
func EnsureToken(dataDir string) (string, error) {
	tok, err := ReadToken(dataDir)
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return tok, err
	}

	tok, err = NewToken()
	if err != nil {
		return "", err
	}
	tmp, err := writeTempToken(dataDir, tok)
	if err != nil {
		return "", err
	}
	linkErr := os.Link(tmp, TokenPath(dataDir))
	os.Remove(tmp)
	if errors.Is(linkErr, fs.ErrExist) {
		return ReadToken(dataDir)
	}
	if linkErr != nil {
		return "", fmt.Errorf("cannot create token file: %v", linkErr)
	}
	if err := syncDir(dataDir); err != nil {
		return "", err
	}
	return tok, nil
}

// RotateToken replaces the stored token with a new one atomically.
func RotateToken(dataDir string) (string, error) {
	tok, err := NewToken()
	if err != nil {
		return "", err
	}
	tmp, err := writeTempToken(dataDir, tok)
	if err != nil {
		return "", err
	}
	if err := os.Rename(tmp, TokenPath(dataDir)); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("cannot replace token file: %v", err)
	}
	if err := syncDir(dataDir); err != nil {
		return "", err
	}
	return tok, nil
}

// writeTempToken writes tok to a new fsynced temporary file (mode 0600) in
// dataDir and returns its path.
func writeTempToken(dataDir, tok string) (string, error) {
	f, err := os.CreateTemp(dataDir, ".token-*.tmp")
	if err != nil {
		return "", fmt.Errorf("cannot create temporary token file: %v", err)
	}
	_, err = f.WriteString(tok + "\n")
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", fmt.Errorf("cannot write temporary token file: %v", err)
	}
	return f.Name(), nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("cannot open data directory to sync it: %v", err)
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("cannot sync data directory: %v", err)
	}
	return nil
}
