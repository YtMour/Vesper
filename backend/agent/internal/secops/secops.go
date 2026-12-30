// Package secops is the M2.3 security engine (batch 3): sshd_config
// parsing (with sshd_config.d includes), sshd validate/reload/restart,
// fail2ban jail status and ban/unban. Root-only.
//
// Pure parts (unit-tested): sshd_config line parsing, effective merge,
// fail2ban jail-list and jail-status parsing, jail/IP validation.
package secops

import (
	"fmt"
	"net"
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

// ValidSshdAction: reload / restart.
func ValidSshdAction(s string) error {
	switch s {
	case "reload", "restart":
		return nil
	}
	return fmt.Errorf("动作 %q 不是 reload/restart 之一", s)
}
