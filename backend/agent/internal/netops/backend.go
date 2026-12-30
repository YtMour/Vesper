package netops

// backend.go — the exec half: /etc/netplan/*.yaml read + netplan apply.
// Rootd runs it.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"time"
)

// Backend is the surface register_networkops.go drives.
type Backend interface {
	Read() (ReadResult, error)
	Apply(ctx context.Context, force bool) (string, error)
}

// ReadResult is net.read's payload.
type ReadResult struct {
	Files      []NetplanFile
	Interfaces []NetIface
}

// NetplanFile is one raw config file.
type NetplanFile struct {
	Path    string
	Content string
}

// SysBackend is the production Backend.
type SysBackend struct {
	Dir string // default /etc/netplan
}

func NewSysBackend() *SysBackend { return &SysBackend{Dir: "/etc/netplan"} }

func (b *SysBackend) Read() (ReadResult, error) {
	var res ReadResult
	matches, err := filepath.Glob(filepath.Join(b.Dir, "*.yaml"))
	if err != nil {
		return res, nil
	}
	if len(matches) == 0 {
		matches, _ = filepath.Glob(filepath.Join(b.Dir, "*.yml"))
	}
	sort.Strings(matches)
	for _, f := range matches {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		res.Files = append(res.Files, NetplanFile{Path: f, Content: string(raw)})
		cfg := ParseNetplan(string(raw))
		res.Interfaces = append(res.Interfaces, cfg.Interfaces...)
	}
	return res, nil
}

func (b *SysBackend) Apply(ctx context.Context, force bool) (string, error) {
	if !force {
		return "", &CodeError{Code: CodeGuard, Msg: "netplan apply 会瞬断网络——带 force 确认"}
	}
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "netplan", "apply").CombinedOutput()
	text := trim(string(out))
	if err != nil {
		return "", &CodeError{Code: CodeNet, Msg: "netplan apply: " + trim(err.Error()) + " " + text}
	}
	return text, nil
}

func trim(s string) string {
	if len(s) > 4096 {
		s = s[len(s)-4096:]
	}
	out := []rune(s)
	for len(out) > 0 && (out[len(out)-1] == '\n' || out[len(out)-1] == ' ' || out[len(out)-1] == '\t') {
		out = out[:len(out)-1]
	}
	return string(out)
}

const (
	CodeNet        = "net_error"
	CodeValidation = "validation_failed"
	CodeGuard      = "guard"
)

// CodeError is a typed netops error (rootd unwraps VesperErrorCode).
type CodeError struct {
	Code string
	Msg  string
}

func (e *CodeError) Error() string           { return e.Msg }
func (e *CodeError) Unwrap() error           { return nil }
func (e *CodeError) VesperErrorCode() string { return e.Code }
