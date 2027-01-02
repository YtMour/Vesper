package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
	"github.com/vesper/vesper/backend/central/internal/db"
	"github.com/vesper/vesper/backend/central/internal/enrollment"
	"github.com/vesper/vesper/backend/central/internal/eventbus"
	"github.com/vesper/vesper/backend/central/internal/taskengine"
	"gorm.io/gorm"
)

// registerREST wires the authenticated REST surface: servers, agents,
// enrollments, tasks, audit, metrics, SSE events. auth/bus/tasks/enroll
// may be nil for health-only tests (routes skip accordingly).
func (s *Server) registerREST(enroll *enrollment.Service, tasks *taskengine.Engine, auth *authsvc.Service, bus *eventbus.Bus) {
	if auth == nil {
		return
	}

	// --- auth ----------------------------------------------------------------
	authG := s.eng.Group("/api/v1/auth")
	authG.POST("/login", func(c *gin.Context) {
		var body struct {
			Name     string `json:"name"`
			Password string `json:"password"`
			OTP      string `json:"otp"`
		}
		_ = c.ShouldBindJSON(&body)
		res, err := auth.Login(c.Request.Context(), body.Name, body.Password, body.OTP,
			c.ClientIP(), c.Request.UserAgent())
		if err != nil {
			// otp_required is not a failure: 200 with the flag, no session.
			if errors.Is(err, authsvc.ErrOTPREquired) {
				c.JSON(http.StatusOK, gin.H{"otp_required": true})
				return
			}
			code := http.StatusUnauthorized
			if errors.Is(err, authsvc.ErrThrottled) {
				code = http.StatusTooManyRequests
			}
			c.JSON(code, gin.H{"error": err.Error()})
			return
		}
		http.SetCookie(c.Writer, &http.Cookie{
			Name: authsvc.CookieName, Value: res.CookieValue, Path: "/",
			HttpOnly: true, SameSite: http.SameSiteLaxMode,
			Expires: time.Now().Add(24 * time.Hour),
		})
		c.JSON(http.StatusOK, gin.H{
			"user":        res.User,
			"csrf_token":  res.CSRFToken,
			"permissions": res.Perms,
		})
	})
	authG.POST("/logout", auth.Middleware(), func(c *gin.Context) {
		if p := authsvc.PrincipalFrom(c); p != nil {
			auth.Logout(c.Request.Context(), p.SessionID)
		}
		http.SetCookie(c.Writer, &http.Cookie{
			Name: authsvc.CookieName, Value: "", Path: "/",
			HttpOnly: true, Expires: time.Unix(0, 0),
		})
		c.JSON(http.StatusOK, gin.H{"status": "logged_out"})
	})
	authG.GET("/me", auth.Middleware(), func(c *gin.Context) {
		p := authsvc.PrincipalFrom(c)
		perms := make([]string, 0, len(p.Perms))
		for k := range p.Perms {
			perms = append(perms, k)
		}
		totpEnabled := false
		var u db.User
		if s.db.Select("totp_secret_enc").Where("id = ?", p.UserID).First(&u).Error == nil {
			totpEnabled = u.TOTPSecretEnc != nil && *u.TOTPSecretEnc != ""
		}
		c.JSON(http.StatusOK, gin.H{
			"id": p.UserID, "name": p.Name, "display_name": p.DisplayName,
			"csrf_token": p.CSRFToken, "permissions": perms,
			"totp_enabled": totpEnabled,
		})
	})

	// --- TOTP enrollment (M2.14) --------------------------------------------------
	authG.POST("/totp/enroll", auth.Middleware(), func(c *gin.Context) {
		p := authsvc.PrincipalFrom(c)
		secret, url, err := auth.EnrollTOTP(c.Request.Context(), p.UserID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"secret": secret, "url": url})
	})
	authG.POST("/totp/enable", auth.Middleware(), func(c *gin.Context) {
		p := authsvc.PrincipalFrom(c)
		var body struct {
			Secret string `json:"secret"`
			Code   string `json:"code"`
		}
		_ = c.ShouldBindJSON(&body)
		if err := auth.EnableTOTP(c.Request.Context(), p.UserID, body.Secret, body.Code); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "enabled"})
	})
	authG.POST("/totp/disable", auth.Middleware(), func(c *gin.Context) {
		p := authsvc.PrincipalFrom(c)
		var body struct {
			Password string `json:"password"`
		}
		_ = c.ShouldBindJSON(&body)
		if err := auth.DisableTOTP(c.Request.Context(), p.UserID, body.Password); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "disabled"})
	})

	// --- authenticated group ---------------------------------------------------
	// REST audit hook: every non-GET mutation writes one audit_logs row
	// (action = method + route pattern; params redacted at 2KB).
	auditMW := auth.AuditMiddleware(authsvc.NewAuditWriter(s.db), func(c *gin.Context) string {
		verb := map[string]string{
			http.MethodGet: "get", http.MethodPost: "post", http.MethodPatch: "patch",
			http.MethodDelete: "delete", http.MethodPut: "put",
		}[c.Request.Method]
		return verb + "." + strings.TrimPrefix(c.FullPath(), "/api/v1/")
	})
	api := s.eng.Group("/api/v1", auth.Middleware(), auditMW)

	// Servers.
	servers := api.Group("", authsvc.Require(authsvc.PermServersRead))
	servers.GET("/servers", func(c *gin.Context) {
		limit := queryLimit(c, 100)
		var items []db.Server
		s.db.Order("created_at DESC").Limit(limit).Find(&items)
		c.JSON(http.StatusOK, gin.H{"items": items})
	})
	servers.GET("/servers/:id", func(c *gin.Context) {
		var srv db.Server
		if err := s.db.First(&srv, "id = ?", c.Param("id")).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "server not found"})
			return
		}
		var agents []db.Agent
		s.db.Where("server_id = ?", srv.ID).Find(&agents)
		c.JSON(http.StatusOK, gin.H{"server": srv, "agents": agents})
	})

	// Server writes (servers:update).
	srvWrites := api.Group("", authsvc.Require(authsvc.PermServersUpdate))
	srvWrites.POST("/servers", func(c *gin.Context) {
		var body struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		_ = c.ShouldBindJSON(&body)
		if body.Name == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "name required"})
			return
		}
		p := authsvc.PrincipalFrom(c)
		srvRow := db.Server{
			ID: newUUID(), Name: body.Name, Description: body.Description,
			Status: "offline", CreatedBy: p.Name,
		}
		if err := s.db.Create(&srvRow).Error; err != nil {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusCreated, srvRow)
	})
	srvWrites.PATCH("/servers/:id", func(c *gin.Context) {
		var body struct {
			Name        *string `json:"name"`
			Description *string `json:"description"`
		}
		_ = c.ShouldBindJSON(&body)
		upd := map[string]any{}
		if body.Name != nil && *body.Name != "" {
			upd["name"] = *body.Name
		}
		if body.Description != nil {
			upd["description"] = *body.Description
		}
		if len(upd) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "nothing to update"})
			return
		}
		res := s.db.Model(&db.Server{}).Where("id = ?", c.Param("id")).Updates(upd)
		if res.RowsAffected == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "server not found"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "updated"})
	})
	srvWrites.DELETE("/servers/:id", func(c *gin.Context) {
		// Detach agents first (no cascade in P1).
		s.db.Where("server_id = ?", c.Param("id")).Delete(&db.Agent{})
		res := s.db.Delete(&db.Server{}, "id = ?", c.Param("id"))
		if res.RowsAffected == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "server not found"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "deleted"})
	})

	// Agents (read).
	agentsG := api.Group("", authsvc.Require(authsvc.PermAgentsRead))
	agentsG.GET("/agents", func(c *gin.Context) {
		limit := queryLimit(c, 100)
		var items []db.Agent
		s.db.Order("last_heartbeat_at DESC NULLS LAST").Limit(limit).Find(&items)
		// Task F (L1 observability): attach the current certificate's expiry
		// to every agent. Additive fields on the same route and permission
		// (agents:read) — no new surface, no widening.
		type agentOut struct {
			db.Agent
			CertNotAfter      *time.Time `json:"cert_not_after"`
			CertDaysRemaining *int       `json:"cert_days_remaining"`
		}
		certIDs := make([]string, 0, len(items))
		for _, a := range items {
			if a.CurrentCertID != nil {
				certIDs = append(certIDs, *a.CurrentCertID)
			}
		}
		certsByID := make(map[string]db.AgentCertificate, len(certIDs))
		if len(certIDs) > 0 {
			var certs []db.AgentCertificate
			s.db.Where("id IN ?", certIDs).Find(&certs)
			for _, ct := range certs {
				certsByID[ct.ID] = ct
			}
		}
		now := time.Now()
		out := make([]agentOut, 0, len(items))
		for _, a := range items {
			o := agentOut{Agent: a}
			if a.CurrentCertID != nil {
				if ct, ok := certsByID[*a.CurrentCertID]; ok {
					o.CertNotAfter = &ct.NotAfter
					days := int(ct.NotAfter.Sub(now).Hours() / 24)
					o.CertDaysRemaining = &days
				}
			}
			out = append(out, o)
		}
		c.JSON(http.StatusOK, gin.H{"items": out})
	})
	agentsG.GET("/servers/:id/agents", func(c *gin.Context) {
		var items []db.Agent
		s.db.Where("server_id = ?", c.Param("id")).Find(&items)
		c.JSON(http.StatusOK, gin.H{"items": items})
	})

	// Revoke the agent's current certificate (C4 acceptance + operations):
	// any live status (issued|rotated|superseded) flips to revoked — the
	// Phase C finding was that a superseded current cert made a naive
	// `status = 'issued'` update a silent no-op. The next hello from the
	// agent fails with cert_revoked.
	api.POST("/agents/:id/revoke-cert", authsvc.Require(authsvc.PermAgentsManage), func(c *gin.Context) {
		var body struct {
			Reason string `json:"reason"`
		}
		_ = c.ShouldBindJSON(&body)
		reason := body.Reason
		if reason == "" {
			reason = "admin"
		}
		var agent db.Agent
		if err := s.db.Where("id = ?", c.Param("id")).First(&agent).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
			return
		}
		if agent.CurrentCertID == nil {
			c.JSON(http.StatusConflict, gin.H{"error": "agent has no current certificate"})
			return
		}
		now := time.Now()
		res := s.db.Model(&db.AgentCertificate{}).
			Where("id = ? AND status IN ?", *agent.CurrentCertID, []string{"issued", "rotated", "superseded"}).
			Updates(map[string]any{
				"status":        "revoked",
				"revoked_at":    &now,
				"revoke_reason": reason,
			})
		if res.Error != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": res.Error.Error()})
			return
		}
		if res.RowsAffected == 0 {
			c.JSON(http.StatusConflict, gin.H{"error": "current certificate is not revocable (already revoked or expired)"})
			return
		}
		slog.Info("cert revoked via REST", "agent_id", agent.ID, "cert_id", *agent.CurrentCertID, "reason", reason)
		// Task B (M2.1.2-A.1): revoke must terminate the live stream too —
		// the Hello cert-status gate only guards reconnects, so without a
		// kick a revoked agent keeps its already-open stream (heartbeats,
		// task acks) until TCP dies. Best effort: the gate is the guarantee.
		if s.kickAgent != nil {
			s.kickAgent(agent.ID, "cert_revoked")
		}
		c.JSON(http.StatusOK, gin.H{"agent_id": agent.ID, "cert_id": *agent.CurrentCertID, "status": "revoked", "reason": reason})
	})

	// Enrollments.
	enrollG := api.Group("/enrollments", authsvc.Require(authsvc.PermEnrollRead))
	enrollG.GET("", func(c *gin.Context) {
		limit := queryLimit(c, 100)
		var items []db.Enrollment
		s.db.Order("created_at DESC").Limit(limit).Find(&items)
		c.JSON(http.StatusOK, gin.H{"items": items})
	})
	if enroll != nil {
		api.POST("/enrollments", authsvc.Require(authsvc.PermEnrollManage), func(c *gin.Context) {
			var body struct {
				ServerHint string `json:"server_hint"`
				MaxUses    int    `json:"max_uses"`
			}
			_ = c.ShouldBindJSON(&body)
			plain, id, exp, err := enroll.CreateToken(c.Request.Context(), body.ServerHint, body.MaxUses,
				authsvc.PrincipalFrom(c).Name)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			c.JSON(http.StatusCreated, gin.H{
				"id": id, "token": plain, "expires_at": exp, "server_hint": body.ServerHint,
			})
		})
	}

	// Tasks.
	if tasks != nil {
		tasksG := api.Group("/tasks", authsvc.Require(authsvc.PermTasksRead))
		tasksG.GET("", func(c *gin.Context) {
			limit := queryLimit(c, 50)
			var items []db.Task
			q := s.db.Order("id DESC").Limit(limit)
			if v := c.Query("server_id"); v != "" {
				q = q.Where("scope_server_id = ?", v)
			}
			if v := c.Query("status"); v != "" {
				q = q.Where("status = ?", v)
			}
			// P1 review: scope filtering — a principal without the
			// unrestricted flag only sees tasks scoped to servers they
			// hold a grant on (plus unscoped system tasks).
			q = applyTaskScopeFilter(s.db, c, q)
			q.Find(&items)
			c.JSON(http.StatusOK, gin.H{"items": items})
		})
		tasksG.GET("/:id", func(c *gin.Context) {
			var task db.Task
			if err := s.db.First(&task, "id = ?", c.Param("id")).Error; err != nil {
				c.JSON(http.StatusNotFound, gin.H{"error": "task not found"})
				return
			}
			// P1 review: a task id is a locator, not a credential. Reading
			// a task result requires read access to its SCOPE SERVER —
			// the same grant rule the docker/server routes enforce.
			// Unscoped tasks (no server) stay readable by tasks:read
			// holders (system tasks); scoped tasks require the server
			// grant or the unrestricted flag (owner/admin without grants
			// see everything, matching the P1 grant-presence model).
			if !taskReadableBy(s.db, c, &task) {
				c.JSON(http.StatusNotFound, gin.H{"error": "task not found"})
				return
			}
			c.JSON(http.StatusOK, task)
		})
		api.POST("/tasks", authsvc.Require(authsvc.PermTasksCreate), func(c *gin.Context) {
			var body struct {
				ScopeServerID  string          `json:"scope_server_id"`
				Op             string          `json:"op"`
				Params         json.RawMessage `json:"params"`
				IdempotencyKey string          `json:"idempotency_key"`
				CorrelationID  string          `json:"correlation_id"`
				Timeout        int             `json:"timeout"`
			}
			_ = c.ShouldBindJSON(&body)
			// M2.1.1 §四: `timeout` binds the engine deadline (seconds). 0
			// (default) leaves the task without a deadline; a positive value
			// sets tasks.deadline and the sweeper expires late tasks. Guard
			// the range at the door: a negative value would silently mean
			// "no deadline" (engine only sets a deadline when > 0) and an
			// absurd one would pin a deadline for years.
			if body.Timeout < 0 || body.Timeout > 86400 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "timeout out of range (0 = none, max 86400s)"})
				return
			}
			task, replayed, err := tasks.CreateTask(c.Request.Context(), taskengine.CreateRequest{
				ScopeServerID:  body.ScopeServerID,
				Op:             body.Op,
				ParamsJSON:     body.Params,
				IdempotencyKey: body.IdempotencyKey,
				CorrelationID:  body.CorrelationID,
				CreatedBy:      authsvc.PrincipalFrom(c).Name,
				TimeoutSec:     body.Timeout,
			})
			if err != nil {
				code := http.StatusInternalServerError
				if errors.Is(err, taskengine.ErrOpNotFound) {
					code = http.StatusBadRequest
				}
				c.JSON(code, gin.H{"error": err.Error()})
				return
			}
			code := http.StatusCreated
			if replayed {
				code = http.StatusOK
			}
			c.JSON(code, gin.H{
				"id": task.ID, "op": task.Op, "status": task.Status,
				"idempotency_key": task.IdempotencyKey, "replayed": replayed,
			})
		})
		api.POST("/tasks/:id/cancel", authsvc.Require(authsvc.PermTasksCancel), func(c *gin.Context) {
			p := authsvc.PrincipalFrom(c)
			// Closure round P1-1: cancel carries the SAME server-scope
			// authorization as the read path (taskCancellableBy) — a
			// scoped task needs a grant on its server (or the explicit
			// tasks:cancel:all). Unauthorized → 404, not 403: the task id
			// must not become a existence oracle for other servers' tasks.
			var task db.Task
			if err := s.db.First(&task, "id = ?", c.Param("id")).Error; err != nil {
				c.JSON(http.StatusNotFound, gin.H{"error": "task not found"})
				return
			}
			if !taskCancellableBy(s.db, c, &task) {
				c.JSON(http.StatusNotFound, gin.H{"error": "task not found"})
				return
			}
			if err := tasks.CancelTask(c.Request.Context(), c.Param("id"), p.Name); err != nil {
				c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
				return
			}
			c.JSON(http.StatusOK, gin.H{"status": "cancelled"})
		})
	}

	// Audit (rootd trail + REST mutations share audit_logs).
	api.GET("/audit", authsvc.Require(authsvc.PermAuditRead), func(c *gin.Context) {
		limit := queryLimit(c, 100)
		q := s.db.Model(&db.AuditLog{}).Order("ts DESC").Limit(limit)
		if v := c.Query("server_id"); v != "" {
			q = q.Where("server_id = ?", v)
		}
		if v := c.Query("action"); v != "" {
			q = q.Where("action = ?", v)
		}
		if v := c.Query("source"); v != "" {
			q = q.Where("source = ?", v)
		}
		var items []db.AuditLog
		q.Find(&items)
		c.JSON(http.StatusOK, gin.H{"items": items})
	})

	// Metrics: latest sample per (metric, labels) for one server (P1;
	// rollup series land with P2).
	api.GET("/servers/:id/metrics/latest", authsvc.Require(authsvc.PermMetricsRead), func(c *gin.Context) {
		type row struct {
			Metric     string  `json:"metric"`
			LabelsHash string  `json:"-"`
			Labels     string  `json:"labels"`
			TS         int64   `json:"ts"`
			Value      float64 `json:"value"`
		}
		var rows []row
		s.db.Raw(`
			SELECT DISTINCT ON (metric, labels_hash) metric, labels_hash, labels, ts, value
			FROM metric_samples WHERE server_id = ? AND ts >= ?
			ORDER BY metric, labels_hash, ts DESC`,
			c.Param("id"), time.Now().Add(-time.Hour).UnixMilli()).Scan(&rows)
		c.JSON(http.StatusOK, gin.H{"items": rows})
	})

	// ADR-0006 P1 keeps 48h of samples; the home resource strip draws a
	// 24h sparkline per metric through this range endpoint. Stride
	// downsampling to <= 288 points — a sparkline never needs more.
	api.GET("/servers/:id/metrics/range", authsvc.Require(authsvc.PermMetricsRead), func(c *gin.Context) {
		metric := c.Query("metric")
		if metric == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "metric required"})
			return
		}
		hours := 24
		if h, err := strconv.Atoi(c.DefaultQuery("hours", "24")); err == nil && h > 0 {
			hours = h
		}
		if hours > 48 {
			hours = 48 // retention ceiling
		}
		type point struct {
			TS    int64   `json:"ts"`
			Value float64 `json:"value"`
		}
		var pts []point
		q := `SELECT ts, value FROM metric_samples WHERE server_id = ? AND metric = ? AND ts >= ?`
		args := []any{c.Param("id"), metric, time.Now().Add(-time.Duration(hours) * time.Hour).UnixMilli()}
		if inc := c.Query("labelsIncludes"); inc != "" {
			q += ` AND labels LIKE ?`
			args = append(args, "%"+inc+"%")
		}
		q += ` ORDER BY ts ASC`
		s.db.Raw(q, args...).Scan(&pts)
		const maxPoints = 288
		if len(pts) > maxPoints {
			stride := (len(pts) + maxPoints - 1) / maxPoints
			thinned := pts[:0:maxPoints]
			for i := 0; i < len(pts); i += stride {
				thinned = append(thinned, pts[i])
			}
			pts = thinned
		}
		c.JSON(http.StatusOK, gin.H{"metric": metric, "points": pts})
	})

	// ---- Docker REST (M2.1) -------------------------------------------------
	// Browser → Central → Task Engine → gRPC → Agent → rootd → Docker SDK.
	// Every route is a task wrapper: it creates a typed docker op scoped to
	// the path server (server-existence check = the resource-ownership
	// anchor; the op then executes only on that server's agent) and waits a
	// bounded budget. Done inside the budget → 200 with the result; still
	// pending at the deadline → 202 + task id (browser polls GET /tasks/:id,
	// which settles via agent result or sweeper — no silent orphans).
	//
	// RBAC: docker:read gates the whole group (info/list/inspect/stats),
	// docker:admin narrows start/stop/restart. Viewer keeps read-only
	// visibility. Rootd re-validates every target independently (M2.1
	// security model — central is the first gate, not the last).
	if tasks != nil {
		dockerRead := api.Group("/servers/:id/docker", authsvc.Require(authsvc.PermDockerRead))
		dockerRead.GET("/info", func(c *gin.Context) {
			runDockerOp(s, c, "docker.info", gin.H{})
		})
		dockerRead.GET("/containers", func(c *gin.Context) {
			runDockerOp(s, c, "docker.container.list", gin.H{"all": c.Query("all") == "true"})
		})
		dockerRead.GET("/containers/:target", func(c *gin.Context) {
			runDockerOp(s, c, "docker.container.inspect", gin.H{"target": c.Param("target")})
		})
		dockerRead.GET("/containers/:target/stats", func(c *gin.Context) {
			runDockerOp(s, c, "docker.container.stats", gin.H{"target": c.Param("target")})
		})

		// M2.1.5 reads: images / networks / volumes lists + inspects + container logs.
		dockerRead.GET("/images", func(c *gin.Context) {
			runDockerOp(s, c, "docker.image.list", gin.H{"all": c.Query("all") == "true"})
		})
		dockerRead.GET("/images/dangling", func(c *gin.Context) {
			runScopedOp(s, c, "docker.image.dangling", map[string]any{}, 90)
		})
		dockerRead.GET("/images/:target", func(c *gin.Context) {
			runDockerOp(s, c, "docker.image.inspect", gin.H{"target": c.Param("target")})
		})
		dockerRead.GET("/containers/:target/logs", func(c *gin.Context) {
			tail, _ := strconv.ParseInt(c.DefaultQuery("tail", "0"), 10, 64)
			runDockerOp(s, c, "docker.container.logs", gin.H{
				"target":     c.Param("target"),
				"tail":       tail,
				"timestamps": c.Query("timestamps") == "true",
			})
		})
		dockerRead.GET("/networks", func(c *gin.Context) {
			runDockerOp(s, c, "docker.network.list", gin.H{})
		})
		dockerRead.GET("/networks/:target", func(c *gin.Context) {
			runDockerOp(s, c, "docker.network.inspect", gin.H{"target": c.Param("target")})
		})
		dockerRead.GET("/volumes", func(c *gin.Context) {
			runDockerOp(s, c, "docker.volume.list", gin.H{})
		})
		dockerRead.GET("/volumes/:target", func(c *gin.Context) {
			runDockerOp(s, c, "docker.volume.inspect", gin.H{"target": c.Param("target")})
		})

		dockerAdmin := api.Group("/servers/:id/docker/containers/:target",
			authsvc.Require(authsvc.PermDockerAdmin))
		dockerAdmin.POST("/start", func(c *gin.Context) {
			runDockerOp(s, c, "docker.container.start", gin.H{"target": c.Param("target")})
		})
		dockerAdmin.POST("/stop", func(c *gin.Context) {
			runDockerOp(s, c, "docker.container.stop", gin.H{
				"target":  c.Param("target"),
				"timeout": stopTimeout(c),
			})
		})
		dockerAdmin.POST("/restart", func(c *gin.Context) {
			runDockerOp(s, c, "docker.container.restart", gin.H{
				"target":  c.Param("target"),
				"timeout": stopTimeout(c),
			})
		})

		// M2.1.5 mutations (docker:admin): container remove, image
		// pull/remove/tag, network create/remove, volume create/remove.
		dockerAdmin.POST("/remove", func(c *gin.Context) {
			var body struct {
				Force         bool `json:"force"`
				RemoveVolumes bool `json:"remove_volumes"`
			}
			_ = c.ShouldBindJSON(&body)
			runDockerOp(s, c, "docker.container.remove", gin.H{
				"target":         c.Param("target"),
				"force":          body.Force,
				"remove_volumes": body.RemoveVolumes,
			})
		})

		dockerWrite := api.Group("/servers/:id/docker", authsvc.Require(authsvc.PermDockerAdmin))

		// container create sits at the /containers level (no :target yet)
		dockerWrite.POST("/containers", func(c *gin.Context) {
			var body struct {
				Name          string   `json:"name"`
				Image         string   `json:"image"`
				Cmd           []string `json:"cmd"`
				Env           []string `json:"env"`
				Ports         []string `json:"ports"`
				Volumes       []string `json:"volumes"`
				RestartPolicy string   `json:"restart_policy"`
				Network       string   `json:"network"`
				Privileged    bool     `json:"privileged"`
			}
			_ = c.ShouldBindJSON(&body)
			runDockerOp(s, c, "docker.container.create", gin.H{
				"name": body.Name, "image": body.Image,
				"cmd": body.Cmd, "env": body.Env,
				"ports": body.Ports, "volumes": body.Volumes,
				"restart_policy": body.RestartPolicy, "network": body.Network,
				"privileged": body.Privileged,
			})
		})

		dockerWrite.POST("/images/prune", func(c *gin.Context) {
			var body struct {
				Force bool `json:"force"`
			}
			_ = c.ShouldBindJSON(&body)
			runScopedOp(s, c, "docker.image.prune", map[string]any{"force": body.Force}, 300)
		})
		dockerWrite.POST("/images/pull", func(c *gin.Context) {
			var body struct {
				Reference string `json:"reference"`
				Timeout   int64  `json:"timeout"`
			}
			_ = c.ShouldBindJSON(&body)
			runDockerOp(s, c, "docker.image.pull", gin.H{
				"reference": body.Reference,
				"timeout":   body.Timeout,
			})
		})
		dockerWrite.POST("/images/:target/remove", func(c *gin.Context) {
			var body struct {
				Force bool `json:"force"`
			}
			_ = c.ShouldBindJSON(&body)
			runDockerOp(s, c, "docker.image.remove", gin.H{
				"target": c.Param("target"),
				"force":  body.Force,
			})
		})
		dockerWrite.POST("/images/:target/tag", func(c *gin.Context) {
			var body struct {
				Repository string `json:"repository"`
				Tag        string `json:"tag"`
			}
			_ = c.ShouldBindJSON(&body)
			runDockerOp(s, c, "docker.image.tag", gin.H{
				"source":     c.Param("target"),
				"repository": body.Repository,
				"tag":        body.Tag,
			})
		})

		dockerWrite.POST("/networks", func(c *gin.Context) {
			var body struct {
				Name   string `json:"name"`
				Driver string `json:"driver"`
				Subnet string `json:"subnet"`
			}
			_ = c.ShouldBindJSON(&body)
			runDockerOp(s, c, "docker.network.create", gin.H{
				"name": body.Name, "driver": body.Driver, "subnet": body.Subnet,
			})
		})
		dockerWrite.POST("/networks/:target/remove", func(c *gin.Context) {
			runDockerOp(s, c, "docker.network.remove", gin.H{"target": c.Param("target")})
		})

		dockerWrite.POST("/volumes", func(c *gin.Context) {
			var body struct {
				Name string `json:"name"`
			}
			_ = c.ShouldBindJSON(&body)
			runDockerOp(s, c, "docker.volume.create", gin.H{"name": body.Name})
		})
		dockerWrite.POST("/volumes/:target/remove", func(c *gin.Context) {
			var body struct {
				Force bool `json:"force"`
			}
			_ = c.ShouldBindJSON(&body)
			runDockerOp(s, c, "docker.volume.remove", gin.H{
				"target": c.Param("target"),
				"force":  body.Force,
			})
		})
	}

	// ---- Compose REST (M2.2) ----------------------------------------------
	// Same task-wrapper discipline as docker, plus the DB registry layer
	// (compose_projects + compose_file_versions). See compose.go.
	registerComposeRoutes(s, api, tasks, auth)

	// ---- Firewall REST (M2.3) ----------------------------------------------
	// Same task-wrapper discipline as docker. See firewall.go.
	registerFirewallRoutes(s, api)

	// ---- Cronjob REST (M2.3) ------------------------------------------------
	// Same task-wrapper discipline. See cronjob.go.
	registerCronjobRoutes(s, api)

	// ---- File manager REST (M2.3) --------------------------------------------
	// Same task-wrapper discipline. See fileops.go.
	registerFileOpsRoutes(s, api)

	// ---- Process & unit REST (M2.3) ------------------------------------------
	// Same task-wrapper discipline. See procops.go.
	registerProcOpsRoutes(s, api)

	// ---- Snapshot REST (M2.3) -------------------------------------------------
	// Same task-wrapper discipline. See snapshotops.go.
	registerSnapshotOpsRoutes(s, api)

	// ---- Host tools REST (M2.3) ------------------------------------------------
	// Same task-wrapper discipline. See sysinfoops.go.
	registerSysinfoOpsRoutes(s, api)

	// ---- Database REST (M2.3 batch 2) ------------------------------------------
	// Same task-wrapper discipline. See databaseops.go.
	registerDatabaseOpsRoutes(s, api)

	// ---- Security REST (M2.3 batch 3) ------------------------------------------
	// Same task-wrapper discipline. See securityops.go.
	registerSecurityOpsRoutes(s, api)

	// ---- Sites REST (M2.3 batch 4) ---------------------------------------------
	// Same task-wrapper discipline. See nginxops.go + siteops.go.
	registerNginxOpsRoutes(s, api)
	registerSiteOpsRoutes(s, api)

	// ---- Network REST (M2.3 batch 9) -------------------------------------------
	// Same task-wrapper discipline. See networkops.go.
	registerNetworkOpsRoutes(s, api)

	// SSE event stream.
	if bus != nil {
		api.GET("/events", authsvc.Require(authsvc.PermEventsRead), func(c *gin.Context) {
			sseHandler(c, bus)
		})
	}

	// Terminal (M2.11): lease + sessions + WS. Registered unconditionally —
	// SetTerminal lands AFTER server.New (registerREST runs inside New), so
	// the nil check belongs in the handlers, not here. terminal:exec gates all.
	s.registerTerminalRoutes(api)
	registerSettingsRoutes(s, api)
	registerUsersRoutes(s, api)
	registerNotifyRoutes(s, api)

	// --- public (no auth): file share viewer --------------------------------------
	registerPublicShareRoute(s, s.eng.Group(""))
}

