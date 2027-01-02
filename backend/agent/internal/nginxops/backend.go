package nginxops

// backend.go — the exec half: status probe, config-tree walk (nginx.conf
// + conf.d/*.conf + sites-enabled/*), nginx -t and reload/restart. Rootd
// runs it.

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Backend is the surface register_nginxops.go drives.
type Backend interface {
	Status() (StatusResult, error)
	Vhosts() ([]Vhost, error)
	Action(ctx context.Context, action string, force bool) (string, error)
	Logs(ctx context.Context, file string, lines int32) (string, string, error)
	Logrotate() (string, string, int64, error)
}

// StatusResult is nginx.status's payload.
type StatusResult struct {
	Installed  bool
	Running    bool
	Version    string
	ConfigPath string
	Unit       string
}

// SysBackend is the production Backend.
type SysBackend struct{}

func NewSysBackend() *SysBackend { return &SysBackend{} }

// ---- status ------------------------------------------------------------------

func (b *SysBackend) Status() (StatusResult, error) {
	var res StatusResult
	_, err := exec.LookPath("nginx")
	if err != nil {
		return res, nil // honest absent
	}
	res.Installed = true
	if out, err := exec.Command("nginx", "-v").CombinedOutput(); err == nil {
		// "nginx version: nginx/1.24.0 (Ubuntu)" → last token pair
		text := strings.TrimSpace(string(out))
		if idx := strings.LastIndex(text, "nginx/"); idx >= 0 {
			rest := text[idx+len("nginx/"):]
			if sp := strings.IndexAny(rest, " )"); sp > 0 {
				res.Version = rest[:sp]
			} else {
				res.Version = rest
			}
		}
	}
	// config path from nginx -t
	if conf, err := b.testConf(); err == nil {
		if out, err := exec.Command("nginx", "-t", "-c", conf).CombinedOutput(); err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				// Two lines carry "configuration file": the "syntax is ok"
				// one (path + " syntax") and the "test is successful" one
				// (path + prose). Only the first splits — otherwise the
				// trailing sentence becomes the "config path" (M2.13 audit).
				if _, rest, ok := strings.Cut(line, "configuration file "); ok {
					if before, _, found := strings.Cut(rest, " syntax"); found {
						res.ConfigPath = strings.TrimSpace(before)
					}
				}
			}
		}
	}
	// running: port 80 or 443 answers
	for _, port := range []int{80, 443} {
		c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 600*time.Millisecond)
		if err == nil {
			_ = c.Close()
			res.Running = true
			break
		}
	}
	res.Unit = nginxUnit()
	return res, nil
}

// mainConf resolves the main config path from nginx -V's --conf-path
// (fallback /etc/nginx/nginx.conf).
func (b *SysBackend) mainConf() string {
	out, err := exec.Command("nginx", "-V").CombinedOutput()
	if err == nil {
		for _, f := range strings.Fields(string(out)) {
			if v, ok := strings.CutPrefix(f, "--conf-path="); ok {
				return v
			}
		}
	}
	return "/etc/nginx/nginx.conf"
}

var pidRe = regexp.MustCompile(`(?m)^(\s*)pid\s+[^\s;]+;`)
var errLogRe = regexp.MustCompile(`(?m)^(\s*)error_log\s+[^;\s]+;`)

// testConf writes a pid-rewritten copy of the main config into
// /run/vesper and returns its path. Why the copy: under
// ProtectSystem=strict /run is read-only and nginx -t opens the pid
// file with O_CREAT — EROFS turns a passing config into a failed test.
// `-g "pid ..."` would collide with configs that already declare pid
// (Ubuntu's does), so the copy rewrites the directive in place instead.
// The copy's includes are absolute on Debian/Ubuntu, so -c finds them.
// TestConf is the package-level entry (siteops reuses it): write the
// pid/log-rewritten copy and return its path.
func TestConf() (string, error) {
	return defaultBackend.testConf()
}

