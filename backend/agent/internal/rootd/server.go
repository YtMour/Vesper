package rootd

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/user"
	"sort"
	"strconv"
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
}

// NewServer builds the helper service.
func NewServer(reg *RootRegistry, audit *AuditWriter, allowedUIDs []string) *Server {
	return &Server{reg: reg, audit: audit, AllowedUIDs: allowedUIDs}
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
			Op: req.GetOp(), PeerUid: peerUID, ParamsRedacted: redact(req.GetParams()),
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
	paramsMsg := spec.Params.ProtoReflect().New().Interface().(proto.Message)
	if len(req.GetParams()) > 0 {
		if err := proto.Unmarshal(req.GetParams(), paramsMsg); err != nil {
			return &vespercv1.PrivilegedResponse{
				Ok: false, Error: err.Error(), ErrorCode: "param_invalid",
				DurationMs: ms(start),
			}, nil
		}
	}

	// Destructive: serialize + intent audit first (two-phase).
	opID := ""
	intentPersisted := false
	if spec.Destructive {
		s.mu.Lock()
		opID = newOpID()
		_, err := s.audit.Append(&vespercv1.RootdAuditRecord{
			Op: req.GetOp(), PeerUid: peerUID, OpId: opID, Kind: "intent",
			ParamsRedacted: redact(req.GetParams()), Result: "intent",
			SessionId: req.GetSessionId(),
		})
		if err != nil {
			s.mu.Unlock()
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
	} else if rm, ok := result.(proto.Message); ok {
		b, mErr := proto.Marshal(rm)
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
		ParamsRedacted: redact(req.GetParams()), SessionId: req.GetSessionId(),
	}
	if intentPersisted {
		rec.Kind = "result"
	}
	s.auditAppend(rec)
	if spec.Destructive {
		s.mu.Unlock()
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

// --- helpers ---------------------------------------------------------------------

func redact(params []byte) string {
	// P1: params are tiny; store the raw bytes (ops are declared, not shell).
	if len(params) > 512 {
		return string(params[:512]) + "..."
	}
	return string(params)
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
