// Package secops is the M2.3 security engine (batch 3): sshd_config
// parsing (with sshd_config.d includes), sshd validate/reload/restart,
// fail2ban jail status and ban/unban. Root-only.
//
// Pure parts (unit-tested): sshd_config line parsing, effective merge,
// fail2ban jail-list and jail-status parsing, jail/IP validation.
package secops

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// SshdDirective is one parsed sshd_config line.
type SshdDirective struct {
	Key   string
	Value string
	File  string
}

// ParseSSHDConfig parses one sshd_config-style file. Lines are
// "key value..." separated by whitespace; '#' starts a comment.
func ParseSSHDConfig(text, file string) []SshdDirective {
	var out []SshdDirective
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if idx := strings.Index(line, " #"); idx > 0 {
			line = strings.TrimSpace(line[:idx])
		}
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		out = append(out, SshdDirective{
			Key:   strings.ToLower(f[0]),
			Value: strings.Join(f[1:], " "),
			File:  file,
		})
	}
	return out
}

// EffectiveSSHD merges directives last-wins.
func EffectiveSSHD(dirs []SshdDirective) map[string]string {
	out := map[string]string{}
	for _, d := range dirs {
		out[d.Key] = d.Value
	}
	return out
}

// ParseF2BJailList parses "fail2ban-client status" jail list lines:
//
//	Jail list:	sshd, [ssh-ddos], nginx[sshd]
func ParseF2BJailList(text string) []string {
	for _, line := range strings.Split(text, "\n") {
		if !strings.Contains(line, "Jail list:") {
			continue
		}
		_, rest, _ := strings.Cut(line, "Jail list:")
		rest = strings.TrimSpace(rest)
		if rest == "" {
			return nil
		}
		var out []string
		for _, part := range strings.Split(rest, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			part = strings.Trim(part, "[] ")
			if idx := strings.Index(part, "["); idx > 0 {
				part = part[:idx]
			}
			if part != "" {
				out = append(out, part)
			}
		}
		return out
	}
	return nil
}

// F2BJailStatus is the parsed output of "fail2ban-client status <jail>".
type F2BJailStatus struct {
	CurrentlyFailed string
	TotalFailed     string
	CurrentlyBanned string
	TotalBanned     string
	BannedIPs       []string
}

// ParseF2BJailStatus parses the counter/ban lines.
func ParseF2BJailStatus(text string) F2BJailStatus {
	var st F2BJailStatus
	for _, line := range strings.Split(text, "\n") {
		clean := strings.TrimLeft(strings.TrimSpace(line), "|-` ")
		key, v, ok := strings.Cut(clean, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		v = strings.TrimSpace(v)
		v = strings.TrimSuffix(v, " IPs")
		switch key {
		case "Currently failed":
			st.CurrentlyFailed = v
		case "Total failed":
			st.TotalFailed = v
		case "Currently banned":
			st.CurrentlyBanned = v
		case "Total banned":
			st.TotalBanned = v
		case "Banned IP list":
			for _, ip := range strings.Fields(v) {
				if net.ParseIP(ip) != nil {
					st.BannedIPs = append(st.BannedIPs, ip)
				}
			}
		}
	}
	return st
}

// ValidJailName: fail2ban jail names are [A-Za-z0-9_-].
func ValidJailName(s string) error {
	if s == "" || len(s) > 64 {
		return fmt.Errorf("jail 名无效")
	}
	for _, r := range s {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-'
		if !ok {
			return fmt.Errorf("jail 名 %q 含非法字符", s)
		}
	}
	return nil
}

// ValidAction: ban / unban.
func ValidAction(s string) error {
	switch s {
	case "ban", "unban":
		return nil
	}
	return fmt.Errorf("动作 %q 不是 ban/unban 之一", s)
}

// SshdSet writes one directive into /etc/ssh/sshd_config.d/50-vesper.conf
// (the panel's own drop-in — the distro file stays untouched). Value
// "" removes the directive from the drop-in.
func (b *SysBackend) SshdSet(ctx context.Context, key, value string) (string, error) {
	key = strings.ToLower(strings.TrimSpace(key))
	if key == "" || len(key) > 64 {
		return "", &CodeError{Code: CodeValidation, Msg: "指令名无效"}
	}
	for _, r := range key {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_'
		if !ok {
			return "", &CodeError{Code: CodeValidation, Msg: "指令名 " + key + " 含非法字符"}
		}
	}
	value = strings.TrimSpace(value)
	if len(value) > 4096 {
		return "", &CodeError{Code: CodeValidation, Msg: "值过长"}
	}
	for _, r := range value {
		if r < 0x20 {
			return "", &CodeError{Code: CodeValidation, Msg: "值含控制字符"}
		}
	}
	// read current drop-in, replace or append the line
	path := "/etc/ssh/sshd_config.d/50-vesper.conf"
	var lines []string
	if raw, err := os.ReadFile(path); err == nil {
		for _, line := range strings.Split(strings.TrimRight(string(raw), "\n"), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				lines = append(lines, line)
				continue
			}
			f := strings.Fields(trimmed)
			if len(f) > 0 && strings.ToLower(f[0]) == key {
				continue // drop the old declaration
			}
			lines = append(lines, line)
		}
	}
	if value != "" {
		lines = append(lines, key+" "+value)
	}
	// strip trailing empties, write back
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	content := strings.Join(lines, "\n") + "\n"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", &CodeError{Code: CodeSec, Msg: err.Error()}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return "", &CodeError{Code: CodeSec, Msg: err.Error()}
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", &CodeError{Code: CodeSec, Msg: err.Error()}
	}
	return path, nil
}

