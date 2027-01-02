package server

// sysinfoops.go — the M2.3 host-tools REST surface. system:read gates
// overview/disks/network/journal; system:admin narrows clean.

import (
	"github.com/gin-gonic/gin"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
)

func registerSysinfoOpsRoutes(s *Server, api *gin.RouterGroup) {
	so := api.Group("/servers/:id/sysinfo", authsvc.Require(authsvc.PermSystemRead))
	so.GET("/overview", func(c *gin.Context) {
		runScopedOp(s, c, "sysinfo.overview", map[string]any{}, 60)
	})
	so.GET("/gpu", func(c *gin.Context) {
		runScopedOp(s, c, "sysinfo.gpu", map[string]any{}, 30)
	})
	so.GET("/disks", func(c *gin.Context) {
		params := map[string]any{}
		if c.Query("all") == "true" {
			params["all"] = true
		}
		runScopedOp(s, c, "sysinfo.disks", params, 60)
	})
	so.GET("/network", func(c *gin.Context) {
		runScopedOp(s, c, "sysinfo.network", map[string]any{}, 60)
	})
	so.GET("/journal", func(c *gin.Context) {
		params := map[string]any{}
		if q := c.Query("unit"); q != "" {
			params["unit"] = q
		}
		if q := c.Query("grep"); q != "" {
			params["grep"] = q
		}
		if q := c.Query("lines"); q != "" {
			params["lines"] = q
		}
		runScopedOp(s, c, "sysinfo.journal", params, 90)
	})

	soAdmin := so.Group("", authsvc.Require(authsvc.PermSystemAdmin))
	soAdmin.POST("/clean", func(c *gin.Context) {
		var body struct {
			Targets []string `json:"targets"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "sysinfo.clean", map[string]any{"targets": body.Targets}, 300)
	})
}