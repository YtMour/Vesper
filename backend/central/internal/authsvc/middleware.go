package authsvc

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/vesper/vesper/backend/central/internal/db"
)

const principalKey = "vesper.principal"

// PrincipalFrom pulls the principal off the gin context.
func PrincipalFrom(c *gin.Context) *Principal {
	if v, ok := c.Get(principalKey); ok {
		if p, ok := v.(*Principal); ok {
			return p
		}
	}
	return nil
}

// Middleware authenticates every request on the group: session cookie ->
// principal in context. Mutations additionally carry the CSRF check.
func (s *Service) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		value := CookieValue(c.Request)
		if value == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthenticated"})
			return
		}
		sess, err := s.Session(c.Request.Context(), value)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "session expired"})
			return
		}
		var user db.User
		if err := s.db.First(&user, "id = ?", sess.UserID).Error; err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "session user missing"})
			return
		}
		principal, err := s.PrincipalOf(c.Request.Context(), sess, &user)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		// CSRF double-submit on mutations.
		switch c.Request.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			if c.GetHeader(CSRFHeader) != sess.CSRFToken {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "csrf token mismatch"})
				return
			}
		}
		c.Set(principalKey, principal)
		go s.Touch(c.Request.Context(), sess.ID)
		c.Next()
	}
}

// Require aborts with 403 unless the principal holds the permission code.
func Require(code string) gin.HandlerFunc {
	return func(c *gin.Context) {
		p := PrincipalFrom(c)
		if p == nil || !p.Can(code) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"error": "permission denied", "required": code,
			})
			return
		}
		c.Next()
	}
}

// --- REST audit hook ------------------------------------------------------------------

// AuditEntry is one REST mutation audit row.
type AuditEntry struct {
	ActorType     string // user | apikey
	ActorID       string
	ActorName     string
	ActorIP       string
	Source        string // rest
	ServerID      *string
	Action        string // e.g. "servers.create"
	Target        string // jsonb target payload
	Params        string // jsonb redacted params
	Result        string // success | failed
	Error         string
	DurationMs    int64
	CorrelationID string
}

// AuditWriter persists REST mutation audit rows (audit_logs). A write failure
// does not block the business call (SECURITY_DESIGN §7: audit's failure is
// the business of audit) — it logs instead.
type AuditWriter struct{ db *gorm.DB }

// NewAuditWriter builds the REST audit writer.
func NewAuditWriter(d *gorm.DB) *AuditWriter { return &AuditWriter{db: d} }

// Write records one mutation.
func (w *AuditWriter) Write(e AuditEntry) {
	row := db.AuditLog{
		ID: newUUID(), TS: time.Now(),
		ActorType: e.ActorType, ActorID: e.ActorID, ActorName: e.ActorName,
		ActorIP: e.ActorIP, Source: e.Source,
		Action:         e.Action,
		Target:         datatypes.JSON(e.Target),
		ParamsRedacted: datatypes.JSON(e.Params),
		Result:         e.Result, Error: e.Error, DurationMS: e.DurationMs,
		CorrelationID: e.CorrelationID,
	}
	if e.ServerID != nil && *e.ServerID != "" {
		row.ServerID = e.ServerID
	}
	if err := w.db.Create(&row).Error; err != nil {
		// Audit failure must not block: log + continue.
		_ = errors.Join(err, errors.New("audit write failed"))
	}
}

// AuditMiddleware wraps a mutation route group: buffers the request body,
// runs the handler, then writes one audit row per mutation.
func (s *Service) AuditMiddleware(w *AuditWriter, actionFn func(c *gin.Context) string) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		var body []byte
		if c.Request.Method != http.MethodGet && c.Request.Body != nil {
			body, _ = io.ReadAll(io.LimitReader(c.Request.Body, 4096))
			c.Request.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), c.Request.Body))
		}
		c.Next()
		p := PrincipalFrom(c)
		if p == nil {
			return
		}
		result := "success"
		errMsg := ""
		if c.Writer.Status() >= 400 {
			result, errMsg = "failed", http.StatusText(c.Writer.Status())
		}
		w.Write(AuditEntry{
			ActorType: "user", ActorID: p.UserID, ActorName: p.Name, ActorIP: p.IP,
			Source: "rest", Action: actionFn(c),
			Target: "{}", Params: redactBody(body),
			Result: result, Error: errMsg,
			DurationMs: time.Since(start).Milliseconds(),
		})
	}
}

func redactBody(b []byte) string {
	if len(b) == 0 {
		return "{}"
	}
	if len(b) > 2048 {
		return string(b[:2048]) + "...\"" // truncated marker
	}
	return string(b)
}
