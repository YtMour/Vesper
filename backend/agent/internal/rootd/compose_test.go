package rootd

// compose_test.go — M2.2 compose op family through the real rootd Invoke
// path (registry → admission → intent audit → handler → result audit) with
// a fake composeops.Backend. Coverage: registration of all nine ops, ref
// re-validation before the backend (the rootd-is-the-authority rule),
// timeout/tail bounds, typed error codes, non-zero exit riding back as a
// result, and the intent-first audit pair for destructive ops.

import (
	"context"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/composeops"
)

// fakeComposeBackend is a scriptable composeops.Backend.
type fakeComposeBackend struct {
	projects   []composeops.ProjectRow
	projectsEr error
	services   []composeops.ServiceStatus
	statusEr   error
	actionRes  *composeops.ActionResult
	actionEr   error
	logsRes    *composeops.LogsResult
	writeRes   *composeops.FileWriteResult
	writeEr    error
	report     *composeops.ValidateReport
	calls      []string

	// last records the arguments of the last call.
	lastRef     composeops.ProjectRef
	lastTimeout time.Duration
	lastTail    int64
	lastContent string
	lastPriv    bool
}

func composeTestServer(t *testing.T, b *fakeComposeBackend) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	aw, err := NewAuditWriter(dir, DefaultRotationBytes, DefaultReserveBytes)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(aw.Close)
	reg := NewRootRegistry()
	if err := RegisterComposeOps(reg, b); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(reg, aw, nil)
	return srv, dir
}

func composeInvoke(t *testing.T, srv *Server, op string, params proto.Message) *vespercv1.PrivilegedResponse {
	t.Helper()
	pb, err := proto.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Invoke(context.Background(), &vespercv1.PrivilegedRequest{
		Op: op, Params: pb, IdempotencyKey: "compose-" + op,
	})
	if err != nil {
		t.Fatalf("invoke %s: %v", op, err)
	}
	return resp
}

func ref() composeops.ProjectRef {
	return composeops.ProjectRef{Project: "web", WorkingDir: "/opt/web", FileName: "docker-compose.yml"}
}

func (f *fakeComposeBackend) Projects(context.Context) ([]composeops.ProjectRow, error) {
	f.calls = append(f.calls, "projects")
	return f.projects, f.projectsEr
}
func (f *fakeComposeBackend) Status(_ context.Context, r composeops.ProjectRef) ([]composeops.ServiceStatus, error) {
	f.calls = append(f.calls, "status")
	f.lastRef = r
	return f.services, f.statusEr
}
func (f *fakeComposeBackend) Up(_ context.Context, r composeops.ProjectRef, t time.Duration) (*composeops.ActionResult, error) {
	f.calls = append(f.calls, "up")
	f.lastRef, f.lastTimeout = r, t
	return f.actionRes, f.actionEr
}
func (f *fakeComposeBackend) Down(_ context.Context, r composeops.ProjectRef, t time.Duration) (*composeops.ActionResult, error) {
	f.calls = append(f.calls, "down")
	f.lastRef, f.lastTimeout = r, t
	return f.actionRes, f.actionEr
}
func (f *fakeComposeBackend) Restart(_ context.Context, r composeops.ProjectRef, t time.Duration) (*composeops.ActionResult, error) {
	f.calls = append(f.calls, "restart")
	f.lastRef, f.lastTimeout = r, t
	return f.actionRes, f.actionEr
}
func (f *fakeComposeBackend) Pull(_ context.Context, r composeops.ProjectRef, t time.Duration) (*composeops.ActionResult, error) {
	f.calls = append(f.calls, "pull")
	f.lastRef, f.lastTimeout = r, t
	return f.actionRes, f.actionEr
}
func (f *fakeComposeBackend) Logs(_ context.Context, r composeops.ProjectRef, tail int64) (*composeops.LogsResult, error) {
	f.calls = append(f.calls, "logs")
	f.lastRef, f.lastTail = r, tail
	return f.logsRes, nil
}
func (f *fakeComposeBackend) WriteFile(_ context.Context, r composeops.ProjectRef, content string, priv bool) (*composeops.FileWriteResult, error) {
	f.calls = append(f.calls, "write")
	f.lastRef, f.lastContent, f.lastPriv = r, content, priv
	return f.writeRes, f.writeEr
}
func (f *fakeComposeBackend) ValidateFile(_ context.Context, r composeops.ProjectRef, content string, priv bool) (*composeops.ValidateReport, error) {
	f.calls = append(f.calls, "validate")
	f.lastRef, f.lastContent, f.lastPriv = r, content, priv
	if f.report != nil {
		return f.report, nil
	}
	return &composeops.ValidateReport{Valid: true}, nil
}

