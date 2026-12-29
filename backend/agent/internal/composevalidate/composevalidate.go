// Package composevalidate is the compose file validator (PHASE2_DOCKER_DESIGN
// B.4): YAML parse + structure whitelist + privilege scan + env_file jail
// check, with structured issues (path + line + severity).
//
// Two modes:
//
//   - preview  (Enforce=false): privileged-field findings stay WARNINGS —
//     the REST preview route shows the operator what a privileged write
//     would contain before they spend docker:privileged on it;
//   - enforce  (Enforce=true):  privileged-field findings become ERRORS
//     when AllowPrivileged=false — compose.file.write runs this internally,
//     rootd is the authority (the Central pre-check is UX, not a gate).
//
// Parsing is goccy/go-yaml (TECH_STACK §40: NOT compose-go — Vesper never
// chases compose v2 semantics; the CLI remains the only executor).
//
// Lives in the agent module because rootd is the enforcement point; the
// agent/central split rule (shared types only via api/gen) is untouched —
// Central never imports this package, it dispatches compose.file.validate
// tasks and renders the report.
package composevalidate

import (
	"fmt"
	"path"
	"strings"

	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
)

// MaxContentBytes bounds one validate/write payload (1MB — a compose file
// beyond this is a mistake or an attack on the validator).
const MaxContentBytes = 1 << 20

// Issue is one structured finding.
type Issue struct {
	Severity string // error|warning
	Path     string // dotted location, e.g. "services.web.volumes[0]"
	Line     int64  // 1-based YAML line; 0 when not resolvable
	Message  string
}

// Report is the validator verdict.
type Report struct {
	Valid  bool
	Issues []Issue
}

// Summary renders up to 3 issues inline (error messages + audit trail).
func (r *Report) Summary() string {
	if len(r.Issues) == 0 {
		return "ok"
	}
	parts := make([]string, 0, 3)
	for _, i := range r.Issues {
		if len(parts) == 3 {
			parts = append(parts, fmt.Sprintf("… +%d more", len(r.Issues)-3))
			break
		}
		parts = append(parts, fmt.Sprintf("%s: %s", i.Path, i.Message))
	}
	return strings.Join(parts, "; ")
}

// Options tunes one validation run.
type Options struct {
	AllowPrivileged bool // principal holds docker:privileged
	Enforce         bool // write path (errors) vs preview path (warnings)
}

// topKeys are the accepted compose top-level keys (B.4 layer 1).
var topKeys = map[string]bool{
	"services": true, "volumes": true, "networks": true,
	"configs": true, "secrets": true, "name": true,
}

// serviceKeys are the accepted per-service keys (the docker compose spec
// common set, B.4 layer 1). Unknown keys are warnings — the spec evolves
// faster than Vesper's whitelist and a warning must not block `up`.
var serviceKeys = map[string]bool{
	// core
	"image": true, "container_name": true, "ports": true, "volumes": true,
	"environment": true, "env_file": true, "command": true, "entrypoint": true,
	"depends_on": true, "restart": true, "labels": true, "networks": true,
	"deploy": true, "healthcheck": true, "build": true, "profiles": true,
	// commonly safe additions
	"ulimits": true, "working_dir": true, "user": true, "hostname": true,
	"tty": true, "stdin_open": true, "expose": true, "dns": true,
	"dns_search": true, "extra_hosts": true, "shm_size": true,
	"stop_grace_period": true, "init": true, "read_only": true,
	"annotations": true, "platform": true, "pull_policy": true,
	"stop_signal": true, "scale": true, "logging": true,
	// privilege-class keys (scanned, not whitelisted away)
	"privileged": true, "pid": true, "network_mode": true,
	"cap_add": true, "cap_drop": true, "security_opt": true, "devices": true,
	"sysctls": true, "runtime": true,
}

// sensitiveBindPrefixes: an absolute bind source hitting one of these is a
// privileged-class finding (B.4 layer 2 — docker.sock = daemon root, / =
// whole filesystem, /etc /root /var/run /var/lib/docker = host guts).
var sensitiveBindPrefixes = []string{
	"/var/run/docker.sock",
	"/var/run",
	"/var/lib/docker",
	"/etc",
	"/root",
	"/",
}

