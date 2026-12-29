package composevalidate

import (
	"strings"
	"testing"
)

// composevalidate tests (T3.4): parse failures, top-level whitelist,
// service key whitelist, the privilege scan (preview warning vs enforce
// error), the docker:privileged grant suppression, bind source jail and
// env_file jail checks.

const goodCompose = `name: web
services:
  web:
    image: nginx:1.27
    ports:
      - "8080:80"
    volumes:
      - ./html:/usr/share/nginx/html:ro
    environment:
      - NGINX_HOST=example.com
    depends_on:
      - api
  api:
    image: app:latest
    restart: unless-stopped
    env_file: .env
`

func sev(report *Report) map[string]string { // path -> severity (first hit)
	out := map[string]string{}
	for _, i := range report.Issues {
		if _, dup := out[i.Path]; !dup {
			out[i.Path] = i.Severity
		}
	}
	return out
}

func TestValidate_GoodFile(t *testing.T) {
	r := Validate(goodCompose, "/opt/web", Options{Enforce: true})
	if !r.Valid {
		t.Fatalf("valid file rejected: %s", r.Summary())
	}
	for _, i := range r.Issues {
		if i.Severity == "error" {
			t.Errorf("unexpected error issue at %s: %s", i.Path, i.Message)
		}
	}
}

func TestValidate_BadYAML(t *testing.T) {
	r := Validate("services:\n  web:\n\tpublic: true\n bad-indent: x\n", "/opt/web", Options{Enforce: true})
	if r.Valid {
		t.Fatal("malformed YAML passed")
	}
	if !strings.Contains(r.Issues[0].Message, "yaml parse") {
		t.Fatalf("issue = %+v, want parse error", r.Issues[0])
	}
}

func TestValidate_EmptyDocument(t *testing.T) {
	r := Validate("", "/opt/web", Options{Enforce: true})
	if r.Valid {
		t.Fatal("empty document passed")
	}
}

func TestValidate_TopLevelWhitelist(t *testing.T) {
	// include: hard error (P2 unsupported)
	r := Validate("include:\n  - other.yml\nservices:\n  web:\n    image: nginx\n", "/opt", Options{Enforce: true})
	if r.Valid {
		t.Fatal("include passed")
	}
	// unknown top-level key: warning only
	r = Validate("mystuff:\n  a: 1\nservices:\n  web:\n    image: nginx\n", "/opt", Options{Enforce: true})
	if !r.Valid {
		t.Fatalf("unknown top key should warn, got error: %s", r.Summary())
	}
	if got := sev(r)["mystuff"]; got != "warning" {
		t.Fatalf("mystuff severity = %q, want warning", got)
	}
	// x-* extension: silent
	r = Validate("x-anchor: &a\n  image: nginx\nservices:\n  web:\n    <<: *a\n", "/opt", Options{Enforce: true})
	if !r.Valid {
		t.Fatalf("x-* extension rejected: %s", r.Summary())
	}
}

func TestValidate_ServiceKeyWhitelist(t *testing.T) {
	r := Validate("services:\n  web:\n    image: nginx\n    imag: nginx\n", "/opt", Options{Enforce: true})
	if !r.Valid {
		t.Fatalf("unknown service key must warn, not block: %s", r.Summary())
	}
	if got := sev(r)["services.web.imag"]; got != "warning" {
		t.Fatalf("imag severity = %q, want warning", got)
	}
}

