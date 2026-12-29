// Package composeops is the M2.2 Compose op family (PHASE2_DOCKER_DESIGN
// Part B): domain types, the rootd-facing Backend interface, rootd-side
// validation, and the execx-backed production implementation.
//
// Execution model: `docker compose` CLI v2 through the execx argv lane —
// argv only, no shell, no compose-go. Live project discovery reads the
// daemon over the SDK socket with the com.docker.compose.project label
// filter (same socket rootd already holds for the docker family).
package composeops

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/vesper/vesper/backend/agent/internal/safepath"
)

// Error codes ride PrivilegedResponse.error_code (same coded-error
// interface rootd's Invoke unwraps for dockerops.CodeError).
const (
	CodeInvalid  = "validation_failed"
	CodeNotFound = "project_not_found"
	CodeTimeout  = "compose_timeout"
	CodeInternal = "compose_error"
)

// CodeError is the package's typed error.
type CodeError struct {
	Code string
	Msg  string
	Err  error
}

func (e *CodeError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Msg, e.Err)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Msg)
}

func (e *CodeError) Unwrap() error { return e.Err }

// VesperErrorCode implements the rootd-side coded-error interface.
func (e *CodeError) VesperErrorCode() string { return e.Code }

// codedError is the interface rootd's Invoke unwraps.
type codedError interface{ VesperErrorCode() string }

// ErrorCode extracts the typed code from an error chain ("" = no code).
func ErrorCode(err error) string {
	var ce codedError
	if errors.As(err, &ce) {
		return ce.VesperErrorCode()
	}
	return ""
}

// ---- domain types -----------------------------------------------------------

// ProjectRef is the registry-resolved coordinate of one compose project:
// project name + jail root + file. Central fills it from the
// compose_projects row; rootd re-validates shape on every op.
type ProjectRef struct {
	Project    string
	WorkingDir string
	FileName   string
}

// ProjectRow is one live-discovered project (daemon facts).
type ProjectRow struct {
	Name              string
	ContainersTotal   int64
	ContainersRunning int64
	WorkingDir        string
	ConfigFiles       string
}

// ServiceStatus is one normalized `compose ps` row.
type ServiceStatus struct {
	Service     string
	ContainerID string
	Name        string
	Image       string
	State       string
	Status      string
	Ports       string
}

// ActionResult is one compose CLI action outcome.
type ActionResult struct {
	Action    string // up|down|restart|pull
	ExitCode  int
	Output    string
	Truncated bool
}

// LogsResult is the bounded logs payload.
type LogsResult struct {
	Logs      string
	Truncated bool
	Bytes     int64
}

// FileWriteResult is the compose.file.write outcome.
type FileWriteResult struct {
	Path          string
	Bytes         int64
	ContentSHA256 string
}

// Backend is the composeops surface rootd handlers drive. ExecBackend is
// the production implementation; tests inject fakes.
type Backend interface {
	Projects(ctx context.Context) ([]ProjectRow, error)
	Status(ctx context.Context, ref ProjectRef) ([]ServiceStatus, error)
	Up(ctx context.Context, ref ProjectRef, timeout time.Duration) (*ActionResult, error)
	Down(ctx context.Context, ref ProjectRef, timeout time.Duration) (*ActionResult, error)
	Restart(ctx context.Context, ref ProjectRef, timeout time.Duration) (*ActionResult, error)
	Pull(ctx context.Context, ref ProjectRef, timeout time.Duration) (*ActionResult, error)
	Logs(ctx context.Context, ref ProjectRef, tail int64) (*LogsResult, error)
	WriteFile(ctx context.Context, ref ProjectRef, content string, allowPrivileged bool) (*FileWriteResult, error)
	ValidateFile(ctx context.Context, ref ProjectRef, content string, allowPrivileged bool) (*ValidateReport, error)
}

// ---- validation (rootd-authoritative) ----------------------------------------

// projectRe is the compose project name charset (compose spec: alphanumeric
// plus . _ -, must not start with . _ -; Vesper tightens the first char).
var projectRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,62}$`)

// ValidateProject rejects anything that is not a plausible compose project
// name. Pure check — runs in rootd BEFORE any exec or socket call.
func ValidateProject(s string) error {
	if s == "" {
		return &CodeError{Code: CodeInvalid, Msg: "project: empty"}
	}
	if len(s) > 63 {
		return &CodeError{Code: CodeInvalid, Msg: "project: longer than 63 bytes"}
	}
	if !projectRe.MatchString(s) {
		return &CodeError{Code: CodeInvalid, Msg: fmt.Sprintf("project: %q not in compose name charset", s)}
	}
	return nil
}

// ValidateWorkingDir rejects a non-absolute or unclean jail root.
func ValidateWorkingDir(s string) error {
	if s == "" {
		return &CodeError{Code: CodeInvalid, Msg: "working_dir: empty"}
	}
	if !strings.HasPrefix(s, "/") {
		return &CodeError{Code: CodeInvalid, Msg: fmt.Sprintf("working_dir: %q not absolute", s)}
	}
	if path.Clean(s) != s {
		return &CodeError{Code: CodeInvalid, Msg: fmt.Sprintf("working_dir: %q not cleaned", s)}
	}
	return nil
}

// ValidateFileName rejects empty names, absolute names and any path that
// escapes via .. segments. (The jail check proper is ResolveFile.)
func ValidateFileName(s string) error {
	if s == "" {
		return &CodeError{Code: CodeInvalid, Msg: "file_name: empty"}
	}
	if strings.HasPrefix(s, "/") {
		return &CodeError{Code: CodeInvalid, Msg: fmt.Sprintf("file_name: %q is absolute", s)}
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return &CodeError{Code: CodeInvalid, Msg: fmt.Sprintf("file_name: %q has empty/dot segments", s)}
		}
	}
	return nil
}

// ResolveFile jail-resolves fileName against ref.WorkingDir (symlink-safe,
// safepath.Resolve) and returns the absolute path.
func ResolveFile(ref ProjectRef) (string, error) {
	resolved, err := safepath.Resolve([]string{ref.WorkingDir}, ref.FileName)
	if err != nil {
		return "", &CodeError{Code: CodeInvalid, Msg: fmt.Sprintf("file_name jail: %v", err), Err: err}
	}
	return resolved, nil
}

// ValidateRef is the shared entry validation for every project op.
func ValidateRef(ref ProjectRef) error {
	if err := ValidateProject(ref.Project); err != nil {
		return err
	}
	if err := ValidateWorkingDir(ref.WorkingDir); err != nil {
		return err
	}
	return ValidateFileName(ref.FileName)
}

// ---- timeout / tail bounds -----------------------------------------------------

// BoundTimeout clamps a requested action timeout: 0 → def, > max → reject.
func BoundTimeout(req, def int64, max int64) (time.Duration, error) {
	if req < 0 || req > max {
		return 0, &CodeError{Code: CodeInvalid, Msg: fmt.Sprintf("timeout: %d seconds out of [0, %d]", req, max)}
	}
	if req == 0 {
		req = def
	}
	return time.Duration(req) * time.Second, nil
}

// BoundTail clamps the logs tail: 0 → 200 default, max 5000.
func BoundTail(tail int64) (int64, error) {
	if tail < 0 || tail > 5000 {
		return 0, &CodeError{Code: CodeInvalid, Msg: fmt.Sprintf("tail: %d lines out of [0, 5000]", tail)}
	}
	if tail == 0 {
		tail = 200
	}
	return tail, nil
}
