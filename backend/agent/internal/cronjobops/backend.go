package cronjobops

// backend.go — the side-effecting half: the JSON job state under rootd's
// directory, the /etc/cron.d/vesper render-and-write, immediate execution
// (sh -c, bounded) and the log tail. Runs as root inside rootd.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// State is the persisted job state.
type State struct {
	Jobs   []Job `json:"jobs"`
	NextID int64 `json:"nextId"`
}

// RunResult is cronjob.run's output.
type RunResult struct {
	ExitCode   int
	Output     string
	Truncated  bool
	DurationMS int64
}

// LogResult is cronjob.logs' output.
type LogResult struct {
	Lines      []string
	Truncated  bool
	SizeBytes  int64
	ModifiedAt string // RFC3339, "" when the file does not exist
}

const (
	runTimeout    = 300 * time.Second
	runOutputCap  = 64 * 1024
	logReadWindow = 1 << 20 // 1MB tail window
	logDefault    = 200
	logMax        = 2000
)

// Backend is the surface register_cronjob.go drives.
type Backend interface {
	List(ctx context.Context) ([]Job, bool, int64, error) // jobs, fileSynced, nextID, err
	Create(ctx context.Context, name, spec, command string) (Job, error)
	Update(ctx context.Context, id int64, name, spec, command string) (Job, error)
	Toggle(ctx context.Context, id int64, enabled bool) (Job, error)
	Remove(ctx context.Context, id int64) error
	Run(ctx context.Context, id int64) (RunResult, error)
	Logs(ctx context.Context, id int64, tail int32) (LogResult, error)
}

// FileBackend is the production Backend.
type FileBackend struct {
	Dir     string // state directory (rootd-owned)
	CronDir string // /etc/cron.d
	LogDir  string // /var/log/vesper/cron
}

func NewFileBackend(dir, cronDir, logDir string) *FileBackend {
	if cronDir == "" {
		cronDir = "/etc/cron.d"
	}
	if logDir == "" {
		logDir = "/var/log/vesper/cron"
	}
	return &FileBackend{Dir: dir, CronDir: cronDir, LogDir: logDir}
}

func (b *FileBackend) statePath() string { return filepath.Join(b.Dir, "state.json") }
func (b *FileBackend) cronPath() string  { return filepath.Join(b.CronDir, "vesper") }
func (b *FileBackend) logPath(id int64) string {
	return LogPath(b.LogDir, id)
}

func (b *FileBackend) load() (State, error) {
	raw, err := os.ReadFile(b.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return State{NextID: 1}, nil
	}
	if err != nil {
		return State{}, err
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		return State{}, fmt.Errorf("cronjob state: %w", err)
	}
	if st.NextID < 1 {
		st.NextID = 1
	}
	return st, nil
}

func (b *FileBackend) save(st State) error {
	if err := os.MkdirAll(b.Dir, 0o750); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := b.statePath() + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, b.statePath())
}

// writeCron renders and writes /etc/cron.d/vesper in one step. The file is
// only read by cron at minute ticks, so a plain write is atomic enough; the
// tmp+rename keeps a mid-write tick from seeing a partial file.
func (b *FileBackend) writeCron(st State) error {
	content := Render(st.Jobs, b.LogDir)
	if err := os.MkdirAll(b.CronDir, 0o755); err != nil {
		return err
	}
	tmp := b.cronPath() + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		_ = os.Chmod(tmp, 0o644)
	}
	return os.Rename(tmp, b.cronPath())
}

func (b *FileBackend) fileSynced(st State) bool {
	raw, err := os.ReadFile(b.cronPath())
	if err != nil {
		// No file yet: synced only when there is nothing to write.
		return Render(st.Jobs, b.LogDir) == ""
	}
	return string(raw) == Render(st.Jobs, b.LogDir)
}

// List implements Backend.
func (b *FileBackend) List(ctx context.Context) ([]Job, bool, int64, error) {
	st, err := b.load()
	if err != nil {
		return nil, false, 0, err
	}
	jobs := st.Jobs
	if jobs == nil {
		jobs = []Job{}
	}
	return jobs, b.fileSynced(st), st.NextID, nil
}

