package siteops

// backend.go — the exec half: sites-available/sites-enabled management
// with nginx -t + reload and rollback on failure. Rootd runs it; the
// unit carries a ReadWritePaths drop-in for the two site dirs (the
// config tree is read-only under ProtectSystem=strict).

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/vesper/vesper/backend/agent/internal/nginxops"
)

// Backend is the surface register_siteops.go drives.
type Backend interface {
	Create(ctx context.Context, domain, root, port, template string) (SiteInfo, error)
	Remove(ctx context.Context, domain string) (SiteInfo, error)
	Read(ctx context.Context, domain string) (string, error)
	SSL(ctx context.Context, domain, certFile, keyFile string) (SiteInfo, error)
	SSLOff(ctx context.Context, domain string) (SiteInfo, error)
	Update(ctx context.Context, domain, content string) (SiteInfo, error)
	Logs(ctx context.Context, domain string, lines int32) (string, string, error)
	RecycleList() ([]RecycleEntry, error)
	RecyclePurge(name string) (int64, error)
	Proxy(ctx context.Context, domain, upstream string) (SiteInfo, error)
	Domains(ctx context.Context, domain string, names []string) ([]string, error)
	Certbot(ctx context.Context, domain, email, staging string) (string, string, string, error)
}

// RecycleEntry is one recycle-bin entry.
type RecycleEntry struct {
	Name    string
	Domain  string
	Created string // RFC3339
}

// SiteInfo is create/remove's payload.
type SiteInfo struct {
	Domain string
	File   string
	Root   string
	Listen string
}

// SiteBackend is the production Backend.
type SiteBackend struct {
	AvailableDir string
	EnabledDir   string
}

func NewSiteBackend() *SiteBackend {
	return &SiteBackend{
		AvailableDir: "/etc/nginx/sites-available",
		EnabledDir:   "/etc/nginx/sites-enabled",
	}
}

func (b *SiteBackend) available(domain string) string {
	return filepath.Join(b.AvailableDir, domain)
}

func (b *SiteBackend) enabled(domain string) string {
	return filepath.Join(b.EnabledDir, domain)
}

// ---- create --------------------------------------------------------------------