// ---- tests ---------------------------------------------------------------------

func TestComposeOps_Registered(t *testing.T) {
	srv, _ := composeTestServer(t, &fakeComposeBackend{})
	for _, op := range []string{
		"compose.project.list", "compose.project.status",
		"compose.project.up", "compose.project.down", "compose.project.restart",
		"compose.project.pull", "compose.project.logs",
		"compose.file.write", "compose.file.validate",
	} {
		if _, ok := srv.reg.Get(op); !ok {
			t.Errorf("op %s not registered", op)
		}
	}
}

func TestCompose_List(t *testing.T) {
	b := &fakeComposeBackend{projects: []composeops.ProjectRow{
		{Name: "web", ContainersTotal: 2, ContainersRunning: 2, WorkingDir: "/opt/web"},
	}}
	srv, _ := composeTestServer(t, b)
	resp := composeInvoke(t, srv, "compose.project.list", &vespercv1.ComposeProjectListRequest{})
	var out vespercv1.ComposeProjectListResponse
	if err := proto.Unmarshal(resp.Result, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Projects) != 1 || out.Projects[0].Name != "web" || out.Projects[0].ContainersRunning != 2 {
		t.Fatalf("out = %+v", out)
	}
}

func TestCompose_Up_DefaultTimeout(t *testing.T) {
	b := &fakeComposeBackend{actionRes: &composeops.ActionResult{Action: "up", ExitCode: 0, Output: "created"}}
	srv, _ := composeTestServer(t, b)
	resp := composeInvoke(t, srv, "compose.project.up", &vespercv1.ComposeProjectUpRequest{
		Project: "web", WorkingDir: "/opt/web", FileName: "docker-compose.yml",
	})
	if b.lastTimeout != 120*time.Second {
		t.Fatalf("default timeout = %v, want 120s", b.lastTimeout)
	}
	var out vespercv1.ComposeActionResult
	proto.Unmarshal(resp.Result, &out)
	if out.Action != "up" || out.ExitCode != 0 || out.Output != "created" {
		t.Fatalf("out = %+v", out)
	}
}

func TestCompose_Up_TimeoutBound(t *testing.T) {
	// == max passes through; > max rejects (BoundTimeout: reject, not clamp).
	b := &fakeComposeBackend{actionRes: &composeops.ActionResult{Action: "up"}}
	srv, _ := composeTestServer(t, b)
	composeInvoke(t, srv, "compose.project.up", &vespercv1.ComposeProjectUpRequest{
		Project: "web", WorkingDir: "/opt/web", FileName: "docker-compose.yml", Timeout: 3600,
	})
	if b.lastTimeout != 3600*time.Second {
		t.Fatalf("max timeout = %v, want 3600s", b.lastTimeout)
	}
	resp := composeInvoke(t, srv, "compose.project.up", &vespercv1.ComposeProjectUpRequest{
		Project: "web", WorkingDir: "/opt/web", FileName: "docker-compose.yml", Timeout: 99999,
	})
	if resp.GetErrorCode() != "validation_failed" {
		t.Fatalf("over-max code = %q, want validation_failed", resp.GetErrorCode())
	}
}

