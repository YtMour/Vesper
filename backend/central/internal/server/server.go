// Package server wires the central HTTP surface (Gin).
//
// Phase 1 skeleton: /healthz and /readyz. REST routes land with the
// auth/REST commits; the router is kept here so main stays thin.
package server

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Server is the HTTP surface.
type Server struct {
	db   *gorm.DB
	eng  *gin.Engine
	http *http.Server
}

// New builds the HTTP server.
func New(db *gorm.DB) *Server {
	gin.SetMode(gin.ReleaseMode)
	eng := gin.New()
	eng.Use(gin.Recovery())

	// Health surface (no auth).
	eng.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	eng.GET("/readyz", func(c *gin.Context) {
		if db == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "degraded", "reason": "db handle"})
			return
		}
		sqlDB, err := db.DB()
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "degraded", "reason": "db handle"})
			return
		}
		if err := sqlDB.PingContext(c.Request.Context()); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "degraded", "reason": "db ping"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ready"})
	})

	return &Server{db: db, eng: eng, http: &http.Server{
		Handler: eng,
		// Skeleton: defaults; tuned with the REST commit.
		ReadHeaderTimeout: 10 * time.Second,
	}}
}

// Handler exposes the underlying engine (tests).
func (s *Server) Handler() http.Handler { return s.eng }

// Listen serves until ctx cancellation.
func (s *Server) Listen(addr string) error {
	s.http.Addr = addr
	return s.http.ListenAndServe()
}

// Shutdown stops the HTTP server gracefully (5s bound).
func (s *Server) Shutdown() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.http.Shutdown(ctx)
}
