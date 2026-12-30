package server

// cronjob.go — the M2.3 cronjob REST surface. Same task-wrapper shape as
// docker/firewall. cronjob:read gates list/logs; cronjob:admin narrows the
// mutations and the immediate run.

import (
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
)

func registerCronjobRoutes(s *Server, api *gin.RouterGroup) {
	cj := api.Group("/servers/:id/cronjobs", authsvc.Require(authsvc.PermCronRead))
	cj.GET("", func(c *gin.Context) {
		runScopedOp(s, c, "cronjob.list", nil, 60)
	})
	cj.GET("/:jobId/logs", func(c *gin.Context) {
		id, _ := strconv.ParseInt(c.Param("jobId"), 10, 64)
		tail, _ := strconv.Atoi(c.DefaultQuery("tail", "200"))
		runScopedOp(s, c, "cronjob.logs", map[string]any{"id": id, "tail": tail}, 60)
	})

	cjAdmin := cj.Group("", authsvc.Require(authsvc.PermCronAdmin))
	cjAdmin.POST("", func(c *gin.Context) {
		var body struct {
			Name    string `json:"name"`
			Spec    string `json:"spec"`
			Command string `json:"command"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "cronjob.create", map[string]any{
			"name": strings.TrimSpace(body.Name), "spec": strings.TrimSpace(body.Spec),
			"command": strings.TrimSpace(body.Command),
		}, 60)
	})
	cjAdmin.PUT("/:jobId", func(c *gin.Context) {
		id, _ := strconv.ParseInt(c.Param("jobId"), 10, 64)
		var body struct {
			Name    string `json:"name"`
			Spec    string `json:"spec"`
			Command string `json:"command"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "cronjob.update", map[string]any{
			"id": id, "name": strings.TrimSpace(body.Name),
			"spec": strings.TrimSpace(body.Spec), "command": strings.TrimSpace(body.Command),
		}, 60)
	})
	cjAdmin.POST("/:jobId/toggle", func(c *gin.Context) {
		id, _ := strconv.ParseInt(c.Param("jobId"), 10, 64)
		var body struct {
			Enabled bool `json:"enabled"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "cronjob.toggle", map[string]any{"id": id, "enabled": body.Enabled}, 60)
	})
	cjAdmin.DELETE("/:jobId", func(c *gin.Context) {
		id, _ := strconv.ParseInt(c.Param("jobId"), 10, 64)
		runScopedOp(s, c, "cronjob.remove", map[string]any{"id": id}, 60)
	})
	cjAdmin.POST("/:jobId/run", func(c *gin.Context) {
		id, _ := strconv.ParseInt(c.Param("jobId"), 10, 64)
		runScopedOp(s, c, "cronjob.run", map[string]any{"id": id}, 330)
	})
}