func (b *SiteBackend) Create(ctx context.Context, domain, root, port, template string) (SiteInfo, error) {
	if err := ValidDomain(domain); err != nil {
		return SiteInfo{}, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	switch template {
	case "", "static", "php", "node":
	default:
		return SiteInfo{}, &CodeError{Code: CodeValidation, Msg: "未知模板：" + template}
	}
	if port == "" {
		port = "80"
	}
	if err := ValidPort(port); err != nil {
		return SiteInfo{}, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if root == "" {
		root = DefaultRoot(domain)
	}
	if err := ValidRoot(root); err != nil {
		return SiteInfo{}, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	avail := b.available(domain)
	if _, err := os.Stat(avail); err == nil {
		return SiteInfo{}, &CodeError{Code: CodeGuard, Msg: "站点 " + domain + " 已存在"}
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return SiteInfo{}, &CodeError{Code: CodeSite, Msg: "建 root 目录：" + err.Error()}
	}
	if template != "node" {
		// php sites serve index.php (the fpm socket handles the rest); node
		// sites are pure proxies — no landing page to seed.
		index := filepath.Join(root, "index.html")
		if _, err := os.Stat(index); err != nil {
			_ = os.WriteFile(index, []byte("<!doctype html>\n<title>"+domain+"</title>\n<h1>"+domain+"</h1>\n"), 0o644)
		}
	}
	content := RenderVhost(domain, root, port, template)
	if err := os.WriteFile(avail, []byte(content), 0o644); err != nil {
		return SiteInfo{}, &CodeError{Code: CodeSite, Msg: err.Error()}
	}
	// relative symlink, Debian style: ../sites-available/<domain>
	_ = os.Remove(b.enabled(domain))
	if err := os.Symlink(filepath.Join("..", "sites-available", domain), b.enabled(domain)); err != nil {
		_ = os.Remove(avail)
		return SiteInfo{}, &CodeError{Code: CodeSite, Msg: "symlink：" + err.Error()}
	}
	// validate + reload, with rollback
	if err := b.validateAndReload(); err != nil {
		_ = os.Remove(b.enabled(domain))
		_ = os.Remove(avail)
		return SiteInfo{}, &CodeError{Code: CodeSite, Msg: "回滚：" + err.Error()}
	}
	return SiteInfo{Domain: domain, File: avail, Root: root, Listen: port}, nil
}

// ---- remove ------------------------------------------------------------------------

func (b *SiteBackend) Remove(ctx context.Context, domain string) (SiteInfo, error) {
	if err := ValidDomain(domain); err != nil {
		return SiteInfo{}, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	avail := b.available(domain)
	raw, err := os.ReadFile(avail)
	if err != nil {
		return SiteInfo{}, &CodeError{Code: CodeNotFound, Msg: "站点 " + domain + " 不存在"}
	}
	_ = os.Remove(b.enabled(domain))
	_ = os.Remove(avail)
	if err := b.validateAndReload(); err != nil {
		// restore
		_ = os.WriteFile(avail, raw, 0o644)
		_ = os.Symlink(filepath.Join("..", "sites-available", domain), b.enabled(domain))
		return SiteInfo{}, &CodeError{Code: CodeSite, Msg: "已恢复：" + err.Error()}
	}
	// recycle: move the vhost file into the bin
	b.recycle(domain, raw)
	return SiteInfo{Domain: domain, File: avail}, nil
}

// recycleDir is the bin root.
func (b *SiteBackend) recycleDir() string {
	return "/var/lib/vesper/rootd/recycle"
}

// recycle moves a vhost file into the bin (best-effort; the delete already
// succeeded, a failed move just loses the copy).
func (b *SiteBackend) recycle(domain string, raw []byte) {
	dir := b.recycleDir()
	_ = os.MkdirAll(dir, 0o755)
	stamp := time.Now().UTC().Format("20060102-150405")
	name := domain + "-" + stamp
	_ = os.WriteFile(filepath.Join(dir, name), raw, 0o644)
}

// RecycleList enumerates the bin.
func (b *SiteBackend) RecycleList() ([]RecycleEntry, error) {
	dir := b.recycleDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil // no bin yet
	}
	var out []RecycleEntry
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		domain := e.Name()
		if idx := strings.LastIndex(domain, "-2"); idx > 0 {
			domain = domain[:idx]
		}
		out = append(out, RecycleEntry{
			Name: e.Name(), Domain: domain,
			Created: fi.ModTime().UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// RecyclePurge removes one entry or the whole bin; returns the file count.
func (b *SiteBackend) RecyclePurge(name string) (int64, error) {
	dir := b.recycleDir()
	if name == "" {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return 0, nil
		}
		var n int64
		for _, e := range entries {
			_ = os.Remove(filepath.Join(dir, e.Name()))
			n++
		}
		return n, nil
	}
	// one entry: validate the name shape (no slashes)
	if strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") {
		return 0, &CodeError{Code: CodeValidation, Msg: "回收站条目名无效"}
	}
	target := filepath.Join(dir, name)
	if _, err := os.Stat(target); err != nil {
		return 0, &CodeError{Code: CodeNotFound, Msg: "回收站条目不存在：" + name}
	}
	_ = os.Remove(target)
	return 1, nil
}

// ---- read ------------------------------------------------------------------------------

func (b *SiteBackend) Read(ctx context.Context, domain string) (string, error) {
	if err := ValidDomain(domain); err != nil {
		return "", &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	raw, err := os.ReadFile(b.available(domain))
	if err != nil {
		return "", &CodeError{Code: CodeNotFound, Msg: "站点 " + domain + " 不存在"}
	}
	return string(raw), nil
}

// ---- update -----------------------------------------------------------------------------

func (b *SiteBackend) Update(ctx context.Context, domain, content string) (SiteInfo, error) {
	if err := ValidDomain(domain); err != nil {
		return SiteInfo{}, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if err := ValidSiteContent(content); err != nil {
		return SiteInfo{}, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	avail := b.available(domain)
	raw, err := os.ReadFile(avail)
	if err != nil {
		return SiteInfo{}, &CodeError{Code: CodeNotFound, Msg: "站点 " + domain + " 不存在"}
	}
	if err := os.WriteFile(avail, []byte(content), 0o644); err != nil {
		return SiteInfo{}, &CodeError{Code: CodeSite, Msg: err.Error()}
	}
	if err := b.validateAndReload(); err != nil {
		_ = os.WriteFile(avail, raw, 0o644) // rollback
		return SiteInfo{}, &CodeError{Code: CodeSite, Msg: "已恢复：" + err.Error()}
	}
	return SiteInfo{Domain: domain, File: avail}, nil
}

// ---- logs ----------------------------------------------------------------------------------

func (b *SiteBackend) Logs(ctx context.Context, domain string, lines int32) (string, string, error) {
	if err := ValidDomain(domain); err != nil {
		return "", "", &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if lines <= 0 {
		lines = 200
	}
	if lines > 2000 {
		lines = 2000
	}
	raw, err := os.ReadFile(b.available(domain))
	if err != nil {
		return "", "", &CodeError{Code: CodeNotFound, Msg: "站点 " + domain + " 不存在"}
	}
	path := ParseAccessLog(string(raw))
	if path == "" {
		// http-level default from the main config, else the Debian default
		path = "/var/log/nginx/access.log"
		if main, err := os.ReadFile("/etc/nginx/nginx.conf"); err == nil {
			if p := ParseAccessLog(string(main)); p != "" {
				path = p
			}
		}
	}
	if _, err := os.Stat(path); err != nil {
		return "", path, &CodeError{Code: CodeNotFound, Msg: "日志文件不存在：" + path}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tail", "-n", fmt.Sprint(lines), path).CombinedOutput()
	if err != nil && len(out) == 0 {
		return "", path, &CodeError{Code: CodeSite, Msg: "tail: " + err.Error()}
	}
	text := string(out)
	if len(text) > MaxLogBytes {
		text = text[len(text)-MaxLogBytes:]
	}
	return text, path, nil
}

// ---- ssl -----------------------------------------------------------------------------

var rootRe = regexp.MustCompile(`(?m)^\s*root\s+([^;\s]+);`)

// parseRoot pulls the root directive out of an existing vhost file.
func parseRoot(content string) string {
	if m := rootRe.FindStringSubmatch(content); len(m) == 2 {
		return m[1]
	}
	return ""
}

func (b *SiteBackend) SSL(ctx context.Context, domain, certFile, keyFile string) (SiteInfo, error) {
	if err := ValidDomain(domain); err != nil {
		return SiteInfo{}, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	avail := b.available(domain)
	raw, err := os.ReadFile(avail)
	if err != nil {
		return SiteInfo{}, &CodeError{Code: CodeNotFound, Msg: "站点 " + domain + " 不存在"}
	}
	for _, p := range []string{certFile, keyFile} {
		if !strings.HasPrefix(p, "/") {
			return SiteInfo{}, &CodeError{Code: CodeValidation, Msg: "证书路径必须绝对：" + p}
		}
		if _, err := os.Stat(p); err != nil {
			return SiteInfo{}, &CodeError{Code: CodeNotFound, Msg: "证书文件不存在：" + p}
		}
	}
	root := parseRoot(string(raw))
	if root == "" {
		root = DefaultRoot(domain)
	}
	content := RenderVhostSSL(domain, root, certFile, keyFile)
	if err := os.WriteFile(avail, []byte(content), 0o644); err != nil {
		return SiteInfo{}, &CodeError{Code: CodeSite, Msg: err.Error()}
	}
	if err := b.validateAndReload(); err != nil {
		_ = os.WriteFile(avail, raw, 0o644) // rollback
		return SiteInfo{}, &CodeError{Code: CodeSite, Msg: "已恢复：" + err.Error()}
	}
	return SiteInfo{Domain: domain, File: avail, Root: root, Listen: "443"}, nil
}

func (b *SiteBackend) SSLOff(ctx context.Context, domain string) (SiteInfo, error) {
	if err := ValidDomain(domain); err != nil {
		return SiteInfo{}, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	avail := b.available(domain)
	raw, err := os.ReadFile(avail)
	if err != nil {
		return SiteInfo{}, &CodeError{Code: CodeNotFound, Msg: "站点 " + domain + " 不存在"}
	}
	root := parseRoot(string(raw))
	if root == "" {
		root = DefaultRoot(domain)
	}
	content := RenderVhost(domain, root, "80", "")
	if err := os.WriteFile(avail, []byte(content), 0o644); err != nil {
		return SiteInfo{}, &CodeError{Code: CodeSite, Msg: err.Error()}
	}
	if err := b.validateAndReload(); err != nil {
		_ = os.WriteFile(avail, raw, 0o644)
		return SiteInfo{}, &CodeError{Code: CodeSite, Msg: "已恢复：" + err.Error()}
	}
	return SiteInfo{Domain: domain, File: avail, Root: root, Listen: "80"}, nil
}

// ---- proxy / domains (M2.6) ---------------------------------------------------------------

func (b *SiteBackend) Proxy(ctx context.Context, domain, upstream string) (SiteInfo, error) {
	if err := ValidDomain(domain); err != nil {
		return SiteInfo{}, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if err := ValidUpstream(upstream); err != nil {
		return SiteInfo{}, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	avail := b.available(domain)
	raw, err := os.ReadFile(avail)
	if err != nil {
		return SiteInfo{}, &CodeError{Code: CodeNotFound, Msg: "站点 " + domain + " 不存在"}
	}
	content := RenderProxyVhost(domain, upstream)
	if err := os.WriteFile(avail, []byte(content), 0o644); err != nil {
		return SiteInfo{}, &CodeError{Code: CodeSite, Msg: err.Error()}
	}
	if err := b.validateAndReload(); err != nil {
		_ = os.WriteFile(avail, raw, 0o644)
		return SiteInfo{}, &CodeError{Code: CodeSite, Msg: "已恢复：" + err.Error()}
	}
	return SiteInfo{Domain: domain, File: avail}, nil
}

func (b *SiteBackend) Domains(ctx context.Context, domain string, names []string) ([]string, error) {
	if err := ValidDomain(domain); err != nil {
		return nil, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if len(names) == 0 {
		return nil, &CodeError{Code: CodeValidation, Msg: "域名列表为空"}
	}
	for _, n := range names {
		if err := ValidDomain(n); err != nil {
			return nil, &CodeError{Code: CodeValidation, Msg: err.Error()}
		}
	}
	avail := b.available(domain)
	raw, err := os.ReadFile(avail)
	if err != nil {
		return nil, &CodeError{Code: CodeNotFound, Msg: "站点 " + domain + " 不存在"}
	}
	content := string(raw)
	// rewrite the server_name line; insert after listen block if absent
	newLine := "    server_name " + strings.Join(names, " ") + ";"
	if strings.Contains(content, "server_name ") {
		out := make([]string, 0)
		done := false
		for _, line := range strings.Split(content, "\n") {
			trimmed := strings.TrimSpace(line)
			if !done && strings.HasPrefix(trimmed, "server_name ") {
				out = append(out, newLine)
				done = true
				continue
			}
			out = append(out, line)
		}
		content = strings.Join(out, "\n")
	} else {
		content = strings.Replace(content, "{\n", "{\n"+newLine+"\n", 1)
	}
	if err := os.WriteFile(avail, []byte(content), 0o644); err != nil {
		return nil, &CodeError{Code: CodeSite, Msg: err.Error()}
	}
	if err := b.validateAndReload(); err != nil {
		_ = os.WriteFile(avail, raw, 0o644)
		return nil, &CodeError{Code: CodeSite, Msg: "已恢复：" + err.Error()}
	}
	return names, nil
}

// ---- certbot loop (M2.7) ------------------------------------------------------------------

// Certbot issues a certificate for the site and rewrites the vhost into
// the SSL form. The vhost template serves the ACME challenge from
// /var/www/certbot, so --webroot works without the nginx plugin.
func (b *SiteBackend) Certbot(ctx context.Context, domain, email, staging string) (string, string, string, error) {
	if err := ValidDomain(domain); err != nil {
		return "", "", "", &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	avail := b.available(domain)
	if _, err := os.Stat(avail); err != nil {
		return "", "", "", &CodeError{Code: CodeNotFound, Msg: "站点 " + domain + " 不存在"}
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
	if staging != "" && staging != "false" && staging != "false" {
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
		return "", "", "", &CodeError{Code: CodeSite, Msg: "certbot: " + err.Error() + "\n" + text}
	}
	certPath := "/etc/letsencrypt/live/" + domain + "/fullchain.pem"
	keyPath := "/etc/letsencrypt/live/" + domain + "/privkey.pem"
	// rewrite the vhost into the SSL form
	raw, err := os.ReadFile(avail)
	if err != nil {
		return certPath, keyPath, avail, &CodeError{Code: CodeSite, Msg: "读 vhost：" + err.Error()}
	}
	root := parseRoot(string(raw))
	if root == "" {
		root = DefaultRoot(domain)
	}
	content := RenderVhostSSL(domain, root, certPath, keyPath)
	if err := os.WriteFile(avail, []byte(content), 0o644); err != nil {
		return certPath, keyPath, avail, &CodeError{Code: CodeSite, Msg: err.Error()}
	}
	if err := b.validateAndReload(); err != nil {
		_ = os.WriteFile(avail, raw, 0o644)
		return certPath, keyPath, avail, &CodeError{Code: CodeSite, Msg: "已恢复：" + err.Error()}
	}
	return certPath, keyPath, avail, nil
}

// ---- nginx test + reload -----------------------------------------------------------------

func (b *SiteBackend) validateAndReload() error {
	conf, err := nginxops.TestConf()
	if err != nil {
		return fmt.Errorf("testConf：%w", err)
	}
	out, err := exec.Command("nginx", "-t", "-c", conf).CombinedOutput()
	if err != nil {
		return fmt.Errorf("nginx -t：%s", strings.TrimSpace(string(out)))
	}
	out, err = exec.Command("systemctl", "reload", "nginx").CombinedOutput()
	if err != nil {
		return fmt.Errorf("reload：%s", strings.TrimSpace(string(out)))
	}
	return nil
}

// ---- typed errors ----------------------------------------------------------------------------

const (
	CodeSite       = "site_error"
	CodeValidation = "validation_failed"
	CodeNotFound   = "not_found"
	CodeGuard      = "guard"
)

// CodeError is a typed siteops error (rootd unwraps VesperErrorCode).
type CodeError struct {
	Code string
	Msg  string
}

func (e *CodeError) Error() string           { return e.Msg }
func (e *CodeError) Unwrap() error           { return nil }
func (e *CodeError) VesperErrorCode() string { return e.Code }