// sseHandler streams bus events to one client (text/event-stream).
func sseHandler(c *gin.Context, bus *eventbus.Bus) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Writer.Flush()

	ch, unsub := bus.Subscribe()
	defer unsub()

	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-c.Request.Context().Done():
			return
		case <-ping.C:
			_, _ = fmt.Fprint(c.Writer, ": ping\n\n")
			c.Writer.Flush()
		case ev, ok := <-ch:
			if !ok {
				return
			}
			data, _ := json.Marshal(ev)
			_, _ = fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", ev.Topic, data)
			c.Writer.Flush()
		}
	}
}

func queryLimit(c *gin.Context, def int) int {
	limit := def
	if v := c.Query("limit"); v != "" {
		_, _ = fmt.Sscanf(v, "%d", &limit) // invalid -> default, clamped below
	}
	if limit <= 0 || limit > 1000 {
		limit = def
	}
	return limit
}

func newUUID() string {
	u, err := uuid.NewV7()
	if err != nil {
		return fmt.Sprintf("uuid-%d", time.Now().UnixNano())
	}
	return u.String()
}

// ---- docker REST helpers (M2.1) ------------------------------------------------

// dockerBudgets: wait seconds per op class before the 202 shape. Vars so
// the REST tests shrink them (a docker op without a connected agent must
// not make the suite wait a minute).
var (
	dockerReadBudgetSec   = 30
	dockerActionBudgetSec = 60
)

