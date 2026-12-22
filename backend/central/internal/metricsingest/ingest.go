// Package metricsingest receives agent MetricsBatches and writes them into
// metric_samples (ADR-0006 P1): server_id resolution from the agent row,
// labels hashing for the dedup key, insert with ON CONFLICT DO NOTHING, and
// the 48h retention sweep.
package metricsingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"time"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/central/internal/db"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Service ingests metric batches.
type Service struct {
	db *gorm.DB
	// Retention is how long samples are kept (default 48h).
	Retention time.Duration
}

// New builds the ingest service.
func New(d *gorm.DB) *Service {
	return &Service{db: d, Retention: 48 * time.Hour}
}

// Ingest writes one batch. Returns the inserted row count. Duplicates
// (replayed batches after a lost ack) are dropped by the unique key.
func (s *Service) Ingest(ctx context.Context, agentID string, batch *vespercv1.MetricsBatch) (int, error) {
	if len(batch.GetSamples()) == 0 {
		return 0, nil
	}
	var agent db.Agent
	if err := s.db.WithContext(ctx).Where("id = ?", agentID).First(&agent).Error; err != nil {
		return 0, fmt.Errorf("metricsingest: unknown agent %s: %w", agentID, err)
	}
	rows := make([]db.MetricSample, 0, len(batch.GetSamples()))
	for _, sm := range batch.GetSamples() {
		labelsJSON, _ := json.Marshal(sortedLabelPairs(sm.GetLabels()))
		rows = append(rows, db.MetricSample{
			ServerID:   agent.ServerID,
			Metric:     sm.GetMetric(),
			LabelsHash: LabelsHash(sm.GetLabels()),
			TS:         sm.GetTs(),
			Value:      sm.GetValue(),
			Labels:     datatypes.JSON(labelsJSON),
		})
	}
	res := s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).
		CreateInBatches(&rows, 1000)
	if res.Error != nil {
		return 0, res.Error
	}
	slog.Info("metrics ingested", "agent_id", agentID, "batch_seq", batch.GetBatchSeq(),
		"rows", res.RowsAffected, "of", len(rows))
	return int(res.RowsAffected), nil
}

// Sweep deletes samples older than Retention. Returns the deleted count.
func (s *Service) Sweep(ctx context.Context) (int64, error) {
	cutoff := time.Now().Add(-s.Retention).UnixMilli()
	res := s.db.WithContext(ctx).Exec(
		`DELETE FROM metric_samples WHERE ts < ?`, cutoff)
	if res.Error != nil {
		return 0, res.Error
	}
	if res.RowsAffected > 0 {
		slog.Info("metrics retention sweep", "deleted", res.RowsAffected)
	}
	return res.RowsAffected, nil
}

// LabelsHash is the canonical hash of a label map: sha256 over sorted
// "key=value\n" pairs (stable across maps with equal content).
func LabelsHash(labels map[string]string) string {
	h := sha256.New()
	for _, kv := range sortedLabelPairs(labels) {
		h.Write([]byte(kv.Key))
		h.Write([]byte{0})
		h.Write([]byte(kv.Value))
		h.Write([]byte{10})
	}
	return hex.EncodeToString(h.Sum(nil))
}

type labelPair struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func sortedLabelPairs(labels map[string]string) []labelPair {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]labelPair, 0, len(keys))
	for _, k := range keys {
		out = append(out, labelPair{Key: k, Value: labels[k]})
	}
	return out
}
