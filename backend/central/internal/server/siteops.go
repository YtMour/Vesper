package server

// siteops.go — the M2.3 site REST surface (batch 5, the write side).
// site:read gates site.read; site:admin narrows create/remove.

import (
	"github.com/gin-gonic/gin"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
)

func registerSiteOpsRoutes(s *Server, api *gin.RouterGroup) {
	sg := api.Group("/servers/:id/sites", authsvc.Require(authsvc.PermSiteRead))
	sg.GET("/read", func(c *gin.Context) {
		runScopedOp(s, c, "site.read", map[string]any{"domain": c.Query("domain")}, 60)
	})

	sgAdmin := sg.Group("", authsvc.Require(authsvc.PermSiteAdmin))
	sgAdmin.POST("/create", func(c *gin.Context) {
		var body struct {
			Domain string `json:"domain"`
			Root   string `json:"root"`
			Port   string `json:"port"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "site.create", map[string]any{"domain": body.Domain, "root": body.Root, "port": body.Port}, 120)
	})
	sgAdmin.POST("/ssl", func(c *gin.Context) {
		var body struct {
			Domain   string `json:"domain"`
			CertFile string `json:"cert_file"`
			KeyFile  string `json:"key_file"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "site.ssl", map[string]any{"domain": body.Domain, "cert_file": body.CertFile, "key_file": body.KeyFile}, 120)
	})
	sgAdmin.POST("/ssl/off", func(c *gin.Context) {
		var body struct {
			Domain string `json:"domain"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "site.ssl.off", map[string]any{"domain": body.Domain}, 120)
	})
	sgAdmin.POST("/remove", func(c *gin.Context) {
		var body struct {
			Domain string `json:"domain"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "site.remove", map[string]any{"domain": body.Domain}, 120)
	})
}
