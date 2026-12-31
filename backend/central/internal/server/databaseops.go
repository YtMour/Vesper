package server

// databaseops.go — the M2.3 database REST surface (batch 2).
// database:read gates list/databases/users; database:admin narrows
// create/drop/dump.

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/central/internal/authsvc"
	"github.com/vesper/vesper/backend/central/internal/db"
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
		engine := c.Query("engine")
		database := c.Query("database")
		sqlText := c.Query("sql")
		principal := authsvc.PrincipalFrom(c)
		// run through runScopedOp but capture the outcome for the history
		// row: reuse the wrapper by calling it with a recorder.
		runScopedOpRecorded(s, c, "db.query", map[string]any{"engine": engine, "database": database, "sql": sqlText}, 150,
			func(taskID string, ok bool, errMsg string, resultJSON []byte) {
				// psql/mysql exit 0 even when the SQL errors — the error
				// text is in the output. Detect the error markers.
				if ok && len(resultJSON) > 0 {
					s := string(resultJSON)
					if strings.Contains(s, "ERROR:") || strings.Contains(s, "error:") || strings.Contains(s, "FATAL:") {
						ok = false
						if idx := strings.Index(s, "ERROR:"); idx >= 0 {
							end := idx + 200
							if end > len(s) {
								end = len(s)
							}
							errMsg = s[idx:end]
						}
					}
				}
				row := db.SqlQueryHistory{
					ID: newHistoryID(), UserID: principal.UserID, ServerID: c.Param("id"),
					Engine: engine, Database: database, SQL: sqlText,
					Ok: ok, ErrorMsg: truncateErrMsg(errMsg), CreatedAt: time.Now().UTC(),
				}
				_ = s.db.Create(&row).Error
			})
	})
	dg.GET("/history", func(c *gin.Context) {
		limit := 50
		if q := c.Query("limit"); q != "" {
			fmt.Sscanf(q, "%d", &limit)
		}
		if limit <= 0 || limit > 200 {
			limit = 50
		}
		principal := authsvc.PrincipalFrom(c)
		var rows []db.SqlQueryHistory
		s.db.Where("user_id = ?", principal.UserID).Order("created_at DESC").Limit(limit).Find(&rows)
		out := vespercv1.DbHistoryListResponse{}
		for _, r := range rows {
			out.Items = append(out.Items, &vespercv1.DbHistoryItem{
				Id: r.ID, Engine: r.Engine, Database: r.Database, Sql: r.SQL,
				Ok: r.Ok, ErrorMsg: r.ErrorMsg, CreatedAt: r.CreatedAt.UTC().Format(time.RFC3339),
			})
		}
		c.JSON(http.StatusOK, gin.H{"result": out})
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
func truncateErrMsg(s string) string {
	if len(s) > 512 {
		return s[len(s)-512:]
	}
	return s
}

func newHistoryID() string {
	return newUUID()
}
