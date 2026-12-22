// Package executor runs dispatched tasks on the agent: op lookup, idempotency,
// capacity, lock, journal append, ack, execute, result. The pipeline is the
// agent half of the disconnect-recovery trio (ADR-0001):
//
//	DispatchTask -> [op_not_found | duplicate | capacity | lock_rejected |
//	               bad_params] -> TaskAck reject
//	otherwise -> journal(dispatched) -> TaskAck accept -> run ->
//	journal(succeeded|failed) -> TaskResult
package executor

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/journal"
	"github.com/vesper/vesper/backend/agent/internal/opregistry"
	"github.com/vesper/vesper/backend/agent/internal/store"
)

// Sender delivers agent -> central messages (the live control stream).
type Sender interface {
	Send(m *vespercv1.AgentMessage) error
}

// RootdInvoker runs a root-privileged op through the helper UDS channel.
type RootdInvoker interface {
	Invoke(ctx context.Context, op string, params, result proto.Message, idempotencyKey, sessionId string) (*vespercv1.PrivilegedResponse, error)
}

// Executor runs dispatched tasks.
type Executor struct {
	reg      *opregistry.Registry
	jr       *journal.Writer
	st       *store.Stores
	sender   Sender
	rootd    RootdInvoker
	version  string
	maxConc  int
	mu       sync.Mutex
	locks    map[string]string // lockKey -> taskID
	sem      chan struct{}
	inflight sync.WaitGroup
}

// New builds an executor. maxConc <= 0 defaults to 8.
func New(reg *opregistry.Registry, jr *journal.Writer, st *store.Stores, sender Sender, version string, maxConc int) *Executor {
	if maxConc <= 0 {
		maxConc = 8
	}
	return &Executor{
		reg: reg, jr: jr, st: st, sender: sender, version: version,
		maxConc: maxConc, locks: make(map[string]string),
		sem: make(chan struct{}, maxConc),
	}
}

// Inflight returns the number of running tasks.
func (e *Executor) Inflight() int { return len(e.sem) }

// SetRootd installs the helper invoker (root-privileged ops route through it).
func (e *Executor) SetRootd(r RootdInvoker) { e.rootd = r }