// Validate runs the full three-layer check. jailRoot anchors env_file /
// relative path checks ("" = skip jail checks).
func Validate(content string, jailRoot string, opts Options) *Report {
	r := &Report{}
	fail := func(path string, line int64, format string, args ...any) {
		r.Issues = append(r.Issues, Issue{Severity: "error", Path: path, Line: line, Message: fmt.Sprintf(format, args...)})
	}
	warn := func(path string, line int64, format string, args ...any) {
		r.Issues = append(r.Issues, Issue{Severity: "warning", Path: path, Line: line, Message: fmt.Sprintf(format, args...)})
	}
	// Privileged finding: error in enforce mode without the grant,
	// warning in preview mode (B.4: "validate 报 warning 级 + write 拒绝").
	priv := func(path string, line int64, format string, args ...any) {
		if opts.AllowPrivileged {
			return
		}
		sev := "warning"
		if opts.Enforce {
			sev = "error"
		}
		r.Issues = append(r.Issues, Issue{
			Severity: sev, Path: path, Line: line,
			Message: fmt.Sprintf(format, args...),
		})
	}

	if len(content) > MaxContentBytes {
		fail("", 0, "content exceeds %d bytes", MaxContentBytes)
		r.finish()
		return r
	}

	f, err := parser.ParseBytes([]byte(content), 0)
	if err != nil {
		fail("", 0, "yaml parse: %v", err)
		r.finish()
		return r
	}
	if len(f.Docs) == 0 || f.Docs[0].Body == nil {
		fail("", 0, "empty document")
		r.finish()
		return r
	}
	body, ok := f.Docs[0].Body.(*ast.MappingNode)
	if !ok {
		fail("", lineOf(body), "top level must be a mapping")
		r.finish()
		return r
	}

	for _, pair := range body.Values {
		keyNode := pair.Key
		valNode := pair.Value
		key, ok := keyNode.(*ast.StringNode)
		if !ok {
			warn("", lineOf(keyNode), "non-string top-level key")
			continue
		}
		name := key.Value
		switch {
		case topKeys[name]:
			// fall through to per-section checks
		case strings.HasPrefix(name, "x-"):
			continue // extension fields: accepted, never scanned
		case name == "include":
			fail(name, lineOf(key), "top-level %q is not supported (P2: cross-file include jail complexity)", name)
			continue
		default:
			warn(name, lineOf(key), "unknown top-level key")
			continue
		}

		switch name {
		case "services":
			svcMap, ok := valNode.(*ast.MappingNode)
			if !ok {
				fail("services", lineOf(valNode), "services must be a mapping")
				continue
			}
			for _, svcPair := range svcMap.Values {
				svcKey := svcPair.Key
				svcVal := svcPair.Value
				svcName, ok := svcKey.(*ast.StringNode)
				if !ok {
					warn("services", lineOf(svcKey), "non-string service name")
					continue
				}
				checkService(svcVal, "services."+svcName.Value, svcName.Value, jailRoot, opts, fail, warn, priv)
			}
		case "volumes", "networks", "configs", "secrets":
			// Section presence only in P2: their internals are either
			// driver config (opaque to Vesper) or referenced from services.
			continue
		case "name":
			continue
		}
	}

	r.finish()
	return r
}

type issueFn func(path string, line int64, format string, args ...any)

func checkService(val ast.Node, basePath, svcName, jailRoot string, opts Options, fail, warn, priv issueFn) {
	svcMap, ok := val.(*ast.MappingNode)
	if !ok {
		fail(basePath, lineOf(val), "service must be a mapping")
		return
	}
	for _, pair := range svcMap.Values {
		keyNode := pair.Key
		valNode := pair.Value
		key, ok := keyNode.(*ast.StringNode)
		if !ok {
			warn(basePath, lineOf(keyNode), "non-string service key")
			continue
		}
		name := key.Value
		kline := lineOf(key)
		field := basePath + "." + name

		if !serviceKeys[name] {
			warn(field, kline, "unknown service key (compose spec may be newer)")
			continue
		}

		switch name {
		case "build":
			priv(field, kline, "build section present — build context can point at any host path (requires docker:privileged)")
		case "privileged":
			if isTruthy(valNode) {
				priv(field, kline, "privileged: true")
			}
		case "pid":
			if s, ok := scalarString(valNode); ok && s == "host" {
				priv(field, kline, "pid: host")
			}
		case "network_mode":
			if s, ok := scalarString(valNode); ok && s == "host" {
				priv(field, kline, "network_mode: host")
			}
		case "cap_add":
			if n := seqLen(valNode); n > 0 {
				priv(field, kline, "cap_add: %d entries (requires docker:privileged)", n)
			}
		case "devices":
			if n := seqLen(valNode); n > 0 {
				priv(field, kline, "devices: %d entries (requires docker:privileged)", n)
			}
		case "security_opt":
			if n := seqLen(valNode); n > 0 {
				priv(field, kline, "security_opt: %d entries (requires docker:privileged)", n)
			}
		case "volumes":
			scanVolumes(valNode, field, jailRoot, opts, priv, fail)
		case "env_file":
			scanEnvFile(valNode, field, jailRoot, fail)
		}
	}
}

