package server

// snapshotops.go — the M2.3 snapshot REST surface. snapshot:read gates
// list/manifest; snapshot:admin narrows create/delete.

import (
	"github.com/gin-gonic/gin"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
)

func registerSnapshotOpsRoutes(s *Server, api *gin.RouterGroup) {
	so := api.Group("/servers/:id/snapshots", authsvc.Require(authsvc.PermSnapshotRead))
	so.GET("", func(c *gin.Context) {
		runScopedOp(s, c, "snapshot.list", map[string]any{}, 120)
	})
	so.GET("/manifest", func(c *gin.Context) {
		runScopedOp(s, c, "snapshot.manifest", map[string]any{"stamp": c.Query("stamp")}, 60)
	})

	soAdmin := so.Group("", authsvc.Require(authsvc.PermSnapshotAdmin))
	soAdmin.POST("", func(c *gin.Context) {
		var body struct {
			Name string   `json:"name"`
			Dirs []string `json:"dirs"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "snapshot.create", map[string]any{"name": body.Name, "dirs": body.Dirs}, 300)
	})
	soAdmin.POST("/delete", func(c *gin.Context) {
		var body struct {
			Stamp string `json:"stamp"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "snapshot.delete", map[string]any{"stamp": body.Stamp}, 60)
	})
}
