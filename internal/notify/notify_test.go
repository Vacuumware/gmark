package notify

import (
	"bytes"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/vacuumware/gmark/internal/config"
)

// script writes an executable shell script into a temporary directory and
// returns its path.
func script(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "notify.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func newNotifier(t *testing.T, timeout time.Duration, command ...string) (*Notifier, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	n := New(&config.Notify{Command: command, Timeout: timeout}, log.New(logs, "", 0))
	t.Cleanup(n.Wait)
	return n, logs
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// clearGmarkEnv removes every GMARK_ variable from the test's environment
// until the test ends, so a developer's own settings, which may hold secrets,
// neither reach the command nor show up in a failure message.
func clearGmarkEnv(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "GMARK_") {
			t.Setenv(name, "")
			os.Unsetenv(name)
		}
	}
}

func TestArgumentsAndEnvironment(t *testing.T) {
	for _, event := range []Event{NewMark, VoiceNote} {
		t.Run(string(event), func(t *testing.T) {
			clearGmarkEnv(t)
			// A stale value in gmark's own environment must not reach the command.
			t.Setenv("GMARK_EVENT", "stale")
			out := filepath.Join(t.TempDir(), "out")
			sh := script(t, `{
  printf 'arg=%s\n' "$@"
  printf 'event=%s\n' "$GMARK_EVENT"
  printf 'id=%s\n' "$GMARK_MARK_ID"
  printf 'file=%s\n' "$GMARK_MARK_FILE"
  env | grep '^GMARK_' | cut -d= -f1 | sort
} > "$1"
`)
			n, logs := newNotifier(t, 5*time.Second, sh, out, "--flag")
			n.Start(event, "M-7", "/data/marks/M-7.json")
			n.Wait()

			want := "arg=" + out + "\narg=--flag\narg=M-7\nevent=" + string(event) + "\nid=M-7\nfile=/data/marks/M-7.json\n" +
				"GMARK_EVENT\nGMARK_MARK_FILE\nGMARK_MARK_ID\n"
			if got := readFile(t, out); got != want {
				t.Errorf("command saw:\n%s\nwant:\n%s", got, want)
			}
			if logs.Len() != 0 {
				t.Errorf("unexpected log output: %q", logs.String())
			}
		})
	}
}

func TestNotRunThroughShell(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	pwned := filepath.Join(dir, "pwned")
	sh := script(t, `printf '%s\n' "$2" > "$1"`+"\n")
	tricky := "$(touch " + pwned + "); `touch " + pwned + "` | > *"
	n, logs := newNotifier(t, 5*time.Second, sh, out, tricky)
	n.Start(NewMark, "M-1", "/x/M-1.json")
	n.Wait()

	if got := readFile(t, out); got != tricky+"\n" {
		t.Errorf("argument changed on the way: got %q, want %q", got, tricky+"\n")
	}
	if _, err := os.Stat(pwned); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("shell syntax in an argument was run: %v", err)
	}
	if logs.Len() != 0 {
		t.Errorf("unexpected log output: %q", logs.String())
	}
}

func TestRunsInBackground(t *testing.T) {
	dir := t.TempDir()
	release := filepath.Join(dir, "release")
	out := filepath.Join(dir, "out")
	// The command waits for a file the test creates only after Start returns,
	// so a Start that waited for the command would end in a timeout.
	sh := script(t, `while [ ! -e "$1" ]; do sleep 0.01; done
echo done > "$2"
`)
	n, logs := newNotifier(t, 10*time.Second, sh, release, out)
	n.Start(NewMark, "M-1", "/x/M-1.json")
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	n.Wait()
	if got := readFile(t, out); got != "done\n" {
		t.Errorf("out = %q", got)
	}
	if logs.Len() != 0 {
		t.Errorf("unexpected log output: %q", logs.String())
	}
}

func TestTimeoutKillsCommandAndChildren(t *testing.T) {
	dir := t.TempDir()
	pids := filepath.Join(dir, "pids")
	sh := script(t, `sleep 60 &
echo $! > "$1.tmp"
echo $$ >> "$1.tmp"
mv "$1.tmp" "$1"
sleep 60
`)
	n, logs := newNotifier(t, time.Second, sh, pids)
	start := time.Now()
	n.Start(NewMark, "M-3", "/x/M-3.json")
	n.Wait()
	if took := time.Since(start); took > 20*time.Second {
		t.Fatalf("Wait took %v; the command was not killed at the timeout", took)
	}

	fields := strings.Fields(readFile(t, pids))
	if len(fields) != 2 {
		t.Fatalf("pids file = %q", fields)
	}
	for _, f := range fields {
		pid, err := strconv.Atoi(f)
		if err != nil {
			t.Fatal(err)
		}
		waitGone(t, pid)
	}
	if got := logs.String(); !strings.Contains(got, "M-3") || !strings.Contains(got, "timeout") {
		t.Errorf("log should name the mark and the timeout: %q", got)
	}
}

// waitGone fails unless process pid disappears soon. An orphaned child killed
// by the timeout may briefly remain as a zombie until init reaps it.
func waitGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("process %d still running after the timeout (kill 0: %v)", pid, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestFailuresAreLogged(t *testing.T) {
	t.Run("exit status", func(t *testing.T) {
		n, logs := newNotifier(t, 5*time.Second, script(t, "exit 3\n"))
		n.Start(VoiceNote, "M-4", "/x/M-4.json")
		n.Wait()
		if got := logs.String(); !strings.Contains(got, "voice_note on M-4") || !strings.Contains(got, "exit status 3") {
			t.Errorf("log = %q", got)
		}
	})
	t.Run("missing program", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "no-such-program")
		n, logs := newNotifier(t, 5*time.Second, missing)
		n.Start(NewMark, "M-5", "/x/M-5.json")
		n.Wait()
		if got := logs.String(); !strings.Contains(got, "M-5") || !strings.Contains(got, missing) {
			t.Errorf("log = %q", got)
		}
	})
}

func TestNotConfigured(t *testing.T) {
	n := New(nil, log.New(&bytes.Buffer{}, "", 0))
	if n != nil {
		t.Fatalf("New(nil) = %v, want nil", n)
	}
	n.Start(NewMark, "M-1", "/x/M-1.json")
	n.Wait()
}
