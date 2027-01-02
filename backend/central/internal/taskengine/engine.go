// Package taskengine is the central task engine (ADR-0001): task creation
// with idempotency, dispatch to live agent streams, the state machine
// (pending -> dispatched -> running -> succeeded|failed|expired|cancelled),
// deadline sweeps, and journal-batch reconciliation.
package taskengine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/anypb"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/central/internal/controlplane"
	"github.com/vesper/vesper/backend/central/internal/db"
	"github.com/vesper/vesper/backend/central/internal/eventbus"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrOpNotFound: unknown op name at creation.
var ErrOpNotFound = errors.New("taskengine: unknown op")

// CreateRequest is one task creation.
type CreateRequest struct {
	ScopeServerID  string
	Op             string
	ParamsJSON     []byte // op request as proto-JSON ({} allowed)
	IdempotencyKey string
	CorrelationID  string
	CreatedBy      string
	TimeoutSec     int
}

// Engine is the central task engine.
type Engine struct {
	db    *gorm.DB
	plane *controlplane.Registry
	ops   map[string]*OpSpec
	bus   *eventbus.Bus

	mu      sync.Mutex
	seqs    map[string]*atomic.Int64 // per-agent dispatch_seq
	sweeper sync.WaitGroup
	tickSec int
}

// SetBus installs the SSE fan-out bus (task state events).
func (e *Engine) SetBus(b *eventbus.Bus) { e.bus = b }

func (e *Engine) publishBus(ev eventbus.Event) {
	if e.bus != nil {
		e.bus.Publish(ev)
	}
}

// ErrTaskNotCancellable is returned when a task already reached a terminal
// state (or the server has no connected agent).
var ErrTaskNotCancellable = errors.New("task not cancellable")

// CancelTask cancels a live task: status -> cancelled + best-effort wire
// cancel to the agent. The agent journal keeps the agent side honest on
// replay (the cancel message may arrive before or after the result).
func (e *Engine) CancelTask(ctx context.Context, taskID, actor string) error {
	e.mu.Lock()
	var task db.Task
	if err := e.db.WithContext(ctx).First(&task, "id = ?", taskID).Error; err != nil {
		e.mu.Unlock()
		return err
	}
	live := task.Status == "pending" || task.Status == "dispatched" || task.Status == "running"
	serverID := ""
	if task.ScopeServerID != nil {
		serverID = *task.ScopeServerID
	}
	var agent db.Agent
	agentFound := false
	if live && serverID != "" {
		agentFound = e.db.WithContext(ctx).
			Where("server_id = ? AND status = ?", serverID, "connected").
			Order("id DESC").First(&agent).Error == nil
	}
	e.mu.Unlock()

	if !live {
		return fmt.Errorf("%w: status %s", ErrTaskNotCancellable, task.Status)
	}
	e.db.WithContext(ctx).Model(&db.Task{}).Where("id = ?", taskID).Updates(map[string]any{
		"status": "cancelled", "error_code": "cancelled_by_user", "finished_at": time.Now(),
	})
	if agentFound {
		_ = e.plane.CancelTask(agent.ID, taskID, actor, time.Now().Unix())
	}
	e.publishBus(eventbus.Event{
		Type: "task.state", Topic: "tasks", ServerID: serverID,
		Payload: map[string]any{"task_id": taskID, "status": "cancelled", "actor": actor},
	})
	slog.Info("task cancelled", "task_id", taskID, "actor", actor, "wired", agentFound)
	return nil
}

// New builds the engine.
func New(d *gorm.DB, plane *controlplane.Registry) *Engine {
	return &Engine{
		db: d, plane: plane, ops: CentralOpRegistry(),
		seqs:    make(map[string]*atomic.Int64),
		tickSec: 1,
	}
}

// DB exposes the gorm handle (REST routes).
func (e *Engine) DB() *gorm.DB { return e.db }

