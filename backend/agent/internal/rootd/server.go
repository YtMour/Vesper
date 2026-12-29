package rootd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/peer"
	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
)

// RootSpec is one rootd-registered privileged op (the helper-side registry;
// the agent mirrors the name + privilege=root declaration).
type RootSpec struct {
	Name    string
	Params  proto.Message
	Result  proto.Message
	Handler func(ctx context.Context, req proto.Message, peerUID string) (proto.Message, error)
	// Destructive: two-phase audit (intent persisted before execution).
	Destructive bool
}

// RootRegistry is the rootd op table.
type RootRegistry struct {
	mu  sync.RWMutex
	ops map[string]*RootSpec
}

// NewRootRegistry builds an empty registry.
func NewRootRegistry() *RootRegistry {
	return &RootRegistry{ops: make(map[string]*RootSpec)}
}

// Register adds an op (duplicate name errors).
func (r *RootRegistry) Register(spec *RootSpec) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.ops[spec.Name]; dup {
		return fmt.Errorf("rootd: duplicate op %q", spec.Name)
	}
	r.ops[spec.Name] = spec
	return nil
}

// Get resolves one op.
func (r *RootRegistry) Get(name string) (*RootSpec, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.ops[name]
	return s, ok
}

// Names lists registered ops sorted.
func (r *RootRegistry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.ops))
	for n := range r.ops {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Server is the PrivilegedService implementation.
type Server struct {
	vespercv1.UnimplementedPrivilegedServiceServer
	reg   *RootRegistry
	audit *AuditWriter
	// AllowedUIDs whitelists peer uid:gid strings ("0:0", "1001:1001",
	// "uid:1000:1000"). Empty = any peer (dev).
	AllowedUIDs []string
	// DestructiveLock serializes destructive ops (P1: one lock, global).
	mu sync.Mutex
	// reserve is the Emergency Audit Reserve writer (ADR-0011). Nil in
	// unit tests that wire neither — capacity features degrade off.
	reserve *ReserveWriter
	// admission is the atomic admission gate (ADR-0011 §原子准入). Nil in
	// unit tests.
	admission *Admission
	// truncatedGens counts emergency truncations (heartbeat metric).
	truncatedGens int64
	// writeFailures counts main-trail write failures (heartbeat metric).
	writeFailures int64
}

// NewServer builds the helper service.
func NewServer(reg *RootRegistry, audit *AuditWriter, allowedUIDs []string) *Server {
	return &Server{reg: reg, audit: audit, AllowedUIDs: allowedUIDs}
}

// SetReserve attaches the Emergency Audit Reserve writer (run.go wiring).
func (s *Server) SetReserve(r *ReserveWriter) { s.reserve = r }

// SetAdmission attaches the admission gate (run.go wiring).
func (s *Server) SetAdmission(a *Admission) { s.admission = a }

// Snapshot builds the observability snapshot (audit_state.json + heartbeat).
func (s *Server) Snapshot() StateSnapshot {
	snap := StateSnapshot{
		UsageBytes:    s.audit.Usage(),
		WriteFailures: s.writeFailures,
		DroppedEvents: s.writeFailures, // main-trail drops ride write failures in P1
	}
	if s.reserve != nil {
		rs := s.reserve.Stats()
		snap.ReserveWritten = rs.Written
		snap.ReserveCursor = rs.Cursor
		snap.ReserveQuota = rs.Quota
		snap.ReserveDropped = rs.Dropped
		snap.ReserveExhausted = rs.Exhausted
		snap.DroppedEvents += rs.Dropped
	}
	snap.TruncatedGensTotal = s.truncatedGens
	snap.GensOnDisk = s.audit.GensOnDisk()
	return snap
}

// writeSnapshot persists the observability snapshot for the agent heartbeat.
func (s *Server) writeSnapshot() {
	s.audit.SaveSnapshot(s.Snapshot())
}

// capacityWarning emits a reserve critical event when usage crosses a tier
// (75/90/100), throttled per tier by the reserve writer.
func (s *Server) capacityWarning() {
	if s.admission == nil || s.reserve == nil {
		return
	}
	tier := s.admission.Tier()
	if tier >= 100 {
		tier = 100
	}
	if tier >= 75 {
		s.reserve.CapacityWarning(tier, s.audit.Usage(), s.admission.quota)
	}
}

// truncateOldestLocked frees the oldest generation file when the audit
// budget is exhausted (ADR-0011 100% last resort): truncation Intent into
// the reserve → delete the oldest gen → Result into the reserve. No silent
// deletion: every removal is an intent/result pair on the reserve.
func (s *Server) truncateOldestLocked() bool {
	if s.reserve == nil {
		return false
	}
	entries, err := os.ReadDir(s.audit.Dir())
	if err != nil {
		return false
	}
	curGen := s.audit.Gen()
	var oldestName string
	var oldestGen int64 = -1
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, "rootd-audit-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		var gen int64
		if _, err := fmt.Sscanf(name, "rootd-audit-%d.jsonl", &gen); err != nil {
			continue
		}
		if gen < curGen && (oldestGen < 0 || gen < oldestGen) {
			oldestGen, oldestName = gen, name
		}
	}
	if oldestGen < 0 {
		return false // nothing older to truncate
	}
	intentID := fmt.Sprintf("trunc-%d", oldestGen)
	_ = s.reserve.AppendCritical(&vespercv1.RootdAuditRecord{
		Op: ReserveEventTruncated, OpId: intentID, Kind: "intent",
		ParamsRedacted: fmt.Sprintf("gen=%d reason=capacity", oldestGen),
		Result:         "intent",
	})
	path := filepath.Join(s.audit.Dir(), oldestName)
	if err := os.Remove(path); err != nil {
		_ = s.reserve.AppendCritical(&vespercv1.RootdAuditRecord{
			Op: ReserveEventTruncated, OpId: intentID, Kind: "result",
			ParamsRedacted: fmt.Sprintf("gen=%d error=%v", oldestGen, err),
			Result:         "failed", Error: err.Error(),
		})
		return false
	}
	_ = s.reserve.AppendCritical(&vespercv1.RootdAuditRecord{
		Op: ReserveEventTruncated, OpId: intentID, Kind: "result",
		ParamsRedacted: fmt.Sprintf("gen=%d", oldestGen),
		Result:         "result",
	})
	s.truncatedGens++
	slog.Info("rootd audit truncated", "gen", oldestGen, "reason", "capacity")
	// Marker #14: a truncation while the capacity tier sits below the 75%
	// warning line is the F3 equilibrium signature — usage stays under
	// quota while generations keep being sacrificed. Surface it (journal +
	// snapshot consumers watch truncated_gens_total deltas).
	if s.admission != nil {
		if tier := s.admission.Tier(); tier < 75 {
			slog.Warn("rootd audit truncated below warning tier",
				"gen", oldestGen, "tier", tier, "truncated_gens_total", s.truncatedGens)
		}
	}
	return true
}

