package server

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/vesper/vesper/backend/central/internal/db"
)

// TestAgentsListCertExpiry covers task F (L1 observability): GET /agents
// attaches the current certificate's not_after and days_remaining without
// adding a route or a permission.
func TestAgentsListCertExpiry(t *testing.T) {
	env := newRestEnv(t)
	d := env.db

	certID := "cert-exp-1"
	notAfter := time.Now().Add(45*24*time.Hour + time.Hour) // inside the 60d warn window; +1h so the floor is 45
	if err := d.Create(&db.AgentCertificate{
		ID: certID, AgentID: "agent-exp-1", SANURI: "vesper://agent/agent-exp-1",
		Status: "issued", NotAfter: notAfter,
	}).Error; err != nil {
		t.Fatalf("cert: %v", err)
	}
	if err := d.Create(&db.Server{ID: "srv-exp", Name: "srv-exp"}).Error; err != nil {
		t.Fatalf("server: %v", err)
	}
	if err := d.Create(&db.Agent{
		ID: "agent-exp-1", ServerID: "srv-exp", CurrentCertID: &certID, Status: "connected",
	}).Error; err != nil {
		t.Fatalf("agent: %v", err)
	}
	// Second agent without a cert: fields stay null.
	if err := d.Create(&db.Agent{
		ID: "agent-nocert", ServerID: "srv-exp", Status: "disconnected",
	}).Error; err != nil {
		t.Fatalf("agent2: %v", err)
	}

	rec := env.do(t, http.MethodGet, "/api/v1/agents", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Items []struct {
			ID                string     `json:"id"`
			CertNotAfter      *time.Time `json:"cert_not_after"`
			CertDaysRemaining *int       `json:"cert_days_remaining"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	withIdx, withoutIdx := -1, -1
	for i := range out.Items {
		switch out.Items[i].ID {
		case "agent-exp-1":
			withIdx = i
		case "agent-nocert":
			withoutIdx = i
		}
	}
	if withIdx < 0 {
		t.Fatal("agent-exp-1 missing from response")
	}
	if out.Items[withIdx].CertNotAfter == nil {
		t.Fatal("cert_not_after missing")
	}
	if out.Items[withIdx].CertDaysRemaining == nil || *out.Items[withIdx].CertDaysRemaining != 45 {
		t.Fatalf("days_remaining = %v, want 45", out.Items[withIdx].CertDaysRemaining)
	}
	if withoutIdx < 0 {
		t.Fatal("agent-nocert missing from response")
	}
	if out.Items[withoutIdx].CertNotAfter != nil || out.Items[withoutIdx].CertDaysRemaining != nil {
		t.Fatal("cert-less agent got non-null cert fields")
	}
}
