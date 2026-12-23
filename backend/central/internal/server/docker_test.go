package server

// docker_test.go — M2.1 docker REST surface: the task-wrapper contract,
// server-existence ownership anchor, RBAC (docker:read vs docker:admin),
// and the 202-pending shape when no agent settles the task. Engine-level
// duplicate submission and sweeper reconcile live in the taskengine tests;
// the rootd-side matrix lives in agent/internal/rootd/docker_test.go.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
	"github.com/vesper/vesper/backend/central/internal/controlplane"
	"github.com/vesper/vesper/backend/central/internal/db"
	"github.com/vesper/vesper/backend/central/internal/eventbus"
	"github.com/vesper/vesper/backend/central/internal/taskengine"
)

// newDockerEnv wires REST + a real task engine (no sweeper, no connected
// agent — tasks settle as pending, which is exactly the 202 path) and seeds
// two servers for the cross-server scope test.
// doAs issues a request with an explicit cookie (viewer sessions).
func (e *restEnv) doAs(t *testing.T, cookie, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return e.doAsCSRF(t, cookie, "", method, path, body)
}

func (e *restEnv) doAsCSRF(t *testing.T, cookie, csrf, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *strings.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	} else {
		rdr = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("Cookie", cookie)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if csrf != "" {
		req.Header.Set(authsvc.CSRFHeader, csrf)
	}
	rec := httptest.NewRecorder()
	e.eng.ServeHTTP(rec, req)
	return rec
}

