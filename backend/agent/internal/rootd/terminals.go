package rootd

// terminals.go — the pty lane manager behind InvokeStream (M2.11,
// PHASE2_TERMINAL_DESIGN T.5). One InvokeStream carries every terminal lane
// for the stream's lifetime; lanes are keyed by session_id.
//
// Concurrency shape (M11 discipline: the frame path does NOT take s.mu —
// the change-serialization lock guards registry ops, not lanes):
//
//   - stream.Recv loop  → OPEN/STDIN/RESIZE/CLOSE dispatch (this goroutine)
//   - per-lane pty read → STDOUT frames fan into one merged channel
//   - single writer     → drains the merged channel into stream.Send
//     (stream.Send is not concurrency-safe; one drainer, by construction)
//   - per-lane wait     → cmd.Wait → EXIT frame + cleanup
//
// Lifecycle furniture:
//   - pid files /run/vesper/rootd-sessions/<sid>.pid — /run is tmpfs, so a
//     machine reboot self-cleans; a rootd crash does not, hence the startup
//     sweep (orphan shells are the terminal version of E2's lesson).
//   - CLOSE: SIGHUP → 10s grace → SIGKILL (ADR-0005 §9).
//   - shell whitelist: /bin/bash /bin/sh /bin/ash (validator lives here and
//     in the central lease path — belt and braces).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/creack/pty"
)

// termSessionPIDDir holds one pid file per live lane.
const termSessionPIDDir = "/run/vesper/rootd-sessions"

// termShellWhitelist is the only accepted shell set (P2 fixed; P4 maps
// system users but the binary list stays).
var termShellWhitelist = map[string]bool{
	"/bin/bash": true,
	"/bin/sh":   true,
	"/bin/ash":  true,
}

// termOpenSpec is the OPEN frame's data payload (JSON).
type termOpenSpec struct {
	Cols  int    `json:"cols"`
	Rows  int    `json:"rows"`
	Shell string `json:"shell"`
	RunAs string `json:"run_as"`
}

// termSession is one live pty lane.
type termSession struct {
	id   string
	cmd  *exec.Cmd
	ptmx *os.File
}

// termManager multiplexes lanes over one InvokeStream.
type termManager struct {
	s *Server

	mu    sync.Mutex
	lanes map[string]*termSession

	// fan merges every lane's output frames; the single writer drains it.
	fan chan *vespercv1.PrivilegedFrame

	once sync.Once
}

func newTermManager(s *Server) *termManager {
	return &termManager{
		s:     s,
		lanes: make(map[string]*termSession),
		fan:   make(chan *vespercv1.PrivilegedFrame, 256),
	}
}

// ---- InvokeStream entry ---------------------------------------------------------

