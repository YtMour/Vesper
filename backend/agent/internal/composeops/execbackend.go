package composeops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"

	"github.com/vesper/vesper/backend/agent/internal/composevalidate"
	"github.com/vesper/vesper/backend/agent/internal/execx"
	"github.com/vesper/vesper/backend/agent/internal/safepath"
)

// ValidateReport is the validator report type (re-exported for the Backend
// signature; the implementation lives in composevalidate).
type ValidateReport = composevalidate.Report

const (
	composeBin = "docker" // the ONLY binary allowed in the compose lane

	labelProject    = "com.docker.compose.project"
	labelWorkingDir = "com.docker.compose.project.working_dir"
	labelConfigFile = "com.docker.compose.project.config_files"

	logsByteLimit = 256 * 1024
)

// ExecBackend is the production backend: docker compose CLI v2 through the
// execx argv lane + the SDK socket for label-filtered live discovery.
type ExecBackend struct {
	sockPath string
	cli      *client.Client // lazy, discovery only
}

// NewExecBackend builds the production backend. No socket dial at
// construction — a host without Docker still boots and answers typed
// errors per op (same discipline as dockerops.SDKBackend).
func NewExecBackend(sockPath string) *ExecBackend {
	return &ExecBackend{sockPath: sockPath}
}

// composeArgv builds the argv: compose -p <p> --project-directory <wd> -f <file> <sub...>
func composeArgv(ref ProjectRef, fileAbs string, sub ...string) []string {
	argv := make([]string, 0, 6+len(sub))
	argv = append(argv, "compose", "-p", ref.Project,
		"--project-directory", ref.WorkingDir, "-f", fileAbs)
	return append(argv, sub...)
}

// runAction executes one compose CLI subcommand group.
//
// Error semantics (deliberate): a NON-ZERO EXIT is not a lane failure — the
// CLI wrote its diagnostics to stdout/stderr and the caller needs them
// (up failure output is the rollback decision input). So exit!=0 rides back
// as ActionResult.ExitCode with a nil error; only timeout / spawn / argv
// refusals produce a typed error.
func (b *ExecBackend) runAction(ctx context.Context, ref ProjectRef, action string, timeout time.Duration, sub ...string) (*ActionResult, error) {
	fileAbs, err := ResolveFile(ref)
	if err != nil {
		return nil, err
	}
	argv := composeArgv(ref, fileAbs, sub...)
	res, runErr := execx.Run(ctx, composeBin, argv, execx.Options{
		Timeout:     timeout,
		Dir:         ref.WorkingDir,
		StdoutLimit: logsByteLimit,
		StderrLimit: 64 * 1024,
	})
	if runErr != nil {
		var re *execx.RunError
		if errors.As(runErr, &re) {
			switch re.Kind {
			case "timeout":
				return actionResult(res, action), &CodeError{
					Code: CodeTimeout,
					Msg:  fmt.Sprintf("%s: %s timed out after %s", ref.Project, action, timeout),
					Err:  re,
				}
			case "exit":
				// Non-zero exit rides back as a result (see runAction doc).
				return actionResult(res, action), nil
			}
		}
		return nil, &CodeError{
			Code: CodeInternal,
			Msg:  fmt.Sprintf("%s: %s: %v", ref.Project, action, runErr),
			Err:  runErr,
		}
	}
	return actionResult(res, action), nil
}

func actionResult(res *execx.Result, action string) *ActionResult {
	if res == nil {
		return &ActionResult{Action: action}
	}
	return &ActionResult{
		Action:    action,
		ExitCode:  res.ExitCode,
		Output:    mergeOutput(res),
		Truncated: res.Truncated,
	}
}

func mergeOutput(res *execx.Result) string {
	if res == nil {
		return ""
	}
	parts := make([]string, 0, 2)
	if strings.TrimSpace(res.Stdout) != "" {
		parts = append(parts, res.Stdout)
	}
	if strings.TrimSpace(res.Stderr) != "" {
		parts = append(parts, res.Stderr)
	}
	return strings.Join(parts, "\n")
}

