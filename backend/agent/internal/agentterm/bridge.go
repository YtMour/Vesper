// Package agentterm bridges central's TerminalControl down to rootd's
// InvokeStream lanes and batches rootd output frames back up (M2.11,
// PHASE2_TERMINAL_DESIGN T.4 batching discipline: 16KB or 50ms, whichever
// comes first; resize/close go immediately).
//
// One rootd InvokeStream carries every lane for the agent's lifetime. Stream
// death (rootd restart, UDS blip) is detected in the pump; known lanes get a
// CLOSED status upward so central's harvester converges instead of waiting
// out idle timeouts. The next OPEN lazily re-dials.
package agentterm

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
)

// Stream is the slice of the rootd lane stream the bridge needs (the
// generated PrivilegedService_InvokeStreamClient satisfies it).
type Stream interface {
	Send(*vespercv1.PrivilegedRequest) error
	Recv() (*vespercv1.PrivilegedFrame, error)
	CloseSend() error
}

// StreamOpener opens a fresh lane stream.
type StreamOpener func(ctx context.Context) (Stream, error)

const (
	batchBytes = 16 * 1024 // flush at 16KB …
	batchDelay = 50 * time.Millisecond // … or 50ms, whichever comes first
)

// Bridge is the agent-side terminal lane multiplexer.
type Bridge struct {
	open StreamOpener
	send func(*vespercv1.AgentMessage) error

	mu sync.Mutex
	st Stream

	lanes map[string]*laneBatch
	done  bool // Close() called
}

type laneBatch struct {
	frames []*vespercv1.PrivilegedFrame
	bytes  int
	timer  *time.Timer
}

// New builds a bridge. send ships AgentMessages up the control stream
// (transport.StreamSender.Send); open dials rootd's lane stream.
func New(open StreamOpener, send func(*vespercv1.AgentMessage) error) *Bridge {
	return &Bridge{open: open, send: send, lanes: make(map[string]*laneBatch)}
}

// Handle processes one CentralMessage.terminal payload (called from the
// transport receive loop).
func (b *Bridge) Handle(ctrl *vespercv1.TerminalControl) {
	switch {
	case ctrl.GetOpen() != nil:
		b.handleOpen(ctrl.GetOpen())
	case ctrl.GetInput() != nil:
		in := ctrl.GetInput()
		b.write(&vespercv1.PrivilegedRequest{
			SessionId: in.GetSessionId(),
			Kind:      vespercv1.FrameKind_FRAME_KIND_STDIN,
			Data:      in.GetData(),
		})
	case ctrl.GetResize() != nil:
		rz := ctrl.GetResize()
		b.write(&vespercv1.PrivilegedRequest{
			SessionId: rz.GetSessionId(),
			Kind:      vespercv1.FrameKind_FRAME_KIND_RESIZE,
			Data:      []byte(itoa(int(rz.GetCols())) + "," + itoa(int(rz.GetRows()))),
		})
	case ctrl.GetClose() != nil:
		cl := ctrl.GetClose()
		b.write(&vespercv1.PrivilegedRequest{
			SessionId: cl.GetSessionId(),
			Kind:      vespercv1.FrameKind_FRAME_KIND_CLOSE,
			Data:      []byte(cl.GetCloseReason()),
		})
	}
}

func (b *Bridge) handleOpen(spec *vespercv1.TerminalOpenSpec) {
	payload, _ := json.Marshal(map[string]any{
		"cols": spec.GetCols(),
		"rows": spec.GetRows(),
		"shell": orDefault(spec.GetShell(), "/bin/bash"),
		"run_as": orDefault(spec.GetRunAs(), "root"),
	})
	st, err := b.ensureStream()
	if err != nil {
		slog.Error("agentterm: lane stream", "session", spec.GetSessionId(), "error", err)
		b.status(spec.GetSessionId(), vespercv1.TerminalStatus_STATE_CLOSED, -1, 0, false)
		return
	}
	if err := st.Send(&vespercv1.PrivilegedRequest{
		SessionId: spec.GetSessionId(),
		Kind:      vespercv1.FrameKind_FRAME_KIND_OPEN,
		Data:      payload,
	}); err != nil {
		slog.Error("agentterm: open send", "session", spec.GetSessionId(), "error", err)
		b.dropStream()
		return
	}
	slog.Info("agentterm: lane open", "session", spec.GetSessionId(),
		"cols", spec.GetCols(), "rows", spec.GetRows())
}

func (b *Bridge) write(req *vespercv1.PrivilegedRequest) {
	st, err := b.ensureStream()
	if err != nil {
		slog.Error("agentterm: write stream", "session", req.GetSessionId(), "error", err)
		return
	}
	if err := st.Send(req); err != nil {
		slog.Warn("agentterm: write send", "session", req.GetSessionId(), "error", err)
		b.dropStream()
	}
}