// Invoke runs one privileged op: peer check -> registry -> (intent audit ->)
// execute -> result audit.
func (s *Server) Invoke(ctx context.Context, req *vespercv1.PrivilegedRequest) (*vespercv1.PrivilegedResponse, error) {
	start := time.Now()
	peerUID := "unknown"
	if p, ok := peer.FromContext(ctx); ok {
		if uid, err := PeerUID(p); err == nil {
			peerUID = uid
		}
	}

	// Peer whitelist (kernel identity, never wire).
	if len(s.AllowedUIDs) > 0 && !s.uidAllowed(peerUID) {
		s.auditAppend(&vespercv1.RootdAuditRecord{
			Op: req.GetOp(), PeerUid: peerUID, ParamsRedacted: redactOp(req.GetOp(), req.GetParams()),
			Result: "failed", Error: "peer_uid_denied:" + peerUID, DurationMs: ms(start),
		})
		return &vespercv1.PrivilegedResponse{
			Ok: false, Error: "peer not in whitelist", ErrorCode: "peer_denied",
			DurationMs: ms(start),
		}, nil
	}

	spec, ok := s.reg.Get(req.GetOp())
	if !ok {
		s.auditAppend(&vespercv1.RootdAuditRecord{
			Op: req.GetOp(), PeerUid: peerUID, Result: "failed", Error: "op_not_found:" + req.GetOp(),
			DurationMs: ms(start),
		})
		return &vespercv1.PrivilegedResponse{
			Ok: false, Error: "op not found: " + req.GetOp(), ErrorCode: "op_not_found",
			DurationMs: ms(start),
		}, nil
	}

	// Params decode.
	paramsMsg := spec.Params.ProtoReflect().New().Interface()
	if len(req.GetParams()) > 0 {
		if err := proto.Unmarshal(req.GetParams(), paramsMsg); err != nil {
			return &vespercv1.PrivilegedResponse{
				Ok: false, Error: err.Error(), ErrorCode: "param_invalid",
				DurationMs: ms(start),
			}, nil
		}
	}

	// Destructive: admission gate -> intent audit (fsynced) first
	// (two-phase, ADR-0011). Admission failure rejects BEFORE execution;
	// intent write failure releases the reservation and rejects.
	opID := ""
	intentPersisted := false
	admitRelease := func() {}
	if spec.Destructive {
		if s.admission != nil {
			release, ok := s.admission.TryAcquire(DefaultOpEstimate)
			if !ok {
				// 100% last resort: emergency truncation of the oldest
				// generation (reserve intent/result pair), retry once.
				s.mu.Lock()
				freed := s.truncateOldestLocked()
				if !freed && s.audit.Gen() == 1 {
					// Marker #13: single-generation directory (quota below
					// the rotation threshold). Nothing is strictly older, so
					// rotate first — the writer seals and fsyncs the current
					// gen, then gen 1 becomes an older generation that
					// truncateOldestLocked can delete. The rotated-out content
					// is exactly what the 100% last resort may sacrifice; the
					// intent/result pair still audits the sacrifice, and the
					// live trail (new gen) keeps accepting appends.
					_ = s.audit.Rotate()
					freed = s.truncateOldestLocked()
				}
				s.mu.Unlock()
				_ = freed
				release, ok = s.admission.TryAcquire(DefaultOpEstimate)
			}
			if !ok {
				s.auditAppend(&vespercv1.RootdAuditRecord{
					Op: req.GetOp(), PeerUid: peerUID, ParamsRedacted: redactOp(req.GetOp(), req.GetParams()),
					Result: "failed", Error: "audit-capacity-exhausted:admission", DurationMs: ms(start),
				})
				s.writeFailures++
				s.capacityWarning()
				s.writeSnapshot()
				return &vespercv1.PrivilegedResponse{
					Ok: false, Error: "audit capacity exhausted", ErrorCode: "audit_capacity",
					DurationMs: ms(start),
				}, nil
			}
			admitRelease = release
		}
		s.mu.Lock()
		opID = newOpID()
		_, err := s.audit.AppendSync(&vespercv1.RootdAuditRecord{
			Op: req.GetOp(), PeerUid: peerUID, OpId: opID, Kind: "intent",
			ParamsRedacted: redactOp(req.GetOp(), req.GetParams()), Result: "intent",
			SessionId: req.GetSessionId(),
		})
		if err != nil {
			s.mu.Unlock()
			admitRelease()
			s.writeFailures++
			s.capacityWarning()
			s.writeSnapshot()
			return &vespercv1.PrivilegedResponse{
				Ok: false, Error: err.Error(), ErrorCode: "audit_capacity",
				DurationMs: ms(start),
			}, nil
		}
		intentPersisted = true
	}

	// Execute.
	result, runErr := spec.Handler(ctx, paramsMsg, peerUID)
	resp := &vespercv1.PrivilegedResponse{
		Ok: runErr == nil, IntentPersisted: intentPersisted, DurationMs: ms(start),
	}
	if runErr != nil {
		resp.Error = runErr.Error()
		resp.ErrorCode = "internal"
		// Typed error contract (M2.1): handlers may return errors that
		// carry a stable code — rootd's error classes plus dockerops'
		// *CodeError. The code rides PrivilegedResponse.error_code so the
		// agent/central never string-match daemon messages.
		var coded interface{ VesperErrorCode() string }
		if errors.As(runErr, &coded) && coded.VesperErrorCode() != "" {
			resp.ErrorCode = coded.VesperErrorCode()
		}
	} else if result != nil {
		b, mErr := proto.Marshal(result)
		if mErr != nil {
			resp.Ok = false
			resp.Error = mErr.Error()
			resp.ErrorCode = "internal"
		} else {
			resp.Result = b
		}
	}
	// Result audit (paired with intent when destructive).
	rec := &vespercv1.RootdAuditRecord{
		Op: req.GetOp(), PeerUid: peerUID, OpId: opID,
		Result: "result", Error: resp.Error, DurationMs: resp.DurationMs,
		ParamsRedacted: redactOp(req.GetOp(), req.GetParams()), SessionId: req.GetSessionId(),
	}
	if intentPersisted {
		rec.Kind = "result"
	}
	s.auditAppend(rec)
	if spec.Destructive {
		s.mu.Unlock()
		admitRelease()
		s.capacityWarning()
		s.writeSnapshot()
	}

	slog.Info("rootd invoke", "op", req.GetOp(), "peer_uid", peerUID,
		"ok", resp.Ok, "duration_ms", resp.DurationMs, "idem", req.GetIdempotencyKey())
	return resp, nil
}

