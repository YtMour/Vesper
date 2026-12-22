// Package journal is the agent-side append-only op journal (ADR-0001: the
// dispatch-recovery trio — TaskAck + journal_seq reconcile + idempotency).
//
// One row per journal event; the AUTOINCREMENT id IS the journal_seq
// coordinate. Central keeps the reconcile anchor (agents.journal_seq_last);
// on reconnect the agent resends anything the anchor is behind.
package journal

import (
	"database/sql"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
)

// Writer appends and reads journal entries.
type Writer struct{ db *sql.DB }

// New builds a journal writer over vesper.db.
func New(db *sql.DB) *Writer { return &Writer{db: db} }

// Append writes one entry and returns its journal_seq (row id).
func (w *Writer) Append(taskID, op, idemKey, state, corrID string) (int64, error) {
	res, err := w.db.Exec(
		`INSERT INTO journal (task_id, op, idempotency_key, state, correlation_id)
		 VALUES (?, ?, ?, ?, ?)`,
		taskID, op, idemKey, state, corrID)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// LastSeq returns the highest journal_seq (0 when empty).
func (w *Writer) LastSeq() (int64, error) {
	var seq int64
	err := w.db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM journal`).Scan(&seq)
	return seq, err
}

// ReadFrom resends entries with id > fromSeq (reconcile response), at most
// limit rows; latest is the highest id seen (>= fromSeq).
func (w *Writer) ReadFrom(fromSeq int64, limit int) ([]*vespercv1.JournalEntry, int64, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := w.db.Query(
		`SELECT id, task_id, op, idempotency_key, state, error, correlation_id, reject_reason
		 FROM journal WHERE id > ? ORDER BY id LIMIT ?`, fromSeq, limit)
	if err != nil {
		return nil, fromSeq, err
	}
	defer func() { _ = rows.Close() }()
	latest := fromSeq
	var entries []*vespercv1.JournalEntry
	for rows.Next() {
		var (
			e    vespercv1.JournalEntry
			err2 string
			rej  string
			corr string
			st   string
		)
		if err := rows.Scan(&e.JournalSeq, &e.TaskId, &e.Op, &e.IdempotencyKey, &st, &err2, &corr, &rej); err != nil {
			return nil, latest, err
		}
		e.State = TaskStateFromName(st)
		e.Error = err2
		e.CorrelationId = corr
		e.RejectReason = rej
		if e.JournalSeq > latest {
			latest = e.JournalSeq
		}
		entries = append(entries, &e)
	}
	return entries, latest, rows.Err()
}

// StateName maps a TaskState to its journal TEXT form.
func StateName(s vespercv1.TaskState) string {
	switch s {
	case vespercv1.TaskState_TASK_STATE_DISPATCHED:
		return "dispatched"
	case vespercv1.TaskState_TASK_STATE_SUCCEEDED:
		return "succeeded"
	case vespercv1.TaskState_TASK_STATE_FAILED:
		return "failed"
	case vespercv1.TaskState_TASK_STATE_REJECTED:
		return "rejected"
	case vespercv1.TaskState_TASK_STATE_CANCELLED:
		return "cancelled"
	default:
		return "dispatched"
	}
}

// TaskStateFromName is the inverse of StateName.
func TaskStateFromName(s string) vespercv1.TaskState {
	switch s {
	case "succeeded":
		return vespercv1.TaskState_TASK_STATE_SUCCEEDED
	case "failed":
		return vespercv1.TaskState_TASK_STATE_FAILED
	case "rejected":
		return vespercv1.TaskState_TASK_STATE_REJECTED
	case "cancelled":
		return vespercv1.TaskState_TASK_STATE_CANCELLED
	default:
		return vespercv1.TaskState_TASK_STATE_DISPATCHED
	}
}