// SshdSetRemove drops every declaration of key from the drop-in.
func (b *SysBackend) SshdSetRemove(ctx context.Context, key string) (string, error) {
	return b.SshdSet(ctx, key, "")
}

// ValidSshdAction: reload / restart.
func ValidSshdAction(s string) error {
	switch s {
	case "reload", "restart":
		return nil
	}
	return fmt.Errorf("动作 %q 不是 reload/restart 之一", s)
}

// ---- certbot (cert.list / cert.issue) ----------------------------------------------

// CertInfo is one certificate.
type CertInfo struct {
	Domain   string
	SANs     []string
	CertPath string
	KeyPath  string
	Expiry   string // RFC3339 notAfter
	Status   string // VALID / EXPIRED / INVALID
}

// ParseCertbotCertificates parses "certbot certificates" output:
//
//  - - - - - - - - - - - - - - - - - - - - - - - - - - -
//    Found the following certificates:
//    Certificate Name: example.com
//      Key Type: rsa
//      Domain: example.com
//      Subject Sans: www.example.com
//      Serial Number: ...
//      Paths: /etc/letsencrypt/live/example.com/cert.pem
//      Expiry Date: 2026-03-30 12:00:00+00:00 (VALID: 89 days)
//      Certificate Path: /etc/letsencrypt/live/example.com/fullchain.pem
//      Private Key Path: /etc/letsencrypt/live/example.com/privkey.pem
func ParseCertbotCertificates(text string) []CertInfo {
	var out []CertInfo
	var cur *CertInfo
	flush := func() {
		if cur != nil {
			out = append(out, *cur)
			cur = nil
		}
	}
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(trimmed, "Certificate Name: "); ok {
			flush()
			cur = &CertInfo{Domain: strings.TrimSpace(v)}
			continue
		}
		if cur == nil {
			continue
		}
		if v, ok := strings.CutPrefix(trimmed, "Subject Sans: "); ok {
			for _, s := range strings.Split(strings.TrimSpace(v), ",") {
				if s = strings.TrimSpace(s); s != "" {
					cur.SANs = append(cur.SANs, s)
				}
			}
		} else if v, ok := strings.CutPrefix(trimmed, "Certificate Path: "); ok {
			cur.CertPath = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(trimmed, "Private Key Path: "); ok {
			cur.KeyPath = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(trimmed, "Expiry Date: "); ok {
			// "2026-03-30 12:00:00+00:00 (VALID: 89 days)" or "(EXPIRED)"
			rest := strings.TrimSpace(v)
			datePart := rest
			status := ""
			if idx := strings.Index(rest, " ("); idx > 0 {
				datePart = rest[:idx]
				status = strings.Trim(rest[idx+1:], " ()")
			}
			cur.Expiry = datePart
			if strings.HasPrefix(status, "VALID") {
				cur.Status = "VALID"
			} else if strings.HasPrefix(status, "EXPIRED") {
				cur.Status = "EXPIRED"
			} else {
				cur.Status = "INVALID"
			}
		}
	}
	flush()
	return out
}
