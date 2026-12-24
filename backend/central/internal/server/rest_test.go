package server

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
	"github.com/vesper/vesper/backend/central/internal/db"
	"github.com/vesper/vesper/backend/central/internal/eventbus"
)

// restEnv is a fully wired REST server over SQLite (auth + routes).
type restEnv struct {
	db     *gorm.DB
	eng    http.Handler
	srv    *Server
	csrf   string
	cookie string

	// viewerCookie/viewerCsrf are optional second-session credentials
	// (docker_test seeds a viewer).
	viewerCookie string
	viewerCsrf   string
}

func newRestEnv(t *testing.T) *restEnv {
	t.Helper()
	dir := t.TempDir()
	dbPath := dir + "/rest.db"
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
		// glebarez sqlite sidecars (-wal/-shm/-journal) can linger past
		// Close; t.TempDir's RemoveAll (registered first, so it runs last
		// under LIFO) then races them and fails flakily with
		// "directory not empty" (CI run 51152157575, a docs-only commit).
		// Remove the sidecars here, while this cleanup still runs before
		// RemoveAll.
		for _, s := range []string{"-wal", "-shm", "-journal"} {
			_ = os.Remove(dbPath + s)
		}
	})
	auth := authsvc.New(d, time.Hour, false)
	if err := auth.SeedBuiltin("admin", "s3cret"); err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := New(d, nil, nil, auth, eventbus.New())
	env := &restEnv{db: d, eng: s.Handler(), srv: s}

	// Login as the bootstrap admin and keep the session cookie + CSRF token.
	cookie, csrf := loginAs(t, env.eng, "admin", "s3cret")
	env.cookie, env.csrf = cookie, csrf
	return env
}

// loginAs performs POST /api/v1/auth/login and returns the session cookie
// plus the CSRF token from the response body.
func loginAs(t *testing.T, eng http.Handler, name, password string) (cookie, csrf string) {
	t.Helper()
	body := `{"name":"` + name + `","password":"` + password + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	eng.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login %s: %d %s", name, rec.Code, rec.Body.String())
	}
	var cookies []*http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == authsvc.CookieName {
			cookies = append(cookies, c)
		}
	}
	if len(cookies) == 0 {
		t.Fatal("no session cookie")
	}
	var out struct {
		CSRFToken string `json:"csrf_token"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	return cookies[0].Name + "=" + cookies[0].Value, out.CSRFToken
}

// do issues an authenticated request (cookie + CSRF on mutations).
func (e *restEnv) do(t *testing.T, method, path string, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *strings.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	} else {
		rdr = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("Cookie", e.cookie)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(authsvc.CSRFHeader, e.csrf)
	}
	rec := httptest.NewRecorder()
	e.eng.ServeHTTP(rec, req)
	return rec
}

func TestRESTUnauthenticated(t *testing.T) {
	env := newRestEnv(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/servers", nil)
	env.eng.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no cookie: %d", rec.Code)
	}
}

func TestRESTServerCRUDAndAudit(t *testing.T) {
	env := newRestEnv(t)

	// Create.
	rec := env.do(t, http.MethodPost, "/api/v1/servers", `{"name":"web-01","description":"prod"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var created db.Server
	json.Unmarshal(rec.Body.Bytes(), &created)
	if created.ID == "" || created.Status != "offline" || created.CreatedBy != "admin" {
		t.Fatalf("created row: %+v", created)
	}

	// List.
	rec = env.do(t, http.MethodGet, "/api/v1/servers", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "web-01") {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}

	// Detail.
	rec = env.do(t, http.MethodGet, "/api/v1/servers/"+created.ID, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "web-01") {
		t.Fatalf("detail: %d", rec.Code)
	}

	// Rename.
	rec = env.do(t, http.MethodPatch, "/api/v1/servers/"+created.ID, `{"name":"web-01b"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch: %d", rec.Code)
	}

	// Audit rows for the mutations (GETs are not audited).
	rec = env.do(t, http.MethodGet, "/api/v1/audit", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("audit: %d", rec.Code)
	}
	var auditOut struct {
		Items []db.AuditLog `json:"items"`
	}
	json.Unmarshal(rec.Body.Bytes(), &auditOut)
	actions := map[string]bool{}
	for _, a := range auditOut.Items {
		actions[a.Action] = true
	}
	for _, want := range []string{"post.servers", "patch.servers/:id"} {
		if !actions[want] {
			t.Fatalf("audit actions missing %q: %v", want, actions)
		}
	}

	// CSRF rejection: mutation without the header.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/servers", strings.NewReader(`{"name":"x"}`))
	req.Header.Set("Cookie", env.cookie)
	rec2 := httptest.NewRecorder()
	env.eng.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("csrf: %d", rec2.Code)
	}
}

func TestRESTRBACViewerForbidden(t *testing.T) {
	env := newRestEnv(t)

	// Seed a viewer user directly (user-management routes land later).
	var viewerRole db.Role
	env.db.Where("name = ?", "viewer").First(&viewerRole)
	hash, err := authsvc.HashPassword("viewer-pw")
	if err != nil {
		t.Fatal(err)
	}
	viewer := db.User{ID: newUUID(), Name: "viewer", DisplayName: "Viewer", PasswordHash: hash, Status: "active"}
	env.db.Create(&viewer)
	env.db.Create(&db.UserRole{UserID: viewer.ID, RoleID: viewerRole.ID})

	cookie, csrf := loginAs(t, env.eng, "viewer", "viewer-pw")
	ve := &restEnv{db: env.db, eng: env.eng, cookie: cookie, csrf: csrf}

	// Viewer can read.
	rec := ve.do(t, http.MethodGet, "/api/v1/servers", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer read: %d", rec.Code)
	}
	// Viewer cannot write.
	rec = ve.do(t, http.MethodPost, "/api/v1/servers", `{"name":"nope"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer write: %d %s", rec.Code, rec.Body.String())
	}
}
