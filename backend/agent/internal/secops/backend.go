package secops

// backend.go — the exec half: sshd_config + includes, sshd -t, reload/
// restart, fail2ban-client status and ban/unban. Rootd runs it.

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Backend is the surface register_securityops.go drives.
type Backend interface {
	SshdConfig() (SshdConfigResult, error)
	SshdValidate() (bool, string, error)
	SshdAction(ctx context.Context, action string, force bool) (string, error)
	F2BStatus() (F2BStatusResult, error)
	F2BAction(ctx context.Context, jail, action, ip string) (string, error)
	Certs() (bool, []CertInfo, error)
	CertIssue(ctx context.Context, domain, email, staging string) (string, string, string, error)
	SshdSet(ctx context.Context, key, value string) (string, error)
	F2BInstall(ctx context.Context, force bool) (bool, string, error)
}

// SshdConfigResult is sshd.config's payload.
type SshdConfigResult struct {
	Directives []SshdDirective
	Effective  map[string]string
	Path       string
}

// F2BJail is one jail row.
type F2BJail struct {
	Name            string
	CurrentlyFailed string
	TotalFailed     string
	CurrentlyBanned string
	TotalBanned     string
	BannedIPs       []string
}

// F2BStatusResult is fail2ban.status's payload.
type F2BStatusResult struct {
	Installed bool
	Running   bool
	Version   string
	Jails     []F2BJail
}

// SysBackend is the production Backend.
type SysBackend struct {
	ConfigPath string // default /etc/ssh/sshd_config
}

func NewSysBackend() *SysBackend {
	return &SysBackend{ConfigPath: "/etc/ssh/sshd_config"}
}

// ---- sshd -------------------------------------------------------------------

func (b *SysBackend) SshdConfig() (SshdConfigResult, error) {
	res := SshdConfigResult{Path: b.ConfigPath}
	raw, err := os.ReadFile(b.ConfigPath)
	if err != nil {
		return res, &CodeError{Code: CodeSec, Msg: "读不到 " + b.ConfigPath}
	}
	res.Directives = append(res.Directives, ParseSSHDConfig(string(raw), b.ConfigPath)...)
	// includes: /etc/ssh/sshd_config.d/*.conf (sorted), plus any Include
	// glob found in the main file (absolute paths only).
	globs := []string{filepath.Join(filepath.Dir(b.ConfigPath), "sshd_config.d", "*.conf")}
	for _, d := range res.Directives {
		if d.Key == "include" {
			globs = append(globs, d.Value)
		}
	}
	var files []string
	seen := map[string]bool{b.ConfigPath: true}
	for _, g := range globs {
		m, err := filepath.Glob(g)
		if err != nil {
			continue
		}
		sort.Strings(m)
		for _, f := range m {
			if seen[f] {
				continue
			}
			seen[f] = true
			files = append(files, f)
		}
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		res.Directives = append(res.Directives, ParseSSHDConfig(string(raw), f)...)
	}
	res.Effective = EffectiveSSHD(res.Directives)
	return res, nil
}

func (b *SysBackend) SshdValidate() (bool, string, error) {
	out, err := exec.Command("sshd", "-t").CombinedOutput()
	text := strings.TrimSpace(string(out))
	return err == nil, text, nil
}

// sshdUnit tries "ssh" then "sshd" (Debian vs RHEL unit names).
func sshdUnit() string {
	for _, u := range []string{"ssh", "sshd"} {
		out, err := exec.Command("systemctl", "cat", u).CombinedOutput()
		if err == nil && len(out) > 0 {
			return u
		}
	}
	return "ssh"
}

