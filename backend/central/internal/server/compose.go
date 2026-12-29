package server

// compose.go — M2.2 Compose REST surface (PHASE2_DOCKER_DESIGN B.8).
//
// Two layers meet here:
//
//   - TASK layer: every live op (list/status/up/down/restart/pull/logs/
//     validate/file.write) is a task wrapper like the docker family —
//     server-existence check, CreateTask scoped to the path server, bounded
//     wait, 200-with-result or 202-with-task-id. The refs (working_dir /
//     file_name) come from the registry row, never from the request body:
//     the browser only ever names a project.
//   - DB layer: the registry (compose_projects) + version history
//     (compose_file_versions). file.read is REST-direct (the tenth op —
//     it never dispatches). file.write is the ONLY path that creates a
//     version: op succeeds → version row max+1; rollback = explicit write
//     of old content (note "rollback: vN") + up.
//
// Privileged gate: the principal's docker:privileged resolves
// central-side into allow_privileged; rootd enforces (preview=warning,
// write=reject). Central resolving it is UX, rootd deciding is the gate.

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
	"github.com/vesper/vesper/backend/central/internal/db"
	"github.com/vesper/vesper/backend/central/internal/taskengine"
)

// composeBudgets: wait seconds per op class before the 202 shape. Vars so
// the REST tests shrink them (a compose op without a connected agent must
// not make the suite wait).
var (
	composeReadBudgetSec   = 30
	composeActionBudgetSec = 150
	composePullBudgetSec   = 660
	composeWriteBudgetSec  = 60
)

