// Package siteops is the M2.3 site engine (batch 5 — the site write
// surface): vhost rendering, sites-available/sites-enabled management
// with nginx -t + reload and rollback on failure. Root-only.
//
// Pure parts (unit-tested): domain/port/root validation and the vhost
// template.
package siteops

import (
	"fmt"
	"strings"
)

// ValidDomain: lowercase labels of [a-z0-9-], dots between, no scheme,
// no slash. One or more labels, each ≤63 chars, total ≤253.
func ValidDomain(s string) error {
	s = strings.TrimSpace(s)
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
				return fmt.Errorf("域名 %q 含非法字符（小写 + 数字 + -）", s)
			}
		}
	}
	if !strings.Contains(s, ".") {
		return fmt.Errorf("域名 %q 至少一个点", s)
	}
	return nil
}

// ValidPort: 1-65535 as a decimal string.
func ValidPort(s string) error {
	if s == "" {
		return fmt.Errorf("端口为空")
	}
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return fmt.Errorf("端口 %q 含非数字", s)
		}
		n = n*10 + int(r-'0')
		if n > 65535 {
			return fmt.Errorf("端口 %q 越界", s)
		}
	}
	if n < 1 {
		return fmt.Errorf("端口 %q 越界", s)
	}
	return nil
}

// ValidRoot: absolute, no control chars, no trailing junk. Reuses the
// file manager's discipline (absolute-only) without importing it.
func ValidRoot(s string) error {
	if !strings.HasPrefix(s, "/") {
		return fmt.Errorf("root 必须是绝对路径")
	}
	if len(s) > 4096 {
		return fmt.Errorf("root 路径过长")
	}
	for _, r := range s {
		if r < 0x20 {
			return fmt.Errorf("root 路径含控制字符")
		}
	}
	return nil
}

// RenderVhost is the vhost template. Port defaults are applied by the
// backend; the template takes the final values.
// RenderVhost is the vhost template. Port defaults are applied by the
// backend; the template takes the final values. template picks the kind
// (M2.14, 1Panel website templates): "" / "static" is the classic file
// server, "php" wires php-fpm, "node" reverse-proxies to a local app.
func RenderVhost(domain, root, port, template string) string {
	switch template {
	case "php":
		return fmt.Sprintf(`server {
    listen %s;
    listen [::]:%s;

    server_name %s;

    root %s;
    index index.php index.html;

    location /.well-known/acme-challenge/ {
        root /var/www/certbot;
    }

    location ~ \\.php$ {
        # TCP 而非 unix socket：nginx -t 解析时不连 TCP，unix socket 缺文件会 emerg。
        # fastcgi 参数整组内联：test conf 在 /run/vesper/ 下，相对 include
        # （snippets/fastcgi-php.conf、fastcgi_params）会跟着 conf 目录找不到。
        fastcgi_pass 127.0.0.1:9000;
        fastcgi_index index.php;
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
        fastcgi_param QUERY_STRING $query_string;
        fastcgi_param REQUEST_METHOD $request_method;
        fastcgi_param CONTENT_TYPE $content_type;
        fastcgi_param CONTENT_LENGTH $content_length;
        fastcgi_param SCRIPT_NAME $fastcgi_script_name;
        fastcgi_param REQUEST_URI $request_uri;
        fastcgi_param DOCUMENT_URI $document_uri;
        fastcgi_param DOCUMENT_ROOT $document_root;
        fastcgi_param SERVER_PROTOCOL $server_protocol;
        fastcgi_param GATEWAY_INTERFACE CGI/1.1;
        fastcgi_param SERVER_SOFTWARE nginx;
        fastcgi_param REMOTE_ADDR $remote_addr;
        fastcgi_param REMOTE_PORT $remote_port;
        fastcgi_param SERVER_ADDR $server_addr;
        fastcgi_param SERVER_PORT $server_port;
        fastcgi_param SERVER_NAME $server_name;
    }

    location / {
        try_files $uri $uri/ /index.php?$args;
    }
}
`, port, port, domain, root)
	case "node":
		return fmt.Sprintf(`server {
    listen %s;
    listen [::]:%s;

    server_name %s;

    root %s;
    index index.html;

    location /.well-known/acme-challenge/ {
        root /var/www/certbot;
    }

    # node 应用（默认 127.0.0.1:3000，站点页反代/配置里改）
    location / {
        proxy_pass http://127.0.0.1:3000;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
    }
}
`, port, port, domain, root)
	default:
		return fmt.Sprintf(`server {
    listen %s;
    listen [::]:%s;

    server_name %s;

    root %s;
    index index.html index.htm;

    location /.well-known/acme-challenge/ {
        root /var/www/certbot;
    }

    location / {
        try_files $uri $uri/ =404;
    }
}
`, port, port, domain, root)
	}
}

