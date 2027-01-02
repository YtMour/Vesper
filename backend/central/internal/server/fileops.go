package server

// fileops.go — the M2.3 file manager REST surface. Same task-wrapper shape.
// file:read gates list/stat/read (viewer included); file:admin narrows the
// mutations. Paths travel as query parameters or JSON bodies — never both.

import (
	"github.com/gin-gonic/gin"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
)

func registerFileOpsRoutes(s *Server, api *gin.RouterGroup) {
	fo := api.Group("/servers/:id/files", authsvc.Require(authsvc.PermFileRead))
	fo.GET("", func(c *gin.Context) {
		runScopedOp(s, c, "file.list", map[string]any{"path": c.Query("path")}, 60)
	})
	fo.GET("/stat", func(c *gin.Context) {
		runScopedOp(s, c, "file.stat", map[string]any{"path": c.Query("path")}, 60)
	})
	fo.GET("/content", func(c *gin.Context) {
		runScopedOp(s, c, "file.read", map[string]any{"path": c.Query("path")}, 60)
	})
	fo.GET("/download", func(c *gin.Context) {
		runScopedOp(s, c, "file.download", map[string]any{"path": c.Query("path")}, 120)
	})
	fo.GET("/history", func(c *gin.Context) {
		params := map[string]any{}
		if q := c.Query("path"); q != "" {
			params["path"] = q
		}
		if l := c.Query("limit"); l != "" {
			params["limit"] = l
		}
		runScopedOp(s, c, "file.history.list", params, 30)
	})
	fo.GET("/recycle", func(c *gin.Context) {
		runScopedOp(s, c, "file.recycle.list", map[string]any{}, 60)
	})

	foAdmin := fo.Group("", authsvc.Require(authsvc.PermFileAdmin))
	foAdmin.POST("", func(c *gin.Context) {
		var body struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "file.write", map[string]any{"path": body.Path, "content": body.Content}, 60)
	})
	foAdmin.POST("/mkdir", func(c *gin.Context) {
		var body struct {
			Path string `json:"path"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "file.mkdir", map[string]any{"path": body.Path}, 60)
	})
	foAdmin.POST("/remove", func(c *gin.Context) {
		var body struct {
			Path      string `json:"path"`
			Recursive bool   `json:"recursive"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "file.remove", map[string]any{"path": body.Path, "recursive": body.Recursive}, 60)
	})
	foAdmin.POST("/move", func(c *gin.Context) {
		var body struct {
			From string `json:"from"`
			To   string `json:"to"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "file.move", map[string]any{"from": body.From, "to": body.To}, 60)
	})
	foAdmin.POST("/copy", func(c *gin.Context) {
		var body struct {
			From string `json:"from"`
			To   string `json:"to"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "file.copy", map[string]any{"from": body.From, "to": body.To}, 300)
	})
	foAdmin.POST("/chmod", func(c *gin.Context) {
		var body struct {
			Path string `json:"path"`
			Mode string `json:"mode"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "file.chmod", map[string]any{"path": body.Path, "mode": body.Mode}, 60)
	})
	foAdmin.POST("/history/restore", func(c *gin.Context) {
		var body struct {
			Id string `json:"id"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "file.history.restore", map[string]any{"id": body.Id}, 60)
	})
	foAdmin.POST("/recycle", func(c *gin.Context) {
		var body struct {
			Path string `json:"path"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "file.recycle", map[string]any{"path": body.Path}, 90)
	})
	foAdmin.POST("/recycle/purge", func(c *gin.Context) {
		var body struct {
			Name string `json:"name"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "file.recycle.purge", map[string]any{"name": body.Name}, 90)
	})
	foAdmin.POST("/upload", func(c *gin.Context) {
		var body struct {
			Path       string `json:"path"`
			ContentB64 string `json:"content_b64"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "file.upload", map[string]any{"path": body.Path, "content_b64": body.ContentB64}, 120)
	})
	registerShareRoutes(s, fo, foAdmin)

	foAdmin.POST("/chown", func(c *gin.Context) {
		var body struct {
			Path  string `json:"path"`
			User  string `json:"user"`
			Group string `json:"group"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "file.chown", map[string]any{"path": body.Path, "user": body.User, "group": body.Group}, 90)
	})
	foAdmin.POST("/compress", func(c *gin.Context) {
		var body struct {
			Path   string `json:"path"`
			Format string `json:"format"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "file.compress", map[string]any{"path": body.Path, "format": body.Format}, 300)
	})
	foAdmin.POST("/decompress", func(c *gin.Context) {
		var body struct {
			Path string `json:"path"`
			Dest string `json:"dest"`
		}
		_ = c.ShouldBindJSON(&body)
		runScopedOp(s, c, "file.decompress", map[string]any{"path": body.Path, "dest": body.Dest}, 300)
	})
}
