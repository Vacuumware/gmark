package config

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestNewTokenFormat(t *testing.T) {
	a, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewToken()
	if !ValidToken(a) || len(a) != 43 || a == b {
		t.Fatalf("bad tokens %q %q", a, b)
	}
}

func TestValidToken(t *testing.T) {
	good, _ := NewToken()
	bad := []string{
		"",
		good[:42],
		good + "A",
		good[:42] + "=",
		good[:42] + "+",
		good[:42] + "/",
		strings.Repeat("A", 42) + "B", // non-zero trailing bits
	}
	for _, s := range bad {
		if ValidToken(s) {
			t.Errorf("ValidToken(%q) = true", s)
		}
	}
	if !ValidToken(strings.Repeat("A", 42) + "E") {
		t.Error("expected valid token")
	}
}

func TestTokenEqual(t *testing.T) {
	a, _ := NewToken()
	b, _ := NewToken()
	if !TokenEqual(a, a) || TokenEqual(a, b) || TokenEqual(a, "") || TokenEqual("", a) {
		t.Fatal("TokenEqual gave a wrong answer")
	}
}

func TestEnsureTokenCreatesWithMode0600(t *testing.T) {
	dir := t.TempDir()
	tok, err := EnsureToken(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !ValidToken(tok) {
		t.Fatalf("invalid token %q", tok)
	}
	info, err := os.Stat(TokenPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
	}
	data, _ := os.ReadFile(TokenPath(dir))
	if string(data) != tok+"\n" {
		t.Fatalf("file holds %q", data)
	}
	again, err := EnsureToken(dir)
	if err != nil || again != tok {
		t.Fatalf("second call returned a different token or error: %v", err)
	}
	assertNoTempFiles(t, dir)
}

func TestEnsureTokenConcurrentCreatorsAgree(t *testing.T) {
	for round := 0; round < 20; round++ {
		dir := t.TempDir()
		const n = 16
		toks := make([]string, n)
		errs := make([]error, n)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				toks[i], errs[i] = EnsureToken(dir)
			}(i)
		}
		close(start)
		wg.Wait()
		for i := 0; i < n; i++ {
			if errs[i] != nil {
				t.Fatal(errs[i])
			}
			if toks[i] != toks[0] {
				t.Fatal("concurrent creators returned different tokens")
			}
		}
		stored, err := ReadToken(dir)
		if err != nil || stored != toks[0] {
			t.Fatalf("stored token differs: %v", err)
		}
		assertNoTempFiles(t, dir)
	}
}

func TestReadTokenRejectsInvalid(t *testing.T) {
	dir := t.TempDir()
	if _, err := ReadToken(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing token: got %v", err)
	}
	for _, content := range []string{"", "\n", "short\n", strings.Repeat("A", 43) + "\n\n"} {
		if err := os.WriteFile(TokenPath(dir), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadToken(dir); err == nil {
			t.Errorf("content %q: expected error", content)
		}
	}
}

func TestReadTokenErrorHidesValue(t *testing.T) {
	dir := t.TempDir()
	secret := strings.Repeat("s", 44)
	os.WriteFile(TokenPath(dir), []byte(secret), 0o600)
	_, err := ReadToken(dir)
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("error must not contain the file contents: %v", err)
	}
}

func TestEnsureTokenDoesNotReplaceInvalidToken(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(TokenPath(dir), []byte("bad\n"), 0o600)
	if _, err := EnsureToken(dir); err == nil {
		t.Fatal("expected error for an invalid stored token")
	}
	data, _ := os.ReadFile(TokenPath(dir))
	if string(data) != "bad\n" {
		t.Fatal("invalid token file was changed")
	}
}

func TestRotateTokenChangesToken(t *testing.T) {
	dir := t.TempDir()
	old, err := EnsureToken(dir)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := RotateToken(dir)
	if err != nil {
		t.Fatal(err)
	}
	if tok == old || !ValidToken(tok) {
		t.Fatal("rotation did not produce a new valid token")
	}
	stored, err := ReadToken(dir)
	if err != nil || stored != tok {
		t.Fatalf("stored token is not the new one: %v", err)
	}
	if TokenEqual(stored, old) {
		t.Fatal("old token still matches")
	}
	info, _ := os.Stat(TokenPath(dir))
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
	}
	assertNoTempFiles(t, dir)
}

func TestRotateTokenIsAtomicForReaders(t *testing.T) {
	dir := t.TempDir()
	if _, err := EnsureToken(dir); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	readErr := make(chan error, 1)
	go func() {
		defer close(readErr)
		for {
			select {
			case <-done:
				return
			default:
			}
			if _, err := ReadToken(dir); err != nil {
				readErr <- err
				return
			}
		}
	}()
	for i := 0; i < 50; i++ {
		if _, err := RotateToken(dir); err != nil {
			t.Fatal(err)
		}
	}
	close(done)
	if err := <-readErr; err != nil {
		t.Fatalf("a reader saw a missing or partial token: %v", err)
	}
	assertNoTempFiles(t, dir)
}

func assertNoTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "token" {
			t.Errorf("unexpected file left behind: %s", e.Name())
		}
	}
}
