package netops

// backend.go — the exec half: /etc/netplan/*.yaml read + netplan apply.
// Rootd runs it.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Backend is the surface register_networkops.go drives.
type Backend interface {
	Read() (ReadResult, error)
	Apply(ctx context.Context, force bool) (string, error)
	Set(file string, cfg NetIfaceConfig) (string, error)
	Diff(file string, cfg NetIfaceConfig) (string, string, error)
}

// NetIfaceConfig is one interface's desired state.
type NetIfaceConfig struct {
	Name        string
	Addresses   []string
	Nameservers []string
	Gateway4    string
	Gateway6    string
	DHCP4       bool
	DHCP6       bool
	MTU         string
	MatchMAC    string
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

// ---- set / diff (M2.5) -------------------------------------------------------------------

// RenderNetplan renders the whole file for one interface (declarative:
// the file holds exactly this interface).
func RenderNetplan(cfg NetIfaceConfig) string {
	var b strings.Builder
	b.WriteString("network:\n  version: 2\n  ethernets:\n    ")
	b.WriteString(cfg.Name)
	b.WriteString(":\n")
	if cfg.MatchMAC != "" {
		b.WriteString("      match:\n        macaddress: \"" + cfg.MatchMAC + "\"\n")
	}
	if cfg.DHCP4 || cfg.DHCP6 {
		b.WriteString("      dhcp4: " + boolStr(cfg.DHCP4) + "\n")
		b.WriteString("      dhcp6: " + boolStr(cfg.DHCP6) + "\n")
	} else {
		if len(cfg.Addresses) > 0 {
			b.WriteString("      addresses:\n")
			for _, a := range cfg.Addresses {
				b.WriteString("      - \"" + a + "\"\n")
			}
		}
		if len(cfg.Nameservers) > 0 {
			b.WriteString("      nameservers:\n        addresses:\n")
			for _, ns := range cfg.Nameservers {
				b.WriteString("        - " + ns + "\n")
			}
		}
		if cfg.Gateway4 != "" {
			b.WriteString("      gateway4: " + cfg.Gateway4 + "\n")
		}
		if cfg.Gateway6 != "" {
			b.WriteString("      gateway6: " + cfg.Gateway6 + "\n")
		}
	}
	if cfg.MTU != "" {
		b.WriteString("      mtu: " + cfg.MTU + "\n")
	}
	return b.String()
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func (b *SysBackend) Set(file string, cfg NetIfaceConfig) (string, error) {
	if cfg.Name == "" {
		return "", &CodeError{Code: CodeValidation, Msg: "接口名为空"}
	}
	content := RenderNetplan(cfg)
	path := filepath.Join(b.Dir, file)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return "", &CodeError{Code: CodeNet, Msg: err.Error()}
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", &CodeError{Code: CodeNet, Msg: err.Error()}
	}
	return content, nil
}

func (b *SysBackend) Diff(file string, cfg NetIfaceConfig) (string, string, error) {
	path := filepath.Join(b.Dir, file)
	current, err := os.ReadFile(path)
	if err != nil {
		current = []byte("")
	}
	return string(current), RenderNetplan(cfg), nil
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