func (b *FileBackend) validate(name, spec, command string) (string, error) {
	if err := ValidName(name); err != nil {
		return "", &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if err := ValidSchedule(spec); err != nil {
		return "", &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if err := ValidCommand(command); err != nil {
		return "", &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	return strings.TrimSpace(name), nil
}

// Create implements Backend.
func (b *FileBackend) Create(ctx context.Context, name, spec, command string) (Job, error) {
	st, err := b.load()
	if err != nil {
		return Job{}, err
	}
	if len(st.Jobs) >= MaxJobs {
		return Job{}, &CodeError{Code: CodeValidation, Msg: fmt.Sprintf("任务数已达上限 %d", MaxJobs)}
	}
	name, err = b.validate(name, spec, command)
	if err != nil {
		return Job{}, err
	}
	job := Job{
		ID: st.NextID, Name: name, Spec: strings.TrimSpace(spec),
		Command: strings.TrimSpace(command), Enabled: true,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	st.NextID++
	st.Jobs = append(st.Jobs, job)
	if err := b.save(st); err != nil {
		return Job{}, err
	}
	if err := b.writeCron(st); err != nil {
		return Job{}, err
	}
	return job, nil
}

func (b *FileBackend) find(st State, id int64) (int, *Job) {
	for i := range st.Jobs {
		if st.Jobs[i].ID == id {
			return i, &st.Jobs[i]
		}
	}
	return -1, nil
}

// Update implements Backend (full replace of name/spec/command).
func (b *FileBackend) Update(ctx context.Context, id int64, name, spec, command string) (Job, error) {
	st, err := b.load()
	if err != nil {
		return Job{}, err
	}
	i, job := b.find(st, id)
	if job == nil {
		return Job{}, &CodeError{Code: CodeNotFound, Msg: fmt.Sprintf("任务 %d 不存在", id)}
	}
	name, err = b.validate(name, spec, command)
	if err != nil {
		return Job{}, err
	}
	job.Name = name
	job.Spec = strings.TrimSpace(spec)
	job.Command = strings.TrimSpace(command)
	if err := b.save(st); err != nil {
		return Job{}, err
	}
	if err := b.writeCron(st); err != nil {
		return Job{}, err
	}
	_ = i
	return *job, nil
}

// Toggle implements Backend.
func (b *FileBackend) Toggle(ctx context.Context, id int64, enabled bool) (Job, error) {
	st, err := b.load()
	if err != nil {
		return Job{}, err
	}
	_, job := b.find(st, id)
	if job == nil {
		return Job{}, &CodeError{Code: CodeNotFound, Msg: fmt.Sprintf("任务 %d 不存在", id)}
	}
	job.Enabled = enabled
	if err := b.save(st); err != nil {
		return Job{}, err
	}
	if err := b.writeCron(st); err != nil {
		return Job{}, err
	}
	return *job, nil
}

// Remove implements Backend (the log file is kept).
func (b *FileBackend) Remove(ctx context.Context, id int64) error {
	st, err := b.load()
	if err != nil {
		return err
	}
	i, _ := b.find(st, id)
	if i < 0 {
		return &CodeError{Code: CodeNotFound, Msg: fmt.Sprintf("任务 %d 不存在", id)}
	}
	st.Jobs = append(st.Jobs[:i], st.Jobs[i+1:]...)
	if err := b.save(st); err != nil {
		return err
	}
	return b.writeCron(st)
}

// Run implements Backend: sh -c the command, bounded, output tail-capped.
func (b *FileBackend) Run(ctx context.Context, id int64) (RunResult, error) {
	st, err := b.load()
	if err != nil {
		return RunResult{}, err
	}
	_, job := b.find(st, id)
	if job == nil {
		return RunResult{}, &CodeError{Code: CodeNotFound, Msg: fmt.Sprintf("任务 %d 不存在", id)}
	}
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	start := time.Now()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", job.Command)
	out, err := cmd.Output()
	res := RunResult{DurationMS: time.Since(start).Milliseconds()}
	truncated := false
	if len(out) > runOutputCap {
		out = out[len(out)-runOutputCap:]
		truncated = true
	}
	res.Output = string(out)
	res.Truncated = truncated
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
	} else if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			res.Output += "\n[vesper] 超时：超过 " + runTimeout.String()
			res.ExitCode = -1
			return res, nil
		}
		return RunResult{}, &CodeError{Code: CodeCronjob, Msg: err.Error()}
	}
	return res, nil
}

// Logs implements Backend: tail the job's log file.
func (b *FileBackend) Logs(ctx context.Context, id int64, tail int32) (LogResult, error) {
	st, err := b.load()
	if err != nil {
		return LogResult{}, err
	}
	if _, job := b.find(st, id); job == nil {
		return LogResult{}, &CodeError{Code: CodeNotFound, Msg: fmt.Sprintf("任务 %d 不存在", id)}
	}
	if tail <= 0 {
		tail = logDefault
	}
	if tail > logMax {
		tail = logMax
	}
	path := b.logPath(id)
	fi, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return LogResult{Lines: []string{}, SizeBytes: 0}, nil
	}
	if err != nil {
		return LogResult{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return LogResult{}, err
	}
	defer f.Close()
	window := fi.Size()
	if window > logReadWindow {
		window = logReadWindow
	}
	buf := make([]byte, window)
	if _, err := f.ReadAt(buf, fi.Size()-window); err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		if err.Error() != "EOF" {
			return LogResult{}, err
		}
	}
	text := string(buf)
	truncated := fi.Size() > window
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if truncated && len(lines) > 0 {
		lines = lines[1:] // the first line may be mid-line
	}
	if len(lines) > int(tail) {
		lines = lines[len(lines)-int(tail):]
		truncated = true
	}
	if lines == nil || (len(lines) == 1 && lines[0] == "") {
		lines = []string{}
	}
	return LogResult{
		Lines:      lines,
		Truncated:  truncated,
		SizeBytes:  fi.Size(),
		ModifiedAt: fi.ModTime().UTC().Format(time.RFC3339),
	}, nil
}

// ---- typed errors -------------------------------------------------------------

const (
	CodeValidation = "validation_failed"
	CodeNotFound   = "job_not_found"
	CodeCronjob    = "cronjob_error"
)

// CodeError is a typed cronjob error (rootd unwraps VesperErrorCode).
type CodeError struct {
	Code string
	Msg  string
}

func (e *CodeError) Error() string           { return e.Msg }
func (e *CodeError) Unwrap() error           { return nil }
func (e *CodeError) VesperErrorCode() string { return e.Code }