// scanVolumes walks short-syntax ("src:dst[:mode]") and long-syntax
// ({type: bind, source: …}) bind sources. Relative sources resolve inside
// the project directory (fine); absolute sources hitting a sensitive prefix
// are privileged-class findings.
func scanVolumes(val ast.Node, field, jailRoot string, opts Options, priv, fail issueFn) {
	seq, ok := val.(*ast.SequenceNode)
	if !ok {
		return // mapping form at service level is unusual; skip
	}
	for i, elem := range seq.Values {
		line := lineOf(elem)
		switch n := elem.(type) {
		case *ast.StringNode:
			src, _, _ := strings.Cut(n.Value, ":")
			checkBindSource(src, fmt.Sprintf("%s[%d]", field, i), line, opts, priv, fail)
		case *ast.MappingNode:
			src := ""
			typ := ""
			for _, pair := range n.Values {
				k, ok := pair.Key.(*ast.StringNode)
				if !ok {
					continue
				}
				v, _ := scalarString(pair.Value)
				switch k.Value {
				case "type":
					typ = v
				case "source":
					src = v
				}
			}
			if typ == "bind" || (typ == "" && strings.HasPrefix(src, "/")) {
				checkBindSource(src, fmt.Sprintf("%s[%d]", field, i), line, opts, priv, fail)
			}
		}
	}
}

func checkBindSource(src, field string, line int64, opts Options, priv, fail issueFn) {
	if !strings.HasPrefix(src, "/") {
		return // relative: compose resolves inside the project directory
	}
	clean := path.Clean(src)
	for _, prefix := range sensitiveBindPrefixes {
		// Exact hit, or the source sits UNDER a sensitive directory. The
		// "/" entry only ever matches exactly "/" (whole-filesystem mount)
		// — a prefix match on "/" would flag every absolute path.
		if clean == prefix || strings.HasPrefix(clean, prefix+"/") {
			priv(field, line, "bind source %q hits sensitive host path %q (requires docker:privileged)", clean, prefix)
			return
		}
	}
}

// scanEnvFile checks env_file paths: relative = project-directory-relative
// (accepted), absolute = must sit inside the jail root.
func scanEnvFile(val ast.Node, field, jailRoot string, fail issueFn) {
	add := func(n ast.Node) {
		s, ok := scalarString(n)
		if !ok || s == "" {
			return
		}
		line := lineOf(n)
		p := s
		if idx := strings.IndexAny(p, ":="); idx > 0 {
			p = p[:idx] // "path:env_file" or "=path" forms
		}
		p = strings.TrimPrefix(p, "=")
		if !strings.HasPrefix(p, "/") {
			return // relative: compose resolves inside the project directory
		}
		if jailRoot == "" {
			return // no jail context (validate without registry row)
		}
		clean := path.Clean(p)
		root := path.Clean(jailRoot)
		if clean != root && !strings.HasPrefix(clean, root+"/") {
			fail(field, line, "env_file %q is absolute and outside the project jail %q", p, root)
		}
	}
	switch n := val.(type) {
	case *ast.StringNode:
		add(n)
	case *ast.SequenceNode:
		for _, e := range n.Values {
			add(e)
		}
	case *ast.MappingNode:
		for _, pair := range n.Values {
			add(pair.Value)
		}
	}
}

// ---- helpers -----------------------------------------------------------------

func (r *Report) finish() {
	for _, i := range r.Issues {
		if i.Severity == "error" {
			r.Valid = false
			return
		}
	}
	r.Valid = true
}

func lineOf(n ast.Node) int64 {
	if n == nil {
		return 0
	}
	tok := n.GetToken()
	if tok == nil {
		return 0
	}
	return int64(tok.Position.Line)
}

func scalarString(n ast.Node) (string, bool) {
	switch v := n.(type) {
	case *ast.StringNode:
		return v.Value, true
	case *ast.IntegerNode:
		return fmt.Sprint(v.Value), true
	case *ast.FloatNode:
		return fmt.Sprint(v.Value), true
	case *ast.BoolNode:
		return fmt.Sprint(v.Value), true
	}
	return "", false
}

func isTruthy(n ast.Node) bool {
	if b, ok := n.(*ast.BoolNode); ok {
		return bool(b.Value)
	}
	if s, ok := scalarString(n); ok {
		return s == "true" || s == "True" || s == "yes"
	}
	return false
}

func seqLen(n ast.Node) int {
	if s, ok := n.(*ast.SequenceNode); ok {
		return len(s.Values)
	}
	if m, ok := n.(*ast.MappingNode); ok {
		return len(m.Values)
	}
	return 0
}