func TestCompose_Down_NoRemoveOrphansAtRootd(t *testing.T) {
	// The rootd-level proof: down reaches the backend with the ref intact
	// (the argv-level "no --remove-orphans" lives in ExecBackend; here the
	// contract is that down is its own op with its own 120s default).
	b := &fakeComposeBackend{actionRes: &composeops.ActionResult{Action: "down"}}
	srv, _ := composeTestServer(t, b)
	composeInvoke(t, srv, "compose.project.down", &vespercv1.ComposeProjectDownRequest{
		Project: "web", WorkingDir: "/opt/web", FileName: "docker-compose.yml",
	})
	if b.lastTimeout != 120*time.Second || b.lastRef.Project != "web" {
		t.Fatalf("last = %+v %v", b.lastRef, b.lastTimeout)
	}
}

func TestCompose_BadRefRejected(t *testing.T) {
	b := &fakeComposeBackend{actionRes: &composeops.ActionResult{Action: "up"}}
	srv, _ := composeTestServer(t, b)
	resp := composeInvoke(t, srv, "compose.project.up", &vespercv1.ComposeProjectUpRequest{
		Project: "../evil", WorkingDir: "/opt/web", FileName: "docker-compose.yml",
	})
	if resp.GetErrorCode() != "validation_failed" {
		t.Fatalf("code = %q (body %s)", resp.GetErrorCode(), resp.GetError())
	}
	if len(b.calls) != 0 {
		t.Fatalf("backend ran despite bad ref: %v", b.calls)
	}
}

func TestCompose_ActionTimeoutCode(t *testing.T) {
	b := &fakeComposeBackend{actionEr: &composeops.CodeError{
		Code: composeops.CodeTimeout, Msg: "web: up timed out",
	}}
	srv, _ := composeTestServer(t, b)
	resp := composeInvoke(t, srv, "compose.project.up", &vespercv1.ComposeProjectUpRequest{
		Project: "web", WorkingDir: "/opt/web", FileName: "docker-compose.yml",
	})
	if resp.GetErrorCode() != "compose_timeout" {
		t.Fatalf("code = %q", resp.GetErrorCode())
	}
}

func TestCompose_NonZeroExitRidesBack(t *testing.T) {
	// B.2 exit semantics: exit!=0 → result with ExitCode, NO error code.
	b := &fakeComposeBackend{actionRes: &composeops.ActionResult{
		Action: "up", ExitCode: 1, Output: "ERROR: failed to start",
	}}
	srv, _ := composeTestServer(t, b)
	resp := composeInvoke(t, srv, "compose.project.up", &vespercv1.ComposeProjectUpRequest{
		Project: "web", WorkingDir: "/opt/web", FileName: "docker-compose.yml",
	})
	if resp.GetErrorCode() != "" {
		t.Fatalf("exit!=0 must not error: %q", resp.GetErrorCode())
	}
	var out vespercv1.ComposeActionResult
	proto.Unmarshal(resp.Result, &out)
	if out.ExitCode != 1 || !strings.Contains(out.Output, "ERROR") {
		t.Fatalf("out = %+v", out)
	}
}

func TestCompose_StatusRows(t *testing.T) {
	b := &fakeComposeBackend{services: []composeops.ServiceStatus{
		{Service: "web", ContainerID: "abc123", State: "running", Ports: "0.0.0.0:80->80/tcp"},
	}}
	srv, _ := composeTestServer(t, b)
	resp := composeInvoke(t, srv, "compose.project.status", &vespercv1.ComposeProjectStatusRequest{
		Project: "web", WorkingDir: "/opt/web", FileName: "docker-compose.yml",
	})
	var out vespercv1.ComposeProjectStatusResponse
	proto.Unmarshal(resp.Result, &out)
	if len(out.Services) != 1 || out.Services[0].Service != "web" || out.Services[0].ContainerId != "abc123" {
		t.Fatalf("out = %+v", out)
	}
}

