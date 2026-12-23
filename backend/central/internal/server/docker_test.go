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
		if sqlDB, err := d.DB(); err == nil {
			sqlDB.Close()
		}
		for _, s := range []string{"-wal", "-shm", "-journal"} {
			_ = os.Remove(dbPath + s)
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

// seedTask plants a task scoped to a server (bypassing the engine).
func seedTask(t *testing.T, env *restEnv, id, scopeServerID, createdBy string) {
	t.Helper()
	var scope *string
	if scopeServerID != "" {
		scope = &scopeServerID
	}
	task := db.Task{
		ID: id, Op: "sys.info", Status: "succeeded", ScopeServerID: scope,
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