// tailString clips s to its last n bytes (error-message hygiene).
func tailString(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

var _ = tailString // used by register_compose error snippets

// Up runs `up -d`.
func (b *ExecBackend) Up(ctx context.Context, ref ProjectRef, timeout time.Duration) (*ActionResult, error) {
	return b.runAction(ctx, ref, "up", timeout, "up", "-d")
}

// Down runs bare `down` — deliberately WITHOUT --remove-orphans (B.2:
// remove-orphans would kill same-label containers outside the registry).
func (b *ExecBackend) Down(ctx context.Context, ref ProjectRef, timeout time.Duration) (*ActionResult, error) {
	return b.runAction(ctx, ref, "down", timeout, "down")
}

// Restart runs `restart` (no arguments).
func (b *ExecBackend) Restart(ctx context.Context, ref ProjectRef, timeout time.Duration) (*ActionResult, error) {
	return b.runAction(ctx, ref, "restart", timeout, "restart")
}

// Pull runs `pull`.
func (b *ExecBackend) Pull(ctx context.Context, ref ProjectRef, timeout time.Duration) (*ActionResult, error) {
	return b.runAction(ctx, ref, "pull", timeout, "pull")
}

// Status runs `ps --format json --all` and normalizes the rows. An empty
// output (project without containers) is a success with zero rows.
func (b *ExecBackend) Status(ctx context.Context, ref ProjectRef) ([]ServiceStatus, error) {
	res, err := b.runAction(ctx, ref, "status", 60*time.Second, "ps", "--format", "json", "--all")
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, nil
	}
	return parsePSJSON(res.Output)
}

// Logs runs `logs --no-color --tail N` and bounds the payload at 256KB
// (execx keeps the head; Truncated marks the clip).
func (b *ExecBackend) Logs(ctx context.Context, ref ProjectRef, tail int64) (*LogsResult, error) {
	res, err := b.runAction(ctx, ref, "logs", 90*time.Second,
		"logs", "--no-color", "--tail", strconv.FormatInt(tail, 10))
	if err != nil {
		return nil, err
	}
	if res == nil {
		return &LogsResult{}, nil
	}
	return &LogsResult{
		Logs:      res.Output,
		Truncated: res.Truncated,
		Bytes:     int64(len(res.Output)),
	}, nil
}

// psRow is one row of `compose ps --format json` (NDJSON or array —
// compose v2.x shipped both; parse tolerantly).
type psRow struct {
	ID         string   `json:"ID"`
	Name       string   `json:"Name"`
	Image      string   `json:"Image"`
	Service    string   `json:"Service"`
	State      string   `json:"State"`
	Status     string   `json:"Status"`
	ExitCode   int      `json:"ExitCode"`
	Publishers []psPeer `json:"Publishers"`
}

type psPeer struct {
	URL    string `json:"URL"`
	HostIP string `json:"HostIP"`
	// compose ps --format json emits these as NUMBERS (PascalCase Go
	// struct field names, no json tags — "TargetPort":80). Declaring
	// them string makes every line fail to unmarshal → empty services.
	TargetPort    json.Number `json:"TargetPort"`
	PublishedPort json.Number `json:"PublishedPort"`
	Protocol      string      `json:"Protocol"`
}

func parsePSJSON(output string) ([]ServiceStatus, error) {
	output = strings.TrimSpace(output)
	if output == "" {
		return nil, nil
	}
	var rows []psRow
	if err := json.Unmarshal([]byte(output), &rows); err == nil {
		return normalizePS(rows), nil
	}
	// NDJSON fallback: one object per line.
	rows = nil
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var r psRow
		if err := json.Unmarshal([]byte(line), &r); err == nil {
			rows = append(rows, r)
		}
	}
	return normalizePS(rows), nil
}

func normalizePS(rows []psRow) []ServiceStatus {
	out := make([]ServiceStatus, 0, len(rows))
	for _, r := range rows {
		out = append(out, ServiceStatus{
			Service:     r.Service,
			ContainerID: shortID(r.ID),
			Name:        r.Name,
			Image:       r.Image,
			State:       r.State,
			Status:      r.Status,
			Ports:       formatPublishers(r.Publishers),
		})
	}
	return out
}

