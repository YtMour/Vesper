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
	sg.GET("/recycle", func(c *gin.Context) {
		runScopedOp(s, c, "site.recycle.list", map[string]any{}, 60)
	})
	sg.GET("/logs", func(c *gin.Context) {
		params := map[string]any{"domain": c.Query("domain")}
		if q := c.Query("lines"); q != "" {
			params["lines"] = q
		}
		runScopedOp(s, c, "site.logs", params, 90)
	})

	sgAdmin := sg.Group("", authsvc.Require(authsvc.PermSiteAdmin))
	sgAdmin.POST("/create", func(c *gin.Context) {
		var body struct {
			Domain   string `json:"domain"`
			Root     string `json:"root"`
			Port     string `json:"port"`
			Template string `json:"template"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "site.create", map[string]any{"domain": body.Domain, "root": body.Root, "port": body.Port, "template": body.Template}, 120)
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
	sgAdmin.POST("/recycle/purge", func(c *gin.Context) {
		var body struct {
			Name string `json:"name"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "site.recycle.purge", map[string]any{"name": body.Name}, 90)
	})
	sgAdmin.POST("/certbot", func(c *gin.Context) {
		var body struct {
			Domain  string `json:"domain"`
			Email   string `json:"email"`
			Staging string `json:"staging"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "site.certbot", map[string]any{"domain": body.Domain, "email": body.Email, "staging": body.Staging}, 330)
	})
	sgAdmin.POST("/proxy", func(c *gin.Context) {
		var body struct {
			Domain   string `json:"domain"`
			Upstream string `json:"upstream"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "site.proxy", map[string]any{"domain": body.Domain, "upstream": body.Upstream}, 120)
	})
	sgAdmin.POST("/domains", func(c *gin.Context) {
		var body struct {
			Domain string   `json:"domain"`
			Names  []string `json:"names"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "site.domains", map[string]any{"domain": body.Domain, "names": body.Names}, 120)
	})
	sgAdmin.POST("/update", func(c *gin.Context) {
		var body struct {
			Domain  string `json:"domain"`
			Content string `json:"content"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "site.update", map[string]any{"domain": body.Domain, "content": body.Content}, 120)
	})
	sgAdmin.POST("/remove", func(c *gin.Context) {
		var body struct {
			Domain string `json:"domain"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "site.remove", map[string]any{"domain": body.Domain}, 120)
	})
}