// serveInvokeStream runs one InvokeStream until the agent side goes away.
// Replaces the P1 skeleton (immediate EXIT(-1) on every request).
func (s *Server) serveInvokeStream(stream vespercv1.PrivilegedService_InvokeStreamServer) error {
	tm := newTermManager(s)
	tm.sweepOrphans()

	ctx, cancel := context.WithCancel(stream.Context())
	defer cancel()

	// The single writer: every frame that reaches tm.fan goes on the wire.
	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		for {
			select {
			case f, ok := <-tm.fan:
				if !ok {
					return
				}
				if err := stream.Send(f); err != nil {
					return // agent gone; reader loop unwinds via ctx
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	// Request loop: OPEN / STDIN / RESIZE / CLOSE.
	for {
		req, err := stream.Recv()
		if err != nil {
			break // client done or stream dead
		}
		sid := req.GetSessionId()
		switch req.GetKind() {
		case vespercv1.FrameKind_FRAME_KIND_OPEN:
			tm.open(ctx, sid, req.GetData())
		case vespercv1.FrameKind_FRAME_KIND_STDIN:
			tm.mu.Lock()
			lane := tm.lanes[sid]
			tm.mu.Unlock()
			if lane != nil {
				_, _ = lane.ptmx.Write(req.GetData())
			}
		case vespercv1.FrameKind_FRAME_KIND_RESIZE:
			tm.resize(sid, req.GetData())
		case vespercv1.FrameKind_FRAME_KIND_CLOSE:
			tm.closeLane(sid, "frame_close")
		}
	}

	// Stream gone: SIGHUP every lane (the agent will re-OPEN or central
	// reconciles; the pid sweep catches true orphans on next boot).
	tm.mu.Lock()
	left := make([]*termSession, 0, len(tm.lanes))
	for _, l := range tm.lanes {
		left = append(left, l)
	}
	tm.mu.Unlock()
	for _, l := range left {
		_ = l.cmd.Process.Signal(syscall.SIGHUP)
	}
	cancel()
	_ = writeDone
	return nil
}

// ---- lane lifecycle ---------------------------------------------------------------

func (tm *termManager) open(ctx context.Context, sid string, data []byte) {
	var spec termOpenSpec
	if err := json.Unmarshal(data, &spec); err != nil {
		slog.Warn("terminal open: bad spec", "session", sid, "error", err)
		return
	}
	shell := spec.Shell
	if shell == "" {
		shell = "/bin/bash"
	}
	if !termShellWhitelist[shell] {
		slog.Warn("terminal open: shell not whitelisted", "session", sid, "shell", shell)
		return
	}
	cols, rows := spec.Cols, spec.Rows
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}

	tm.mu.Lock()
	if _, dup := tm.lanes[sid]; dup {
		tm.mu.Unlock()
		slog.Warn("terminal open: lane exists", "session", sid)
		return
	}
	tm.mu.Unlock()

	tm.s.auditAppend(&vespercv1.RootdAuditRecord{
		Op: "lane.open", PeerUid: "lane", SessionId: sid,
		ParamsRedacted: `{"cols":` + strconv.Itoa(cols) + `,"rows":` + strconv.Itoa(rows) + `,"shell":"` + shell + `"}`,
		Result: "intent", Kind: "lane",
	})

	cmd := exec.Command(shell)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{
		Rows: uint16(rows), // #nosec G115 — validated positive above
		Cols: uint16(cols),
	})
	if err != nil {
		slog.Error("terminal open: pty start", "session", sid, "error", err)
		tm.emit(&vespercv1.PrivilegedFrame{
			SessionId: sid, Kind: vespercv1.FrameKind_FRAME_KIND_EXIT,
			Data: encodeExit(-1), Ts: time.Now().Unix(),
		})
		return
	}

	lane := &termSession{id: sid, cmd: cmd, ptmx: ptmx}
	tm.mu.Lock()
	tm.lanes[sid] = lane
	tm.mu.Unlock()
	tm.writePID(sid, cmd.Process.Pid)

	go tm.pump(sid, lane)
	slog.Info("terminal lane open", "session", sid, "pid", cmd.Process.Pid, "shell", shell, "cols", cols, "rows", rows)
}

// pump reads the pty until EOF, then reaps the child and emits EXIT.
func (tm *termManager) pump(sid string, lane *termSession) {
	buf := make([]byte, 32*1024)
	var readErr error
	for {
		n, err := lane.ptmx.Read(buf)
		readErr = err
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			tm.emit(&vespercv1.PrivilegedFrame{
				SessionId: sid, Kind: vespercv1.FrameKind_FRAME_KIND_STDOUT,
				Data: chunk, Ts: time.Now().Unix(),
			})
		}
		if err != nil {
			break
		}
	}
	code := int64(0)
	if waitErr := lane.cmd.Wait(); waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			code = int64(ee.ExitCode())
		} else {
			code = -1
		}
	}
	tm.emit(&vespercv1.PrivilegedFrame{
		SessionId: sid, Kind: vespercv1.FrameKind_FRAME_KIND_EXIT,
		Data: encodeExit(code), Ts: time.Now().Unix(),
	})
	tm.cleanup(sid, lane)
	slog.Info("terminal lane exit", "session", sid, "code", code, "read_err", fmt.Sprint(readErr))
}

func (tm *termManager) resize(sid string, data []byte) {
	var cols, rows int
	if _, err := fmt.Sscanf(string(data), "%d,%d", &cols, &rows); err != nil || cols <= 0 || rows <= 0 {
		return
	}
	tm.mu.Lock()
	lane := tm.lanes[sid]
	tm.mu.Unlock()
	if lane == nil {
		return
	}
	_ = pty.Setsize(lane.ptmx, &pty.Winsize{
		Rows: uint16(rows), // #nosec G115 — validated above
		Cols: uint16(cols),
	})
}