// StartSweeper runs the dispatcher + deadline sweeper until ctx ends.
func (e *Engine) StartSweeper(ctx context.Context) {
	e.sweeper.Add(1)
	go func() {
		defer e.sweeper.Done()
		tick := time.NewTicker(time.Duration(e.tickSec) * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				e.sweep(ctx)
			}
		}
	}()
}

// --- creation ----------------------------------------------------------------

// CreateTask creates (or resolves an idempotent replay of) one task and tries
// an immediate dispatch. Returns the task row and whether it was a replay.
func (e *Engine) CreateTask(ctx context.Context, req CreateRequest) (*db.Task, bool, error) {
	spec, ok := e.ops[req.Op]
	if !ok {
		return nil, false, fmt.Errorf("%w: %q", ErrOpNotFound, req.Op)
	}
	// Params: proto-JSON -> validated against the op request prototype.
	reqMsg := spec.RequestProto.ProtoReflect().New().Interface()
	params := req.ParamsJSON
	if len(params) == 0 {
		params = []byte("{}")
	}
	if err := protojson.Unmarshal(params, reqMsg); err != nil {
		return nil, false, fmt.Errorf("taskengine: bad params for %q: %w", req.Op, err)
	}
	_ = reqMsg // validated here; dispatch re-wraps into Any from stored JSON

	idemKey := req.IdempotencyKey
	if idemKey == "" {
		idemKey = newUUID()
	}
	now := time.Now()
	// Empty scope means UNSCOPED (NULL) — the isolation rule of closure
	// round P1-2 keys off ScopeServerID == nil, so an empty-string scope
	// must not become a non-NULL anchor.
	var scopeID *string
	if req.ScopeServerID != "" {
		scopeID = &req.ScopeServerID
	}
	task := db.Task{
		ID:             newUUID(),
		Type:           req.Op,
		Op:             req.Op,
		ScopeServerID:  scopeID,
		IdempotencyKey: idemKey,
		Params:         datatypes.JSON(params),
		Status:         "pending",
		Timeout:        req.TimeoutSec,
		Priority:       0,
		CreatedBy:      req.CreatedBy,
		CorrelationID:  req.CorrelationID,
		Risk:           spec.Risk,
		RunAs:          spec.Privilege,
	}
	if req.TimeoutSec > 0 {
		deadline := now.Add(time.Duration(req.TimeoutSec) * time.Second)
		task.Deadline = &deadline
	}

	err := e.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "idempotency_key"}},
		DoNothing: true,
	}).Create(&task).Error
	if err != nil {
		return nil, false, err
	}
	// Replay path: nothing inserted -> resolve the existing row.
	var existing db.Task
	err = e.db.WithContext(ctx).Where("idempotency_key = ?", idemKey).First(&existing).Error
	if err != nil {
		return nil, false, err
	}
	if existing.ID != task.ID {
		return &existing, true, nil
	}
	e.dispatch(ctx, &existing)
	return &task, false, nil
}

// dispatch tries one task; failure leaves it pending for the sweeper.
func (e *Engine) dispatch(ctx context.Context, task *db.Task) {
	// Unscoped tasks (ScopeServerID == nil) have no server to dispatch
	// to — closure round P1-2 made empty scope a real NULL; dispatch
	// guards instead of dereferencing.
	if task.ScopeServerID == nil {
		return
	}
	var agent db.Agent
	err := e.db.WithContext(ctx).
		Where("server_id = ? AND status = ?", *task.ScopeServerID, "connected").
		Order("id DESC").First(&agent).Error
	if err != nil {
		return // no connected agent: stays pending
	}
	if !e.plane.Has(agent.ID) {
		return // no live stream
	}
	seq := e.agentSeq(agent.ID).Add(1)
	msg := &vespercv1.CentralMessage{Payload: &vespercv1.CentralMessage_Dispatch{
		Dispatch: &vespercv1.DispatchTask{
			TaskId:         task.ID,
			ServerId:       *task.ScopeServerID,
			Op:             task.Op,
			Params:         taskParamsAny(task),
			IdempotencyKey: task.IdempotencyKey,
			CorrelationId:  task.CorrelationID,
			DeadlineTs:     deadlineUnix(task.Deadline),
			RunAs:          task.RunAs,
			DispatchSeq:    seq,
		},
	}}
	if err := e.plane.Dispatch(agent.ID, msg); err != nil {
		slog.Warn("dispatch enqueue", "task_id", task.ID, "error", err)
		return
	}
	e.db.WithContext(ctx).Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]any{
		"status": "dispatched", "dispatched_at": time.Now(),
	})
	slog.Info("task dispatched", "task_id", task.ID, "op", task.Op, "agent_id", agent.ID, "seq", seq)
}