// Handle processes one dispatch. Rejections are sent synchronously (cheap);
// execution runs in a goroutine bounded by the semaphore.
func (e *Executor) Handle(ctx context.Context, task *vespercv1.DispatchTask) {
	taskID := task.GetTaskId()
	spec, ok := e.reg.Get(task.GetOp())
	if !ok {
		e.reject(taskID, "op_not_found")
		return
	}

	// Idempotency: the key is claimed atomically; a conflict means central
	// replayed this dispatch (at-least-once transport).
	if task.GetIdempotencyKey() != "" {
		res, err := e.st.Vesper.Exec(
			`INSERT INTO idempotency (idempotency_key, task_id) VALUES (?, ?)
			 ON CONFLICT DO NOTHING`,
			task.GetIdempotencyKey(), taskID)
		if err != nil {
			slog.Error("idempotency claim", "task_id", taskID, "error", err)
			e.reject(taskID, "internal")
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			e.reject(taskID, "duplicate")
			return
		}
	}

	// Capacity.
	select {
	case e.sem <- struct{}{}:
	default:
		e.reject(taskID, "capacity")
		return
	}

	// Params: Any -> the op request prototype.
	req := spec.ParamsProto.ProtoReflect().New().Interface()
	if task.GetParams() != nil {
		if err := proto.Unmarshal(task.GetParams().GetValue(), req); err != nil {
			<-e.sem
			e.reject(taskID, "bad_params")
			return
		}
	}

	// Lock.
	lockKey := spec.LockKey
	if lockKey != "" {
		e.mu.Lock()
		if held, busy := e.locks[lockKey]; busy {
			e.mu.Unlock()
			<-e.sem
			e.reject(taskID, "lock_rejected")
			slog.Info("lock rejected", "task_id", taskID, "lock", lockKey, "holder", held)
			return
		}
		e.locks[lockKey] = taskID
		e.mu.Unlock()
	}

	// Root-privileged ops need the helper lane; refuse before journaling
	// when the helper is absent (ADR-0011: fast-fail degradation).
	useRootd := spec.Privilege == "root"
	if useRootd && e.rootd == nil {
		e.releaseLock(lockKey, taskID)
		<-e.sem
		e.reject(taskID, "helper_unavailable")
		return
	}

	// Journal (dispatched) + task mirror.
	jseq, err := e.jr.Append(taskID, task.GetOp(), task.GetIdempotencyKey(),
		journal.StateName(vespercv1.TaskState_TASK_STATE_DISPATCHED), task.GetCorrelationId())
	if err != nil {
		e.releaseLock(lockKey, taskID)
		<-e.sem
		slog.Error("journal append", "task_id", taskID, "error", err)
		e.reject(taskID, "internal")
		return
	}
	e.mirror(task, req, "running")

	// Accept.
	e.send(&vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_Ack{
		Ack: &vespercv1.TaskAck{
			TaskId: taskID, Accepted: true, JournalSeq: jseq, Ts: time.Now().Unix(),
		},
	}})
	slog.Info("task accepted", "task_id", taskID, "op", task.GetOp(), "journal_seq", jseq)

	// Execute.
	e.inflight.Add(1)
	go func() {
		defer e.inflight.Done()
		defer func() {
			e.releaseLock(lockKey, taskID)
			<-e.sem
		}()
		start := time.Now()
		var result proto.Message
		var runErr error
		if useRootd {
			resMsg := spec.ResultProto.ProtoReflect().New().Interface()
			// correlation_id (fallback: task id) joins the rootd audit
			// intent/result pair to the central task — one key, three hops.
			corrID := task.GetCorrelationId()
			if corrID == "" {
				corrID = task.GetTaskId()
			}
			resp, rErr := e.rootd.Invoke(ctx, task.GetOp(), req, resMsg, task.GetIdempotencyKey(), corrID)
			if rErr != nil {
				runErr = rErr
			} else if !resp.GetOk() {
				runErr = fmt.Errorf("%s (%s)", resp.GetError(), resp.GetErrorCode())
			} else {
				result = resMsg
			}
		} else {
			result, runErr = spec.Handler(ctx, req)
		}
		state := vespercv1.TaskState_TASK_STATE_SUCCEEDED
		errMsg := ""
		outRef := ""
		if runErr != nil {
			state = vespercv1.TaskState_TASK_STATE_FAILED
			errMsg = runErr.Error()
		} else {
			// P1: result bytes ride output_ref as proto-JSON (central stores
			// them in tasks.result); P2 forwards task_log_lines separately.
			b, mErr := protojson.Marshal(result)
			if mErr != nil {
				state = vespercv1.TaskState_TASK_STATE_FAILED
				errMsg = "marshal result: " + mErr.Error()
			} else {
				outRef = string(b)
			}
		}
		resSeq, _ := e.jr.Append(taskID, task.GetOp(), task.GetIdempotencyKey(),
			journal.StateName(state), task.GetCorrelationId())
		e.mirror(task, req, stateText(state))
		e.send(&vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_Result{
			Result: &vespercv1.TaskResult{
				TaskId: taskID, State: state, Error: errMsg,
				DurationMs: time.Since(start).Milliseconds(),
				OutputRef:  outRef, JournalSeq: resSeq, Ts: time.Now().Unix(),
			},
		}})
		slog.Info("task finished", "task_id", taskID, "op", task.GetOp(),
			"state", stateText(state), "journal_seq", resSeq, "duration_ms", time.Since(start).Milliseconds())
	}()
}

func (e *Executor) reject(taskID, reason string) {
	e.send(&vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_Ack{
		Ack: &vespercv1.TaskAck{TaskId: taskID, Accepted: false, RejectReason: reason, Ts: time.Now().Unix()},
	}})
	slog.Info("task rejected", "task_id", taskID, "reason", reason)
}

func (e *Executor) send(m *vespercv1.AgentMessage) {
	if e.sender == nil {
		return
	}
	if err := e.sender.Send(m); err != nil {
		slog.Error("sender", "error", err)
	}
}

func (e *Executor) releaseLock(lockKey, taskID string) {
	if lockKey == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.locks[lockKey] == taskID {
		delete(e.locks, lockKey)
	}
}

// mirror upserts the agent-side task mirror (task.db).
func (e *Executor) mirror(task *vespercv1.DispatchTask, req proto.Message, status string) {
	params := "{}"
	if req != nil {
		if b, err := protojson.Marshal(req); err == nil {
			params = string(b)
		}
	}
	runAs := "agent"
	if spec, ok := e.reg.Get(task.GetOp()); ok && spec.Privilege == "root" {
		runAs = "root"
	}
	_, err := e.st.Task.Exec(
		`INSERT INTO tasks (task_id, op, params, status, idempotency_key, correlation_id, run_as)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (task_id) DO UPDATE SET status = excluded.status, finished_at = CASE WHEN excluded.status IN ('succeeded','failed') THEN datetime('now') ELSE finished_at END`,
		task.GetTaskId(), task.GetOp(), params, status,
		task.GetIdempotencyKey(), task.GetCorrelationId(), runAs)
	if err != nil {
		slog.Error("task mirror", "task_id", task.GetTaskId(), "error", err)
	}
}

func stateText(s vespercv1.TaskState) string {
	switch s {
	case vespercv1.TaskState_TASK_STATE_SUCCEEDED:
		return "succeeded"
	case vespercv1.TaskState_TASK_STATE_FAILED:
		return "failed"
	default:
		return "running"
	}
}
