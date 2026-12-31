package server

// networkops.go — the M2.3 network REST surface (batch 9). system:read
// gates net.read; system:admin narrows net.apply (the network family
// shares the system permission pair — it is host tooling).

import (
	"github.com/gin-gonic/gin"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
)

func registerNetworkOpsRoutes(s *Server, api *gin.RouterGroup) {
	ng := api.Group("/servers/:id/net", authsvc.Require(authsvc.PermSystemRead))
	ng.GET("", func(c *gin.Context) {
		runScopedOp(s, c, "net.read", map[string]any{}, 60)
	})

	ng.POST("/diff", func(c *gin.Context) {
		var body struct {
			File      string                    `json:"file"`
			Interface map[string]any            `json:"interface"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "net.diff", map[string]any{"file": body.File, "interface": body.Interface}, 60)
	})

	ngAdmin := ng.Group("", authsvc.Require(authsvc.PermSystemAdmin))
	ngAdmin.POST("/set", func(c *gin.Context) {
		var body struct {
			File      string                    `json:"file"`
			Interface map[string]any            `json:"interface"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "net.set", map[string]any{"file": body.File, "interface": body.Interface}, 90)
	})
	ngAdmin.POST("/apply", func(c *gin.Context) {
		var body struct {
			Force bool `json:"force"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "net.apply", map[string]any{"force": body.Force}, 150)
	})
}