func (e *Engine) agentSeq(agentID string) *atomic.Int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok := e.seqs[agentID]
	if !ok {
		s = &atomic.Int64{}
		e.seqs[agentID] = s
	}
	return s
}

// --- sweeper -----------------------------------------------------------------

func (e *Engine) sweep(ctx context.Context) {
	// 1. Pending tasks -> dispatch.
	var pending []db.Task
	e.db.WithContext(ctx).
		Where("status = ?", "pending").
		Order("priority DESC, id ASC").
		Limit(50).Find(&pending)
	for i := range pending {
		e.dispatch(ctx, &pending[i])
	}
	// 2. Stuck dispatches (no ack for 60s) -> requeue for redelivery
	//    (the agent dedupes by idempotency key).
	e.db.WithContext(ctx).Model(&db.Task{}).
		Where("status = ? AND dispatched_at < ?", "dispatched", time.Now().Add(-60*time.Second)).
		Update("status", "pending")
	// 3. Deadlines: dispatched/running past deadline -> expired + cancel.
	var expired []db.Task
	e.db.WithContext(ctx).
		Where("status IN ? AND deadline IS NOT NULL AND deadline < ?",
			[]string{"dispatched", "running"}, time.Now()).
		Find(&expired)
	for i := range expired {
		e.db.WithContext(ctx).Model(&db.Task{}).Where("id = ?", expired[i].ID).Updates(map[string]any{
			"status": "expired", "error_code": "deadline_expired",
			"error_message": "deadline exceeded before completion",
			"finished_at":   time.Now(),
		})
		e.notify(ctx, &expired[i], "expired", "deadline exceeded before completion")
		if agent, err := e.agentFor(ctx, *expired[i].ScopeServerID); err == nil {
			_ = e.plane.CancelTask(agent.ID, expired[i].ID, "system", time.Now().Unix())
		}
		slog.Info("task expired", "task_id", expired[i].ID)
	}
	// 4. Stale running (marker #12): no deadline AND no completion — the
	// agent died mid-execution (E2 i=20 zombie). Not a pure time condition:
	// a task is only swept when BOTH (a) it has been running for longer
	// than maxStaleAge AND (b) its agent has no live stream. A healthy
	// agent's still-executing task is never touched even past the age;
	// only the orphaned ones get reclaimed.
	e.sweepStale(ctx)
}

// maxStaleAge is how long a no-deadline task may run before the stale
// sweeper considers reclaiming it (condition (a) above). 24h bounds every
// P2 op (all carry explicit execution timeouts; this only catches tasks
// whose result never came home).
const maxStaleAge = 24 * time.Hour