// DefaultRoot is /var/www/<domain>.
func DefaultRoot(domain string) string { return "/var/www/" + domain }

// RenderVhostSSL is the SSL vhost template: an 80→443 redirect block
// plus the 443 ssl block with the certificate paths.
func RenderVhostSSL(domain, root, certFile, keyFile string) string {
	return fmt.Sprintf(`server {
    listen 80;
    listen [::]:80;

    server_name %s;

    return 301 https://$host$request_uri;
}

server {
    listen 443 ssl;
    listen [::]:443 ssl;

    server_name %s;

    ssl_certificate %s;
    ssl_certificate_key %s;

    root %s;
    index index.html index.htm;

    location /.well-known/acme-challenge/ {
        root /var/www/certbot;
    }

    location / {
        try_files $uri $uri/ =404;
    }
}
`, domain, domain, certFile, keyFile, root)
}

// MaxSiteBytes caps one vhost file.
const MaxSiteBytes = 64 * 1024

// MaxLogBytes caps one logs response.
const MaxLogBytes = 256 * 1024

// ValidSiteContent: non-empty, balanced braces, contains a server block.
func ValidSiteContent(s string) error {
	s = strings.TrimSpace(s)
	if s == "" {
		return fmt.Errorf("配置为空")
	}
	if len(s) > MaxSiteBytes {
		return fmt.Errorf("配置超过 64KB")
	}
	depth := 0
	for _, r := range s {
		switch r {
		case '{':
			depth++
		case '}':
			depth--
			if depth < 0 {
				return fmt.Errorf("花括号不配对")
			}
		}
	}
	if depth != 0 {
		return fmt.Errorf("花括号不配对")
	}
	if !strings.Contains(s, "server") {
		return fmt.Errorf("配置里没有 server 块")
	}
	return nil
}

// ParseAccessLog pulls the access_log path out of a vhost file (first
// directive wins; empty means "inherit the http-level default").
func ParseAccessLog(content string) string {
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		rest, ok := strings.CutPrefix(trimmed, "access_log ")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) > 0 {
			path := strings.TrimSuffix(fields[0], ";")
			if path != "off" && path != "" {
				return path
			}
		}
	}
	return ""
}

// RenderProxyVhost is the reverse-proxy vhost template: an 80 listener
// proxying to the upstream with the standard forwarding headers
// (websocket upgrade included).
func RenderProxyVhost(domain, upstream string) string {
	return fmt.Sprintf(`# websocket upgrade map (connection_upgrade)
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 80;
    listen [::]:80;

    server_name %s;

    location / {
        proxy_pass %s;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
    }
}
`, domain, upstream)
}

// ValidUpstream: http:// or https:// + host[:port], no spaces, no slash
// in the host part.
func ValidUpstream(s string) error {
	rest := s
	if strings.HasPrefix(rest, "https://") {
		rest = rest[len("https://"):]
	} else if strings.HasPrefix(rest, "http://") {
		rest = rest[len("http://"):]
	} else {
		return fmt.Errorf("upstream 必须以 http:// 或 https:// 开头")
	}
	if rest == "" {
		return fmt.Errorf("upstream 缺主机")
	}
	if strings.ContainsAny(rest, " \t/\n") {
		return fmt.Errorf("upstream %q 含非法字符", s)
	}
	host := rest
	if idx := strings.LastIndex(rest, ":"); idx > 0 {
		host = rest[:idx]
		port := rest[idx+1:]
		if port == "" || len(port) > 5 {
			return fmt.Errorf("upstream 端口无效")
		}
		for _, r := range port {
			if r < '0' || r > '9' {
				return fmt.Errorf("upstream 端口非数字")
			}
		}
	}
	if host == "" {
		return fmt.Errorf("upstream 缺主机")
	}
	return nil
}

// ParseSiteDomain pulls the server_name line out of a vhost file.
func ParseSiteDomain(content string) []string {
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		rest, ok := strings.CutPrefix(trimmed, "server_name ")
		if !ok {
			continue
		}
		rest = strings.TrimSuffix(strings.TrimSpace(rest), ";")
		var names []string
		for _, n := range strings.Fields(rest) {
			if n != "" {
				names = append(names, n)
			}
		}
		return names
	}
	return nil
}
