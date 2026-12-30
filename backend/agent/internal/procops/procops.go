// Package procops is the M2.3 process & unit engine: /proc walks for the
// process side, ss for listening ports, systemctl JSON for units. Root-only
// (every process's /proc and the system bus).
//
// The lockout guards carry the mini-panel philosophy: "stopping the panel
// itself, SSH or the firewall locks the operator out" becomes a refused
// action unless force is set. Protected names: vesper-rootd, vesper-agent,
// vesper-central, sshd, PID 1.
//
// Pure parts (unit-tested): ParseStat (the /proc/pid/stat field walk — the
// classic parenthesized-name trap), ParseSSLine, guards (Protected/UnitGuard),
// signal parsing, unit JSON → items. The side-effecting half (exec ss /
// systemctl, /proc reads) lives in backend.go.
package procops

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

const (
	MaxList = 1000
	DefList = 200
)

// Process is one row of process.list.
type Process struct {
	PID        int64
	Name       string
	User       string
	CPUPercent float64
	MemRSS     int64
	Cmd        string
	Started    string // RFC3339
}

// Port is one row of process.ports.
type Port struct {
	Proto   string
	Port    int32
	Address string
	PID     int64
	Process string
}

// Info is process.info's detail.
type Info struct {
	PID     int64
	Name    string
	User    string
	Cmd     string
	Exe     string
	Cwd     string
	State   string
	VmRSS   int64
	Threads int64
	Started string
}

// Unit is one row of unit.list.
type Unit struct {
	Name        string
	Load        string
	Active      string
	Sub         string
	Description string
	State       string
}

// Guarded names: the panel's own binaries, sshd and PID 1.
var protectedExes = []string{
	"vesper-rootd", "vesper-agent", "vesper-central", "sshd",
}

// Protected reports whether a process (by exe base name or cmdline) is one
// the panel must not kill by accident.
func Protected(name, cmd string) bool {
	if name == "sshd" || strings.Contains(cmd, "/sshd") {
		return true
	}
	for _, p := range protectedExes {
		if name == p {
			return true
		}
		if strings.Contains(cmd, "/"+p+" ") || strings.HasSuffix(cmd, " "+p) || cmd == p {
			return true
		}
	}
	return false
}

// UnitProtected reports whether a unit is one the panel must not stop or
// disable by accident (stop/disable only — start/restart/reload/enable pass).
func UnitProtected(name string) bool {
	for _, p := range protectedExes {
		if name == p+".service" {
			return true
		}
	}
	return false
}

var validSignals = map[string]bool{
	"TERM": true, "KILL": true, "HUP": true, "INT": true,
	"USR1": true, "USR2": true, "QUIT": true, "STOP": true, "CONT": true,
}

// ParseSignal normalizes a signal name: bare or SIG-prefixed, case-insensitive.
func ParseSignal(s string) (string, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	s = strings.TrimPrefix(s, "SIG")
	if !validSignals[s] {
		return "", fmt.Errorf("信号 %q 不是 TERM/KILL/HUP/INT/QUIT/USR1/USR2/STOP/CONT 之一", s)
	}
	return s, nil
}

var validUnitActions = map[string]bool{
	"start": true, "stop": true, "restart": true, "reload": true,
	"enable": true, "disable": true,
}

// ParseUnitAction normalizes an action name.
func ParseUnitAction(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if !validUnitActions[s] {
		return "", fmt.Errorf("动作 %q 不是 start/stop/restart/reload/enable/disable 之一", s)
	}
	return s, nil
}

// ValidUnitName checks a unit file name: no whitespace, no "/", ≤255 bytes,
// ends with a known suffix or is a bare name (systemctl appends .service).
func ValidUnitName(s string) error {
	if s == "" || len(s) > 255 {
		return fmt.Errorf("单元名无效")
	}
	if strings.ContainsAny(s, " \t\n/\\") {
		return fmt.Errorf("单元名 %q 含空白或路径分隔", s)
	}
	if strings.Contains(s, "..") {
		return fmt.Errorf("单元名 %q 含路径段", s)
	}
	return nil
}

// ParseStat walks /proc/pid/stat. The trap: field 2 (comm) is parenthesized
// and may contain spaces — split from the FIRST ')' onward.
func ParseStat(raw string) (pid int64, name, state string, err error) {
	lparen := strings.IndexByte(raw, '(')
	rparen := strings.LastIndexByte(raw, ')')
	if lparen < 0 || rparen < lparen {
		return 0, "", "", fmt.Errorf("stat 没有括号段")
	}
	head := raw[:lparen] // "pid (comm" part: pid is before ' ('
	pidStr := strings.TrimSpace(head)
	pid, err = strconv.ParseInt(pidStr, 10, 64)
	if err != nil {
		return 0, "", "", fmt.Errorf("stat pid: %w", err)
	}
	name = raw[lparen+1 : rparen]
	rest := strings.Fields(raw[rparen+1:])
	if len(rest) < 2 {
		return 0, "", "", fmt.Errorf("stat 字段不够")
	}
	state = rest[0] // field 3
	return pid, name, state, nil
}

// ParseSSLine parses one "ss -tlnup -H" output line. With -t/-u the columns
// are:
//
//	Netid [State] Recv-Q Send-Q Local-Address:Port Peer-Address:Port users:(("name",pid=123,fd=4))
//
// State appears only on some builds; the discriminator is whether column 1
// is the Recv-Q zero or a state word. pid/name are extracted by scanning the
// remainder, never by fixed column.
func ParseSSLine(line string) (Port, bool) {
	f := strings.Fields(line)
	if len(f) < 5 {
		return Port{}, false
	}
	proto := f[0]
	off := 3
	if len(f) > 4 && f[1] != "0" {
		off = 4 // State column present
	}
	local := f[off]
	idx := strings.LastIndexByte(local, ':')
	if idx < 0 {
		return Port{}, false
	}
	port, err := strconv.ParseInt(local[idx+1:], 10, 32)
	if err != nil {
		return Port{}, false
	}
	p := Port{Proto: proto, Port: int32(port), Address: local[:idx]}
	rest := strings.Join(f[off+1:], " ")
	if i := strings.Index(rest, "pid="); i >= 0 {
		after := rest[i+4:]
		if j := strings.IndexByte(after, ','); j >= 0 {
			after = after[:j]
		}
		p.PID, _ = strconv.ParseInt(strings.TrimSpace(after), 10, 64)
	}
	if i := strings.Index(rest, `(("`); i >= 0 {
		after := rest[i+3:]
		if j := strings.IndexByte(after, '"'); j >= 0 {
			p.Process = after[:j]
		}
	}
	return p, true
}

// ReadProcFile is the small /proc reader the backend shares (test seam:
// backend injects its own).
func ReadProcFile(p string) (string, error) {
	raw, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// CmdlineToString: /proc/pid/cmdline NULs → spaces, trimmed.
func CmdlineToString(raw string) string {
	return strings.TrimRight(strings.ReplaceAll(raw, "\x00", " "), " ")
}