// composeNameRe mirrors the agent-side project charset (composeops
// ValidateProject — duplicated here because the two modules may not
// import each other's internals; the agent remains the authority).
var composeNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,62}$`)

func registerComposeRoutes(s *Server, api *gin.RouterGroup, tasks *taskengine.Engine, auth *authsvc.Service) {
	if tasks == nil {
		return
	}
	need := func(perm string) gin.HandlerFunc { return authsvc.Require(perm) }
	admin := authsvc.PermComposeAdmin

	g := api.Group("/servers/:id/compose", authsvc.Require(authsvc.PermComposeRead))
	g.GET("/projects", s.composeListProjects)
	g.POST("/projects", need(admin), s.composeRegisterProject)

	p := g.Group("/projects/:project")
	p.GET("/status", s.composeProjectStatus)
	p.GET("/file", s.composeGetFile)
	p.PUT("/file", need(admin), s.composePutFile)
	p.POST("/file/validate", s.composeValidateFile)
	p.GET("/logs", s.composeLogs)
	p.GET("/versions", s.composeVersions)
	p.GET("/versions/:version/file", s.composeVersionFile)
	p.POST("/up", need(admin), composeActionHandler(s, "compose.project.up", composeActionBudgetSec))
	p.POST("/down", need(admin), composeActionHandler(s, "compose.project.down", composeActionBudgetSec))
	p.POST("/restart", need(admin), composeActionHandler(s, "compose.project.restart", composeActionBudgetSec))
	p.POST("/pull", need(admin), composeActionHandler(s, "compose.project.pull", composePullBudgetSec))
	p.POST("/rollback", need(admin), s.composeRollback)
}

// ---- task dispatch (shared wait loop, docker family shape) -----------------

// composeDispatch is one terminal/pending dispatch outcome.
type composeDispatch struct {
	Result  map[string]any // succeeded
	Failure map[string]any // failed/expired/cancelled, or server-not-found
	Status  int            // 200 terminal, 202 pending, 404 server missing
	TaskID  string
}

// dispatchComposeOp runs the task wrapper: server-existence check,
// CreateTask scoped to the path server, bounded wait loop.
func dispatchComposeOp(s *Server, c *gin.Context, op string, params map[string]any, budget int) composeDispatch {
	serverID := c.Param("id")
	var cnt int64
	if err := s.db.Model(&db.Server{}).Where("id = ?", serverID).Count(&cnt).Error; err != nil || cnt == 0 {
		return composeDispatch{
			Failure: map[string]any{"error": "server not found"},
			Status:  http.StatusNotFound,
		}
	}
	paramsJSON, _ := json.Marshal(params)
	task, _, err := s.tasks.CreateTask(c.Request.Context(), taskengine.CreateRequest{
		ScopeServerID: serverID,
		Op:            op,
		ParamsJSON:    paramsJSON,
		CreatedBy:     authsvc.PrincipalFrom(c).Name,
		TimeoutSec:    budget,
	})
	if err != nil {
		code := http.StatusInternalServerError
		if strings.Contains(err.Error(), "op not found") {
			code = http.StatusBadRequest
		}
		return composeDispatch{
			Failure: map[string]any{"error": err.Error()},
			Status:  code,
		}
	}
	deadline := time.Now().Add(time.Duration(budget) * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-c.Request.Context().Done():
			return composeDispatch{Status: http.StatusAccepted, TaskID: task.ID}
		case <-time.After(250 * time.Millisecond):
		}
		var cur db.Task
		if err := s.db.First(&cur, "id = ?", task.ID).Error; err != nil {
			break
		}
		switch cur.Status {
		case "succeeded":
			var result map[string]any
			if len(cur.Result) > 0 {
				_ = json.Unmarshal(cur.Result, &result)
			}
			return composeDispatch{Result: result, Status: http.StatusOK, TaskID: cur.ID}
		case "failed", "expired", "cancelled":
			return composeDispatch{
				Failure: map[string]any{
					"task_id": cur.ID, "status": cur.Status,
					"error_code": cur.ErrorCode, "error": cur.ErrorMessage,
				},
				Status: http.StatusOK, TaskID: cur.ID,
			}
		}
	}
	return composeDispatch{Status: http.StatusAccepted, TaskID: task.ID}
}

func writeComposeDispatch(c *gin.Context, d composeDispatch) {
	switch d.Status {
	case http.StatusOK:
		if d.Result != nil {
			c.JSON(http.StatusOK, gin.H{"task_id": d.TaskID, "status": "succeeded", "result": d.Result})
			return
		}
		d.Failure["task_id"] = d.TaskID
		c.JSON(http.StatusOK, d.Failure)
	case http.StatusAccepted:
		c.JSON(http.StatusAccepted, gin.H{
			"task_id": d.TaskID, "status": "pending", "accepted": true,
			"poll": "/api/v1/tasks/" + d.TaskID,
		})
	default:
		c.JSON(d.Status, d.Failure)
	}
}

// writeComposeOp is the plain task-wrapper route shape (status/logs/actions).
func writeComposeOp(s *Server, c *gin.Context, op string, params map[string]any, budget int) {
	writeComposeDispatch(c, dispatchComposeOp(s, c, op, params, budget))
}

// ---- registry ---------------------------------------------------------------

// composeRef resolves :project from the registry (server-scoped). The
// browser names the project; working_dir/file_name come from the DB —
// the request body never carries a jail path.
func composeRef(s *Server, c *gin.Context) (db.ComposeProject, bool) {
	var row db.ComposeProject
	err := s.db.Where("server_id = ? AND name = ?", c.Param("id"), c.Param("project")).First(&row).Error
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": "project not found: " + c.Param("project"), "code": "project_not_found",
		})
		return row, false
	}
	return row, true
}

type composeListItem struct {
	Name              string     `json:"name"`
	Managed           bool       `json:"managed"`
	WorkingDir        string     `json:"working_dir,omitempty"`
	FileName          string     `json:"file_name,omitempty"`
	ContainersTotal   int        `json:"containers_total"`
	ContainersRunning int        `json:"containers_running"`
	Status            string     `json:"status,omitempty"`
	LastVersion       int        `json:"last_version,omitempty"`
	LastDeployedAt    *time.Time `json:"last_deployed_at,omitempty"`
}

// composeListProjects merges the live discovery op with the DB registry:
// live-only projects (unmanaged) + registry rows (managed, live counts
// attached when the server answered). A failed discovery op degrades to
// registry-only with discovery_error — the list is never a hard failure.
func (s *Server) composeListProjects(c *gin.Context) {
	d := dispatchComposeOp(s, c, "compose.project.list", gin.H{}, composeReadBudgetSec)
	if d.Status != http.StatusOK {
		writeComposeDispatch(c, d)
		return
	}
	liveByName := map[string]struct {
		Total, Running int
		WorkingDir     string
	}{}
	discoveryError := ""
	if d.Result != nil {
		raw, _ := json.Marshal(d.Result["projects"])
		// protojson encodes int64 as STRINGS — parse via string fields.
		var live []struct {
			Name              string `json:"name"`
			ContainersTotal   string `json:"containersTotal"`
			ContainersRunning string `json:"containersRunning"`
			WorkingDir        string `json:"workingDir"`
		}
		if err := json.Unmarshal(raw, &live); err != nil {
			discoveryError = err.Error()
		}
		for _, l := range live {
			total, _ := strconv.Atoi(l.ContainersTotal)
			running, _ := strconv.Atoi(l.ContainersRunning)
			liveByName[l.Name] = struct {
				Total, Running int
				WorkingDir     string
			}{total, running, l.WorkingDir}
		}
	} else {
		discoveryError = "agent returned no result"
	}

	var rows []db.ComposeProject
	s.db.Where("server_id = ?", c.Param("id")).Order("name").Find(&rows)
	seen := map[string]bool{}
	items := make([]composeListItem, 0, len(rows))
	for _, r := range rows {
		seen[r.Name] = true
		it := composeListItem{
			Name: r.Name, Managed: true, WorkingDir: r.WorkingDir, FileName: r.FileName,
			Status: r.Status, LastVersion: r.LastVersion, LastDeployedAt: r.LastDeployedAt,
		}
		if l, ok := liveByName[r.Name]; ok {
			it.ContainersTotal, it.ContainersRunning = l.Total, l.Running
		}
		items = append(items, it)
	}
	// Live-only projects: visible, unmanaged, registerable.
	for name, l := range liveByName {
		if seen[name] {
			continue
		}
		items = append(items, composeListItem{
			Name: name, Managed: false,
			WorkingDir: l.WorkingDir, ContainersTotal: l.Total, ContainersRunning: l.Running,
		})
	}
	resp := gin.H{"items": items, "discovery": "ok"}
	if discoveryError != "" {
		resp["discovery"] = "error"
		resp["discovery_error"] = discoveryError
		resp["task_id"] = d.TaskID
	}
	c.JSON(http.StatusOK, resp)
}

// composeRegisterProject registers an existing on-disk compose project
// (DB insert only — no op: the file already exists wherever the operator
// put it; the first file.write or up is what touches the server).
func (s *Server) composeRegisterProject(c *gin.Context) {
	var body struct {
		Name       string `json:"name"`
		WorkingDir string `json:"working_dir"`
		FileName   string `json:"file_name"`
	}
	_ = c.ShouldBindJSON(&body)
	if !composeNameRe.MatchString(body.Name) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid project name (charset: [a-zA-Z0-9._-], first char alphanumeric, ≤63)"})
		return
	}
	if !strings.HasPrefix(body.WorkingDir, "/") || strings.Contains(body.WorkingDir, "\x00") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "working_dir must be an absolute path"})
		return
	}
	if body.FileName == "" {
		body.FileName = "docker-compose.yml"
	}
	if strings.HasPrefix(body.FileName, "/") || strings.Contains(body.FileName, "\x00") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "file_name must be relative"})
		return
	}
	row := db.ComposeProject{
		ID: newUUID(), ServerID: c.Param("id"), Name: body.Name,
		WorkingDir: body.WorkingDir, FileName: body.FileName,
		Status: "registered", CreatedBy: authsvc.PrincipalFrom(c).Name,
	}
	if err := s.db.Create(&row).Error; err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "project already registered on this server"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"project": row})
}

// ---- project detail (registry-driven) ----------------------------------------

func (s *Server) composeProjectStatus(c *gin.Context) {
	row, ok := composeRef(s, c)
	if !ok {
		return
	}
	writeComposeOp(s, c, "compose.project.status", composeParams(row), composeReadBudgetSec)
}

func (s *Server) composeLogs(c *gin.Context) {
	row, ok := composeRef(s, c)
	if !ok {
		return
	}
	tail := int64(queryLimit(c, 200))
	if tail > 5000 {
		tail = 5000
	}
	params := composeParams(row)
	params["tail"] = tail
	writeComposeOp(s, c, "compose.project.logs", params, composeReadBudgetSec)
}

func (s *Server) composeAction(c *gin.Context, op string, budget int) {
	row, ok := composeRef(s, c)
	if !ok {
		return
	}
	params := composeParams(row)
	var body struct {
		Timeout int64 `json:"timeout"`
	}
	_ = c.ShouldBindJSON(&body)
	// ComposeProjectRestartRequest carries no timeout field (proto) —
	// only up/down/pull accept one.
	if body.Timeout > 0 && op != "compose.project.restart" {
		params["timeout"] = body.Timeout
	}
	writeComposeOp(s, c, op, params, budget)
}

// composeActionHandler builds the plain action route (up/down/restart/pull):
// registry ref + optional body timeout, task wrapper with the class budget.
func composeActionHandler(s *Server, op string, budget int) gin.HandlerFunc {
	return func(c *gin.Context) { s.composeAction(c, op, budget) }
}

func composeParams(row db.ComposeProject) map[string]any {
	return map[string]any{
		"project":     row.Name,
		"working_dir": row.WorkingDir,
		"file_name":   row.FileName,
	}
}

// ---- file layer (DB-direct reads; write = task + version row) ----------------

func (s *Server) composeGetFile(c *gin.Context) {
	row, ok := composeRef(s, c)
	if !ok {
		return
	}
	var v db.ComposeFileVersion
	err := s.db.Where("project_id = ?", row.ID).Order("version DESC").First(&v).Error
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"project": row.Name, "working_dir": row.WorkingDir, "file_name": row.FileName,
			"version": 0, "content": "", "content_sha256": nil,
			"note": "no versions yet — PUT /file to deploy the first one",
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"project": row.Name, "working_dir": row.WorkingDir, "file_name": row.FileName,
		"version": v.Version, "content": v.Content,
		"content_sha256": v.ContentSHA256, "bytes": v.Bytes,
		"note": v.Note, "created_by": v.CreatedBy, "created_at": v.CreatedAt,
	})
}

func (s *Server) composeVersions(c *gin.Context) {
	row, ok := composeRef(s, c)
	if !ok {
		return
	}
	var vs []db.ComposeFileVersion
	s.db.Where("project_id = ?", row.ID).Order("version DESC").Limit(200).Find(&vs)
	type ver struct {
		Version       int       `json:"version"`
		Note          string    `json:"note"`
		Bytes         int64     `json:"bytes"`
		ContentSHA256 string    `json:"content_sha256"`
		CreatedBy     string    `json:"created_by"`
		CreatedAt     time.Time `json:"created_at"`
	}
	out := make([]ver, 0, len(vs))
	for _, v := range vs {
		out = append(out, ver{v.Version, v.Note, v.Bytes, v.ContentSHA256, v.CreatedBy, v.CreatedAt})
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (s *Server) composeVersionFile(c *gin.Context) {
	row, ok := composeRef(s, c)
	if !ok {
		return
	}
	var v db.ComposeFileVersion
	err := s.db.Where("project_id = ? AND version = ?", row.ID, c.Param("version")).First(&v).Error
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "version not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"project": row.Name, "version": v.Version, "content": v.Content,
		"content_sha256": v.ContentSHA256, "note": v.Note,
		"created_by": v.CreatedBy, "created_at": v.CreatedAt,
	})
}

func (s *Server) composeValidateFile(c *gin.Context) {
	row, ok := composeRef(s, c)
	if !ok {
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	_ = c.ShouldBindJSON(&body)
	if body.Content == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "content is required"})
		return
	}
	// ComposeFileValidateRequest has no project field (content-only
	// preview; working_dir is the env_file jail context).
	params := map[string]any{
		"working_dir":      row.WorkingDir,
		"file_name":        row.FileName,
		"content":          body.Content,
		"allow_privileged": principalCan(c, authsvc.PermDockerPrivileged),
	}
	writeComposeOp(s, c, "compose.file.validate", params, composeReadBudgetSec)
}

// composePutFile: write op → version row (max+1) → optional up chain.
func (s *Server) composePutFile(c *gin.Context) {
	row, ok := composeRef(s, c)
	if !ok {
		return
	}
	var body struct {
		Content string `json:"content"`
		Note    string `json:"note"`
		Up      bool   `json:"up"`
	}
	_ = c.ShouldBindJSON(&body)
	if body.Content == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "content is required"})
		return
	}
	if body.Note == "" {
		body.Note = "deploy"
	}
	s.deployComposeFile(c, row, body.Content, body.Note, body.Up)
}

// composeRollback redeploys an old version (explicit write of its content
// + up — B.7: rollback is a version too, note "rollback: vN").
func (s *Server) composeRollback(c *gin.Context) {
	row, ok := composeRef(s, c)
	if !ok {
		return
	}
	var body struct {
		Version int `json:"version"`
	}
	_ = c.ShouldBindJSON(&body)
	if body.Version <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "version is required"})
		return
	}
	var v db.ComposeFileVersion
	err := s.db.Where("project_id = ? AND version = ?", row.ID, body.Version).First(&v).Error
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "version not found"})
		return
	}
	s.deployComposeFile(c, row, v.Content, "rollback: v"+itoa(body.Version), true)
}

// deployComposeFile is the shared write chain: op → version insert →
// optional up. The version row is created ONLY on op success (a failed
// write must not burn a version number).
func (s *Server) deployComposeFile(c *gin.Context, row db.ComposeProject, content, note string, up bool) {
	params := composeParams(row)
	params["content"] = content
	params["allow_privileged"] = principalCan(c, authsvc.PermDockerPrivileged)
	d := dispatchComposeOp(s, c, "compose.file.write", params, composeWriteBudgetSec)
	if d.Status != http.StatusOK || d.Result == nil {
		writeComposeDispatch(c, d)
		return
	}
	who := authsvc.PrincipalFrom(c).Name
	// Task.Result is protojson (camelCase keys) — the agent marshals the
	// result proto with protojson.Marshal before it rides OutputRef.
	sha, _ := d.Result["contentSha256"].(string)
	var lasts []db.ComposeFileVersion
	if err := s.db.Where("project_id = ?", row.ID).Order("version DESC").Limit(1).Find(&lasts).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "version lookup: " + err.Error()})
		return
	}
	version := 1
	if len(lasts) > 0 {
		version = lasts[0].Version + 1
	}
	vrow := db.ComposeFileVersion{
		ID: newUUID(), ProjectID: row.ID, Version: version,
		Content: content, ContentSHA256: sha, Bytes: int64(len(content)),
		Note: note, CreatedBy: who,
	}
	if err := s.db.Create(&vrow).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "version insert: " + err.Error()})
		return
	}
	now := time.Now()
	updates := map[string]any{"last_version": version, "last_deployed_at": &now, "last_deployed_by": who}
	if up {
		ud := dispatchComposeOp(s, c, "compose.project.up", composeParams(row), composeActionBudgetSec)
		if ud.Status == http.StatusOK && ud.Result != nil {
			updates["status"] = composeStatusFromUp(ud.Result)
			c.JSON(http.StatusOK, gin.H{
				"task_id": d.TaskID, "version": version, "content_sha256": sha,
				"bytes": len(content), "note": note,
				"up": gin.H{"task_id": ud.TaskID, "result": ud.Result},
			})
			s.db.Model(&row).Updates(updates)
			return
		}
		// up pending/failed: record the version, surface the up outcome.
		if ud.Status == http.StatusAccepted {
			c.JSON(http.StatusOK, gin.H{
				"task_id": d.TaskID, "version": version, "content_sha256": sha,
				"bytes": len(content), "note": note,
				"up": gin.H{"task_id": ud.TaskID, "status": "pending", "poll": "/api/v1/tasks/" + ud.TaskID},
			})
			s.db.Model(&row).Updates(updates)
			return
		}
		ud.Failure["task_id"] = ud.TaskID
		c.JSON(http.StatusOK, gin.H{
			"task_id": d.TaskID, "version": version, "content_sha256": sha,
			"bytes": len(content), "note": note, "up": ud.Failure,
		})
		s.db.Model(&row).Updates(updates)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"task_id": d.TaskID, "version": version, "content_sha256": sha,
		"bytes": len(content), "note": note,
	})
	s.db.Model(&row).Updates(updates)
}

func composeStatusFromUp(result map[string]any) string {
	// exit_code is int64 in proto → protojson emits a STRING; a task result
	// decoded by the settle path may also be a float64. Accept both.
	if v, ok := result["exitCode"]; ok {
		ec := int64(0)
		switch n := v.(type) {
		case string:
			ec, _ = strconv.ParseInt(n, 10, 64)
		case float64:
			ec = int64(n)
		}
		if ec != 0 {
			return "unknown"
		}
	}
	return "up"
}

// principalCan resolves a permission against the request principal
// (nil-safe: anonymous = no).
func principalCan(c *gin.Context, perm string) bool {
	p := authsvc.PrincipalFrom(c)
	return p != nil && p.Can(perm)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