var defaultBackend = &SysBackend{}

func (b *SysBackend) testConf() (string, error) {
	src := b.mainConf()
	raw, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	text := string(raw)
	if pidRe.MatchString(text) {
		text = pidRe.ReplaceAllString(text, "${1}pid /run/vesper/nginx.pid;")
	} else {
		text = "pid /run/vesper/nginx.pid;\n" + text
	}
	// Log paths: every /var/log/nginx/ reference (error_log, access_log,
	// any per-vhost log) moves into rootd's writable runtime dir — the
	// sandbox makes /var/log read-only and nginx -t opens every log it
	// declares.
	text = strings.ReplaceAll(text, "/var/log/nginx/", "/run/vesper/")
	if !errLogRe.MatchString(text) {
		text = "error_log /run/vesper/nginx-error.log;\n" + text
	}
	dst := "/run/vesper/nginx-test.conf"
	if err := os.WriteFile(dst, []byte(text), 0o644); err != nil {
		return "", err
	}
	return dst, nil
}

func nginxUnit() string {
	for _, u := range []string{"nginx"} {
		out, err := exec.Command("systemctl", "cat", u).CombinedOutput()
		if err == nil && len(out) > 0 {
			return u
		}
	}
	return "nginx"
}

// ---- vhosts ----------------------------------------------------------------------

func (b *SysBackend) Vhosts() ([]Vhost, error) {
	// config root: nginx -t's path, else /etc/nginx/nginx.conf
	root := "/etc/nginx/nginx.conf"
	if out, err := exec.Command("nginx", "-t", "-g", "pid /run/vesper/nginx.pid;").CombinedOutput(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			if _, rest, ok := strings.Cut(line, "configuration file "); ok {
				p := strings.TrimSpace(rest)
				if p != "" {
					root = p
				}
			}
		}
	}
	dir := filepath.Dir(root)
	var files []string
	seen := map[string]bool{}
	add := func(p string) {
		if seen[p] {
			return
		}
		if _, err := os.Stat(p); err == nil {
			seen[p] = true
			files = append(files, p)
		}
	}
	add(root)
	// conf.d/*.conf and sites-enabled/* under the config dir
	for _, glob := range []string{
		filepath.Join(dir, "conf.d", "*.conf"),
		filepath.Join(dir, "sites-enabled", "*"),
		filepath.Join(dir, "sites-enabled"),
	} {
		m, _ := filepath.Glob(glob)
		sort.Strings(m)
		for _, f := range m {
			add(f)
		}
	}
	// includes declared inside the main file (absolute paths)
	if raw, err := os.ReadFile(root); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "include ") {
				g := strings.TrimSpace(strings.TrimPrefix(line, "include "))
				g = strings.Trim(g, ";")
				m, _ := filepath.Glob(g)
				sort.Strings(m)
				for _, f := range m {
					add(f)
				}
			}
		}
	}
	var out []Vhost
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		out = append(out, ParseNginxVhosts(string(raw), f)...)
	}
	return out, nil
}

// ---- action -------------------------------------------------------------------------

func (b *SysBackend) Action(ctx context.Context, action string, force bool) (string, error) {
	if err := ValidAction(action); err != nil {
		return "", &CodeError{Code: CodeNginx, Msg: err.Error()}
	}
	if action == "restart" && !force {
		return "", &CodeError{Code: CodeGuard, Msg: "restart 会瞬断所有站点——带 force 确认"}
	}
	if action == "test" || action == "restart" {
		conf, cerr := b.testConf()
		if cerr != nil {
			return "", &CodeError{Code: CodeNginx, Msg: "读不到主配置：" + cerr.Error()}
		}
		out, err := exec.Command("nginx", "-t", "-c", conf).CombinedOutput()
		text := strings.TrimSpace(string(out))
		if err != nil {
			return "", &CodeError{Code: CodeNginx, Msg: "nginx -t 不通过：\n" + text}
		}
		if action == "test" {
			return text, nil
		}
	}
	unit := nginxUnit()
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemctl", action, unit)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return "", &CodeError{Code: CodeNginx, Msg: fmt.Sprintf("systemctl %s: %v %s", action, err, text)}
	}
	return text, nil
}