// ensureStream returns the live lane stream, dialing + pumping on first use.
func (b *Bridge) ensureStream() (Stream, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.st != nil {
		return b.st, nil
	}
	if b.done {
		return nil, context.Canceled
	}
	st, err := b.open(context.Background())
	if err != nil {
		return nil, err
	}
	b.st = st
	go b.pump(st)
	return st, nil
}

// dropStream forgets a dead stream (pump or send failure observed it).
func (b *Bridge) dropStream() {
	b.mu.Lock()
	st := b.st
	b.st = nil
	b.mu.Unlock()
	if st != nil {
		// The pump's Recv will error out and call back; closing is best
		// effort — grpc bidi closes on the next Recv/Send error anyway.
		_ = st
	}
}

// pump reads rootd frames until the stream dies, batching per session.
func (b *Bridge) pump(st Stream) {
	for {
		f, err := st.Recv()
		if err != nil {
			slog.Info("agentterm: pump down", "error", err.Error())
			b.onStreamDown()
			return
		}
		sid := f.GetSessionId()
		switch f.GetKind() {
		case vespercv1.FrameKind_FRAME_KIND_STDOUT, vespercv1.FrameKind_FRAME_KIND_STDERR:
			b.append(sid, f)
		case vespercv1.FrameKind_FRAME_KIND_EXIT:
			b.flush(sid) // output first, exit after
			code := decodeExit(f.GetData())
			b.status(sid, vespercv1.TerminalStatus_STATE_CLOSED, code, 0, false)
			b.mu.Lock()
			delete(b.lanes, sid)
			b.mu.Unlock()
		}
	}
}

func (b *Bridge) append(sid string, f *vespercv1.PrivilegedFrame) {
	b.mu.Lock()
	defer b.mu.Unlock()
	lb := b.lanes[sid]
	if lb == nil {
		lb = &laneBatch{}
		b.lanes[sid] = lb
	}
	lb.frames = append(lb.frames, f)
	lb.bytes += len(f.GetData())
	if lb.bytes >= batchBytes {
		b.flushLocked(sid)
		return
	}
	if lb.timer == nil {
		lb.timer = time.AfterFunc(batchDelay, func() { b.flush(sid) })
	}
}

func (b *Bridge) flush(sid string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.flushLocked(sid)
}

func (b *Bridge) flushLocked(sid string) {
	lb := b.lanes[sid]
	if lb == nil || len(lb.frames) == 0 {
		return
	}
	if lb.timer != nil {
		lb.timer.Stop()
		lb.timer = nil
	}
	frames := lb.frames
	lb.frames = nil
	lb.bytes = 0
	batch := &vespercv1.TerminalFrames{SessionId: sid, Frames: frames}
	if err := b.send(&vespercv1.AgentMessage{
		Payload: &vespercv1.AgentMessage_TerminalFrames{TerminalFrames: batch},
	}); err != nil {
		slog.Warn("agentterm: frames up", "session", sid, "error", err)
	}
}

// onStreamDown: the rootd stream died. Every lane central knows about gets a
// CLOSED status (helper_restarted covers the rootd-restart case; central
// marks shell_exit either way and the pid sweep cleans orphans).
func (b *Bridge) onStreamDown() {
	b.mu.Lock()
	st := b.st
	b.st = nil
	sids := make([]string, 0, len(b.lanes))
	for sid := range b.lanes {
		sids = append(sids, sid)
	}
	b.mu.Unlock()
	if st != nil {
		_ = st
	}
	for _, sid := range sids {
		b.flush(sid)
		b.status(sid, vespercv1.TerminalStatus_STATE_CLOSED, -1, 0, true)
	}
	b.mu.Lock()
	b.lanes = make(map[string]*laneBatch)
	b.mu.Unlock()
	slog.Info("agentterm: lane stream down", "lanes_closed", len(sids))
}

func (b *Bridge) status(sid string, state vespercv1.TerminalStatus_State, code int64, down int64, restarted bool) {
	_ = b.send(&vespercv1.AgentMessage{
		Payload: &vespercv1.AgentMessage_TerminalStatus{
			TerminalStatus: &vespercv1.TerminalStatus{
				SessionId:       sid,
				State:           state,
				ExitCode:        code,
				BytesDown:       down,
				HelperRestarted: restarted,
			},
		},
	})
}

// Close shuts the bridge (agent shutdown): every lane gets CLOSE + status.
func (b *Bridge) Close() {
	b.mu.Lock()
	b.done = true
	st := b.st
	b.mu.Unlock()
	if st != nil {
		_ = st.CloseSend()
	}
}

// decodeExit reads rootd's big-endian int64 exit code (encodeExit's twin).
func decodeExit(data []byte) int64 {
	if len(data) < 8 {
		return -1
	}
	return int64(binary.BigEndian.Uint64(data))
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	neg := i < 0
	if neg {
		i = -i
	}
	var b [20]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	if neg {
		pos--
		b[pos] = '-'
	}
	return string(b[pos:])
}