func (b *SysBackend) SshdAction(ctx context.Context, action string, force bool) (string, error) {
	if err := ValidSshdAction(action); err != nil {
		return "", &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if action == "restart" && !force {
		return "", &CodeError{Code: CodeGuard, Msg: "restart 会断开 SSH 会话——带 force 确认"}
	}
	unit := sshdUnit()
	args := []string{action, unit}
	if action == "restart" {
		// validate first: a broken config + restart = locked out
		if ok, out, _ := b.SshdValidate(); !ok {
			return "", &CodeError{Code: CodeGuard, Msg: "sshd -t 不通过，先修配置：" + out}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemctl", args...)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return "", &CodeError{Code: CodeSec, Msg: fmt.Sprintf("systemctl %s: %v %s", action, err, text)}
	}
	return text, nil
}

// ---- fail2ban -------------------------------------------------------------------

func (b *SysBackend) F2BStatus() (F2BStatusResult, error) {
	var res F2BStatusResult
	_, err := exec.LookPath("fail2ban-client")
	if err != nil {
		return res, nil // not installed — honest absent row
	}
	res.Installed = true
	if out, err := exec.Command("fail2ban-client", "--version").Output(); err == nil {
		res.Version = strings.TrimSpace(string(out))
	}
	out, err := exec.Command("fail2ban-client", "status").CombinedOutput()
	if err != nil {
		return res, nil // installed but server not running
	}
	res.Running = true
	for _, name := range ParseF2BJailList(string(out)) {
		jail := F2BJail{Name: name}
		jo, jerr := exec.Command("fail2ban-client", "status", name).CombinedOutput()
		if jerr == nil {
			st := ParseF2BJailStatus(string(jo))
			jail.CurrentlyFailed = st.CurrentlyFailed
			jail.TotalFailed = st.TotalFailed
			jail.CurrentlyBanned = st.CurrentlyBanned
			jail.TotalBanned = st.TotalBanned
			jail.BannedIPs = st.BannedIPs
		}
		res.Jails = append(res.Jails, jail)
	}
	return res, nil
}

func (b *SysBackend) F2BAction(ctx context.Context, jail, action, ip string) (string, error) {
	if err := ValidJailName(jail); err != nil {
		return "", &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if err := ValidAction(action); err != nil {
		return "", &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if net.ParseIP(ip) == nil {
		return "", &CodeError{Code: CodeValidation, Msg: "IP 无效：" + ip}
	}
	sub := "unbanip"
	if action == "ban" {
		sub = "banip"
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "fail2ban-client", "set", jail, sub, ip)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return "", &CodeError{Code: CodeSec, Msg: fmt.Sprintf("fail2ban-client: %v %s", err, text)}
	}
	return text, nil
}

// ---- typed errors -----------------------------------------------------------------

const (
	CodeSec        = "sec_error"
	CodeValidation = "validation_failed"
	CodeGuard      = "guard"
)

// CodeError is a typed secops error (rootd unwraps VesperErrorCode).
type CodeError struct {
	Code string
	Msg  string
}

func (e *CodeError) Error() string           { return e.Msg }
func (e *CodeError) Unwrap() error           { return nil }
func (e *CodeError) VesperErrorCode() string { return e.Code }
// ---- fail2ban install (M2.6) ---------------------------------------------------------------

const f2bJailLocal = `[DEFAULT]
bantime  = 1h
findtime = 10m
maxretry = 5
backend  = systemd

[sshd]
enabled = true
`

// F2BInstall apt-installs fail2ban when missing, writes the default
// jail.local and enables the service. Idempotent.
func (b *SysBackend) F2BInstall(ctx context.Context, force bool) (bool, string, error) {
	_, lookErr := exec.LookPath("fail2ban-client")
	installed := lookErr == nil
	if installed && !force {
		// still write the jail file + enable (idempotent path)
	}
	if !installed {
		ctx, cancel := context.WithTimeout(ctx, 300*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "apt-get", "install", "-y", "fail2ban")
		out, err := cmd.CombinedOutput()
		text := strings.TrimSpace(string(out))
		if len(text) > 2048 {
			text = text[len(text)-2048:]
		}
		if err != nil {
			return false, text, &CodeError{Code: CodeSec, Msg: "apt-get: " + err.Error() + "\n" + text}
		}
	}
	// jail.local
	jailPath := "/etc/fail2ban/jail.local"
	if _, err := os.Stat(jailPath); err != nil {
		if err := os.MkdirAll(filepath.Dir(jailPath), 0o755); err != nil {
			return installed, "", &CodeError{Code: CodeSec, Msg: err.Error()}
		}
		tmp := jailPath + ".tmp"
		if err := os.WriteFile(tmp, []byte(f2bJailLocal), 0o644); err != nil {
			return installed, "", &CodeError{Code: CodeSec, Msg: err.Error()}
		}
		if err := os.Rename(tmp, jailPath); err != nil {
			return installed, "", &CodeError{Code: CodeSec, Msg: err.Error()}
		}
	}
	// enable + start
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "enable", "--now", "fail2ban").CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return installed, text, &CodeError{Code: CodeSec, Msg: "systemctl: " + err.Error() + " " + text}
	}
	return installed, text, nil
}

// ---- certbot ---------------------------------------------------------------------------

// Certs lists the certificates certbot knows about.
func (b *SysBackend) Certs() (bool, []CertInfo, error) {
	var installed bool
	if _, err := exec.LookPath("certbot"); err == nil {
		installed = true
	}
	if !installed {
		return false, nil, nil
	}
	out, err := exec.Command("certbot", "certificates").CombinedOutput()
	if err != nil && len(out) == 0 {
		return true, nil, &CodeError{Code: CodeSec, Msg: "certbot certificates: " + err.Error()}
	}
	return true, ParseCertbotCertificates(string(out)), nil
}

// CertIssue runs certbot certonly --webroot (the panel's own nginx
// serves /.well-known/acme-challenge from the vhost root — the vhost
// template needs the challenge location; webroot avoids the nginx
// plugin dependency).
func (b *SysBackend) CertIssue(ctx context.Context, domain, email, staging string) (string, string, string, error) {
	if err := ValidDomainName(domain); err != nil {
		return "", "", "", &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	args := []string{"certonly", "--webroot", "-d", domain,
		"--webroot-path", "/var/www/certbot",
		"--config-dir", "/etc/letsencrypt", "--work-dir", "/var/lib/vesper/certbot/work",
		"--logs-dir", "/var/log/letsencrypt"}
	if email != "" {
		args = append(args, "--non-interactive", "--agree-tos", "-m", email)
	} else {
		args = append(args, "--non-interactive", "--agree-tos", "--register-unsafely-without-email")
	}
	if staging != "" && staging != "false" {
		args = append(args, "--test-cert")
	}
	ctx, cancel := context.WithTimeout(ctx, 300*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "certbot", args...)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if len(text) > 4096 {
		text = text[len(text)-4096:]
	}
	if err != nil {
		return domain, "", "", &CodeError{Code: CodeSec, Msg: "certbot: " + err.Error() + "\n" + text}
	}
	certPath := "/etc/letsencrypt/live/" + domain + "/fullchain.pem"
	keyPath := "/etc/letsencrypt/live/" + domain + "/privkey.pem"
	return domain, certPath, keyPath, nil
}

// ValidDomainName reuses the site family's domain rule (the cert family
// validates the same shape).
func ValidDomainName(s string) error {
	if s == "" || len(s) > 253 {
		return fmt.Errorf("域名无效")
	}
	if strings.ContainsAny(s, " /\t\\\n") || strings.HasPrefix(s, ".") || strings.HasSuffix(s, ".") {
		return fmt.Errorf("域名 %q 含非法字符", s)
	}
	for _, label := range strings.Split(s, ".") {
		if label == "" || len(label) > 63 {
			return fmt.Errorf("域名 %q 的标签无效", s)
		}
		for _, r := range label {
			ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-'
			if !ok {
				return fmt.Errorf("域名 %q 含非法字符", s)
			}
		}
	}
	if !strings.Contains(s, ".") {
		return fmt.Errorf("域名 %q 至少一个点", s)
	}
	return nil
}
