package server

// securityops.go — the M2.3 security REST surface (batch 3).
// security:read gates sshd.config + fail2ban.status; security:admin
// narrows sshd validate/action and fail2ban ban/unban.

import (
	"github.com/gin-gonic/gin"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
)

func registerSecurityOpsRoutes(s *Server, api *gin.RouterGroup) {
	sg := api.Group("/servers/:id/security", authsvc.Require(authsvc.PermSecRead))
	sg.GET("/sshd", func(c *gin.Context) {
		runScopedOp(s, c, "sshd.config", map[string]any{}, 60)
	})
	sg.GET("/fail2ban", func(c *gin.Context) {
		runScopedOp(s, c, "fail2ban.status", map[string]any{}, 90)
	})
	sg.GET("/certs", func(c *gin.Context) {
		runScopedOp(s, c, "cert.list", map[string]any{}, 90)
	})

	sgAdmin := sg.Group("", authsvc.Require(authsvc.PermSecAdmin))
	sgAdmin.POST("/sshd/set", func(c *gin.Context) {
		var body struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "sshd.set", map[string]any{"key": body.Key, "value": body.Value}, 90)
	})
	sgAdmin.POST("/sshd/validate", func(c *gin.Context) {
		runScopedOp(s, c, "sshd.validate", map[string]any{}, 60)
	})
	sgAdmin.POST("/sshd/action", func(c *gin.Context) {
		var body struct {
			Action string `json:"action"`
			Force  bool   `json:"force"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "sshd.action", map[string]any{"action": body.Action, "force": body.Force}, 90)
	})
	sgAdmin.POST("/fail2ban/install", func(c *gin.Context) {
		var body struct {
			Force bool `json:"force"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "fail2ban.install", map[string]any{"force": body.Force}, 330)
	})
	sgAdmin.POST("/certs/issue", func(c *gin.Context) {
		var body struct {
			Domain  string `json:"domain"`
			Email   string `json:"email"`
			Staging string `json:"staging"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "cert.issue", map[string]any{"domain": body.Domain, "email": body.Email, "staging": body.Staging}, 330)
	})
	sgAdmin.POST("/fail2ban/action", func(c *gin.Context) {
		var body struct {
			Jail   string `json:"jail"`
			Action string `json:"action"`
			IP     string `json:"ip"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "fail2ban.action", map[string]any{"jail": body.Jail, "action": body.Action, "ip": body.IP}, 60)
	})
}