func formatPublishers(pubs []psPeer) string {
	if len(pubs) == 0 {
		return ""
	}
	parts := make([]string, 0, len(pubs))
	for _, p := range pubs {
		if p.PublishedPort != "" {
			// Prefer the publisher URL (v4/v6 distinguish), then HostIP.
			host := p.URL
			if host == "" {
				host = p.HostIP
			}
			if host == "" {
				host = "0.0.0.0"
			}
			parts = append(parts, fmt.Sprintf("%s:%s->%s/%s", host, p.PublishedPort, p.TargetPort, p.Protocol))
			continue
		}
		if p.URL != "" {
			parts = append(parts, p.URL)
		}
	}
	return strings.Join(parts, ", ")
}

func shortID(id string) string {
	id = strings.TrimPrefix(id, "docker://")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// Projects is the live discovery: every container carrying the project
// label, aggregated by project name.
func (b *ExecBackend) Projects(ctx context.Context) ([]ProjectRow, error) {
	if b.cli == nil {
		cli, err := client.NewClientWithOpts(
			client.WithHost("unix://"+b.sockPath),
			client.WithAPIVersionNegotiation(),
		)
		if err != nil {
			return nil, &CodeError{Code: CodeInternal, Msg: "docker client", Err: err}
		}
		b.cli = cli
	}
	// Full list, label-aggregated in Go: the fleet here is one host's
	// containers (dozens, not thousands) and the go-connections v0.5.0
	// replace pin drops the filters package — not worth a dependency
	// for a scan this small.
	list, err := b.cli.ContainerList(ctx, container.ListOptions{All: true})
	if err != nil {
		return nil, &CodeError{Code: CodeInternal, Msg: "project discovery list", Err: err}
	}
	byName := map[string]*ProjectRow{}
	for _, c := range list {
		name := c.Labels[labelProject]
		if name == "" {
			continue
		}
		row, ok := byName[name]
		if !ok {
			row = &ProjectRow{Name: name}
			byName[name] = row
		}
		row.ContainersTotal++
		if c.State == "running" {
			row.ContainersRunning++
		}
		if row.WorkingDir == "" {
			row.WorkingDir = c.Labels[labelWorkingDir]
		}
		if row.ConfigFiles == "" {
			row.ConfigFiles = c.Labels[labelConfigFile]
		}
	}
	out := make([]ProjectRow, 0, len(byName))
	for _, row := range byName {
		out = append(out, *row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// WriteFile validates (enforce mode), jail-resolves and atomically writes.
// The audit anchor is the sha256 — the body never enters the audit trail
// (B.6: full content lives in the Central version table only).
func (b *ExecBackend) WriteFile(ctx context.Context, ref ProjectRef, content string, allowPrivileged bool) (*FileWriteResult, error) {
	fileAbs, err := ResolveFile(ref)
	if err != nil {
		return nil, err
	}
	report := composevalidate.Validate(content, ref.WorkingDir, composevalidate.Options{
		AllowPrivileged: allowPrivileged,
		Enforce:         true,
	})
	if !report.Valid {
		return nil, &CodeError{
			Code: CodeInvalid,
			Msg:  "file validate: " + report.Summary(),
		}
	}
	if err := safepath.WriteAtomic(fileAbs, []byte(content), 0o644); err != nil {
		return nil, &CodeError{Code: CodeInternal, Msg: "write compose file", Err: err}
	}
	sum := sha256.Sum256([]byte(content))
	return &FileWriteResult{
		Path:          fileAbs,
		Bytes:         int64(len(content)),
		ContentSHA256: hex.EncodeToString(sum[:]),
	}, nil
}

// ValidateFile runs the validator in preview mode (privileged fields are
// warnings unless the principal holds docker:privileged; the REST preview
// route never enforces — write is the enforcement point).
func (b *ExecBackend) ValidateFile(_ context.Context, ref ProjectRef, content string, allowPrivileged bool) (*ValidateReport, error) {
	return composevalidate.Validate(content, ref.WorkingDir, composevalidate.Options{
		AllowPrivileged: allowPrivileged,
		Enforce:         false,
	}), nil
}

// tailString is used by register_compose error paths; kept here so the
// package has one clip helper.
var _ = tailString
