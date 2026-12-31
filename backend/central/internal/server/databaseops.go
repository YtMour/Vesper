package server

// databaseops.go — the M2.3 database REST surface (batch 2).
// database:read gates list/databases/users; database:admin narrows
// create/drop/dump.

import (
	"github.com/gin-gonic/gin"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
)

func registerDatabaseOpsRoutes(s *Server, api *gin.RouterGroup) {
	dg := api.Group("/servers/:id/databases", authsvc.Require(authsvc.PermDbRead))
	dg.GET("", func(c *gin.Context) {
		runScopedOp(s, c, "db.list", map[string]any{}, 60)
	})
	dg.GET("/list", func(c *gin.Context) {
		runScopedOp(s, c, "db.databases", map[string]any{"engine": c.Query("engine")}, 90)
	})
	dg.GET("/users", func(c *gin.Context) {
		runScopedOp(s, c, "db.users", map[string]any{"engine": c.Query("engine")}, 90)
	})

	dg.GET("/query", func(c *gin.Context) {
		runScopedOp(s, c, "db.query", map[string]any{"engine": c.Query("engine"), "database": c.Query("database"), "sql": c.Query("sql")}, 150)
	})

	dgAdmin := dg.Group("", authsvc.Require(authsvc.PermDbAdmin))
	dgAdmin.POST("/user/create", func(c *gin.Context) {
		var body struct {
			Engine   string `json:"engine"`
			Name     string `json:"name"`
			Password string `json:"password"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "db.user.create", map[string]any{"engine": body.Engine, "name": body.Name, "password": body.Password}, 90)
	})
	dgAdmin.POST("/user/grant", func(c *gin.Context) {
		var body struct {
			Engine     string `json:"engine"`
			Name       string `json:"name"`
			Database   string `json:"database"`
			Privileges string `json:"privileges"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "db.user.grant", map[string]any{"engine": body.Engine, "name": body.Name, "database": body.Database, "privileges": body.Privileges}, 90)
	})
	dgAdmin.POST("/user/drop", func(c *gin.Context) {
		var body struct {
			Engine string `json:"engine"`
			Name   string `json:"name"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "db.user.drop", map[string]any{"engine": body.Engine, "name": body.Name}, 90)
	})
	dgAdmin.POST("/create", func(c *gin.Context) {
		var body struct {
			Engine string `json:"engine"`
			Name   string `json:"name"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "db.create", map[string]any{"engine": body.Engine, "name": body.Name}, 90)
	})
	dgAdmin.POST("/drop", func(c *gin.Context) {
		var body struct {
			Engine string `json:"engine"`
			Name   string `json:"name"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "db.drop", map[string]any{"engine": body.Engine, "name": body.Name}, 120)
	})
	dgAdmin.POST("/dump", func(c *gin.Context) {
		var body struct {
			Engine string `json:"engine"`
			Name   string `json:"name"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "db.dump", map[string]any{"engine": body.Engine, "name": body.Name}, 300)
	})
}