// ---- logs --------------------------------------------------------------------------------

// Logs tails one file under /var/log/nginx.
func (b *SysBackend) Logs(ctx context.Context, file string, lines int32) (string, string, error) {
	if file == "" {
		file = "access.log"
	}
	// name validation: no slashes, no dotdots
	if strings.ContainsAny(file, "/\\") || strings.Contains(file, "..") {
		return "", "", &CodeError{Code: CodeNginx, Msg: "日志文件名无效"}
	}
	if lines <= 0 {
		lines = 200
	}
	if lines > 2000 {
		lines = 2000
	}
	path := "/var/log/nginx/" + file
	if _, err := os.Stat(path); err != nil {
		return "", path, &CodeError{Code: CodeNginx, Msg: "日志不存在：" + path}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tail", "-n", fmt.Sprint(lines), path).CombinedOutput()
	if err != nil && len(out) == 0 {
		return "", path, &CodeError{Code: CodeNginx, Msg: "tail: " + err.Error()}
	}
	text := string(out)
	if len(text) > 256*1024 {
		text = text[len(text)-256*1024:]
	}
	return text, path, nil
}

// ---- logrotate (M2.7) -------------------------------------------------------------------

// RenderLogrotate builds the logrotate config for the enabled vhosts.
func RenderLogrotate(vhosts []Vhost) string {
	var b strings.Builder
	b.WriteString("# generated by vesper — one block per enabled vhost\n")
	b.WriteString("/var/log/nginx/*.log {\n")
	b.WriteString("\tdaily\n")
	b.WriteString("\tmissingok\n")
	b.WriteString("\trotate 14\n")
	b.WriteString("\tcompress\n")
	b.WriteString("\tdelaycompress\n")
	b.WriteString("\tnotifempty\n")
	b.WriteString("\tcreate 0640 www-data adm\n")
	b.WriteString("\tsharedscripts\n")
	b.WriteString("\tprerotate\n")
	b.WriteString("\t\tif [ -d /etc/logrotate.d/httpd-prerotate ]; then \\\n")
	b.WriteString("\t\t	run-parts /etc/logrotate.d/httpd-prerotate; \\\n")
	b.WriteString("\t\tfi \\\n")
	b.WriteString("\tendscript\n")
	b.WriteString("\tpostrotate\n")
	b.WriteString("\t\t[ -f /run/nginx.pid ] && kill -USR1 $(cat /run/nginx.pid) \\\n")
	b.WriteString("\tendscript\n")
	b.WriteString("}\n")
	return b.String()
}

func (b *SysBackend) Logrotate() (string, string, int64, error) {
	vhosts, err := b.Vhosts()
	if err != nil {
		return "", "", 0, err
	}
	content := RenderLogrotate(vhosts)
	path := "/etc/logrotate.d/vesper-sites"
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return "", "", 0, &CodeError{Code: CodeNginx, Msg: err.Error()}
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", "", 0, &CodeError{Code: CodeNginx, Msg: err.Error()}
	}
	return path, content, int64(len(vhosts)), nil
}

// ---- typed errors -----------------------------------------------------------------------

const (
	CodeNginx    = "nginx_error"
	CodeValidation = "validation_failed"
	CodeGuard    = "guard"
)

// CodeError is a typed nginxops error (rootd unwraps VesperErrorCode).
type CodeError struct {
	Code string
	Msg  string
}

func (e *CodeError) Error() string           { return e.Msg }
func (e *CodeError) Unwrap() error           { return nil }
func (e *CodeError) VesperErrorCode() string { return e.Code }