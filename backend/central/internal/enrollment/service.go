// Package enrollment implements the agent enrollment flow (ADR-0002):
// one-shot token (SHA-256 at rest) -> CSR -> per-agent client certificate
// with SAN URI vesper://agent/<agent_id>.
//
// Token consumption is atomic (UPDATE ... WHERE uses < max_uses); re-enroll
// on the same server creates a new agent instance, the previous certificate
// moves to superseded (24h grace, then revoked by the sweep).
package enrollment

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	crand "crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/central/internal/db"
	"github.com/vesper/vesper/backend/central/internal/pki"
)

// Sentinel errors.
var (
	// ErrInvalidToken: unknown, expired, or fully consumed.
	ErrInvalidToken = errors.New("enrollment: invalid or expired token")
	// ErrTokenConsumed: lost the atomic consume race.
	ErrTokenConsumed = errors.New("enrollment: token already consumed")
)

// Service owns the enrollment flow.
type Service struct {
	db        *gorm.DB
	ca        *pki.CA
	tokenTTL  time.Duration
	leafTTL   time.Duration
	renewDays int32
}

// New builds the enrollment service.
func New(d *gorm.DB, ca *pki.CA, tokenTTL, leafTTL time.Duration) *Service {
	return &Service{db: d, ca: ca, tokenTTL: tokenTTL, leafTTL: leafTTL, renewDays: 30}
}

// CreateToken mints a one-shot enrollment token. The plaintext is returned
// once; the DB stores only its SHA-256.
func (s *Service) CreateToken(ctx context.Context, serverHint string, maxUses int, createdBy string) (plainToken, id string, expiresAt time.Time, err error) {
	raw := make([]byte, 32)
	if _, err := crand.Read(raw); err != nil {
		return "", "", time.Time{}, fmt.Errorf("token random: %w", err)
	}
	plainToken = base64.RawURLEncoding.EncodeToString(raw)
	id = newID()
	expiresAt = time.Now().Add(s.tokenTTL)
	if maxUses <= 0 {
		maxUses = 1
	}
	row := db.Enrollment{
		ID:         id,
		TokenHash:  TokenHash(plainToken),
		ServerHint: serverHint,
		CreatedBy:  createdBy,
		ExpiresAt:  expiresAt,
		MaxUses:    maxUses,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return "", "", time.Time{}, fmt.Errorf("create enrollment: %w", err)
	}
	return plainToken, id, expiresAt, nil
}

// EnrollResult is the service-level enrollment outcome (gRPC + REST share).
type EnrollResult struct {
	AgentID        string
	CertPEM        []byte
	CAPem          []byte
	Serial         string
	Fingerprint    string
	NotAfter       time.Time
	RenewAfterDays int32
}

// Enroll runs the full flow for one agent contact.
func (s *Service) Enroll(ctx context.Context, token string, req *vespercv1.EnrollRequest) (*EnrollResult, error) {
	// 1. Token lookup (TTL + uses gate).
	hash := TokenHash(token)
	var enr db.Enrollment
	err := s.db.WithContext(ctx).
		Where("token_hash = ? AND expires_at > ? AND uses < max_uses", hash, time.Now()).
		First(&enr).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrInvalidToken
	}
	if err != nil {
		return nil, fmt.Errorf("lookup enrollment: %w", err)
	}

	// 2. CSR parse + P-256 check.
	csr, err := pki.ParseCSR(req.CsrPem)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidToken, err) // bad CSR = bad contact
	}
	pub, ok := csr.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return nil, fmt.Errorf("csr public key must be ECDSA P-256")
	}

	// 3. Transaction: consume -> server resolve -> supersede -> issue -> persist.
	agentID := newID()
	now := time.Now()
	var result *EnrollResult

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Atomic consume.
		res := tx.Model(&db.Enrollment{}).
			Where("id = ? AND uses < max_uses", enr.ID).
			UpdateColumn("uses", gorm.Expr("uses + 1"))
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrTokenConsumed
		}
		if enr.ConsumedAt == nil {
			tx.Model(&db.Enrollment{}).Where("id = ?", enr.ID).Updates(map[string]any{
				"consumed_at":          now,
				"consumed_by_agent_id": agentID,
			})
		}

		// Server resolve: hint wins, else hostname.
		name := enr.ServerHint
		if name == "" {
			name = req.Hostname
		}
		if name == "" {
			name = "agent-" + agentID[:8]
		}
		var server db.Server
		err := tx.Where("name = ?", name).First(&server).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			server = db.Server{
				ID:        newID(),
				Name:      name,
				OSPretty:  req.OsInfo,
				Arch:      req.Platform,
				Status:    "offline",
				CreatedBy: "enrollment",
			}
			if err := tx.Create(&server).Error; err != nil {
				return fmt.Errorf("create server: %w", err)
			}
		} else if err != nil {
			return err
		}

		// Re-enroll: supersede the current instance's cert.
		var cur db.Agent
		if err := tx.Where("server_id = ?", server.ID).Order("id DESC").First(&cur).Error; err == nil {
			tx.Model(&db.AgentCertificate{}).
				Where("agent_id = ? AND status = ?", cur.ID, "issued").
				UpdateColumn("status", "superseded")
			tx.Model(&db.Agent{}).Where("id = ?", cur.ID).UpdateColumn("status", "disconnected")
		} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		// Issue leaf.
		bundle, err := s.ca.IssueAgent(agentID, pub, s.leafTTL)
		if err != nil {
			return err
		}
		certID := newID()
		certRow := db.AgentCertificate{
			ID:                certID,
			AgentID:           agentID,
			Serial:            bundle.Serial,
			Subject:           "vesper-agent-" + agentID,
			SANURI:            pki.SANURIPrefix + agentID,
			NotBefore:         now.Add(-pki.NotBeforeSkew),
			NotAfter:          bundle.NotAfter,
			FingerprintSHA256: bundle.Fingerprint,
			Status:            "issued",
			IssuedBy:          "enrollment:" + enr.ID,
		}
		if err := tx.Create(&certRow).Error; err != nil {
			return err
		}
		agent := db.Agent{
			ID:              agentID,
			ServerID:        server.ID,
			AgentVersion:    req.AgentVersion,
			ProtocolVersion: 1,
			Status:          "connected",
			StartedAt:       &now,
			EnrollmentID:    &enr.ID,
			CurrentCertID:   &certID,
		}
		if err := tx.Create(&agent).Error; err != nil {
			return err
		}
		tx.Model(&db.Server{}).Where("id = ?", server.ID).UpdateColumn("current_agent_id", agentID)

		result = &EnrollResult{
			AgentID:        agentID,
			CertPEM:        bundle.CertPEM,
			CAPem:          s.ca.CertPEM,
			Serial:         bundle.Serial,
			Fingerprint:    bundle.Fingerprint,
			NotAfter:       bundle.NotAfter,
			RenewAfterDays: s.renewDays,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// TokenHash returns the hex SHA-256 of a plaintext token.
func TokenHash(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// newID returns a UUIDv7 string. NewV7 only errors on a broken clock source;
// the panic path is effectively unreachable (journal/audit rely on monotonic
// ids anyway).
func newID() string {
	u, err := uuid.NewV7()
	if err != nil {
		panic("vesper: uuid v7 clock source failed: " + err.Error())
	}
	return u.String()
}
