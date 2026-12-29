// Package execx is the argv-only process lane (PHASE2_DOCKER_DESIGN B.1,
// M2.0 base landed with M2.2): one exported Run, no shell, ever.
//
// Contract:
//
//  1. Run(ctx, name, args, opts) — argv form only; the binary is resolved
//     with exec.LookPath and started with exec.Command. No `sh -c`
//     anywhere: scripts/lint-no-shell.sh greps the tree for the pattern.
//  2. Entry self-check: name and every arg must be free of shell
//     metacharacters ($ ; & | < > \ ` ' " * ? [ ] ( ) { } and newlines).
//     A metachar in argv form is never *needed* — it only signals that
//     someone built the call by string-splicing a command line.
//  3. Output bounds: stdout/stderr capped (head kept + "[truncated]"
//     marker); Result carries the flag.
//  4. Timeout: the child runs in its own process group (Setpgid); on ctx
//     expiry or Timeout the group gets TERM, 5s grace, then KILL.
//  5. Result{Stdout, Stderr, ExitCode, Truncated, DurationMS}. A non-zero
//     exit returns BOTH the result (output kept for the audit/task
//     message) and a *RunError.
//
// The binary-name whitelist (which executables may enter the lane) is the
// CALLER's policy — composeops restricts to "docker"; execx itself only
// enforces the metacharacter rule.
package execx

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// TruncationMarker is appended inline to a stream that overflowed its cap.
const TruncationMarker = "\n[truncated]"

const (
	defaultStdoutLimit = 256 * 1024
	defaultStderrLimit = 64 * 1024
	killGrace          = 5 * time.Second
)

// Options bounds one Run.
type Options struct {
	Timeout     time.Duration // 0 = no timeout (ctx still applies)
	StdoutLimit int           // bytes; 0 = default 256KB
	StderrLimit int           // bytes; 0 = default 64KB
	Dir         string        // working directory ("" = inherit)
	Env         []string      // extra environment (nil = inherit)
}

// Result is one completed run.
type Result struct {
	Stdout     string
	Stderr     string
	ExitCode   int
	Truncated  bool
	DurationMS int64
}

// RunError is a typed lane failure. Kind: exit | spawn | timeout | argv.
// For kind "exit" the caller also received the full Result.
type RunError struct {
	Kind     string
	ExitCode int
	Msg      string
	Err      error
}

func (e *RunError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("execx: %s: exit=%d: %s: %v", e.Kind, e.ExitCode, e.Msg, e.Err)
	}
	return fmt.Sprintf("execx: %s: exit=%d: %s", e.Kind, e.ExitCode, e.Msg)
}

func (e *RunError) Unwrap() error { return e.Err }

// metachars are the shell-significant bytes rejected in name and args.
var metachars = []rune("$;&|<>\\`'\"*?[](){}")

// hasMeta reports whether s contains shell metacharacters or newlines.
func hasMeta(s string) bool {
	if strings.ContainsAny(s, "\n\r") {
		return true
	}
	return strings.ContainsAny(s, string(metachars))
}

// ValidateArgv is the entry self-check, exported for tests and for callers
// that reject before Run (rootd validates params; Run re-checks anyway).
func ValidateArgv(name string, args []string) error {
	if name == "" {
		return errors.New("execx: empty program name")
	}
	if hasMeta(name) {
		return fmt.Errorf("execx: program %q contains shell metacharacters", name)
	}
	for i, a := range args {
		if hasMeta(a) {
			return fmt.Errorf("execx: arg[%d] %q contains shell metacharacters", i, a)
		}
	}
	return nil
}

// Run executes name argv (no shell) and waits for completion.
func Run(ctx context.Context, name string, args []string, opts Options) (*Result, error) {
	if err := ValidateArgv(name, args); err != nil {
		return nil, &RunError{Kind: "argv", Msg: err.Error(), Err: err}
	}
	bin, err := exec.LookPath(name)
	if err != nil {
		return nil, &RunError{Kind: "spawn", Msg: fmt.Sprintf("lookpath %q", name), Err: err}
	}
	if opts.StdoutLimit <= 0 {
		opts.StdoutLimit = defaultStdoutLimit
	}
	if opts.StderrLimit <= 0 {
		opts.StderrLimit = defaultStderrLimit
	}

	start := time.Now()
	cmd := exec.Command(bin, args...)
	cmd.Dir = opts.Dir
	if opts.Env != nil {
		cmd.Env = opts.Env
	}
	// Own process group on unix so the timeout kill reaches grandchildren
	// (docker compose spawns helpers) — platform files: execx_unix.go /
	// execx_windows.go.
	setProcAttr(cmd)

	outBuf := &cappedBuffer{limit: opts.StdoutLimit}
	errBuf := &cappedBuffer{limit: opts.StderrLimit}
	cmd.Stdout = outBuf
	cmd.Stderr = errBuf

	if err := cmd.Start(); err != nil {
		return nil, &RunError{Kind: "spawn", Msg: fmt.Sprintf("start %q", name), Err: err}
	}
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()

	var waitErr error
	timedOut := false
	if opts.Timeout > 0 {
		timer := time.NewTimer(opts.Timeout)
		select {
		case waitErr = <-waitCh:
			timer.Stop()
		case <-timer.C:
			killGroup(cmd)
			waitErr = <-waitCh
			timedOut = true
			timer.Stop()
		}
	} else {
		select {
		case waitErr = <-waitCh:
		case <-ctx.Done():
			killGroup(cmd)
			<-waitCh
			return nil, &RunError{Kind: "timeout", Msg: "context cancelled", Err: ctx.Err()}
		}
	}

	res := &Result{
		Stdout:     outBuf.String(),
		Stderr:     errBuf.String(),
		Truncated:  outBuf.truncated || errBuf.truncated,
		DurationMS: time.Since(start).Milliseconds(),
	}
	if cmd.ProcessState != nil {
		res.ExitCode = cmd.ProcessState.ExitCode()
	}

	if timedOut {
		return res, &RunError{
			Kind: "timeout", ExitCode: res.ExitCode,
			Msg: fmt.Sprintf("%s timed out after %s", name, opts.Timeout),
		}
	}
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			return res, &RunError{Kind: "exit", ExitCode: res.ExitCode, Msg: name, Err: exitErr}
		}
		return res, &RunError{Kind: "spawn", Msg: fmt.Sprintf("wait %q", name), Err: waitErr}
	}
	return res, nil
}

// cappedBuffer accumulates output up to a limit, then switches to
// discard-with-marker.
type cappedBuffer struct {
	mu        sync.Mutex
	buf       []byte
	limit     int
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	room := b.limit - len(b.buf)
	if room > 0 {
		if len(p) > room {
			b.buf = append(b.buf, p[:room]...)
			b.appendMarker()
		} else {
			b.buf = append(b.buf, p...)
		}
	} else {
		b.truncated = true
	}
	return len(p), nil
}

func (b *cappedBuffer) appendMarker() {
	b.truncated = true
	// The marker OVERWRITES the tail: keep buf+marker within the limit so
	// the marker is always visible (a dropped marker hides the truncation
	// from the reader — worse than a few clipped bytes).
	m := []byte(TruncationMarker)
	keep := b.limit - len(m)
	if keep < 0 {
		keep = 0
	}
	b.buf = append(b.buf[:keep], m...)
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}
