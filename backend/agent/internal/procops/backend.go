package procops

// backend.go — the side-effecting half: /proc walks, ss and systemctl.
// Runs as root inside rootd.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Backend is the surface register_procops.go drives.
type Backend interface {
	List(limit int32) ([]Process, int64, error)
	Ports() ([]Port, error)
	Info(pid int64) (Info, error)
	Kill(ctx context.Context, pid int64, signal string, force bool) (bool, error)
	Units(all bool) ([]Unit, error)
	UnitAction(ctx context.Context, name, action string, force bool) (bool, string, error)
}

// SysBackend is the production Backend.
type SysBackend struct{}

func NewSysBackend() *SysBackend { return &SysBackend{} }

// ---- process.list -----------------------------------------------------------

func (b *SysBackend) List(limit int32) ([]Process, int64, error) {
	if limit <= 0 {
		limit = DefList
	}
	if limit > MaxList {
		limit = MaxList
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, 0, &CodeError{Code: CodeProc, Msg: err.Error()}
	}
	hz := 100 // user Hz on linux is almost always 100; only used for cpu%
	_ = hz
	var out []Process
	total := int64(0)
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		pid, err := strconv.ParseInt(ent.Name(), 10, 64)
		if err != nil {
			continue // not a pid dir
		}
		total++
		p, err := b.readProcess(pid)
		if err != nil {
			continue // raced away or unreadable
		}
		out = append(out, p)
		if int64(len(out)) >= int64(limit) {
			break
		}
	}
	return out, total, nil
}

func (b *SysBackend) readProcess(pid int64) (Process, error) {
	base := "/proc/" + strconv.FormatInt(pid, 10)
	statRaw, err := os.ReadFile(base + "/stat")
	if err != nil {
		return Process{}, err
	}
	_, name, _, err := ParseStat(string(statRaw))
	if err != nil {
		return Process{}, err
	}
	var user string
	if st, err := os.Stat(base); err == nil {
		if uid, ok := uidOf(st); ok {
			user = uid
		}
	}
	cmd := ""
	if raw, err := os.ReadFile(base + "/cmdline"); err == nil {
		cmd = CmdlineToString(string(raw))
	}
	if cmd == "" {
		cmd = name // kernel threads have empty cmdlines
	}
	// RSS from statm (field 2 = resident pages)
	var memRSS int64
	if raw, err := os.ReadFile(base + "/statm"); err == nil {
		f := strings.Fields(string(raw))
		if len(f) >= 2 {
			pages, _ := strconv.ParseInt(f[1], 10, 64)
			memRSS = pages * 4096
		}
	}
	started := ""
	if fi, err := os.Stat(base); err == nil {
		started = fi.ModTime().UTC().Format(time.RFC3339)
	}
	return Process{PID: pid, Name: name, User: user, MemRSS: memRSS, Cmd: cmd, Started: started}, nil
}

// ---- process.ports ----------------------------------------------------------

func (b *SysBackend) Ports() ([]Port, error) {
	cmd := exec.Command("ss", "-tlnup", "-H")
	out, err := cmd.Output()
	if err != nil {
		// ss missing is fatal-ish; empty output with exit 0 is not.
		if _, statErr := exec.LookPath("ss"); statErr != nil {
			return nil, &CodeError{Code: CodeProc, Msg: "ss 不可用"}
		}
	}
	var ports []Port
	seen := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		p, ok := ParseSSLine(line)
		if !ok {
			continue
		}
		key := p.Proto + ":" + p.Address + ":" + strconv.Itoa(int(p.Port)) + ":" + strconv.FormatInt(p.PID, 10)
		if seen[key] {
			continue
		}
		seen[key] = true
		ports = append(ports, p)
	}
	return ports, nil
}

// ---- process.info -----------------------------------------------------------

func (b *SysBackend) Info(pid int64) (Info, error) {
	base := "/proc/" + strconv.FormatInt(pid, 10)
	statRaw, err := os.ReadFile(base + "/stat")
	if err != nil {
		return Info{}, &CodeError{Code: CodeNotFound, Msg: fmt.Sprintf("进程 %d 不存在", pid)}
	}
	_, name, state, _ := ParseStat(string(statRaw))
	cmd := ""
	if raw, err := os.ReadFile(base + "/cmdline"); err == nil {
		cmd = CmdlineToString(string(raw))
	}
	exe, _ := os.Readlink(base + "/exe")
	cwd, _ := os.Readlink(base + "/cwd")
	var user string
	if st, err := os.Stat(base); err == nil {
		if uid, ok := uidOf(st); ok {
			user = uid
		}
	}
	var vmRSS int64
	if raw, err := os.ReadFile(base + "/statm"); err == nil {
		f := strings.Fields(string(raw))
		if len(f) >= 2 {
			pages, _ := strconv.ParseInt(f[1], 10, 64)
			vmRSS = pages * 4096
		}
	}
	threads := int64(0)
	if raw, err := os.ReadFile(base + "/status"); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(line, "Threads:") {
				threads, _ = strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "Threads:")), 10, 64)
			}
		}
	}
	started := ""
	if fi, err := os.Stat(base); err == nil {
		started = fi.ModTime().UTC().Format(time.RFC3339)
	}
	return Info{
		PID: pid, Name: name, User: user, Cmd: cmd, Exe: exe, Cwd: cwd,
		State: state, VmRSS: vmRSS, Threads: threads, Started: started,
	}, nil
}