func newDockerEnv(t *testing.T) (*restEnv, *taskengine.Engine) {
	t.Helper()
	dir := t.TempDir()
	dbPath := dir + "/docker.db"
	d, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	err = d.AutoMigrate(
		&db.User{}, &db.Role{}, &db.Permission{}, &db.UserRole{}, &db.RolePermission{},
		&db.ServerGrant{}, &db.Session{}, &db.APIKey{},
		&db.Server{}, &db.Agent{}, &db.Enrollment{}, &db.AgentCertificate{},
		&db.AuditLog{}, &db.MetricSample{}, &db.Task{}, &db.TaskLog{},
	)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() {
		// Deterministic WAL removal: Close() can leave the -wal/-shm
		// files behind on Windows (the temp-dir cleanup then races a
		// lingering handle — CI run 51346394502 caught the flake), so
		// retry the removals until they stick.
		if sqlDB, err := d.DB(); err == nil {
			_ = sqlDB.Close()
		}
		for attempt := 0; attempt < 5; attempt++ {
			removed := true
			for _, suf := range []string{"-wal", "-shm", "-journal"} {
				if err := os.Remove(dbPath + suf); err != nil && !os.IsNotExist(err) {
					removed = false
				}
			}
			if removed {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
	auth := authsvc.New(d, time.Hour, false)
	if err := auth.SeedBuiltin("admin", "s3cret"); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// Shrink the wait budgets: with no connected agent every op must reach
	// the 202 path fast.
	dockerReadBudgetSec = 1
	dockerActionBudgetSec = 1
	t.Cleanup(func() {
		dockerReadBudgetSec = 30
		dockerActionBudgetSec = 60
	})

	engine := taskengine.New(d, controlplane.NewRegistry())
	s := New(d, nil, engine, auth, eventbus.New())
	env := &restEnv{db: d, eng: s.Handler()}
	cookie, csrf := loginAs(t, s.Handler(), "admin", "s3cret")
	env.cookie, env.csrf = cookie, csrf

	// Two servers: docker-a (the target) and docker-b (cross-server check).
	for _, id := range []string{"srv-a", "srv-b"} {
		d.Create(&db.Server{ID: id, Name: id})
	}

	// Viewer user (docker:read only via the viewer builtin role).
	var viewerRole db.Role
	d.Where("name = ?", "viewer").First(&viewerRole)
	hash, err := authsvc.HashPassword("viewer-pw")
	if err != nil {
		t.Fatal(err)
	}
	viewer := db.User{ID: newUUID(), Name: "viewer", DisplayName: "Viewer", PasswordHash: hash, Status: "active"}
	d.Create(&viewer)
	d.Create(&db.UserRole{UserID: viewer.ID, RoleID: viewerRole.ID})
	vCookie, vCsrf := loginAs(t, s.Handler(), "viewer", "viewer-pw")
	env.viewerCookie, env.viewerCsrf = vCookie, vCsrf
	return env, engine
}

// ---- tests ---------------------------------------------------------------------

func TestDockerREST_ServerNotFound(t *testing.T) {
	env, _ := newDockerEnv(t)
	rec := env.do(t, http.MethodGet, "/api/v1/servers/ghost/docker/info", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404 (body %s)", rec.Code, rec.Body.String())
	}
}

func TestDockerREST_ReadSucceedsWrapper(t *testing.T) {
	env, _ := newDockerEnv(t)
	// No agent connected → the wrapper must return 202 + task id + poll URL
	// (the no-silent-orphan contract).
	rec := env.do(t, http.MethodGet, "/api/v1/servers/srv-a/docker/info", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("code = %d, want 202 (body %s)", rec.Code, rec.Body.String())
	}
	var out struct {
		TaskID   string `json:"task_id"`
		Status   string `json:"status"`
		Accepted bool   `json:"accepted"`
		Poll     string `json:"poll"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.TaskID == "" || out.Status != "pending" || !out.Accepted || out.Poll == "" {
		t.Fatalf("202 shape: %+v", out)
	}
	// The task row carries the ownership anchor + root privilege.
	var task db.Task
	env.db.First(&task, "id = ?", out.TaskID)
	if task.Op != "docker.info" || task.RunAs != "root" || task.Risk != "read" {
		t.Fatalf("task row: op=%s run_as=%s risk=%s", task.Op, task.RunAs, task.Risk)
	}
	if task.ScopeServerID == nil || *task.ScopeServerID != "srv-a" {
		t.Fatalf("scope: %v", task.ScopeServerID)
	}
}

func TestDockerREST_ListAndTargetRoutes(t *testing.T) {
	env, _ := newDockerEnv(t)
	// list (query param path), inspect (target path), stats (sub-path).
	for _, path := range []string{
		"/api/v1/servers/srv-a/docker/containers?all=true",
		"/api/v1/servers/srv-a/docker/containers/web",
		"/api/v1/servers/srv-a/docker/containers/web/stats",
	} {
		rec := env.do(t, http.MethodGet, path, "")
		if rec.Code != http.StatusAccepted {
			t.Fatalf("%s: code = %d, want 202 (body %s)", path, rec.Code, rec.Body.String())
		}
	}
	// Op names recorded per route.
	var tasks []db.Task
	env.db.Where("op LIKE 'docker.%'").Find(&tasks)
	ops := map[string]bool{}
	for _, tk := range tasks {
		ops[tk.Op] = true
	}
	for _, want := range []string{"docker.container.list", "docker.container.inspect", "docker.container.stats"} {
		if !ops[want] {
			t.Errorf("missing task for %s (have %v)", want, ops)
		}
	}
}

func TestDockerREST_AdminActions(t *testing.T) {
	env, _ := newDockerEnv(t)
	for _, path := range []string{
		"/api/v1/servers/srv-a/docker/containers/web/start",
		"/api/v1/servers/srv-a/docker/containers/web/stop",
		"/api/v1/servers/srv-a/docker/containers/web/restart",
	} {
		rec := env.do(t, http.MethodPost, path, `{"timeout":10}`)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("%s: code = %d, want 202 (body %s)", path, rec.Code, rec.Body.String())
		}
	}
	var start, stop, restart db.Task
	env.db.Where("op = ?", "docker.container.start").First(&start)
	env.db.Where("op = ?", "docker.container.stop").First(&stop)
	env.db.Where("op = ?", "docker.container.restart").First(&restart)
	if start.Risk != "write" || start.RunAs != "root" {
		t.Fatalf("start row: risk=%s run_as=%s", start.Risk, start.RunAs)
	}
	// The timeout param rode through protojson validation into params.
	if string(stop.Params) == "" || restart.Params == nil {
		t.Fatal("params missing")
	}
}

func TestDockerREST_RBAC(t *testing.T) {
	env, _ := newDockerEnv(t)

	// Viewer: docker:read → info passes RBAC (202 pending path).
	rec := env.doAs(t, env.viewerCookie, http.MethodGet, "/api/v1/servers/srv-a/docker/info", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("viewer info: code = %d, want 202 (body %s)", rec.Code, rec.Body.String())
	}

	// Viewer: POST start → docker:admin required → 403.
	rec = env.doAs(t, env.viewerCookie, http.MethodPost,
		"/api/v1/servers/srv-a/docker/containers/web/start", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer start: code = %d, want 403 (body %s)", rec.Code, rec.Body.String())
	}
}

func TestDockerREST_CrossServerScope(t *testing.T) {
	env, _ := newDockerEnv(t)
	// The same container op against server B must scope to B — the
	// ownership anchor. (Resource-level cross-server isolation is
	// structural: the op executes only on the scoped server's agent.)
	rec := env.do(t, http.MethodPost, "/api/v1/servers/srv-b/docker/containers/web/restart", `{"timeout":5}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("code = %d, want 202 (body %s)", rec.Code, rec.Body.String())
	}
	var out struct {
		TaskID string `json:"task_id"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	var task db.Task
	env.db.First(&task, "id = ?", out.TaskID)
	if task.ScopeServerID == nil || *task.ScopeServerID != "srv-b" {
		t.Fatalf("scope: %v, want srv-b", task.ScopeServerID)
	}
}

// ---- P1 review: task polling authorization ---------------------------------------

// seedTask plants a SUCCEEDED task scoped to a server (bypassing the
// engine). Cancel tests need a live task — they use seedLiveTask.
func seedTask(t *testing.T, env *restEnv, id, scopeServerID, createdBy string) {
	t.Helper()
	seedTaskStatus(t, env, id, scopeServerID, createdBy, "succeeded")
}

func seedTaskStatus(t *testing.T, env *restEnv, id, scopeServerID, createdBy, status string) {
	t.Helper()
	var scope *string
	if scopeServerID != "" {
		scope = &scopeServerID
	}
	task := db.Task{
		ID: id, Op: "sys.info", Status: status, ScopeServerID: scope,
		IdempotencyKey: "seed-" + id, CreatedBy: createdBy,
		Result: []byte(`{"hostname":"x"}`),
	}
	if err := env.db.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
}

// addUserWithRole creates a user bound to a named builtin role and returns
// (cookie, csrf).
func addUserWithRole(t *testing.T, env *restEnv, name, role string) (string, string) {
	t.Helper()
	var r db.Role
	env.db.Where("name = ?", role).First(&r)
	hash, err := authsvc.HashPassword(name + "-pw")
	if err != nil {
		t.Fatal(err)
	}
	u := db.User{ID: newUUID(), Name: name, DisplayName: name, PasswordHash: hash, Status: "active"}
	env.db.Create(&u)
	env.db.Create(&db.UserRole{UserID: u.ID, RoleID: r.ID})
	cookie, csrf := loginAs(t, env.eng, name, name+"-pw")
	return cookie, csrf
}

func TestTaskPolling_ScopeAuthorization(t *testing.T) {
	env, _ := newDockerEnv(t)

	// Seed two scoped tasks.
	seedTask(t, env, "task-srva", "srv-a", "admin")
	seedTask(t, env, "task-srvb", "srv-b", "admin")
	seedTask(t, env, "task-system", "", "system")

	// Viewer (no grants): only the unscoped system task.
	vCookie, vCsrf := addUserWithRole(t, env, "poll-viewer", "viewer")
	rec := env.doAs(t, vCookie, http.MethodGet, "/api/v1/tasks/task-srva", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("viewer task-srva: %d, want 404 (task id must not be a credential)", rec.Code)
	}
	_ = vCsrf
	rec = env.doAs(t, vCookie, http.MethodGet, "/api/v1/tasks/task-system", "")
	if rec.Code != http.StatusOK {
		t.Errorf("viewer task-system: %d, want 200", rec.Code)
	}

	// Viewer WITH a grant on srv-a: task-srva readable, task-srvb not.
	viewerUID := userIDOf(t, env, "poll-viewer")
	env.db.Create(&db.ServerGrant{
		ID: newUUID(), UserID: &viewerUID,
		ServerID: strPtrS("srv-a"), Role: "viewer",
	})
	rec = env.doAs(t, vCookie, http.MethodGet, "/api/v1/tasks/task-srva", "")
	if rec.Code != http.StatusOK {
		t.Errorf("granted viewer task-srva: %d, want 200", rec.Code)
	}
	rec = env.doAs(t, vCookie, http.MethodGet, "/api/v1/tasks/task-srvb", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("granted viewer task-srvb: %d, want 404", rec.Code)
	}

	// Second user (operator, no grants): nothing scoped.
	oCookie, _ := addUserWithRole(t, env, "poll-op", "operator")
	rec = env.doAs(t, oCookie, http.MethodGet, "/api/v1/tasks/task-srva", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("operator no-grant task-srva: %d, want 404", rec.Code)
	}
	rec = env.doAs(t, oCookie, http.MethodGet, "/api/v1/tasks/task-srvb", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("operator no-grant task-srvb: %d, want 404", rec.Code)
	}
	// Grant operator on srv-b.
	opUID := userIDOf(t, env, "poll-op")
	env.db.Create(&db.ServerGrant{
		ID: newUUID(), UserID: &opUID,
		ServerID: strPtrS("srv-b"), Role: "operator",
	})
	rec = env.doAs(t, oCookie, http.MethodGet, "/api/v1/tasks/task-srvb", "")
	if rec.Code != http.StatusOK {
		t.Errorf("granted operator task-srvb: %d, want 200", rec.Code)
	}
	// ...and the list route honours the same filter.
	rec = env.doAs(t, oCookie, http.MethodGet, "/api/v1/tasks?server_id=srv-a", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list: %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "task-srva") {
		t.Errorf("list leaked srv-a task to srv-b-granted operator: %s", rec.Body.String())
	}
}

func userIDOf(t *testing.T, env *restEnv, name string) string {
	t.Helper()
	var u db.User
	env.db.Where("name = ?", name).First(&u)
	return u.ID
}

func strPtrS(s string) *string { return &s }

// TestDockerREST_DuplicateSubmission: two identical POSTs create two tasks
// (each REST request is a deliberate action — dedupe happens at the engine
// idempotency-key layer for RETRIES, not across user requests). The docker
// side-effect count is bounded by the op semantics: the second task's rootd
// run reports already=true (pre-check) or absorbs a typed conflict, so the
// daemon sees at most one real transition.
func TestDockerREST_DuplicateSubmission(t *testing.T) {
	env, _ := newDockerEnv(t)

	var ids []string
	for i := 0; i < 2; i++ {
		rec := env.doAsCSRF(t, env.cookie, env.csrf, http.MethodPost,
			"/api/v1/servers/srv-a/docker/containers/web/start", `{"x":1}`)
		if rec.Code != http.StatusAccepted && rec.Code != http.StatusOK {
			t.Fatalf("start %d: %d %s", i, rec.Code, rec.Body.String())
		}
		var body map[string]any
		json.Unmarshal(rec.Body.Bytes(), &body)
		id, _ := body["task_id"].(string)
		ids = append(ids, id)
	}
	if ids[0] == ids[1] || ids[0] == "" || ids[1] == "" {
		t.Fatalf("two tasks expected, distinct ids: %v", ids)
	}
	var count int64
	env.db.Model(&db.Task{}).Where("op = ? AND scope_server_id = ?",
		"docker.container.start", "srv-a").Count(&count)
	if count != 2 {
		t.Errorf("task rows: %d, want 2", count)
	}
}

// TestTaskPolling_AdminExplicitGlobalRead: the admin builtin holds
// tasks:read:all (the EXPLICIT global grant — final review item 2) and
// reads every scoped task with zero ServerGrants. operator (no tasks:read:
// all, no grants) reads only the system task.
func TestTaskPolling_AdminExplicitGlobalRead(t *testing.T) {
	env, _ := newDockerEnv(t)

	seedTask(t, env, "task-srva", "srv-a", "admin")
	seedTask(t, env, "task-system", "", "system")

	// env.cookie is the bootstrap admin (owner role via SeedBuiltin).
	rec := env.doAs(t, env.cookie, http.MethodGet, "/api/v1/tasks/task-srva", "")
	if rec.Code != http.StatusOK {
		t.Errorf("admin task-srva: %d, want 200 (tasks:read:all)", rec.Code)
	}
	// A second owner-less admin-shaped user is overkill; the operator case
	// is covered by TestTaskPolling_ScopeAuthorization. Assert the admin
	// list shows the scoped task.
	rec = env.doAs(t, env.cookie, http.MethodGet, "/api/v1/tasks", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "task-srva") {
		t.Errorf("admin list: %d %s", rec.Code, rec.Body.String())
	}
}

// TestDockerREST_InspectResultNoSecrets wires a fake agent completion:
// the wrapper's poll loop reads the task row, so a goroutine flips the
// inspect task to succeeded with a DTO-shaped result and the REST response
// is asserted secret-free end to end (task result → REST body).
func TestDockerREST_InspectResultNoSecrets(t *testing.T) {
	env, _ := newDockerEnv(t)

	// Fake agent completion: the first docker.container.inspect task that
	// appears gets a succeeded result carrying the DTO JSON.
	done := make(chan struct{})
	go func() {
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			var task db.Task
			err := env.db.Where("op = ?", "docker.container.inspect").
				Order("created_at DESC").First(&task).Error
			if err == nil && task.Status != "succeeded" {
				task.Status = "succeeded"
				task.Result = []byte(`{"target":"web","container_id":"c1","inspect":{"id":"c1","name":"web","image":"postgres:16","state":"running","status":"running","working_dir":"/var/lib/postgresql/data","ports":["5432:5432/tcp"],"mounts":[{"type":"volume","name":"pgdata","source":"/var/lib/docker/volumes/pgdata/_data","destination":"/var/lib/postgresql/data","mode":"rw"}],"networks":[{"name":"bridge","network_id":"n1","ip_address":"172.17.0.2"}]}}`)
				env.db.Save(&task)
				close(done)
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		close(done)
	}()

	rec := env.doAs(t, env.cookie, http.MethodGet,
		"/api/v1/servers/srv-a/docker/containers/web", "")
	<-done
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	body := strings.ToLower(rec.Body.String())
	// The DTO carries no startup args and no secrets; the fake result
	// above is DTO-shaped, so the whole REST body must be free of:
	for _, leak := range []string{
		"cmd", "entrypoint", "args", // startup-arg fields absent from the DTO
	} {
		if strings.Contains(body, `"`+leak+`"`) {
			t.Errorf("startup-arg field leaked into REST: %q", leak)
		}
	}
	// And the secret needles never appear (they live in Env/Cmd of the
	// raw inspect — the DTO projection dropped them at rootd).
	for _, leak := range []string{
		"password=secret", "tok_live", "api-key=secret", "pgpass",
	} {
		if strings.Contains(body, leak) {
			t.Errorf("secret leaked into REST response: %q", leak)
		}
	}
	// Basic container info survives.
	if !strings.Contains(body, `"name":"web"`) || !strings.Contains(body, `"image":"postgres:16"`) {
		t.Errorf("basics lost: %s", rec.Body.String())
	}
}

// ---- Closure round P1-1: task cancel scope authorization ------------------------

// TestTaskCancel_ScopeAuthorization: cancel carries the read path's scope
// rule. operator with a srv-a grant cancels srv-a's task; the same operator
// gets 404 on srv-b's; an operator with no grants cancels nothing scoped.
func TestTaskCancel_ScopeAuthorization(t *testing.T) {
	env, _ := newDockerEnv(t)

	seedTaskStatus(t, env, "cancel-srva", "srv-a", "admin", "running")
	seedTaskStatus(t, env, "cancel-srvb", "srv-b", "admin", "running")

	// Operator WITH a srv-a grant.
	opCookie, opCsrf := addUserWithRole(t, env, "cancel-op", "operator")
	opUID := userIDOf(t, env, "cancel-op")
	env.db.Create(&db.ServerGrant{
		ID: newUUID(), UserID: &opUID, ServerID: strPtrS("srv-a"), Role: "operator",
	})
	rec := env.doAsCSRF(t, opCookie, opCsrf, http.MethodPost, "/api/v1/tasks/cancel-srva/cancel", "")
	if rec.Code != http.StatusOK {
		t.Errorf("granted operator cancel srv-a: %d %s, want 200", rec.Code, rec.Body.String())
	}
	rec = env.doAsCSRF(t, opCookie, opCsrf, http.MethodPost, "/api/v1/tasks/cancel-srvb/cancel", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("granted operator cancel srv-b: %d, want 404 (no existence leak)", rec.Code)
	}
	var srvb db.Task
	env.db.First(&srvb, "id = ?", "cancel-srvb")
	if srvb.Status == "cancelled" {
		t.Error("srv-b task was cancelled despite 404")
	}

	// Operator with NO grants cancels nothing scoped.
	op2Cookie, op2Csrf := addUserWithRole(t, env, "cancel-op2", "operator")
	seedTaskStatus(t, env, "cancel-srva2", "srv-a", "admin", "running")
	rec = env.doAsCSRF(t, op2Cookie, op2Csrf, http.MethodPost, "/api/v1/tasks/cancel-srva2/cancel", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("no-grant operator cancel: %d, want 404", rec.Code)
	}
	// Boundary-check round: a SYSTEM task is a GLOBAL object — the
	// no-grant operator gets 404 here too (the pre-boundary behaviour
	// leaked a 200 via the read rule). cancel:all is the only grant-free
	// path; the positive case lives in TestTaskCancel_SystemTaskBoundary.
	seedTaskStatus(t, env, "cancel-system", "", "system", "running")
	rec = env.doAsCSRF(t, op2Cookie, op2Csrf, http.MethodPost, "/api/v1/tasks/cancel-system/cancel", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("no-grant operator cancel system task: %d, want 404 (grant is not global cancel)", rec.Code)
	}
}

// TestTaskCancel_ReadAllDoesNotImplyCancel: a user holding
// tasks:read:all but NOT tasks:cancel:all cannot cancel — the cancel route
// is gated by tasks:cancel (which the custom role below holds) and the
// scope rule; conversely a tasks:cancel:all holder cancels anywhere.
func TestTaskCancel_ReadAllDoesNotImplyCancel(t *testing.T) {
	env, _ := newDockerEnv(t)
	seedTaskStatus(t, env, "ra-srva", "srv-a", "admin", "running")

	// Custom role: tasks:read + tasks:read:all + tasks:cancel, NO
	// tasks:cancel:all, NO grants.
	env.db.Create(&db.Role{ID: newUUID(), Name: "readonly-all", Builtin: false})
	var role db.Role
	env.db.Where("name = ?", "readonly-all").First(&role)
	for _, code := range []string{"tasks:read", "tasks:read:all", "tasks:cancel"} {
		var perm db.Permission
		env.db.Where("code = ?", code).First(&perm)
		env.db.Create(&db.RolePermission{RoleID: role.ID, PermissionID: perm.ID})
	}
	hash, _ := authsvc.HashPassword("ra-pw")
	u := db.User{ID: newUUID(), Name: "read-all-user", DisplayName: "RA", PasswordHash: hash, Status: "active"}
	env.db.Create(&u)
	env.db.Create(&db.UserRole{UserID: u.ID, RoleID: role.ID})
	cookie, csrf := loginAs(t, env.eng, "read-all-user", "ra-pw")

	// tasks:read:all gives global READ but the scope rule for cancel is
	// the same grants map — no grants → scoped task needs the explicit
	// tasks:cancel:all → 404.
	rec := env.doAsCSRF(t, cookie, csrf, http.MethodPost, "/api/v1/tasks/ra-srva/cancel", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("read:all without cancel:all: %d, want 404", rec.Code)
	}
	// Read still works (the read path is unaffected).
	rec = env.doAs(t, cookie, http.MethodGet, "/api/v1/tasks/ra-srva", "")
	if rec.Code != http.StatusOK {
		t.Errorf("read:all detail: %d, want 200", rec.Code)
	}

	// A second user WITH tasks:cancel:all cancels the same task.
	env.db.Create(&db.RolePermission{RoleID: role.ID, PermissionID: func() db.Permission {
		var perm db.Permission
		env.db.Where("code = ?", "tasks:cancel:all").First(&perm)
		return perm
	}().ID})
	// Re-login not needed (perms resolve per request).
	rec = env.doAsCSRF(t, cookie, csrf, http.MethodPost, "/api/v1/tasks/ra-srva/cancel", "")
	if rec.Code != http.StatusOK {
		t.Errorf("cancel:all holder: %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
}

// ---- Closure round P1-2: unscoped task isolation --------------------------------

// TestUnscopedTask_Isolation: user-created unscoped tasks are creator-only;
// system tasks follow the system visibility policy; tasks:read:all reads
// everything by the explicit rule.
func TestUnscopedTask_Isolation(t *testing.T) {
	env, _ := newDockerEnv(t)

	// User A creates an unscoped task (via the REST create route — the
	// engine stores created_by = principal name).
	aCookie, aCsrf := addUserWithRole(t, env, "iso-a", "operator")
	rec := env.doAsCSRF(t, aCookie, aCsrf, http.MethodPost, "/api/v1/tasks",
		`{"op":"sys.info","params":{}}`)
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("A create: %d %s", rec.Code, rec.Body.String())
	}
	var created map[string]any
	json.Unmarshal(rec.Body.Bytes(), &created)
	taskID, _ := created["id"].(string)
	if taskID == "" {
		t.Fatalf("no task id: %s", rec.Body.String())
	}
	// created_by must be A's name (the ownership anchor).
	var task db.Task
	env.db.First(&task, "id = ?", taskID)
	if task.ScopeServerID != nil || task.CreatedBy != "iso-a" {
		t.Fatalf("task anchors: scope=%v created_by=%q", task.ScopeServerID, task.CreatedBy)
	}

	// User B (also viewer, no grants): cannot read A's unscoped task.
	bCookie, _ := addUserWithRole(t, env, "iso-b", "viewer")
	rec = env.doAs(t, bCookie, http.MethodGet, "/api/v1/tasks/"+taskID, "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("B reads A's unscoped task: %d, want 404", rec.Code)
	}
	// B's list must not contain A's task.
	rec = env.doAs(t, bCookie, http.MethodGet, "/api/v1/tasks", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("B list: %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), taskID) {
		t.Error("B's list leaked A's unscoped task")
	}
	// A reads their own task.
	rec = env.doAs(t, aCookie, http.MethodGet, "/api/v1/tasks/"+taskID, "")
	if rec.Code != http.StatusOK {
		t.Errorf("A reads own: %d, want 200", rec.Code)
	}
	// A's list contains it.
	rec = env.doAs(t, aCookie, http.MethodGet, "/api/v1/tasks", "")
	if !strings.Contains(rec.Body.String(), taskID) {
		t.Error("A's list lost their own task")
	}

	// System task: visible to B too (the system visibility policy).
	seedTask(t, env, "iso-system", "", "system")
	rec = env.doAs(t, bCookie, http.MethodGet, "/api/v1/tasks/iso-system", "")
	if rec.Code != http.StatusOK {
		t.Errorf("B reads system task: %d, want 200", rec.Code)
	}
	rec = env.doAs(t, bCookie, http.MethodGet, "/api/v1/tasks", "")
	if !strings.Contains(rec.Body.String(), "iso-system") {
		t.Error("B's list lost the system task")
	}

	// tasks:read:all user reads everything by the explicit rule.
	adminCookie := env.cookie
	rec = env.doAs(t, adminCookie, http.MethodGet, "/api/v1/tasks/"+taskID, "")
	if rec.Code != http.StatusOK {
		t.Errorf("admin reads A's unscoped task: %d, want 200", rec.Code)
	}
}

// ---- Boundary-check round: system-task cancel + created_by trust -----------------

// TestTaskCancel_SystemTaskBoundary: a system/cron task is a GLOBAL object
// — a server grant does not confer cancel authority over it, only the
// explicit tasks:cancel:all does (or creatorship of one's own unscoped
// task). read:all never implies cancel.
func TestTaskCancel_SystemTaskBoundary(t *testing.T) {
	env, _ := newDockerEnv(t)

	// Operator WITH a srv-a grant: scoped cancel works, but the SYSTEM
	// task must now 404 (the pre-fix behaviour leaked a 200).
	opCookie, opCsrf := addUserWithRole(t, env, "bnd-op", "operator")
	opUID := userIDOf(t, env, "bnd-op")
	env.db.Create(&db.ServerGrant{
		ID: newUUID(), UserID: &opUID, ServerID: strPtrS("srv-a"), Role: "operator",
	})
	seedTaskStatus(t, env, "bnd-srva", "srv-a", "admin", "running")
	seedTaskStatus(t, env, "bnd-system", "", "system", "running")

	rec := env.doAsCSRF(t, opCookie, opCsrf, http.MethodPost, "/api/v1/tasks/bnd-srva/cancel", "")
	if rec.Code != http.StatusOK {
		t.Errorf("granted operator scoped cancel: %d, want 200", rec.Code)
	}
	rec = env.doAsCSRF(t, opCookie, opCsrf, http.MethodPost, "/api/v1/tasks/bnd-system/cancel", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("granted operator cancel system task: %d, want 404 (grant is not global cancel)", rec.Code)
	}
	var sysTask db.Task
	env.db.First(&sysTask, "id = ?", "bnd-system")
	if sysTask.Status == "cancelled" {
		t.Error("system task was cancelled despite 404")
	}

	// tasks:read:all WITHOUT cancel:all: still cannot cancel the system
	// task (custom role: tasks:read + tasks:read:all + tasks:cancel).
	env.db.Create(&db.Role{ID: newUUID(), Name: "bnd-readall", Builtin: false})
	var role db.Role
	env.db.Where("name = ?", "bnd-readall").First(&role)
	for _, code := range []string{"tasks:read", "tasks:read:all", "tasks:cancel"} {
		var perm db.Permission
		env.db.Where("code = ?", code).First(&perm)
		env.db.Create(&db.RolePermission{RoleID: role.ID, PermissionID: perm.ID})
	}
	hash, _ := authsvc.HashPassword("bnd-pw")
	u := db.User{ID: newUUID(), Name: "bnd-reader", DisplayName: "BND", PasswordHash: hash, Status: "active"}
	env.db.Create(&u)
	env.db.Create(&db.UserRole{UserID: u.ID, RoleID: role.ID})
	raCookie, raCsrf := loginAs(t, env.eng, "bnd-reader", "bnd-pw")

	rec = env.doAsCSRF(t, raCookie, raCsrf, http.MethodPost, "/api/v1/tasks/bnd-system/cancel", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("read:all cancel system task: %d, want 404", rec.Code)
	}
	// Read visibility is unaffected (the system task read policy).
	rec = env.doAs(t, raCookie, http.MethodGet, "/api/v1/tasks/bnd-system", "")
	if rec.Code != http.StatusOK {
		t.Errorf("read:all system task read: %d, want 200", rec.Code)
	}

	// tasks:cancel:all holder cancels the system task.
	var cancelAll db.Permission
	env.db.Where("code = ?", "tasks:cancel:all").First(&cancelAll)
	env.db.Create(&db.RolePermission{RoleID: role.ID, PermissionID: cancelAll.ID})
	rec = env.doAsCSRF(t, raCookie, raCsrf, http.MethodPost, "/api/v1/tasks/bnd-system/cancel", "")
	if rec.Code != http.StatusOK {
		t.Errorf("cancel:all holder system cancel: %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
}

// TestTaskCancel_CreatorOwnUnscoped: a user's OWN unscoped task stays
// cancellable by its creator (no cancel:all needed) — cancel authority over
// one's own task follows the creator branch.
func TestTaskCancel_CreatorOwnUnscoped(t *testing.T) {
	env, _ := newDockerEnv(t)

	// User A (operator) creates an unscoped task via REST.
	aCookie, aCsrf := addUserWithRole(t, env, "own-a", "operator")
	rec := env.doAsCSRF(t, aCookie, aCsrf, http.MethodPost, "/api/v1/tasks",
		`{"op":"sys.info","params":{}}`)
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("A create: %d %s", rec.Code, rec.Body.String())
	}
	var created map[string]any
	json.Unmarshal(rec.Body.Bytes(), &created)
	taskID, _ := created["id"].(string)

	// The task is pending (no agent) — A cancels their own: 200.
	rec = env.doAsCSRF(t, aCookie, aCsrf, http.MethodPost, "/api/v1/tasks/"+taskID+"/cancel", "")
	if rec.Code != http.StatusOK {
		t.Errorf("A cancels own unscoped: %d %s, want 200", rec.Code, rec.Body.String())
	}

	// User B (operator, no grants): another user's unscoped task → 404.
	bCookie, bCsrf := addUserWithRole(t, env, "own-b", "operator")
	seedTaskStatus(t, env, "own-b-sys", "", "system", "running")
	rec = env.doAsCSRF(t, bCookie, bCsrf, http.MethodPost, "/api/v1/tasks/own-b-sys/cancel", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("B cancels system task: %d, want 404", rec.Code)
	}
}

// TestTaskCreate_CreatedByNotForgeable: the create route takes created_by
// from the authenticated principal only — a request-body "created_by" or
// "scope_server_id" trick cannot smuggle system/cron origin or ownership.
func TestTaskCreate_CreatedByNotForgeable(t *testing.T) {
	env, _ := newDockerEnv(t)

	// Operator A forges created_by=system + created_by=cron in the body.
	aCookie, aCsrf := addUserWithRole(t, env, "forge-a", "operator")
	for _, forged := range []string{`{"op":"sys.info","params":{},"created_by":"system"}`,
		`{"op":"sys.info","params":{},"created_by":"cron"}`} {
		rec := env.doAsCSRF(t, aCookie, aCsrf, http.MethodPost, "/api/v1/tasks", forged)
		if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
			t.Fatalf("forge create: %d %s", rec.Code, rec.Body.String())
		}
		var created map[string]any
		json.Unmarshal(rec.Body.Bytes(), &created)
		id, _ := created["id"].(string)
		var task db.Task
		env.db.First(&task, "id = ?", id)
		if task.CreatedBy != "forge-a" {
			t.Errorf("forged created_by=%q stuck, want forge-a", task.CreatedBy)
		}
		if isSystemCreator(task.CreatedBy) {
			t.Errorf("task identified as system: %q", task.CreatedBy)
		}
	}

	// The forged tasks are creator-only for OTHER users: B cannot read
	// A's forged tasks (they are not system tasks).
	bCookie, _ := addUserWithRole(t, env, "forge-b", "operator")
	var tasks []db.Task
	env.db.Where("created_by = ?", "forge-a").Find(&tasks)
	if len(tasks) != 2 {
		t.Fatalf("seed: %d", len(tasks))
	}
	for _, task := range tasks {
		rec := env.doAs(t, bCookie, http.MethodGet, "/api/v1/tasks/"+task.ID, "")
		if rec.Code != http.StatusNotFound {
			t.Errorf("B reads forged task %s: %d, want 404", task.ID, rec.Code)
		}
	}
	// A reads their own.
	for _, task := range tasks {
		rec := env.doAs(t, aCookie, http.MethodGet, "/api/v1/tasks/"+task.ID, "")
		if rec.Code != http.StatusOK {
			t.Errorf("A reads own forged task: %d, want 200", rec.Code)
		}
	}
}

// TestTaskCreateTimeoutValidation — M2.1.1 §四: the REST `timeout` field
// binds the engine deadline (seconds). 0/omitted leaves the task without a
// deadline; a positive value sets tasks.deadline for the sweeper. The route
// rejects out-of-range values at the door: a negative would silently mean
// "no deadline" (the engine only sets a deadline when > 0) and an absurd
// one would pin a deadline for years. Idempotency semantics are untouched —
// validation runs before CreateTask, replay still returns 200.
func TestTaskCreateTimeoutValidation(t *testing.T) {
	env, _ := newDockerEnv(t)

	cases := []struct {
		name     string
		body     string
		wantCode int
	}{
		{"negative rejected", `{"op":"docker.info","timeout":-1}`, http.StatusBadRequest},
		{"above max rejected", `{"op":"docker.info","timeout":86401}`, http.StatusBadRequest},
		{"zero accepted (no deadline)", `{"op":"docker.info","timeout":0}`, http.StatusCreated},
		{"omitted accepted", `{"op":"docker.info"}`, http.StatusCreated},
		{"30s accepted", `{"op":"docker.info","timeout":30}`, http.StatusCreated},
		{"max accepted", `{"op":"docker.info","timeout":86400}`, http.StatusCreated},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.doAsCSRF(t, env.cookie, env.csrf, http.MethodPost, "/api/v1/tasks", tc.body)
			if rec.Code != tc.wantCode {
				t.Fatalf("%s: code %d body %s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}

	// The accepted 30s task carries timeout + deadline in the row; a
	// deadline-less task stays deadline-less.
	rec := env.doAsCSRF(t, env.cookie, env.csrf, http.MethodPost, "/api/v1/tasks", `{"op":"docker.info","timeout":30}`)
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	var task db.Task
	env.db.First(&task, "id = ?", created.ID)
	if task.Timeout != 30 {
		t.Errorf("timeout = %d, want 30", task.Timeout)
	}
	if task.Deadline == nil {
		t.Error("deadline not set for timeout=30")
	}

	rec = env.doAsCSRF(t, env.cookie, env.csrf, http.MethodPost, "/api/v1/tasks", `{"op":"docker.info"}`)
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	var task2 db.Task
	env.db.First(&task2, "id = ?", created.ID)
	if task2.Deadline != nil {
		t.Error("deadline set for timeout=0, want none")
	}

	// Idempotency replay still 200 with the same key.
	keyBody := `{"op":"docker.info","timeout":30,"idempotency_key":"timeout-replay-1"}`
	rec = env.doAsCSRF(t, env.cookie, env.csrf, http.MethodPost, "/api/v1/tasks", keyBody)
	if rec.Code != http.StatusCreated {
		t.Fatalf("first keyed create: %d", rec.Code)
	}
	rec = env.doAsCSRF(t, env.cookie, env.csrf, http.MethodPost, "/api/v1/tasks", keyBody)
	if rec.Code != http.StatusOK {
		t.Errorf("replay code %d, want 200", rec.Code)
	}
}
