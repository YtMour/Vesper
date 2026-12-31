package hostops

// backend.go — the exec half: hostnamectl, timedatectl, apt source
// files. Rootd runs it.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Backend is the surface register_hostops.go drives.
type Backend interface {
	Info() (InfoResult, error)
	Set(ctx context.Context, hostname, timezone string) (string, string, error)
	Sources() (SourcesResult, error)
	WriteSource(name, content string) (string, error)
}

// InfoResult is host.info's payload.
type InfoResult struct {
	Hostname       string
	MachineID      string
	BootID         string
	Virtualization string
	Timezone       string
	ClockSync      bool
	UptimeSec      int64
}

// SourcesResult is apt.sources' payload.
type SourcesResult struct {
	Files        []SourceFile
	SourcesList  string
}

// SourceFile is one file under sources.list.d.
type SourceFile struct {
	Name    string
	Content string
}

// SysBackend is the production Backend.
type SysBackend struct {
	SourcesDir string // default /etc/apt/sources.list.d
	SourcesList string // default /etc/apt/sources.list
}

func NewSysBackend() *SysBackend {
	return &SysBackend{
		SourcesDir:  "/etc/apt/sources.list.d",
		SourcesList: "/etc/apt/sources.list",
	}
}

// ---- info / set -----------------------------------------------------------------

func (b *SysBackend) Info() (InfoResult, error) {
	var res InfoResult
	if out, err := exec.Command("hostnamectl").CombinedOutput(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			k, v, ok := cutColon(line)
			if !ok {
				continue
			}
			switch k {
			case "Static hostname":
				res.Hostname = v
			case "Machine ID":
				res.MachineID = v
			case "Boot ID":
				res.BootID = v
			case "Virtualization":
				res.Virtualization = v
			}
		}
	}
	if out, err := exec.Command("timedatectl").CombinedOutput(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			k, v, ok := cutColon(line)
			if !ok {
				continue
			}
			switch k {
			case "Time zone":
				res.Timezone = strings.Fields(v)[0]
			case "System clock synchronized":
				res.ClockSync = v == "yes"
			}
		}
	}
	if raw, err := os.ReadFile("/proc/uptime"); err == nil {
		f := strings.Fields(string(raw))
		if len(f) > 0 {
			var sec float64
			fmt.Sscanf(f[0], "%f", &sec)
			res.UptimeSec = int64(sec)
		}
	}
	return res, nil
}

func cutColon(line string) (string, string, bool) {
	k, v, ok := strings.Cut(line, ":")
	if !ok {
		return "", "", false
	}
	return strings.TrimSpace(k), strings.TrimSpace(v), true
}

func (b *SysBackend) Set(ctx context.Context, hostname, timezone string) (string, string, error) {
	if hostname != "" {
		if err := ValidHostname(hostname); err != nil {
			return "", "", &CodeError{Code: CodeValidation, Msg: err.Error()}
		}
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		out, err := exec.CommandContext(ctx, "hostnamectl", "hostname", hostname).CombinedOutput()
		cancel()
		if err != nil {
			return "", "", &CodeError{Code: CodeHost, Msg: "hostnamectl: " + trim(string(out))}
		}
	}
	if timezone != "" {
		if err := ValidTimezone(timezone); err != nil {
			return "", "", &CodeError{Code: CodeValidation, Msg: err.Error()}
		}
		// the shape check passed; timedatectl is the authority
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		out, err := exec.CommandContext(ctx, "timedatectl", "set-timezone", timezone).CombinedOutput()
		cancel()
		if err != nil {
			return "", "", &CodeError{Code: CodeHost, Msg: "timedatectl: " + trim(string(out))}
		}
	}
	return hostname, timezone, nil
}

// ---- apt sources --------------------------------------------------------------------

func (b *SysBackend) Sources() (SourcesResult, error) {
	var res SourcesResult
	matches, _ := filepath.Glob(filepath.Join(b.SourcesDir, "*"))
	sort.Strings(matches)
	for _, f := range matches {
		fi, err := os.Stat(f)
		if err != nil || fi.IsDir() {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		res.Files = append(res.Files, SourceFile{Name: filepath.Base(f), Content: string(raw)})
	}
	if raw, err := os.ReadFile(b.SourcesList); err == nil {
		res.SourcesList = string(raw)
	}
	return res, nil
}

func (b *SysBackend) WriteSource(name, content string) (string, error) {
	if name == "" {
		// sources.list
		if err := ValidSourceContent(content); err != nil {
			return "", &CodeError{Code: CodeValidation, Msg: err.Error()}
		}
		tmp := b.SourcesList + ".tmp"
		if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
			return "", &CodeError{Code: CodeHost, Msg: err.Error()}
		}
		if err := os.Rename(tmp, b.SourcesList); err != nil {
			return "", &CodeError{Code: CodeHost, Msg: err.Error()}
		}
		return b.SourcesList, nil
	}
	if err := ValidSourceName(name); err != nil {
		return "", &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if err := ValidSourceContent(content); err != nil {
		return "", &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	path := filepath.Join(b.SourcesDir, name)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return "", &CodeError{Code: CodeHost, Msg: err.Error()}
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", &CodeError{Code: CodeHost, Msg: err.Error()}
	}
	return path, nil
}

func trim(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 512 {
		s = s[len(s)-512:]
	}
	return s
}

const (
	CodeHost       = "host_error"
	CodeValidation = "validation_failed"
)

// CodeError is a typed hostops error (rootd unwraps VesperErrorCode).
type CodeError struct {
	Code string
	Msg  string
}

func (e *CodeError) Error() string           { return e.Msg }
func (e *CodeError) Unwrap() error           { return nil }
func (e *CodeError) VesperErrorCode() string { return e.Code }
