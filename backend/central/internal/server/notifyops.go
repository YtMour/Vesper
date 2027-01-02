package server

// notifyops.go — the bell (M2.16). The engine writes notifications when a
// task settles failed/cancelled or its deadline sweeps; this is the read
// side: list + unread count, mark one read, mark all read.

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
	"github.com/vesper/vesper/backend/central/internal/db"
)

func registerNotifyRoutes(s *Server, api *gin.RouterGroup) {
	g := api.Group("/notifications")
	g.GET("", func(c *gin.Context) {
		p := authsvc.PrincipalFrom(c)
		var items []db.Notification
		s.db.Where("user_id IS NULL OR user_id = ?", p.UserID).
			Order("ts desc").Limit(50).Find(&items)
		var unread int64
		s.db.Model(&db.Notification{}).
			Where("(user_id IS NULL OR user_id = ?) AND read_at IS NULL", p.UserID).
			Count(&unread)
		c.JSON(http.StatusOK, gin.H{"items": items, "unread": unread})
	})
	g.POST("/read-all", func(c *gin.Context) {
		p := authsvc.PrincipalFrom(c)
		now := time.Now()
		s.db.Model(&db.Notification{}).
			Where("(user_id IS NULL OR user_id = ?) AND read_at IS NULL", p.UserID).
			Update("read_at", now)
		c.JSON(http.StatusOK, gin.H{"status": "read"})
	})
	g.POST("/:id/read", func(c *gin.Context) {
		p := authsvc.PrincipalFrom(c)
		now := time.Now()
		s.db.Model(&db.Notification{}).
			Where("id = ? AND (user_id IS NULL OR user_id = ?)", c.Param("id"), p.UserID).
			Update("read_at", now)
		c.JSON(http.StatusOK, gin.H{"status": "read"})
	})
}