// closeLane is the explicit CLOSE path: SIGHUP, 10s grace, SIGKILL.
func (tm *termManager) closeLane(sid, reason string) {
	tm.mu.Lock()
	lane := tm.lanes[sid]
	tm.mu.Unlock()
	if lane == nil {
		return
	}
	_ = lane.cmd.Process.Signal(syscall.SIGHUP)
	tm.s.auditAppend(&vespercv1.RootdAuditRecord{
		Op: "lane.close", PeerUid: "lane", SessionId: sid,
		ParamsRedacted: `{"reason":"` + reason + `"}`, Result: "intent", Kind: "lane",
	})
	go func() {
		select {
		case <-time.After(10 * time.Second):
			tm.mu.Lock()
			still := tm.lanes[sid]
			tm.mu.Unlock()
			if still != nil && still.cmd.Process != nil {
				slog.Warn("terminal lane: SIGHUP grace expired", "session", sid)
				_ = still.cmd.Process.Signal(syscall.SIGKILL)
			}
		}
		// The pump's EXIT frame + cleanup finishes the lane either way.
	}()
}

func (tm *termManager) cleanup(sid string, lane *termSession) {
	tm.mu.Lock()
	delete(tm.lanes, sid)
	tm.mu.Unlock()
	_ = lane.ptmx.Close()
	_ = os.Remove(filepath.Join(termSessionPIDDir, sid+".pid"))
}

func (tm *termManager) emit(f *vespercv1.PrivilegedFrame) {
	select {
	case tm.fan <- f:
	default:
		// Fan saturated (256 frames): drop rather than block the pump —
		// the writer is either dead or the agent is slow; pty output is
		// lossy-tolerant at this depth (scrollback, not a journal).
		slog.Warn("terminal fan full, frame dropped", "session", f.GetSessionId(), "kind", f.GetKind())
	}
}

// ---- pid files + orphan sweep -------------------------------------------------------

func (tm *termManager) writePID(sid string, pid int) {
	_ = os.MkdirAll(termSessionPIDDir, 0o755)
	_ = os.WriteFile(filepath.Join(termSessionPIDDir, sid+".pid"), []byte(strconv.Itoa(pid)), 0o644)
}

// sweepOrphans kills shells left behind by a rootd crash: pid files whose
// process is still alive and whose cmdline is one of the whitelisted shells
// (or whose parent is us). Machine reboots self-clean /run; this covers the
// process-crash case.
func (tm *termManager) sweepOrphans() {
	entries, err := fs.ReadDir(os.DirFS(termSessionPIDDir), ".")
	if err != nil {
		return // no dir yet — first boot
	}
	self := os.Getpid()
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".pid") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(termSessionPIDDir, e.Name()))
		if err != nil {
			continue
		}
		var pid int
		if _, err := fmt.Sscanf(strings.TrimSpace(string(raw)), "%d", &pid); err != nil || pid <= 1 {
			_ = os.Remove(filepath.Join(termSessionPIDDir, e.Name()))
			continue
		}
		stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
		if err != nil {
			_ = os.Remove(filepath.Join(termSessionPIDDir, e.Name()))
			continue // already gone
		}
		// /proc/<pid>/stat: "pid (comm) state ppid ..." — comm may contain
		// spaces/parens, so the ppid is whatever follows the last ") ".
		rest := string(stat)
		ppid := 0
		if idx := strings.LastIndex(rest, ") "); idx >= 0 {
			fields := strings.Fields(rest[idx+2:])
			if len(fields) >= 2 {
				fmt.Sscanf(fields[1], "%d", &ppid) // #nosec G110 — best effort
			}
		}
		cmdline, _ := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
		isShell := false
		for sh := range termShellWhitelist {
			if strings.HasPrefix(string(cmdline), sh) {
				isShell = true
				break
			}
		}
		if !isShell && ppid != self {
			_ = os.Remove(filepath.Join(termSessionPIDDir, e.Name()))
			continue // not ours — leave it alone
		}
		slog.Warn("terminal sweep: killing orphan shell", "pid", pid, "file", e.Name())
		proc, perr := os.FindProcess(pid)
		if perr == nil {
			_ = proc.Signal(syscall.SIGHUP)
		}
		time.Sleep(200 * time.Millisecond)
		if perr == nil {
			_ = proc.Signal(syscall.SIGKILL)
		}
		_ = os.Remove(filepath.Join(termSessionPIDDir, e.Name()))
	}
}