// sweepStale reclaims zombie running/dispatched tasks (marker #12).
func (e *Engine) sweepStale(ctx context.Context) {
	cutoff := time.Now().Add(-maxStaleAge)
	var zombies []db.Task
	e.db.WithContext(ctx).
		Where("status IN ? AND deadline IS NULL AND COALESCE(started_at, dispatched_at) < ?",
			[]string{"dispatched", "running"}, cutoff).
		Find(&zombies)
	for i := range zombies {
		t := zombies[i]
		agent, err := e.agentFor(ctx, *t.ScopeServerID)
		if err == nil && e.plane.Has(agent.ID) {
			// Live stream: the agent may still be executing (or the ack
			// was lost mid-window). Leave it; the deadline path or the
			// agent's own result will settle it.
			continue
		}
		e.db.WithContext(ctx).Model(&db.Task{}).Where("id = ?", t.ID).Updates(map[string]any{
			"status": "expired", "error_code": "swept_stale",
			"error_message": "no completion and agent offline past stale age",
			"finished_at":   time.Now(),
		})
		if err == nil {
			_ = e.plane.CancelTask(agent.ID, t.ID, "system", time.Now().Unix())
		}
		slog.Info("task swept stale", "task_id", t.ID, "status", t.Status)
	}
}

func (e *Engine) agentFor(ctx context.Context, serverID string) (db.Agent, error) {
	var a db.Agent
	err := e.db.WithContext(ctx).
		Where("server_id = ?", serverID).Order("id DESC").First(&a).Error
	return a, err
}

// --- controlplane.TaskHandler --------------------------------------------------

// OnTaskAck applies a TaskAck.
func (e *Engine) OnTaskAck(ctx context.Context, agentID string, ack *vespercv1.TaskAck) {
	var task db.Task
	if err := e.db.WithContext(ctx).Where("id = ?", ack.TaskId).First(&task).Error; err != nil {
		slog.Warn("ack unknown task", "task_id", ack.TaskId, "agent_id", agentID)
		return
	}
	if ack.Accepted {
		e.db.WithContext(ctx).Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]any{
			"status": "running", "started_at": time.Now(),
		})
		return
	}
	switch ack.RejectReason {
	case "capacity":
		// Backpressure: requeue; the sweeper redelivers.
		e.db.WithContext(ctx).Model(&db.Task{}).Where("id = ?", task.ID).
			Update("status", "pending")
	case "duplicate":
		// The agent already holds this task (replay after central lost the
		// ack): trust the agent and mark running.
		e.db.WithContext(ctx).Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]any{
			"status": "running", "started_at": time.Now(),
		})
	default:
		// op_not_found | bad_params | lock_rejected | internal | helper_unavailable
		e.db.WithContext(ctx).Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]any{
			"status": "failed", "error_code": ack.RejectReason,
			"error_message": "agent rejected: " + ack.RejectReason,
			"finished_at":   time.Now(),
		})
	}
}

// OnTaskProgress: P1 logs only.
func (e *Engine) OnTaskProgress(ctx context.Context, agentID string, p *vespercv1.TaskProgress) {
	slog.Debug("task progress", "task_id", p.GetTaskId(), "step", p.GetStepName(), "message", p.GetMessage())
}

// OnTaskResult applies a TaskResult.
func (e *Engine) OnTaskResult(ctx context.Context, agentID string, res *vespercv1.TaskResult) {
	var task db.Task
	if err := e.db.WithContext(ctx).Where("id = ?", res.TaskId).First(&task).Error; err != nil {
		slog.Warn("result unknown task", "task_id", res.TaskId, "agent_id", agentID)
		return
	}
	status := "succeeded"
	switch res.State {
	case vespercv1.TaskState_TASK_STATE_FAILED:
		status = "failed"
	case vespercv1.TaskState_TASK_STATE_CANCELLED:
		status = "cancelled"
	}
	upd := map[string]any{"status": status, "finished_at": time.Now()}
	if res.Error != "" {
		upd["error_code"] = "task_failed"
		upd["error_message"] = res.Error
	}
	if res.OutputRef != "" {
		upd["result"] = datatypes.JSON(res.OutputRef)
	}
	e.db.WithContext(ctx).Model(&db.Task{}).Where("id = ?", task.ID).Updates(upd)
	serverID := ""
	if task.ScopeServerID != nil {
		serverID = *task.ScopeServerID
	}
	e.publishBus(eventbus.Event{
		Type: "task.state", Topic: "tasks", ServerID: serverID,
		Payload: map[string]any{"task_id": task.ID, "status": status, "op": task.Op},
	})
	if status == "failed" || status == "cancelled" {
		e.notify(ctx, &task, status, res.Error)
	}
	slog.Info("task result", "task_id", res.TaskId, "status", status, "duration_ms", res.DurationMs)
}