func stopTimeout(c *gin.Context) int64 {
	var body struct {
		Timeout int64 `json:"timeout"`
	}
	_ = c.ShouldBindJSON(&body)
	return body.Timeout
}

// runDockerOp is the task wrapper: server-existence check (ownership anchor),
// CreateTask with the path server as scope, bounded wait, 200-with-result or
// 202-with-task-id.
func runDockerOp(s *Server, c *gin.Context, op string, params map[string]any) {
	serverID := c.Param("id")
	var cnt int64
	if err := s.db.Model(&db.Server{}).Where("id = ?", serverID).Count(&cnt).Error; err != nil || cnt == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "server not found"})
		return
	}
	paramsJSON, _ := json.Marshal(params)
	budget := dockerReadBudgetSec
	if op == "docker.container.start" || op == "docker.container.stop" || op == "docker.container.restart" {
		budget = dockerActionBudgetSec
	}
	task, _, err := s.tasks.CreateTask(c.Request.Context(), taskengine.CreateRequest{
		ScopeServerID: serverID,
		Op:            op,
		ParamsJSON:    paramsJSON,
		CreatedBy:     authsvc.PrincipalFrom(c).Name,
		TimeoutSec:    budget,
	})
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, taskengine.ErrOpNotFound) {
			code = http.StatusBadRequest
		}
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	deadline := time.Now().Add(time.Duration(budget) * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-c.Request.Context().Done():
			c.JSON(http.StatusOK, gin.H{"task_id": task.ID, "status": task.Status, "accepted": true})
			return
		case <-time.After(250 * time.Millisecond):
		}
		var cur db.Task
		if err := s.db.First(&cur, "id = ?", task.ID).Error; err != nil {
			break
		}
		switch cur.Status {
		case "succeeded":
			var result any
			if len(cur.Result) > 0 {
				_ = json.Unmarshal(cur.Result, &result)
			}
			c.JSON(http.StatusOK, gin.H{
				"task_id": cur.ID, "status": cur.Status, "result": result,
			})
			return
		case "failed", "expired", "cancelled":
			c.JSON(http.StatusOK, gin.H{
				"task_id":    cur.ID,
				"status":     cur.Status,
				"error_code": cur.ErrorCode,
				"error":      cur.ErrorMessage,
			})
			return
		}
	}
	c.JSON(http.StatusAccepted, gin.H{
		"task_id": task.ID, "status": task.Status, "accepted": true,
		"poll": "/api/v1/tasks/" + task.ID,
	})
}