// ---- process.kill -----------------------------------------------------------

func (b *SysBackend) Kill(ctx context.Context, pid int64, signal string, force bool) (bool, error) {
	sig, err := ParseSignal(signal)
	if err != nil {
		return false, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if pid <= 1 {
		return false, &CodeError{Code: CodeGuard, Msg: "PID 1 是 init——不给杀，要 force 也得是活的进程"}
	}
	base := "/proc/" + strconv.FormatInt(pid, 10)
	statRaw, err := os.ReadFile(base + "/stat")
	if err != nil {
		return false, &CodeError{Code: CodeNotFound, Msg: fmt.Sprintf("进程 %d 不存在", pid)}
	}
	_, name, _, _ := ParseStat(string(statRaw))
	cmd := ""
	if raw, err := os.ReadFile(base + "/cmdline"); err == nil {
		cmd = CmdlineToString(string(raw))
	}
	if !force && Protected(name, cmd) {
		return false, &CodeError{Code: CodeGuard, Msg: fmt.Sprintf(
			"%s 是面板自身或 SSH——杀了就锁死自己。确认要杀就带 force", name)}
	}
	num, ok := signalNumber(sig)
	if !ok {
		return false, &CodeError{Code: CodeValidation, Msg: "信号表坏了"}
	}
	if err := killProc(int(pid), num); err != nil {
		if errors.Is(err, errProcNotFound) {
			return false, &CodeError{Code: CodeNotFound, Msg: fmt.Sprintf("进程 %d 不存在", pid)}
		}
		return false, &CodeError{Code: CodeProc, Msg: err.Error()}
	}
	return !force && Protected(name, cmd), nil
}

func signalNumber(s string) (int, bool) {
	m := map[string]int{"HUP": 1, "INT": 2, "KILL": 9, "USR1": 10, "USR2": 12, "TERM": 15, "QUIT": 3, "STOP": 19, "CONT": 18}
	n, ok := m[s]
	return n, ok
}

// ---- unit.list / unit.action ------------------------------------------------

// systemctlUnit is one element of systemctl list-units --output=json, which
// wraps rows in {"units":[...],"summary":...} and uses LOWERCASE keys with
// "unit" (not "name") for the unit file name.
type systemctlUnit struct {
	Unit        string `json:"unit"`
	Load        string `json:"load"`
	Active      string `json:"active"`
	Sub         string `json:"sub"`
	Description string `json:"description"`
}

func (b *SysBackend) Units(all bool) ([]Unit, error) {
	args := []string{"list-units", "--type=service", "--output=json", "--no-legend", "--plain"}
	if all {
		args = append(args, "--all")
	}
	cmd := exec.Command("systemctl", args...)
	out, err := cmd.Output()
	if err != nil {
		return nil, &CodeError{Code: CodeUnit, Msg: fmt.Sprintf("systemctl: %v", err)}
	}
	// systemd 255 prints a bare top-level array; older builds wrap in
	// {"units":[...]}. Accept both.
	var rows []systemctlUnit
	if err := json.Unmarshal(out, &rows); err != nil {
		var wrapped struct {
			Units []systemctlUnit `json:"units"`
		}
		if err2 := json.Unmarshal(out, &wrapped); err2 != nil {
			return nil, &CodeError{Code: CodeUnit, Msg: "systemctl JSON 解析失败"}
		}
		rows = wrapped.Units
	}
	var units []Unit
	for _, u := range rows {
		units = append(units, Unit{
			Name: u.Unit, Load: u.Load, Active: u.Active,
			Sub: u.Sub, Description: u.Description, State: u.Active,
		})
	}
	return units, nil
}

func (b *SysBackend) UnitAction(ctx context.Context, name, action string, force bool) (bool, string, error) {
	act, err := ParseUnitAction(action)
	if err != nil {
		return false, "", &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if err := ValidUnitName(name); err != nil {
		return false, "", &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	guarded := (act == "stop" || act == "disable") && UnitProtected(name)
	if guarded && !force {
		return false, "", &CodeError{Code: CodeGuard, Msg: fmt.Sprintf(
			"%s 是面板自身的单元——%s 它会断掉面板。确认就带 force", name, act)}
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemctl", act, name)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if len(text) > 4096 {
		text = text[len(text)-4096:]
	}
	if err != nil && ctx.Err() == nil {
		return guarded, text, &CodeError{Code: CodeUnit, Msg: fmt.Sprintf("systemctl %s %s: %v\n%s", act, name, err, text)}
	}
	return guarded, text, nil
}

// ---- typed errors -----------------------------------------------------------

const (
	CodeProc       = "proc_error"
	CodeValidation = "validation_failed"
	CodeNotFound   = "not_found"
	CodeGuard      = "guard"
	CodeUnit       = "unit_error"
)

// CodeError is a typed procops error (rootd unwraps VesperErrorCode).
type CodeError struct {
	Code string
	Msg  string
}

func (e *CodeError) Error() string           { return e.Msg }
func (e *CodeError) Unwrap() error           { return nil }
func (e *CodeError) VesperErrorCode() string { return e.Code }

// baseName is a tiny helper for exe paths.
func baseName(p string) string { return filepath.Base(p) }