// notify writes the bell notification for a terminal task (M2.16). Broadcast
// (UserID nil) — the failure of a task belongs to whoever's watching, not
// just the creator.
func (e *Engine) notify(ctx context.Context, task *db.Task, status, errMsg string) {
	body := task.Op
	if errMsg != "" {
		body += " · " + errMsg
	}
	if len(body) > 1000 {
		body = body[:1000]
	}
	e.db.WithContext(ctx).Create(&db.Notification{
		ID: newUUID(), Kind: "task." + status,
		Title: labelZh(status) + " · " + task.Op,
		Body:  body, TaskID: task.ID, TS: time.Now(),
	})
}

func labelZh(status string) string {
	switch status {
	case "failed":
		return "任务失败"
	case "cancelled":
		return "任务取消"
	case "expired":
		return "任务过期"
	}
	return "任务"
}

// OnJournalBatch applies replayed journal entries (crash recovery: the agent
// resends entries central missed; terminal states win, dispatch-only entries
// promote pending/dispatched to running).
func (e *Engine) OnJournalBatch(ctx context.Context, agentID string, batch *vespercv1.JournalBatch) {
	for _, entry := range batch.Entries {
		var task db.Task
		if err := e.db.WithContext(ctx).Where("id = ?", entry.TaskId).First(&task).Error; err != nil {
			continue // unknown task: nothing to reconcile
		}
		switch entry.State {
		case vespercv1.TaskState_TASK_STATE_SUCCEEDED, vespercv1.TaskState_TASK_STATE_FAILED, vespercv1.TaskState_TASK_STATE_CANCELLED:
			if task.Status == "succeeded" || task.Status == "failed" || task.Status == "cancelled" {
				continue // already terminal
			}
			status := "succeeded"
			switch entry.State {
			case vespercv1.TaskState_TASK_STATE_FAILED:
				status = "failed"
			case vespercv1.TaskState_TASK_STATE_CANCELLED:
				status = "cancelled"
			}
			upd := map[string]any{"status": status, "finished_at": time.Now()}
			if entry.Error != "" {
				upd["error_code"] = "task_failed"
				upd["error_message"] = entry.Error
			}
			e.db.WithContext(ctx).Model(&db.Task{}).Where("id = ?", task.ID).Updates(upd)
		case vespercv1.TaskState_TASK_STATE_DISPATCHED:
			if task.Status == "pending" || task.Status == "dispatched" {
				e.db.WithContext(ctx).Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]any{
					"status": "running", "started_at": time.Now(),
				})
			}
		}
	}
}

// --- helpers -------------------------------------------------------------------

func taskParamsAny(task *db.Task) *anypb.Any {
	// P1: re-wrap the stored proto-JSON into the op request Any.
	spec, ok := CentralOpRegistry()[task.Op]
	if !ok {
		return nil
	}
	reqMsg := spec.RequestProto.ProtoReflect().New().Interface()
	if err := protojson.Unmarshal(task.Params, reqMsg); err != nil {
		return nil
	}
	anyMsg, err := anypb.New(reqMsg)
	if err != nil {
		return nil
	}
	return anyMsg
}

func deadlineUnix(t *time.Time) int64 {
	if t == nil {
		return 0
	}
	return t.Unix()
}

func newUUID() string {
	u, err := uuid.NewV7()
	if err != nil {
		panic("vesper: uuid v7 clock source failed: " + err.Error())
	}
	return u.String()
}