// ---- task polling authorization (P1 review) -----------------------------------

// taskServerScopes returns the set of server ids the principal may act on:
// nil = unrestricted (the EXPLICIT tasks:read:all permission — owner/admin
// builtins; never an implicit widening through users:manage/agents:manage);
// otherwise the user's ServerGrant set, expiry-filtered.
func taskServerScopes(d *gorm.DB, c *gin.Context) map[string]bool {
	p := authsvc.PrincipalFrom(c)
	if p == nil {
		return map[string]bool{}
	}
	if p.Can(authsvc.PermTasksReadAll) {
		return nil
	}
	allowed := map[string]bool{}
	var grants []db.ServerGrant
	d.Where("user_id = ?", p.UserID).Find(&grants)
	now := time.Now()
	for _, g := range grants {
		if g.ServerID != nil && (g.ExpiresAt == nil || g.ExpiresAt.After(now)) {
			allowed[*g.ServerID] = true
		}
	}
	return allowed
}

// isSystemCreator reports whether a created_by value marks a system-origin
// task (the engine sweeper writes "system"; cron writes "cron"; API keys
// write the key name). User-created tasks carry the principal's user name.
func isSystemCreator(createdBy string) bool {
	return createdBy == "system" || createdBy == "cron"
}

// taskAuthorizedBy is the ONE authorization rule shared by the list
// filter, the detail route and the cancel route (closure round P1-2).
// The unscoped branch runs FIRST — an empty scope_server_id is not a
// free pass (the old rule short-circuited on NULL scope before any
// ownership check):
//
//   - unscoped task → system-origin (created_by system/cron) is visible
//     to every tasks:read holder (the system-task visibility policy);
//     a USER-created unscoped task is visible only to its creator
//     (created_by = principal name) or tasks:read:all holders;
//   - scoped task → tasks:read:all (nil scopes) or a grant on the server.
func taskAuthorizedBy(p *authsvc.Principal, scopes map[string]bool, task *db.Task) bool {
	if task.ScopeServerID == nil {
		// Unscoped: system tasks visible to all; user tasks creator-only.
		if isSystemCreator(task.CreatedBy) {
			return true
		}
		if scopes == nil {
			return true // tasks:read:all reads user unscoped tasks too
		}
		return p != nil && task.CreatedBy == p.Name
	}
	if scopes == nil {
		return true // tasks:read:all
	}
	return scopes[*task.ScopeServerID]
}

