package server

// firewall.go — the M2.3 firewall REST surface. Same task-wrapper shape as
// docker: every route is a typed op scoped to the server, synchronous up to
// the op budget. firewall:read gates status/rules.list; firewall:admin
// narrows the rule writes, apply and reset.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
	"github.com/vesper/vesper/backend/central/internal/db"
	"github.com/vesper/vesper/backend/central/internal/taskengine"
)

func registerFirewallRoutes(s *Server, api *gin.RouterGroup) {
	fw := api.Group("/servers/:id/firewall", authsvc.Require(authsvc.PermFirewallRead))
	fw.GET("/status", func(c *gin.Context) {
		runFirewallOp(s, c, "firewall.status", nil)
	})
	fw.GET("/rules", func(c *gin.Context) {
		runFirewallOp(s, c, "firewall.rules.list", nil)
	})

	fwAdmin := fw.Group("", authsvc.Require(authsvc.PermFirewallAdmin))
	fwAdmin.POST("/rules", func(c *gin.Context) {
		var body struct {
			Action  string `json:"action"`
			Proto   string `json:"proto"`
			Port    string `json:"port"`
			Source  string `json:"source"`
			Comment string `json:"comment"`
		}
		_ = c.ShouldBindJSON(&body)
		runFirewallOp(s, c, "firewall.rules.add", map[string]any{
			"action":  strings.TrimSpace(body.Action),
			"proto":   strings.TrimSpace(body.Proto),
			"port":    strings.TrimSpace(body.Port),
			"source":  strings.TrimSpace(body.Source),
			"comment": body.Comment,
		})
	})
	fwAdmin.DELETE("/rules/:ruleId", func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("ruleId"), 10, 64)
		if err != nil || id < 1 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "规则 id 无效"})
			return
		}
		runFirewallOp(s, c, "firewall.rules.remove", map[string]any{"id": id})
	})
	fwAdmin.POST("/apply", func(c *gin.Context) {
		runFirewallOp(s, c, "firewall.apply", nil)
	})
	fwAdmin.POST("/reset", func(c *gin.Context) {
		runFirewallOp(s, c, "firewall.reset", nil)
	})
}

func runFirewallOp(s *Server, c *gin.Context, op string, params map[string]any) {
	runScopedOp(s, c, op, params, 60)
}

// runScopedOp is the task wrapper: create the typed op scoped to the
// server, poll to the budget, answer with the terminal result (or the
// task id for browser polling).
func runScopedOp(s *Server, c *gin.Context, op string, params map[string]any, budget int) {
	serverID := c.Param("id")
	var cnt int64
	if err := s.db.Model(&db.Server{}).Where("id = ?", serverID).Count(&cnt).Error; err != nil || cnt == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "server not found"})
		return
	}
	createdBy := ""
	if p := authsvc.PrincipalFrom(c); p != nil {
		createdBy = p.Name
	}
	result, status, opErr := s.runOpSync(c.Request.Context(), serverID, op, params, budget, createdBy)
	if opErr != nil {
		code := http.StatusInternalServerError
		if errors.Is(opErr, taskengine.ErrOpNotFound) {
			code = http.StatusBadRequest
		}
		c.JSON(code, gin.H{"error": opErr.Error()})
		return
	}
	c.JSON(http.StatusOK, result)
	_ = status
}

// runOpSync is the shared core: create the scoped task, poll until it
// settles, return the unwrapped result (M2.16: the public share route
// needs the CONTENT, not a JSON write — it calls this directly).
func (s *Server) runOpSync(ctx context.Context, serverID, op string, params map[string]any, budget int, createdBy string) (any, string, error) {
	if params == nil {
		params = map[string]any{} // protojson chokes on a bare null body
	}
	paramsJSON, _ := json.Marshal(params)
	task, _, err := s.tasks.CreateTask(ctx, taskengine.CreateRequest{
		ScopeServerID: serverID,
		Op:            op,
		ParamsJSON:    paramsJSON,
		CreatedBy:     createdBy,
		TimeoutSec:    budget,
	})
	if err != nil {
		return nil, "", err
	}
	deadline := time.Now().Add(time.Duration(budget) * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return map[string]any{"task_id": task.ID, "status": task.Status, "accepted": true}, task.Status, nil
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
			return map[string]any{"task_id": cur.ID, "status": cur.Status, "result": result}, cur.Status, nil
		case "failed", "expired", "cancelled":
			return map[string]any{
				"task_id":    cur.ID,
				"status":     cur.Status,
				"error_code": cur.ErrorCode,
				"error":      cur.ErrorMessage,
			}, cur.Status, nil
		}
	}
	return map[string]any{"task_id": task.ID, "status": task.Status, "accepted": true}, task.Status, nil
}

// runScopedOpRecorded is runScopedOp with an outcome callback — the
// SQL console uses it to record a history row (ok/error + the result
// JSON) after the task settles.
func runScopedOpRecorded(s *Server, c *gin.Context, op string, params map[string]any, budget int,
	record func(taskID string, ok bool, errMsg string, resultJSON []byte)) {
	serverID := c.Param("id")
	var cnt int64
	if err := s.db.Model(&db.Server{}).Where("id = ?", serverID).Count(&cnt).Error; err != nil || cnt == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "server not found"})
		return
	}
	if params == nil {
		params = map[string]any{}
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
		task = &cur
		switch task.Status {
		case "succeeded":
			record(task.ID, true, "", []byte(task.Result))
			c.JSON(http.StatusOK, gin.H{"task_id": task.ID, "status": task.Status, "result": task.Result})
			return
		case "failed", "expired", "cancelled":
			record(task.ID, false, task.ErrorMessage, nil)
			c.JSON(http.StatusOK, gin.H{"task_id": task.ID, "status": task.Status, "error": task.ErrorMessage})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"task_id": task.ID, "status": task.Status, "accepted": true})
}
