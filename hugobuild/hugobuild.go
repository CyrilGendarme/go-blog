// Package hugobuild runs Hugo, one build at a time, and schedules a build
// when a post with a future date becomes due (Hugo skips future posts).
package hugobuild

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Builder runs "hugo" in a site directory.
type Builder struct {
	Dir     string        // site source directory
	Bin     string        // default env HUGO_BIN or "hugo"
	Args    []string      // default --gc --minify --cleanDestinationDir (deleted posts disappear)
	Env     []string      // extra environment (KEY=value)
	Timeout time.Duration // default 3 minutes

	mu   sync.Mutex
	last time.Time
}

// Build runs Hugo and returns its output on failure.
func (b *Builder) Build(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	bin := b.Bin
	if bin == "" {
		bin = os.Getenv("HUGO_BIN")
	}
	if bin == "" {
		bin = "hugo"
	}
	args := b.Args
	if args == nil {
		args = []string{"--gc", "--minify", "--cleanDestinationDir"}
	}
	timeout := b.Timeout
	if timeout == 0 {
		timeout = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = b.Dir
	cmd.Env = append(os.Environ(), b.Env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(out.String())
		if len(msg) > 4000 {
			msg = msg[len(msg)-4000:]
		}
		return fmt.Errorf("hugo build failed: %w: %s", err, msg)
	}
	b.last = time.Now()
	return nil
}

// Scheduler calls Build at the next due time.
type Scheduler struct {
	Build   func(context.Context) error
	OnError func(error)
	Delay   time.Duration // after the due time, default 5s

	mu    sync.Mutex
	timer *time.Timer
	at    time.Time
}

// Next schedules a build at t (zero = cancel). An earlier pending time wins
// only if it is still in the future.
func (s *Scheduler) Next(t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.at = t
	if t.IsZero() {
		return
	}
	delay := s.Delay
	if delay == 0 {
		delay = 5 * time.Second
	}
	wait := time.Until(t) + delay
	if wait < delay {
		wait = delay
	}
	// time.Timer handles long durations, but cap so clock changes are caught
	if wait > 24*time.Hour {
		wait = 24 * time.Hour
	}
	s.timer = time.AfterFunc(wait, func() {
		if time.Now().Before(t) { // capped wait: re-arm
			s.Next(t)
			return
		}
		if err := s.Build(context.Background()); err != nil && s.OnError != nil {
			s.OnError(err)
		}
	})
}

// Pending returns the scheduled time (zero = none).
func (s *Scheduler) Pending() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.at
}