// applyTaskScopeFilter narrows a task list query to the principal's scope,
// applying the same rule as taskAuthorizedBy (unscoped system tasks + own
// unscoped tasks + granted servers).
func applyTaskScopeFilter(d *gorm.DB, c *gin.Context, q *gorm.DB) *gorm.DB {
	p := authsvc.PrincipalFrom(c)
	scopes := taskServerScopes(d, c)
	if scopes == nil {
		return q
	}
	ids := make([]string, 0, len(scopes))
	for id := range scopes {
		ids = append(ids, id)
	}
	// Unscoped side: system creators OR this principal's own name.
	unscoped := q.Where("scope_server_id IS NULL AND (created_by IN ? OR created_by = ?)",
		[]string{"system", "cron"}, principalName(p))
	if len(ids) == 0 {
		return unscoped
	}
	return unscoped.Or("scope_server_id IN ?", ids)
}

// principalName extracts the name defensively (nil principal = anonymous).
func principalName(p *authsvc.Principal) string {
	if p == nil {
		return ""
	}
	return p.Name
}

// taskReadableBy is the single-task counterpart of applyTaskScopeFilter.
func taskReadableBy(d *gorm.DB, c *gin.Context, task *db.Task) bool {
	p := authsvc.PrincipalFrom(c)
	return taskAuthorizedBy(p, taskServerScopes(d, c), task)
}

