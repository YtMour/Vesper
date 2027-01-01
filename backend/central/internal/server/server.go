// Package server wires the central HTTP surface (Gin): health, web auth
// (session/CSRF/throttle), the REST API (servers/agents/enrollments/tasks/
// audit/metrics) and the SSE event stream.
package server

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
	"github.com/vesper/vesper/backend/central/internal/enrollment"
	"github.com/vesper/vesper/backend/central/internal/eventbus"
	"github.com/vesper/vesper/backend/central/internal/taskengine"
	"github.com/vesper/vesper/backend/central/internal/terminal"
)

// Server is the HTTP surface.
type Server struct {
	db     *gorm.DB
	enroll *enrollment.Service
	tasks  *taskengine.Engine
	eng    *gin.Engine
	http   *http.Server
	// term serves the terminal REST/WS surface (M2.11); nil = routes skip.
	term *terminal.Service
	// kickAgent terminates a live agent stream (M2.1.2-A.1 task B: the
	// revoke-cert route kicks so a revoked agent cannot keep its open
	// stream). nil = no kick (tests / health-only mode); the Hello
	// cert-status gate remains the guarantee.
	kickAgent func(agentID, reason string) bool
}

// SetKickAgent wires the control-plane stream kick (main.go).
func (s *Server) SetKickAgent(fn func(agentID, reason string) bool) { s.kickAgent = fn }

// SetTerminal wires the terminal service (main.go, M2.11).
func (s *Server) SetTerminal(t *terminal.Service) { s.term = t }

// New builds the HTTP server. enroll/tasks/auth/bus may be nil for
// health-only tests (routes skip accordingly).
func New(d *gorm.DB, enroll *enrollment.Service, tasks *taskengine.Engine,
	auth *authsvc.Service, bus *eventbus.Bus) *Server {
	gin.SetMode(gin.ReleaseMode)
	eng := gin.New()
	eng.Use(gin.Recovery())

	// Health surface (no auth).
	eng.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	eng.GET("/readyz", func(c *gin.Context) {
		if d == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "degraded", "reason": "db handle"})
			return
		}
		sqlDB, err := d.DB()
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

	s := &Server{db: d, enroll: enroll, tasks: tasks, eng: eng, http: &http.Server{
		Handler:           eng,
		ReadHeaderTimeout: 10 * time.Second,
	}}
	s.registerREST(enroll, tasks, auth, bus)
	return s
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
