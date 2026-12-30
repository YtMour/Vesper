// Package nginxops is the M2.3 nginx engine (batch 4 — the site
// surface): server-block parsing across nginx.conf + conf.d +
// sites-enabled, nginx -t / reload / restart. Root-only.
//
// Pure parts (unit-tested): the brace-tracking server-block parser and
// the action validator.
package nginxops

import (
	"fmt"
	"strings"
)

// Vhost is one parsed server block.
type Vhost struct {
	Listen     string
	ServerName string
	Root       string
	SSL        bool
	File       string
}

// ParseNginxVhosts walks one nginx config file and extracts server
// blocks. A block-stack tracks nesting: a "server" block opens a vhost
// when its parent is file scope or http (the two places server blocks
// legitimately live); nested location/if blocks fill directives without
// closing it. Includes are expanded by the backend.
func ParseNginxVhosts(text, file string) []Vhost {
	// strip comments
	var clean []string
	for _, line := range strings.Split(text, "\n") {
		if idx := strings.Index(line, "#"); idx >= 0 {
			line = line[:idx]
		}
		clean = append(clean, line)
	}
	text = strings.Join(clean, "\n")

	var vhosts []Vhost
	var stack []string // block names, innermost last
	var cur *Vhost
	var buf []string
	tokens := tokenize(text)
	for _, tok := range tokens {
		switch tok {
		case "{":
			name := ""
			if len(buf) > 0 {
				name = buf[0]
			}
			parent := ""
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
			}
			stack = append(stack, name)
			if name == "server" && (parent == "" || parent == "http") {
				vhosts = append(vhosts, Vhost{File: file})
				cur = &vhosts[len(vhosts)-1]
			}
			buf = buf[:0]
		case "}":
			if len(stack) > 0 {
				closing := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if closing == "server" && cur != nil {
					// find whether this server is the cur one
					cur = nil
				}
			}
			depth := 0
			_ = depth
			buf = buf[:0]
		case ";":
			if len(buf) >= 1 && cur != nil {
				applyDirective(cur, buf)
			}
			buf = buf[:0]
		default:
			buf = append(buf, tok)
		}
	}
	return vhosts
}

func applyDirective(v *Vhost, f []string) {
	name := strings.ToLower(f[0])
	args := f[1:]
	joined := strings.Join(args, " ")
	switch name {
	case "listen":
		if v.Listen == "" {
			v.Listen = joined
		}
		if strings.Contains(joined, "ssl") {
			v.SSL = true
		}
	case "server_name":
		if v.ServerName == "" {
			v.ServerName = joined
		} else {
			v.ServerName += " " + joined
		}
	case "root":
		if v.Root == "" {
			v.Root = joined
		}
	case "ssl_certificate":
		v.SSL = true
	}
}

// tokenize splits nginx config into words, braces and semicolons.
func tokenize(text string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range text {
		switch r {
		case '{', '}', ';':
			flush()
			out = append(out, string(r))
		case ' ', '\t', '\n', '\r':
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

// ValidAction: test / reload / restart.
func ValidAction(s string) error {
	switch s {
	case "test", "reload", "restart":
		return nil
	}
	return fmt.Errorf("动作 %q 不是 test/reload/restart 之一", s)
}