// InvokeStream: concurrent lane (terminal pty). P1 skeleton: OPEN audited,
// lanes not yet supported -> immediate EXIT frame (-1) so the agent side
// degrades cleanly.
func (s *Server) InvokeStream(stream vespercv1.PrivilegedService_InvokeStreamServer) error {
	for {
		req, err := stream.Recv()
		if err != nil {
			return nil // client done
		}
		switch req.GetKind() {
		case vespercv1.FrameKind_FRAME_KIND_OPEN:
			s.auditAppend(&vespercv1.RootdAuditRecord{
				Op: "lane.open", PeerUid: "lane", SessionId: req.GetSessionId(),
				ParamsRedacted: string(req.GetParams()), Result: "intent", Kind: "lane",
				Error: "lanes_unsupported",
			})
			_ = stream.Send(&vespercv1.PrivilegedFrame{
				SessionId: req.GetSessionId(), Kind: vespercv1.FrameKind_FRAME_KIND_EXIT,
				Data: encodeExit(-1), Ts: time.Now().Unix(),
			})
		default:
			_ = stream.Send(&vespercv1.PrivilegedFrame{
				SessionId: req.GetSessionId(), Kind: vespercv1.FrameKind_FRAME_KIND_EXIT,
				Data: encodeExit(-1), Ts: time.Now().Unix(),
			})
		}
	}
}

