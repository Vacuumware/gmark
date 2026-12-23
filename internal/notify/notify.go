// Package notify runs the owner's configured command when a new mark or a
// new voice note is saved.
package notify

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/vacuumware/gmark/internal/config"
)

// Notifier runs the notify command. A nil *Notifier does nothing, which is
// how an unconfigured notify hook is represented.
type Notifier struct {
	command []string
	timeout time.Duration
	log     *log.Logger
	running sync.WaitGroup
}

// Event says what is new. It is passed to the command as GMARK_EVENT.
type Event string

const (
	NewMark   Event = "new_mark"
	VoiceNote Event = "voice_note"
)

// New returns a Notifier for cfg, or nil if cfg is nil.
func New(cfg *config.Notify, logger *log.Logger) *Notifier {
	if cfg == nil {
		return nil
	}
	return &Notifier{command: cfg.Command, timeout: cfg.Timeout, log: logger}
}

// Start runs the command in the background for event on the mark id stored
// at the absolute path file, and returns at once. The command is run
// directly, never through a shell, with id appended as the last argument and
// GMARK_EVENT, GMARK_MARK_ID, and GMARK_MARK_FILE set in its environment.
// Failures are only logged, never retried.
func (n *Notifier) Start(event Event, id, file string) {
	if n == nil {
		return
	}
	n.running.Add(1)
	go func() {
		defer n.running.Done()
		if err := n.run(event, id, file); err != nil {
			n.log.Printf("notify command for %s on %s failed: %v", event, id, err)
		}
	}()
}

// Wait blocks until every started command has finished or been killed.
func (n *Notifier) Wait() {
	if n == nil {
		return
	}
	n.running.Wait()
}

func (n *Notifier) run(event Event, id, file string) error {
	ctx, cancel := context.WithTimeout(context.Background(), n.timeout)
	defer cancel()

	args := append(append([]string{}, n.command[1:]...), id)
	cmd := exec.CommandContext(ctx, n.command[0], args...)
	cmd.Env = append(os.Environ(), "GMARK_EVENT="+string(event), "GMARK_MARK_ID="+id, "GMARK_MARK_FILE="+file)
	// Its own process group lets a timeout kill the command and every child it started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}

	err := cmd.Run()
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.New("killed after timeout " + n.timeout.String())
	}
	return err
}
