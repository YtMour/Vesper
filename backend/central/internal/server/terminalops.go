package server

// terminalops.go — the terminal REST surface (M2.11, PHASE2_TERMINAL_DESIGN
// T.3/T.6/T.8): lease issue, session list/kill, and the browser WS endpoint.
// terminal:exec gates everything (seeded on owner only — §6.1: not in the
// default roles, the owner grants it deliberately).

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
)

func (s *Server) registerTerminalRoutes(api *gin.RouterGroup) {
	g := api.Group("/servers/:id/terminal", authsvc.Require(authsvc.PermTerminalExec))

	noTerm := func(c *gin.Context) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "terminal service not wired"})
	}

	// ① lease issue — the plaintext token rides back exactly once.
	g.POST("/leases", func(c *gin.Context) {
		if s.term == nil {
			noTerm(c)
			return
		}
		leaseID, token, expiresAt, err := s.term.IssueLease(c, c.Param("id"))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"lease_id":   leaseID,
			"token":      token,
			"expires_at": expiresAt,
		})
	})

	// session list (recent first)
	g.GET("/sessions", func(c *gin.Context) {
		if s.term == nil {
			noTerm(c)
			return
		}
		rows, err := s.term.ListSessions(c.Param("id"), 50)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"items": rows})
	})

	// ④ admin kill
	g.DELETE("/sessions/:sid", func(c *gin.Context) {
		if s.term == nil {
			noTerm(c)
			return
		}
		p := authsvc.PrincipalFrom(c)
		name := c.Param("sid")
		_ = name
		operator := ""
		if p != nil {
			operator = p.Name
		}
		ok := s.term.KillSession(c.Param("sid"), operator)
		if !ok {
			c.JSON(http.StatusNotFound, gin.H{"error": "session not found or not live"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "killed"})
	})

	// the WS itself: GET /servers/:id/terminal?lease=<token>
	g.GET("", func(c *gin.Context) {
		if s.term == nil {
			noTerm(c)
			return
		}
		s.term.ServeWS(c, c.Param("id"))
	})
}