func (s *Server) auditAppend(rec *vespercv1.RootdAuditRecord) {
	if _, err := s.audit.Append(rec); err != nil {
		slog.Error("rootd audit append", "error", err)
	}
}

func (s *Server) uidAllowed(uid string) bool {
	for _, a := range s.AllowedUIDs {
		if a == uid {
			return true
		}
	}
	return false
}

// --- canary op -----------------------------------------------------------------

// RegisterCanary installs the P1 canary op: canary.whoami reports the helper
// process identity (uid/gid, hostname, start time, ops list).
func RegisterCanary(reg *RootRegistry) error {
	started := time.Now()
	host, _ := os.Hostname()
	return reg.Register(&RootSpec{
		Name:   "canary.whoami",
		Params: &vespercv1.CanaryWhoamiRequest{},
		Result: &vespercv1.CanaryWhoamiResponse{},
		Handler: func(ctx context.Context, req proto.Message, peerUID string) (proto.Message, error) {
			_ = req.(*vespercv1.CanaryWhoamiRequest)
			uid := "0"
			gid := "0"
			if u, err := user.Current(); err == nil {
				uid, gid = u.Uid, u.Gid
			}
			return &vespercv1.CanaryWhoamiResponse{
				Uid: uid, Gid: gid, Hostname: host,
				HelperVersion: HelperVersion, StartedAt: started.Unix(),
				PeerUid: peerUID,
				Ops:     reg.Names(),
			}, nil
		},
	})
}

// HelperVersion is the build-time rootd version.
var HelperVersion = "dev"

// --- canary.mark op ---------------------------------------------------------------

