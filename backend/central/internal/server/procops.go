package server

// procops.go — the M2.3 process & unit REST surface. process:read gates
// list/ports/info; process:admin narrows kill and unit actions.

import (
	"github.com/gin-gonic/gin"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
)

func registerProcOpsRoutes(s *Server, api *gin.RouterGroup) {
	po := api.Group("/servers/:id/process", authsvc.Require(authsvc.PermProcRead))
	po.GET("", func(c *gin.Context) {
		runScopedOp(s, c, "process.list", map[string]any{}, 60)
	})
	po.GET("/ports", func(c *gin.Context) {
		runScopedOp(s, c, "process.ports", map[string]any{}, 60)
	})
	po.GET("/info", func(c *gin.Context) {
		runScopedOp(s, c, "process.info", map[string]any{"pid": c.Query("pid")}, 60)
	})

	poAdmin := po.Group("", authsvc.Require(authsvc.PermProcAdmin))
	poAdmin.POST("/kill", func(c *gin.Context) {
		var body struct {
			Pid    string `json:"pid"`
			Signal string `json:"signal"`
			Force  bool   `json:"force"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "process.kill", map[string]any{
			"pid": body.Pid, "signal": body.Signal, "force": body.Force,
		}, 60)
	})
	po.GET("/units", func(c *gin.Context) {
		runScopedOp(s, c, "unit.list", map[string]any{"all": c.Query("all") == "true"}, 60)
	})
	poAdmin.POST("/units/action", func(c *gin.Context) {
		var body struct {
			Name   string `json:"name"`
			Action string `json:"action"`
			Force  bool   `json:"force"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "unit.action", map[string]any{
			"name": body.Name, "action": body.Action, "force": body.Force,
		}, 90)
	})
}
