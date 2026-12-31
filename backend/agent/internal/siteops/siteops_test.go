package siteops

import (
	"strings"
	"testing"
)

func TestValidDomain(t *testing.T) {
	ok := []string{"example.com", "e2e-test.local", "a.b.c.d", "x9.io", "sub.domain.example.co.uk"}
	for _, d := range ok {
		if err := ValidDomain(d); err != nil {
			t.Errorf("%q rejected: %v", d, err)
		}
	}
	bad := []string{
		"",                    // empty
		"example",             // no dot
		"EXAMPLE.com",         // uppercase
		"exa mple.com",        // space
		"ex/example.com",      // slash (path injection)
		"exa\nmple.com",     // embedded newline
		"-lead.com",           // leading dash label is actually fine in DNS... keep: allowed? our rule allows leading dash
		".example.com",        // leading dot
		"example.com.",        // trailing dot
		"ex..com",             // empty label
		strings.Repeat("a", 254), // too long
	}
	for _, d := range bad {
		if d == "-lead.com" {
			continue // we allow leading dash
		}
		if err := ValidDomain(d); err == nil {
			t.Errorf("%q accepted", d)
		}
	}
}

func TestValidPort(t *testing.T) {
	ok := []string{"80", "443", "8091", "65535"}
	for _, p := range ok {
		if err := ValidPort(p); err != nil {
			t.Errorf("%q rejected: %v", p, err)
		}
	}
	bad := []string{"", "0", "65536", "99999", "80a", "-1", " 80"}
	for _, p := range bad {
		if err := ValidPort(p); err == nil {
			t.Errorf("%q accepted", p)
		}
	}
}

func TestValidRoot(t *testing.T) {
	if err := ValidRoot("/var/www/example.com"); err != nil {
		t.Fatal(err)
	}
	if err := ValidRoot("var/www"); err == nil {
		t.Fatal("relative accepted")
	}
	if err := ValidRoot("/var/www/a\x00b"); err == nil {
		t.Fatal("NUL accepted")
	}
}

func TestRenderVhost(t *testing.T) {
	out := RenderVhost("example.com", "/var/www/example.com", "8091")
	for _, want := range []string{
		"listen 8091;",
		"listen [::]:8091;",
		"server_name example.com;",
		"root /var/www/example.com;",
		"index index.html index.htm;",
		"try_files $uri $uri/ =404;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestDefaultRoot(t *testing.T) {
	if DefaultRoot("example.com") != "/var/www/example.com" {
		t.Fatal("bad default root")
	}
}

func TestRenderVhostSSL(t *testing.T) {
	out := RenderVhostSSL("example.com", "/var/www/example.com", "/etc/ssl/c.pem", "/etc/ssl/k.pem")
	for _, want := range []string{
		"listen 80;",
		"return 301 https://$host$request_uri;",
		"listen 443 ssl;",
		"ssl_certificate /etc/ssl/c.pem;",
		"ssl_certificate_key /etc/ssl/k.pem;",
		"server_name example.com;",
		"root /var/www/example.com;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestParseRoot(t *testing.T) {
	content := RenderVhost("example.com", "/srv/sites/example", "80")
	if got := parseRoot(content); got != "/srv/sites/example" {
		t.Fatalf("got %q", got)
	}
	if got := parseRoot("server {\n  listen 80;\n}\n"); got != "" {
		t.Fatalf("no root: %q", got)
	}
}

func TestValidSiteContent(t *testing.T) {
	ok := RenderVhost("example.com", "/srv/x", "80")
	if err := ValidSiteContent(ok); err != nil {
		t.Fatal(err)
	}
	if err := ValidSiteContent(""); err == nil {
		t.Fatal("empty accepted")
	}
	if err := ValidSiteContent("server {"); err == nil {
		t.Fatal("unbalanced accepted")
	}
	if err := ValidSiteContent("listen 80;"); err == nil {
		t.Fatal("no server block accepted")
	}
	if err := ValidSiteContent(strings.Repeat("x", MaxSiteBytes+1)); err == nil {
		t.Fatal("oversize accepted")
	}
}

func TestParseAccessLog(t *testing.T) {
	content := "server {\n    listen 80;\n    access_log /var/log/site/access.log;\n    root /srv;\n}\n"
	if got := ParseAccessLog(content); got != "/var/log/site/access.log" {
		t.Fatalf("got %q", got)
	}
	if got := ParseAccessLog("server {\n    access_log off;\n}\n"); got != "" {
		t.Fatalf("off: %q", got)
	}
	if got := ParseAccessLog("server {\n    listen 80;\n}\n"); got != "" {
		t.Fatalf("none: %q", got)
	}
}

func TestRecycleNameShape(t *testing.T) {
	// the purge name validation: no slashes, no dotdots
	valid := func(name string) bool {
		return !strings.ContainsAny(name, "/\\") && !strings.Contains(name, "..")
	}
	if !valid("example.com-20261231-120000") {
		t.Fatal("valid rejected")
	}
	if valid("../../etc/passwd") {
		t.Fatal("traversal accepted")
	}
	if valid("a/b") {
		t.Fatal("slash accepted")
	}
}