func TestCompose_LogsTailBound(t *testing.T) {
	b := &fakeComposeBackend{logsRes: &composeops.LogsResult{Logs: "line", Bytes: 4}}
	srv, _ := composeTestServer(t, b)
	composeInvoke(t, srv, "compose.project.logs", &vespercv1.ComposeProjectLogsRequest{
		Project: "web", WorkingDir: "/opt/web", FileName: "docker-compose.yml", Tail: 5000,
	})
	if b.lastTail != 5000 {
		t.Fatalf("tail = %d, want 5000", b.lastTail)
	}
	resp := composeInvoke(t, srv, "compose.project.logs", &vespercv1.ComposeProjectLogsRequest{
		Project: "web", WorkingDir: "/opt/web", FileName: "docker-compose.yml", Tail: 99999,
	})
	if resp.GetErrorCode() != "validation_failed" {
		t.Fatalf("over-max tail code = %q, want validation_failed", resp.GetErrorCode())
	}
}

func TestCompose_FileWrite_AuditPair(t *testing.T) {
	b := &fakeComposeBackend{writeRes: &composeops.FileWriteResult{
		Path: "/opt/web/docker-compose.yml", Bytes: 11, ContentSHA256: "deadbeef",
	}}
	srv, dir := composeTestServer(t, b)
	resp := composeInvoke(t, srv, "compose.file.write", &vespercv1.ComposeFileWriteRequest{
		Project: "web", WorkingDir: "/opt/web", FileName: "docker-compose.yml",
		Content: "services: {}\n", AllowPrivileged: true,
	})
	if b.lastContent != "services: {}\n" || !b.lastPriv {
		t.Fatalf("backend args: content=%q priv=%v", b.lastContent, b.lastPriv)
	}
	var out vespercv1.ComposeFileWriteResponse
	proto.Unmarshal(resp.Result, &out)
	if out.ContentSha256 != "deadbeef" || out.Bytes != 11 {
		t.Fatalf("out = %+v", out)
	}
	// Destructive: intent-first audit pair, sha in the trail, body never
	// in the audit (redacted params or sha-only).
	lines, err := readTrailLines(dir)
	if err != nil {
		t.Fatal(err)
	}
	intents, results, marked := 0, 0, 0
	for _, ln := range lines {
		s := string(ln)
		if strings.Contains(s, `"kind":"intent"`) {
			intents++
		}
		// JSON escapes "<" as \u003c — match the word, not the bracket.
		if strings.Contains(s, "redacted 13 bytes") {
			marked++
		}
		if strings.Contains(s, "compose.file.write") {
			results++
		}
		if strings.Contains(s, "services: {}") {
			t.Fatal("file body leaked into the audit trail")
		}
	}
	if intents < 1 {
		t.Fatalf("no intent audit for destructive op (%d lines)", len(lines))
	}
	if results < 2 {
		t.Fatalf("audit pair incomplete: %d compose.file.write lines", results)
	}
	if marked < 2 {
		t.Fatalf("content not masked in audit (%d redacted lines)", marked)
	}
}

func TestCompose_FileWrite_ValidateReject(t *testing.T) {
	b := &fakeComposeBackend{writeEr: &composeops.CodeError{
		Code: composeops.CodeInvalid, Msg: "file validate: services.web.privileged: true",
	}}
	srv, _ := composeTestServer(t, b)
	resp := composeInvoke(t, srv, "compose.file.write", &vespercv1.ComposeFileWriteRequest{
		Project: "web", WorkingDir: "/opt/web", FileName: "docker-compose.yml",
		Content: "services:\n  web:\n    image: nginx\n    privileged: true\n",
	})
	if resp.GetErrorCode() != "validation_failed" {
		t.Fatalf("code = %q", resp.GetErrorCode())
	}
}

func TestCompose_FileValidate(t *testing.T) {
	b := &fakeComposeBackend{report: &composeops.ValidateReport{Valid: true}}
	srv, _ := composeTestServer(t, b)
	resp := composeInvoke(t, srv, "compose.file.validate", &vespercv1.ComposeFileValidateRequest{
		WorkingDir: "/opt/web", FileName: "docker-compose.yml",
		Content: "services:\n  web:\n    image: nginx\n",
	})
	if resp.GetErrorCode() != "" {
		t.Fatalf("code = %q", resp.GetErrorCode())
	}
	_ = resp
}