// RegisterCanaryMark installs canary.mark — the safe root-privileged WRITE
// op (ops.proto seven-element declaration). It appends one JSON line to
// <auditDir>/canary-marks.jsonl: append-only, no deletion, no overwrite.
// Destructive=true so the op rides the admission + intent-first path
// (ADR-0011 §121) — the gentlest op that exercises the full capacity
// machinery, and a single observable side effect for the task audit chain.
// Rollback: delete the mark file (documented, no automated rollback in P1).
func RegisterCanaryMark(reg *RootRegistry, auditDir string) error {
	markPath := filepath.Join(auditDir, "canary-marks.jsonl")
	return reg.Register(&RootSpec{
		Name:        "canary.mark",
		Params:      &vespercv1.CanaryMarkRequest{},
		Result:      &vespercv1.CanaryMarkResponse{},
		Destructive: true,
		Handler: func(ctx context.Context, req proto.Message, peerUID string) (proto.Message, error) {
			m, ok := req.(*vespercv1.CanaryMarkRequest)
			if !ok {
				return nil, fmt.Errorf("canary.mark: bad request type %T", req)
			}
			note := m.GetNote()
			if note == "" {
				note = "mark"
			}
			line, err := json.Marshal(struct {
				TS   int64  `json:"ts"`
				Note string `json:"note"`
				Peer string `json:"peer_uid"`
			}{time.Now().Unix(), note, peerUID})
			if err != nil {
				return nil, fmt.Errorf("canary.mark: marshal: %w", err)
			}
			line = append(line, '\n')
			f, err := os.OpenFile(markPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o640)
			if err != nil {
				return nil, fmt.Errorf("canary.mark: open %s: %w", markPath, err)
			}
			defer func() { _ = f.Close() }()
			n, err := f.Write(line)
			if err != nil {
				return nil, fmt.Errorf("canary.mark: write %s: %w", markPath, err)
			}
			if err := f.Sync(); err != nil { // fsync per critical write (ADR-0011 discipline)
				return nil, fmt.Errorf("canary.mark: sync %s: %w", markPath, err)
			}
			// Mark files stay tiny (P1); count lines by re-reading.
			var lines int64
			if b, rErr := os.ReadFile(markPath); rErr == nil {
				lines = int64(strings.Count(string(b), "\n"))
			}
			return &vespercv1.CanaryMarkResponse{
				Path: markPath, BytesAppended: int64(n), Lines: lines,
			}, nil
		},
	})
}

// --- helpers ---------------------------------------------------------------------

func redact(params []byte) string {
	// P1: params are tiny; store the raw bytes (ops are declared, not shell).
	if len(params) > 512 {
		return string(params[:512]) + "..."
	}
	return string(params)
}

// redactOp masks op-family payloads that ride a BODY, not just a ref
// (M2.2 B.6): compose.file.write / compose.file.validate carry the full
// YAML — the audit trail keeps the size marker, the body lives in the
// Central version table only. Other ops fall through to the raw rule.
func redactOp(op string, params []byte) string {
	switch op {
	case "compose.file.write":
		var m vespercv1.ComposeFileWriteRequest
		if err := proto.Unmarshal(params, &m); err == nil {
			m.Content = maskContent(m.Content)
			if b, err := proto.Marshal(&m); err == nil {
				return redact(b)
			}
		}
	case "compose.file.validate":
		var m vespercv1.ComposeFileValidateRequest
		if err := proto.Unmarshal(params, &m); err == nil {
			m.Content = maskContent(m.Content)
			if b, err := proto.Marshal(&m); err == nil {
				return redact(b)
			}
		}
	}
	return redact(params)
}

func maskContent(s string) string {
	return fmt.Sprintf("<redacted %d bytes>", len(s))
}

func ms(start time.Time) int64 { return time.Since(start).Milliseconds() }

func newOpID() string {
	u, err := uuid.NewV7()
	if err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return u.String()
}

func encodeExit(code int64) []byte {
	b := make([]byte, 8)
	v := code
	for i := 7; i >= 0; i-- {
		b[i] = byte(v & 0xff)
		v >>= 8
	}
	return b
}