// taskCancellableBy is the cancel-route counterpart: the scoped/server rule
// is IDENTICAL to taskAuthorizedBy (the same scopes map — a server grant is
// server authority, read or cancel), but the unscoped/system branch keeps
// the read rule while the GLOBAL branch requires the explicit
// tasks:cancel:all (tasks:read:all must not imply cancel authority).
func taskCancellableBy(d *gorm.DB, c *gin.Context, task *db.Task) bool {
	p := authsvc.PrincipalFrom(c)
	if p == nil {
		return false
	}
	if p.Can(authsvc.PermTasksCancelAll) {
		return true // explicit global cancel
	}
	scopes := taskServerScopes(d, c)
	if task.ScopeServerID == nil {
		// Unscoped (boundary-check round): a system/cron task is a GLOBAL
		// object — cancelling one requires the explicit tasks:cancel:all
		// (checked above), NOT a server grant and NOT creatorship of some
		// other user's task. Read visibility stays the loose system-task
		// policy; cancel authority does not follow it. A user's OWN
		// unscoped task stays cancellable by its creator (the creator
		// branch — cancel authority over one's own task, same as the
		// read rule).
		return task.CreatedBy == p.Name
	}
	// Scoped: a server grant is server authority for cancel too.
	// tasks:read:all alone does NOT cancel — scopes==nil means no grant
	// and no cancel:all, so the scoped task is unreachable.
	return scopes != nil && scopes[*task.ScopeServerID]
}
