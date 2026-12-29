package server

// compose_test.go — M2.2 compose REST surface: registry CRUD, the merged
// project list contract, the task-wrapper shape (202 with no agent), the
// write→version chain (settle goroutine flips the task mid-wait), RBAC
// (compose:read vs compose:admin) and rollback. Engine internals and the
// rootd-side matrix live in taskengine/rootd tests.

import (
	"encoding/json"
	"net/http"
	"os"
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

func newComposeEnv(t *testing.T) (*restEnv, *taskengine.Engine) {
	t.Helper()
	dir := t.TempDir()
	dbPath := dir + "/compose.db"
	d, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	err = d.AutoMigrate(
		&db.User{}, &db.Role{}, &db.Permission{}, &db.UserRole{}, &db.RolePermission{},
		&db.ServerGrant{}, &db.Session{}, &db.APIKey{},
		&db.Server{}, &db.Agent{}, &db.Enrollment{}, &db.AgentCertificate{},
		&db.AuditLog{}, &db.MetricSample{}, &db.Task{}, &db.TaskLog{},
		&db.ComposeProject{}, &db.ComposeFileVersion{},
	)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := d.DB(); err == nil {
			_ = sqlDB.Close()
		}
		for attempt := 0; attempt < 5; attempt++ {
			removed := true
			for _, suf := range []string{"-wal", "-shm", "-journal"} {
				if err := removeIfExists(dbPath + suf); err != nil {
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
	// Shrink the wait budgets (no connected agent → fast 202 path).
	composeReadBudgetSec = 1
	composeActionBudgetSec = 1
	composePullBudgetSec = 1
	composeWriteBudgetSec = 1
	t.Cleanup(func() {
		composeReadBudgetSec = 30
		composeActionBudgetSec = 150
		composePullBudgetSec = 660
		composeWriteBudgetSec = 60
	})

	engine := taskengine.New(d, controlplane.NewRegistry())
	s := New(d, nil, engine, auth, eventbus.New())
	env := &restEnv{db: d, eng: s.Handler()}
	cookie, csrf := loginAs(t, s.Handler(), "admin", "s3cret")
	env.cookie, env.csrf = cookie, csrf

	d.Create(&db.Server{ID: "srv-a", Name: "srv-a"})
	// The registered project every :project route resolves against.
	d.Create(&db.ComposeProject{
		ID: "cp-1", ServerID: "srv-a", Name: "web",
		WorkingDir: "/opt/web", FileName: "docker-compose.yml", Status: "registered",
	})

	// Viewer (compose:read via the viewer builtin role).
	var viewerRole db.Role
	d.Where("name = ?", "viewer").First(&viewerRole)
	hash, _ := authsvc.HashPassword("viewer-pw")
	viewer := db.User{ID: newUUID(), Name: "viewer", DisplayName: "Viewer", PasswordHash: hash, Status: "active"}
	d.Create(&viewer)
	d.Create(&db.UserRole{UserID: viewer.ID, RoleID: viewerRole.ID})
	vCookie, vCsrf := loginAs(t, s.Handler(), "viewer", "viewer-pw")
	env.viewerCookie, env.viewerCsrf = vCookie, vCsrf
	return env, engine
}

// settleFirstTask flips the first pending task with the given op to
// succeeded with the given result JSON — the fake agent, at REST level.
func settleFirstTask(env *restEnv, op string, result string) {
	go func() {
		for i := 0; i < 60; i++ {
			var tasks []db.Task
			env.db.Where("op = ? AND status = ?", op, "pending").Find(&tasks)
			if len(tasks) > 0 {
				env.db.Model(&db.Task{}).Where("id = ?", tasks[0].ID).Updates(map[string]any{
					"status": "succeeded", "finished_at": time.Now(), "result": result,
				})
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
}

// ---- registry -----------------------------------------------------------------

func TestComposeREST_ServerNotFound(t *testing.T) {
	env, _ := newComposeEnv(t)
	rec := env.do(t, http.MethodGet, "/api/v1/servers/ghost/compose/projects", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404 (body %s)", rec.Code, rec.Body.String())
	}
}

func TestComposeREST_RegisterProject(t *testing.T) {
	env, _ := newComposeEnv(t)
	// valid + default file_name
	rec := env.doAsCSRF(t, env.cookie, env.csrf, http.MethodPost,
		"/api/v1/servers/srv-a/compose/projects", `{"name":"blog","working_dir":"/opt/blog"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("code = %d, want 201 (body %s)", rec.Code, rec.Body.String())
	}
	var out struct {
		Project db.ComposeProject `json:"project"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Project.FileName != "docker-compose.yml" || out.Project.Status != "registered" {
		t.Fatalf("project = %+v", out.Project)
	}
	// bad name
	rec = env.doAsCSRF(t, env.cookie, env.csrf, http.MethodPost,
		"/api/v1/servers/srv-a/compose/projects", `{"name":"bad/name","working_dir":"/opt/x"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad name code = %d, want 400", rec.Code)
	}
	// relative working_dir
	rec = env.doAsCSRF(t, env.cookie, env.csrf, http.MethodPost,
		"/api/v1/servers/srv-a/compose/projects", `{"name":"ok1","working_dir":"opt/x"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("rel dir code = %d, want 400", rec.Code)
	}
	// duplicate
	rec = env.doAsCSRF(t, env.cookie, env.csrf, http.MethodPost,
		"/api/v1/servers/srv-a/compose/projects", `{"name":"web","working_dir":"/opt/web"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("dup code = %d, want 409", rec.Code)
	}
}

// ---- task wrapper shape ---------------------------------------------------------

func TestComposeREST_ListNoAgent(t *testing.T) {
	env, _ := newComposeEnv(t)
	rec := env.do(t, http.MethodGet, "/api/v1/servers/srv-a/compose/projects", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("code = %d, want 202 (body %s)", rec.Code, rec.Body.String())
	}
	var out struct {
		TaskID string `json:"task_id"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	var task db.Task
	env.db.First(&task, "id = ?", out.TaskID)
	if task.Op != "compose.project.list" || task.RunAs != "root" {
		t.Fatalf("task: op=%s run_as=%s", task.Op, task.RunAs)
	}
}

func TestComposeREST_ReadRoutes(t *testing.T) {
	env, _ := newComposeEnv(t)
	for path := range map[string]string{
		"/api/v1/servers/srv-a/compose/projects/web/status":       "compose.project.status",
		"/api/v1/servers/srv-a/compose/projects/web/logs?tail=50": "compose.project.logs",
	} {
		rec := env.do(t, http.MethodGet, path, "")
		if rec.Code != http.StatusAccepted {
			t.Fatalf("%s: code = %d, want 202 (body %s)", path, rec.Code, rec.Body.String())
		}
	}
	rec := env.doAsCSRF(t, env.cookie, env.csrf, http.MethodPost,
		"/api/v1/servers/srv-a/compose/projects/web/file/validate", `{"content":"services: {}\n"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("validate: code = %d, want 202 (body %s)", rec.Code, rec.Body.String())
	}
	var tasks []db.Task
	env.db.Where("op LIKE 'compose.%'").Find(&tasks)
	have := map[string]db.Task{}
	for _, tk := range tasks {
		have[tk.Op] = tk
	}
	for _, op := range []string{"compose.project.status", "compose.project.logs", "compose.file.validate"} {
		tk, ok := have[op]
		if !ok {
			t.Errorf("missing task for %s (have %v)", op, keys(have))
			continue
		}
		if tk.Risk != "read" || tk.RunAs != "root" {
			t.Errorf("%s: risk=%s run_as=%s", op, tk.Risk, tk.RunAs)
		}
	}
}

func TestComposeREST_ActionRoutes(t *testing.T) {
	env, _ := newComposeEnv(t)
	for _, action := range []string{"up", "down", "restart", "pull"} {
		rec := env.doAsCSRF(t, env.cookie, env.csrf, http.MethodPost,
			"/api/v1/servers/srv-a/compose/projects/web/"+action, `{"timeout":10}`)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("%s: code = %d, want 202 (body %s)", action, rec.Code, rec.Body.String())
		}
	}
	for action, wantRisk := range map[string]string{
		"up": "destructive", "down": "destructive",
		"restart": "write", "pull": "write",
	} {
		var tk db.Task
		env.db.Where("op = ?", "compose.project."+action).Order("created_at DESC").First(&tk)
		if tk.Risk != wantRisk {
			t.Errorf("%s: risk = %s, want %s", action, tk.Risk, wantRisk)
		}
	}
}

func TestComposeREST_FileEmpty(t *testing.T) {
	env, _ := newComposeEnv(t)
	rec := env.do(t, http.MethodGet, "/api/v1/servers/srv-a/compose/projects/web/file", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var out struct {
		Version int `json:"version"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Version != 0 {
		t.Fatalf("version = %d, want 0 (no versions yet)", out.Version)
	}
}

func TestComposeREST_PutFileNoAgent(t *testing.T) {
	env, _ := newComposeEnv(t)
	rec := env.doAsCSRF(t, env.cookie, env.csrf, http.MethodPut,
		"/api/v1/servers/srv-a/compose/projects/web/file", `{"content":"services: {}\n","up":true}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("code = %d, want 202 (body %s)", rec.Code, rec.Body.String())
	}
	// A pending write must NOT burn a version number.
	var cnt int64
	env.db.Model(&db.ComposeFileVersion{}).Where("project_id = ?", "cp-1").Count(&cnt)
	if cnt != 0 {
		t.Fatalf("versions = %d, want 0", cnt)
	}
}

// ---- write → version chain (settled mid-wait) ------------------------------------

func TestComposeREST_PutFileCreatesVersion(t *testing.T) {
	env, _ := newComposeEnv(t)
	settleFirstTask(env, "compose.file.write",
		`{"project":"web","path":"/opt/web/docker-compose.yml","bytes":14,"contentSha256":"aa11bb22"}`)
	rec := env.doAsCSRF(t, env.cookie, env.csrf, http.MethodPut,
		"/api/v1/servers/srv-a/compose/projects/web/file", `{"content":"services: {}\n"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var out struct {
		Version       int    `json:"version"`
		ContentSHA256 string `json:"content_sha256"`
		TaskID        string `json:"task_id"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Version != 1 || out.ContentSHA256 != "aa11bb22" || out.TaskID == "" {
		t.Fatalf("out = %+v (body %s)", out, rec.Body.String())
	}
	var v db.ComposeFileVersion
	env.db.Where("project_id = ? AND version = ?", "cp-1", 1).First(&v)
	if v.Content != "services: {}\n" || v.Note != "deploy" {
		t.Fatalf("version row: content=%q note=%q", v.Content, v.Note)
	}
	var row db.ComposeProject
	env.db.First(&row, "id = ?", "cp-1")
	if row.LastVersion != 1 {
		t.Fatalf("last_version = %d, want 1", row.LastVersion)
	}
}

func TestComposeREST_PutFileWithUp(t *testing.T) {
	env, _ := newComposeEnv(t)
	// Two sequential settles: write first, then the up it chains.
	go func() {
		settled := map[string]bool{}
		for i := 0; i < 120 && len(settled) < 2; i++ {
			var tasks []db.Task
			env.db.Where("op IN ? AND status = ?", []string{"compose.file.write", "compose.project.up"}, "pending").Find(&tasks)
			for _, tk := range tasks {
				if settled[tk.ID] {
					continue
				}
				result := `{"project":"web","path":"/opt/web/docker-compose.yml","bytes":14,"contentSha256":"aa11"}`
				if tk.Op == "compose.project.up" {
					result = `{"project":"web","action":"up","exitCode":0,"output":" Container web Started "}`
				}
				env.db.Model(&db.Task{}).Where("id = ?", tk.ID).Updates(map[string]any{
					"status": "succeeded", "finished_at": time.Now(), "result": result,
				})
				settled[tk.ID] = true
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	rec := env.doAsCSRF(t, env.cookie, env.csrf, http.MethodPut,
		"/api/v1/servers/srv-a/compose/projects/web/file", `{"content":"services: {}\n","up":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var out struct {
		Version int              `json:"version"`
		Up      *json.RawMessage `json:"up"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Version != 1 || out.Up == nil {
		t.Fatalf("out = %+v (body %s)", out, rec.Body.String())
	}
	var row db.ComposeProject
	env.db.First(&row, "id = ?", "cp-1")
	if row.Status != "up" {
		t.Fatalf("status = %q, want up", row.Status)
	}
}

func TestComposeREST_Rollback(t *testing.T) {
	env, _ := newComposeEnv(t)
	// Seed v1 directly (the version chain above is already covered).
	env.db.Create(&db.ComposeFileVersion{
		ID: "v-1", ProjectID: "cp-1", Version: 1, Content: "services:\n  web:\n    image: nginx:1.25\n",
		ContentSHA256: "old", Bytes: 38, Note: "deploy", CreatedBy: "admin",
	})
	settleFirstTask(env, "compose.file.write",
		`{"project":"web","path":"/opt/web/docker-compose.yml","bytes":38,"contentSha256":"old"}`)
	rec := env.doAsCSRF(t, env.cookie, env.csrf, http.MethodPost,
		"/api/v1/servers/srv-a/compose/projects/web/rollback", `{"version":1}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var out struct {
		Version int    `json:"version"`
		Note    string `json:"note"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Version != 2 || out.Note != "rollback: v1" {
		t.Fatalf("out = %+v", out)
	}
	var v2 db.ComposeFileVersion
	env.db.Where("project_id = ? AND version = ?", "cp-1", 2).First(&v2)
	if v2.Content != "services:\n  web:\n    image: nginx:1.25\n" {
		t.Fatalf("v2 content = %q", v2.Content)
	}
}

// ---- RBAC -------------------------------------------------------------------------

func TestComposeREST_RBAC(t *testing.T) {
	env, _ := newComposeEnv(t)
	// viewer: compose:read only. File read is DB-direct (the tenth op
	// never dispatches) → 200 even with no agent.
	rec := env.doAs(t, env.viewerCookie, http.MethodGet, "/api/v1/servers/srv-a/compose/projects/web/file", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer file read: code = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	rec = env.doAs(t, env.viewerCookie, http.MethodPost, "/api/v1/servers/srv-a/compose/projects", `{"name":"x1","working_dir":"/opt/x"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer register: code = %d, want 403 (body %s)", rec.Code, rec.Body.String())
	}
	rec = env.doAsCSRF(t, env.viewerCookie, env.viewerCsrf, http.MethodPut,
		"/api/v1/servers/srv-a/compose/projects/web/file", `{"content":"services: {}\n"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer write: code = %d, want 403 (body %s)", rec.Code, rec.Body.String())
	}
	rec = env.doAsCSRF(t, env.viewerCookie, env.viewerCsrf, http.MethodPost,
		"/api/v1/servers/srv-a/compose/projects/web/up", `{}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer up: code = %d, want 403 (body %s)", rec.Code, rec.Body.String())
	}
}

// ---- helpers -------------------------------------------------------------------------

func removeIfExists(path string) error {
	return os.Remove(path)
}

func keys(m map[string]db.Task) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