func TestValidate_PrivilegedScan(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantSub string
	}{
		{"privileged flag", "services:\n  web:\n    image: nginx\n    privileged: true\n", "privileged"},
		{"pid host", "services:\n  web:\n    image: nginx\n    pid: host\n", "pid"},
		{"network host", "services:\n  web:\n    image: nginx\n    network_mode: host\n", "network_mode"},
		{"cap_add", "services:\n  web:\n    image: nginx\n    cap_add:\n      - SYS_ADMIN\n", "cap_add"},
		{"devices", "services:\n  web:\n    image: nginx\n    devices:\n      - /dev/sda:/dev/sda\n", "devices"},
		{"build", "services:\n  web:\n    build: ./web\n", "build"},
		{"docker.sock bind", "services:\n  web:\n    image: nginx\n    volumes:\n      - /var/run/docker.sock:/var/run/docker.sock\n", "bind source"},
		{"root bind", "services:\n  web:\n    image: nginx\n    volumes:\n      - /:/host\n", "bind source"},
		{"long syntax bind", "services:\n  web:\n    image: nginx\n    volumes:\n      - type: bind\n        source: /etc\n        target: /host/etc\n", "bind source"},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/preview", func(t *testing.T) {
			r := Validate(tc.body, "/opt", Options{Enforce: false})
			if !r.Valid {
				t.Fatalf("preview must stay valid (warnings only): %s", r.Summary())
			}
			found := false
			for _, i := range r.Issues {
				if i.Severity == "warning" && strings.Contains(i.Message, tc.wantSub) {
					found = true
				}
			}
			if !found {
				t.Fatalf("no %q warning in %+v", tc.wantSub, r.Issues)
			}
		})
		t.Run(tc.name+"/enforce", func(t *testing.T) {
			r := Validate(tc.body, "/opt", Options{Enforce: true})
			if r.Valid {
				t.Fatalf("enforce must reject: warnings %+v", r.Issues)
			}
		})
		t.Run(tc.name+"/granted", func(t *testing.T) {
			r := Validate(tc.body, "/opt", Options{Enforce: true, AllowPrivileged: true})
			if !r.Valid {
				t.Fatalf("docker:privileged grant must suppress: %s", r.Summary())
			}
		})
	}
}

func TestValidate_SafeBindsPass(t *testing.T) {
	body := "services:\n  web:\n    image: nginx\n    volumes:\n      - ./html:/usr/share/nginx/html:ro\n      - /opt/data:/data:ro\n"
	r := Validate(body, "/opt/web", Options{Enforce: true})
	if !r.Valid {
		t.Fatalf("safe binds rejected: %s", r.Summary())
	}
}

func TestValidate_EnvFileJail(t *testing.T) {
	// absolute outside jail → error (not privilege-class: always errors)
	body := "services:\n  web:\n    image: nginx\n    env_file: /home/secrets/.env\n"
	r := Validate(body, "/opt/web", Options{Enforce: true})
	if r.Valid {
		t.Fatal("escaping env_file passed")
	}
	if !strings.Contains(r.Summary(), "outside the project jail") {
		t.Fatalf("issue = %+v", r.Issues)
	}
	// inside jail → ok
	body = "services:\n  web:\n    image: nginx\n    env_file: /opt/web/.env\n"
	r = Validate(body, "/opt/web", Options{Enforce: true})
	if !r.Valid {
		t.Fatalf("jailed env_file rejected: %s", r.Summary())
	}
	// relative → ok (compose resolves inside the project directory)
	body = "services:\n  web:\n    image: nginx\n    env_file: .env\n"
	r = Validate(body, "/opt/web", Options{Enforce: true})
	if !r.Valid {
		t.Fatalf("relative env_file rejected: %s", r.Summary())
	}
}

func TestValidate_LineNumbers(t *testing.T) {
	body := "services:\n  web:\n    image: nginx\n    privileged: true\n"
	r := Validate(body, "/opt", Options{Enforce: false})
	for _, i := range r.Issues {
		if strings.Contains(i.Message, "privileged") && i.Line != 4 {
			t.Fatalf("privileged issue line = %d, want 4 (%+v)", i.Line, i)
		}
	}
}

func TestSummary(t *testing.T) {
	r := Validate("include:\n  - a.yml\nservices:\n  web:\n    image: nginx\n", "/opt", Options{Enforce: true})
	if !strings.Contains(r.Summary(), "include") {
		t.Fatalf("summary = %q", r.Summary())
	}
}
