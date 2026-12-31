package server

// nginxops.go — the M2.3 nginx REST surface (batch 4, the site surface).
// site:read gates status/vhosts; site:admin narrows actions.

import (
	"github.com/gin-gonic/gin"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
)

func registerNginxOpsRoutes(s *Server, api *gin.RouterGroup) {
	ng := api.Group("/servers/:id/nginx", authsvc.Require(authsvc.PermSiteRead))
	ng.GET("/status", func(c *gin.Context) {
		runScopedOp(s, c, "nginx.status", map[string]any{}, 60)
	})
	ng.GET("/vhosts", func(c *gin.Context) {
		runScopedOp(s, c, "nginx.vhosts", map[string]any{}, 90)
	})
	ng.GET("/logs", func(c *gin.Context) {
		params := map[string]any{}
		if q := c.Query("file"); q != "" {
			params["file"] = q
		}
		if q := c.Query("lines"); q != "" {
			params["lines"] = q
		}
		runScopedOp(s, c, "nginx.logs", params, 90)
	})

	ngAdmin := ng.Group("", authsvc.Require(authsvc.PermSiteAdmin))
	ngAdmin.POST("/logrotate", func(c *gin.Context) {
		runScopedOp(s, c, "nginx.logrotate", map[string]any{}, 90)
	})
	ngAdmin.POST("/action", func(c *gin.Context) {
		var body struct {
			Action string `json:"action"`
			Force  bool   `json:"force"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "nginx.action", map[string]any{"action": body.Action, "force": body.Force}, 90)
	})
}
