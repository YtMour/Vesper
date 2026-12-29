package composeops

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// composeops tests: ref validation (the rootd pre-flight), file resolution
// (jail containment) and the bound helpers (timeout clamps, tail defaults).

func TestValidateProject(t *testing.T) {
	ok := []string{"web", "Web-1", "a.b_c", "my_project", "a", strings.Repeat("x", 63)}
	for _, n := range ok {
		if err := ValidateProject(n); err != nil {
			t.Errorf("%q rejected: %v", n, err)
		}
	}
	bad := []string{"", "-lead", ".dot", "under score", "a/b", "a b", "..", strings.Repeat("x", 64), "a\nb"}
	for _, n := range bad {
		if err := ValidateProject(n); err == nil {
			t.Errorf("%q accepted", n)
		}
	}
}

func TestValidateWorkingDir(t *testing.T) {
	if err := ValidateWorkingDir("/opt/web"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "opt/web", "/opt/../etc", "/opt/web/"} {
		if err := ValidateWorkingDir(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestValidateFileName(t *testing.T) {
	ok := []string{"docker-compose.yml", "compose.yaml", "sub/docker-compose.yml", "a b.yml"}
	for _, n := range ok {
		if err := ValidateFileName(n); err != nil {
			t.Errorf("%q rejected: %v", n, err)
		}
	}
	for _, bad := range []string{"", "/abs.yml", "../x.yml", "a/..", ".", ".."} {
		if err := ValidateFileName(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestResolveFile_Jail(t *testing.T) {
	// relative file name → jail root join (assert on shape: safepath may
	// Abs-fold the root onto the cwd drive on the windows dev host)
	got, err := ResolveFile(ProjectRef{Project: "web", WorkingDir: "/opt/web", FileName: "docker-compose.yml"})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(got) != "docker-compose.yml" || !strings.Contains(got, "web") {
		t.Fatalf("got %q", got)
	}
	// nested relative
	got, err = ResolveFile(ProjectRef{Project: "web", WorkingDir: "/opt/web", FileName: "deploy/prod.yml"})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(got) != "prod.yml" || !strings.Contains(got, "deploy") {
		t.Fatalf("got %q", got)
	}
	// escape via .. → refused (lexical; symlink re-check is safepath's job
	// on the production path, ResolveFile uses the lexical check for the
	// shape gate)
	_, err = ResolveFile(ProjectRef{Project: "web", WorkingDir: "/opt/web", FileName: "../secrets.yml"})
	if err == nil {
		t.Fatal("escape accepted")
	}
}

func TestValidateRef(t *testing.T) {
	good := ProjectRef{Project: "web", WorkingDir: "/opt/web", FileName: "docker-compose.yml"}
	if err := ValidateRef(good); err != nil {
		t.Fatal(err)
	}
	bad := []ProjectRef{
		{Project: "", WorkingDir: "/opt/web", FileName: "a.yml"},
		{Project: "../x", WorkingDir: "/opt/web", FileName: "a.yml"},
		{Project: "web", WorkingDir: "opt/web", FileName: "a.yml"},
		{Project: "web", WorkingDir: "/opt/web", FileName: "/abs.yml"},
	}
	for _, r := range bad {
		if err := ValidateRef(r); err == nil {
			t.Errorf("%+v accepted", r)
		}
	}
}

func TestBoundTimeout(t *testing.T) {
	d, err := BoundTimeout(0, 120, 3600)
	if err != nil || d != 120*time.Second {
		t.Fatalf("0 → %v, %v", d, err)
	}
	d, _ = BoundTimeout(30, 120, 3600)
	if d != 30*time.Second {
		t.Fatalf("30 → %v", d)
	}
	if _, err := BoundTimeout(99999, 120, 3600); err == nil {
		t.Fatal("over-max accepted (reject, not clamp)")
	}
	if _, err := BoundTimeout(-5, 120, 3600); err == nil {
		t.Fatal("negative accepted")
	}
}

func TestBoundTail(t *testing.T) {
	n, err := BoundTail(0)
	if err != nil || n != 200 {
		t.Fatalf("0 → %d, %v", n, err)
	}
	n, _ = BoundTail(5000)
	if n != 5000 {
		t.Fatalf("5000 → %d", n)
	}
	if _, err := BoundTail(99999); err == nil {
		t.Fatal("over-max accepted (reject, not clamp)")
	}
	if _, err := BoundTail(-1); err == nil {
		t.Fatal("negative accepted")
	}
}

func TestCodeError(t *testing.T) {
	e := &CodeError{Code: CodeInvalid, Msg: "boom"}
	if e.VesperErrorCode() != "validation_failed" {
		t.Fatalf("code = %q", e.VesperErrorCode())
	}
	if !strings.Contains(e.Error(), "boom") {
		t.Fatalf("err = %q", e.Error())
	}
}

// TestParsePSJSON_RealShape — the regression this file exists for:
// compose ps --format json emits PascalCase keys and NUMERIC ports;
// a string-typed port field silently empties the whole result.
func TestParsePSJSON_RealShape(t *testing.T) {
	out := `{"Command":"\"/docker-entrypoint.sh\"","ID":"ff47d8dadbdf1234","Image":"nginx:alpine","Labels":"com.docker.compose.project=smoke","Name":"smoke-web-1","Ports":"0.0.0.0:8090->80/tcp","Project":"smoke","Publishers":[{"URL":"0.0.0.0","TargetPort":80,"PublishedPort":8090,"Protocol":"tcp"},{"URL":"::","TargetPort":80,"PublishedPort":8090,"Protocol":"tcp"}],"Service":"web","State":"running","Status":"Up 27 minutes"}`
	rows, err := parsePSJSON(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1 (numeric ports must not break unmarshal)", len(rows))
	}
	r := rows[0]
	if r.Service != "web" || r.State != "running" || r.Image != "nginx:alpine" {
		t.Fatalf("row = %+v", r)
	}
	if !strings.Contains(r.Ports, "8090") {
		t.Fatalf("ports = %q", r.Ports)
	}
}
