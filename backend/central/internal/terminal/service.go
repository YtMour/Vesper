// Package terminal is the independent terminal session model (M2.11,
// PHASE2_TERMINAL_DESIGN + ADR-0005): lease → WS → central bridge → agent
// lanes → rootd pty. The terminal never enters the task state machine — no
// idempotency key, no retry, no rollback, no task wrapper.
//
// Pieces:
//
//   - leases: POST issues a 256-bit token (sha256 at rest, plaintext once);
//     the WS handshake consumes it atomically (UPDATE ... WHERE consumed_at
//     IS NULL AND expires_at > now()) so two racing sockets can't share one.
//   - bridge: one Live per session — browser WS ↔ gRPC TerminalControl /
//     TerminalFrames. Browser side speaks JSON (input/resize/close down;
//     open/stdout/stderr/exit/closed/denied up); the agent side speaks proto.
//   - five-way close (T.6): user (WS gone), idle/max_age (harvester),
//     shell_exit (status reflux), admin_killed (kill API), agent_offline
//     (registry probe). Every path lands in closeLive → one audit row.
//   - harvester: 15s tick — idle 15min / absolute 4h / agent offline +
//     24h lease-row cleanup.
//
// Known P2 gap: a CENTRAL restart drops the live map while rootd lanes keep
// running (the agent's lane stream outlives the control stream). The DB sweep
// marks them closed; the shells die when they exit or rootd next starts (the
// startup sweep reaps pid files). Documented, not hidden.
package terminal

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/central/internal/authsvc"
	"github.com/vesper/vesper/backend/central/internal/controlplane"
	"github.com/vesper/vesper/backend/central/internal/db"
)

// Tunables (T.3/T.6/T.8 — P2 constants; config knobs later).
const (
	leaseTTL       = 60 * time.Second
	idleTimeout    = 15 * time.Minute
	maxAge         = 4 * time.Hour
	maxPerUser     = 5
	maxPerServer   = 20
	inputFrameMax  = 16 * 1024
	outQueue       = 256
	wsReadMax      = 64 * 1024
	defaultShell   = "/bin/bash"
	defaultRunAs   = "root"
	defaultCols    = 80
	defaultRows    = 24
	closeGraceSend = 2 * time.Second // ws.CloseNotice after the last frame
)

// Service holds leases, live bridges and the harvester.
type Service struct {
	db  *gorm.DB
	reg *controlplane.Registry

	mu     sync.Mutex
	live   map[string]*Live
	liveMu sync.Mutex // guards live map only
}

func New(d *gorm.DB, reg *controlplane.Registry) *Service {
	return &Service{db: d, reg: reg, live: make(map[string]*Live)}
}

// ---- Live bridge state ---------------------------------------------------------------

// Live is one bridged session (browser WS ↔ agent lanes).
type Live struct {
	SID      string
	AgentID  string
	ServerID string
	UserID   string
	UserName string
	ActorIP  string
	LeaseID  string
	CorrID   string
	Cols     int
	Rows     int

	OpenedAt  time.Time
	lastActNs atomic.Int64 // unix nanos — only client→pty input refreshes it
	bytesUp   atomic.Int64
	bytesDown atomic.Int64

	conn *websocket.Conn
	out  chan []byte
	// outMu guards the close: OnFrames (gRPC stream goroutine) can grab the
	// Live between closeLive's close(out) and its map delete — a push onto
	// the closed channel panics the whole central process (send on closed
	// channel, seen live on the VPS). closeOut/push serialize under it.
	outMu     sync.Mutex
	outClosed bool
	svc       *Service // back-pointer: finishShell writes DB+audit through it

	finished atomic.Bool // closeLive ran (idempotent)
	status   atomic.Value // string: pending|active|closing|closed
}

func (l *Live) touch()            { l.lastActNs.Store(time.Now().UnixNano()) }
func (l *Live) idleFor() time.Duration { return time.Since(time.Unix(0, l.lastActNs.Load())) }
func (l *Live) setState(s string) { l.status.Store(s) }
func (l *Live) getState() string {
	if v, ok := l.status.Load().(string); ok {
		return v
	}
	return "pending"
}

// push queues one JSON frame for the write pump (drops when saturated —
// scrollback-tolerant, same discipline as rootd's fan).
func (l *Live) push(f wsFrame) {
	b, err := json.Marshal(f)
	if err != nil {
		return
	}
	l.outMu.Lock()
	defer l.outMu.Unlock()
	if l.outClosed {
		return // lane already finished; the write pump is draining or gone
	}
	select {
	case l.out <- b:
	default:
		slog.Warn("terminal: ws out queue full, frame dropped", "session", l.SID, "type", f.Type)
	}
}

// closeOut closes the frame channel exactly once (idempotent under outMu).
func (l *Live) closeOut() {
	l.outMu.Lock()
	defer l.outMu.Unlock()
	if !l.outClosed {
		l.outClosed = true
		close(l.out)
	}
}

// wsFrame is the browser↔central wire shape (JSON; proto stays agent-side).
type wsFrame struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id,omitempty"`
	Data      string `json:"data,omitempty"` // base64
	Cols      int    `json:"cols,omitempty"`
	Rows      int    `json:"rows,omitempty"`
	Code      int64  `json:"code,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// ---- leases ---------------------------------------------------------------------------

type actorInfo struct {
	ID   string
	Name string
	IP   string
}

func actorOf(c *gin.Context) actorInfo {
	p := authsvc.PrincipalFrom(c)
	if p == nil {
		return actorInfo{}
	}
	return actorInfo{ID: p.UserID, Name: p.DisplayName, IP: p.IP}
}

// IssueLease signs a terminal lease (T.3): caps first, then the token.
// The plaintext token leaves in the response exactly once; the row keeps
// sha256(token).
func (s *Service) IssueLease(c *gin.Context, serverID string) (leaseID, token string, expiresAt time.Time, err error) {
	var act db.Server
	if err := s.db.First(&act, "id = ?", serverID).Error; err != nil {
		return "", "", time.Time{}, err
	}
	actor := actorOf(c)

	var userLive, serverLive int64
	s.db.Model(&db.TerminalSession{}).
		Where("user_id = ? AND status IN ?", actor.ID, []string{"pending", "active"}).Count(&userLive)
	s.db.Model(&db.TerminalSession{}).
		Where("server_id = ? AND status IN ?", serverID, []string{"pending", "active"}).Count(&serverLive)
	if userLive >= maxPerUser || serverLive >= maxPerServer {
		s.audit(actor, "terminal.session.denied", serverID, map[string]any{"deny_reason": "rate_limited"}, "denied", "")
		return "", "", time.Time{}, errRateLimited{int(userLive), int(serverLive)}
	}

	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", "", time.Time{}, err
	}
	token = hex.EncodeToString(raw[:])
	lease := db.TerminalLease{
		ID:            newUUID(),
		ServerID:      serverID,
		UserID:        actor.ID,
		TokenHash:     sha256hex(token),
		TTL:           int(leaseTTL.Seconds()),
		ExpiresAt:     time.Now().Add(leaseTTL),
		CorrelationID: newUUID(),
		CreatedAt:     time.Now(),
	}
	if err := s.db.Create(&lease).Error; err != nil {
		return "", "", time.Time{}, err
	}
	expiresAt = time.Now().Add(leaseTTL)
	s.audit(actor, "terminal.lease.issued", serverID, map[string]any{
		"lease_id": lease.ID, "ttl": lease.TTL,
	}, "success", lease.CorrelationID)
	return lease.ID, token, expiresAt, nil
}

type errRateLimited struct{ user, server int }

func (e errRateLimited) Error() string {
	return "terminal: rate limited (user " + itoa(e.user) + "/5, server " + itoa(e.server) + "/20)"
}

// consumeLease is the atomic single-use consumption (T.2 SQL).
func (s *Service) consumeLease(token, sessionID string) (*db.TerminalLease, string) {
	var lease db.TerminalLease
	if err := s.db.Where("token_hash = ?", sha256hex(token)).First(&lease).Error; err != nil {
		return nil, "lease_replayed" // unknown hash — forged or garbage
	}
	res := s.db.Model(&db.TerminalLease{}).
		Where("id = ? AND consumed_at IS NULL AND expires_at > ?", lease.ID, time.Now()).
		Updates(map[string]any{"consumed_at": time.Now(), "consumed_by_session_id": sessionID})
	if res.RowsAffected == 1 {
		return &lease, ""
	}
	var fresh db.TerminalLease
	s.db.First(&fresh, "id = ?", lease.ID)
	if fresh.ConsumedAt != nil {
		return nil, "lease_consumed"
	}
	return nil, "lease_expired"
}

// ---- WS handler -------------------------------------------------------------------------

// ServeWS runs the browser side: accept (origin-checked by default) → lease
// consumption → session row → TerminalOpen down → read loop → close.
func (s *Service) ServeWS(c *gin.Context, serverID string) {
	token := c.Query("lease")
	actor := actorOf(c)

	conn, err := websocket.Accept(c.Writer, c.Request, &websocket.AcceptOptions{})
	if err != nil {
		slog.Warn("terminal ws: accept", "error", err)
		return
	}
	conn.SetReadLimit(wsReadMax)
	ctx := c.Request.Context()

	sid := newUUID()
	lease, deny := s.consumeLease(token, sid)
	if deny != "" {
		s.denySession(serverID, actor, lease, sid, deny)
		_ = conn.Write(ctx, websocket.MessageText, mustJSON(wsFrame{Type: "denied", Reason: deny}))
		_ = conn.Close(websocket.StatusNormalClosure, "denied")
		return
	}

	var agent db.Agent
	if err := s.db.Where("server_id = ? AND status = ?", serverID, "connected").First(&agent).Error; err != nil {
		s.denySession(serverID, actor, lease, sid, "agent_offline")
		_ = conn.Write(ctx, websocket.MessageText, mustJSON(wsFrame{Type: "denied", Reason: "agent_offline"}))
		_ = conn.Close(websocket.StatusNormalClosure, "agent offline")
		return
	}

	now := time.Now()
	sess := db.TerminalSession{
		ID:             sid,
		ServerID:       serverID,
		UserID:         actor.ID,
		LeaseID:        lease.ID,
		Status:         "pending",
		RunAs:          defaultRunAs,
		OpenedAt:       now,
		LastActivityAt: now,
		ExpiresAt:      now.Add(maxAge),
		Cols:           defaultCols,
		Rows:           defaultRows,
		CorrelationID:  lease.CorrelationID,
	}
	if err := s.db.Create(&sess).Error; err != nil {
		slog.Error("terminal ws: session row", "error", err)
		_ = conn.Close(websocket.StatusInternalError, "session row")
		return
	}

	l := &Live{
		SID: sid, AgentID: agent.ID, ServerID: serverID,
		UserID: actor.ID, UserName: actor.Name, ActorIP: actor.IP,
		LeaseID: lease.ID, CorrID: lease.CorrelationID,
		Cols: defaultCols, Rows: defaultRows,
		OpenedAt: now, conn: conn, out: make(chan []byte, outQueue), svc: s,
	}
	l.touch()
	l.setState("pending")

	s.liveMu.Lock()
	s.live[sid] = l
	s.liveMu.Unlock()
	go l.writePump()

	// Open the lane.
	l.push(wsFrame{Type: "open", SessionID: sid, Cols: defaultCols, Rows: defaultRows})
	s.dispatchTerminal(agent.ID, &vespercv1.TerminalControl{
			Action: &vespercv1.TerminalControl_Open{
				Open: &vespercv1.TerminalOpenSpec{
					SessionId: sid, Cols: defaultCols, Rows: defaultRows,
					Shell: defaultShell, RunAs: defaultRunAs,
				},
			},
		})

	// Read loop: input / resize / close.
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			slog.Info("terminal ws: read loop end", "session", sid, "error", err.Error())
			break
		}
		if len(data) > wsReadMax {
			continue // oversized control frame — ignore, not fatal
		}
		var f wsFrame
		if err := json.Unmarshal(data, &f); err != nil {
			continue
		}
		switch f.Type {
		case "input":
			raw, err := base64.StdEncoding.DecodeString(f.Data)
			if err != nil || len(raw) == 0 {
				continue
			}
			l.touch()
			l.bytesUp.Add(int64(len(raw)))
			s.db.Model(&db.TerminalSession{}).Where("id = ?", sid).Update("last_activity_at", time.Now())
			for len(raw) > 0 {
				chunk := raw
				if len(chunk) > inputFrameMax {
					chunk = chunk[:inputFrameMax]
				}
				raw = raw[len(chunk):]
				s.dispatchTerminal(agent.ID, &vespercv1.TerminalControl{
						Action: &vespercv1.TerminalControl_Input{
							Input: &vespercv1.TerminalInput{SessionId: sid, Data: chunk},
						},
					})
			}
		case "resize":
			if f.Cols <= 0 || f.Rows <= 0 {
				continue
			}
			l.Cols, l.Rows = f.Cols, f.Rows
			s.db.Model(&db.TerminalSession{}).Where("id = ?", sid).
				Updates(map[string]any{"cols": f.Cols, "rows": f.Rows})
			s.dispatchTerminal(agent.ID, &vespercv1.TerminalControl{
					Action: &vespercv1.TerminalControl_Resize{
						Resize: &vespercv1.TerminalResizeSpec{SessionId: sid, Cols: int32(f.Cols), Rows: int32(f.Rows)},
					},
				})
		case "close":
			goto done
		}
	}
done:
	s.closeLive(l, "user", "user:"+actor.ID)
}

// writePump drains l.out into the socket, then hangs up. The hangup is
// GRACEFUL: CloseNow on a drained channel RSTs the connection and the
// kernel throws the send buffer away — the client sees EOF with the last
// frames (and the exit frame) missing. Close() does the close handshake;
// CloseNow is the 2s-fallback for a peer that stopped answering.
func (l *Live) writePump() {
	nwrites := 0
	for b := range l.out {
		wctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := l.conn.Write(wctx, websocket.MessageText, b)
		cancel()
		nwrites++
		if err != nil {
			slog.Error("terminal ws: write failed", "session", l.SID, "bytes", len(b), "error", err.Error())
			break
		}
	}
	slog.Info("terminal ws: pump done", "session", l.SID, "writes", nwrites)
	if err := l.conn.Close(websocket.StatusNormalClosure, "done"); err != nil {
		_ = l.conn.CloseNow()
	}
}

// ---- agent reflux ------------------------------------------------------------------------

// OnFrames routes rootd output frames (controlplane.handleMessage → here).
func (s *Service) OnFrames(agentID string, frames *vespercv1.TerminalFrames) {
	s.liveMu.Lock()
	l := s.live[frames.GetSessionId()]
	s.liveMu.Unlock()
	if l == nil {
		return // lane finished ahead of the reflux — closeLive already wrote it off
	}
	for _, f := range frames.GetFrames() {
		switch f.GetKind() {
		case vespercv1.FrameKind_FRAME_KIND_STDOUT, vespercv1.FrameKind_FRAME_KIND_STDERR:
			kind := "stdout"
			if f.GetKind() == vespercv1.FrameKind_FRAME_KIND_STDERR {
				kind = "stderr"
			}
			l.bytesDown.Add(int64(len(f.GetData())))
			l.push(wsFrame{Type: kind, Data: base64.StdEncoding.EncodeToString(f.GetData())})
		case vespercv1.FrameKind_FRAME_KIND_EXIT:
			code := decodeExit(f.GetData())
			l.push(wsFrame{Type: "exit", Code: code})
			l.shellExited(code, false)
			return
		}
	}
}

// OnStatus handles the state reflux (PENDING→ACTIVE→CLOSED).
func (s *Service) OnStatus(agentID string, st *vespercv1.TerminalStatus) {
	s.liveMu.Lock()
	l := s.live[st.GetSessionId()]
	s.liveMu.Unlock()
	if l == nil {
		return
	}
	switch st.GetState() {
	case vespercv1.TerminalStatus_STATE_ACTIVE:
		l.setState("active")
		s.db.Model(&db.TerminalSession{}).Where("id = ?", l.SID).Update("status", "active")
		s.audit(actorInfo{ID: l.UserID, Name: l.UserName, IP: l.ActorIP}, "terminal.session.opened", l.ServerID, map[string]any{
			"session_id": l.SID, "cols": l.Cols, "rows": l.Rows, "run_as": defaultRunAs, "shell": defaultShell,
		}, "success", l.CorrID)
		slog.Info("terminal: session active", "session", l.SID, "user", l.UserName)
	case vespercv1.TerminalStatus_STATE_CLOSED:
		l.shellExited(st.GetExitCode(), st.GetHelperRestarted())
	}
}

// shellExited: the lane died (shell exit or lane-stream down). DB + audit +
// the browser's closed badge; the WS stays up until the client closes it.
func (l *Live) shellExited(code int64, helperRestarted bool) {
	if !l.finished.CompareAndSwap(false, true) {
		return
	}
	l.finishShell("shell_exit", code, helperRestarted)
}

// finishShell writes the closure: DB row + audit + out-channel close (the
// write pump drains, then hangs up the socket).

// ---- five-way close ----------------------------------------------------------------------

func (s *Service) closeLive(l *Live, reason string, closedBy string) {
	if !l.finished.CompareAndSwap(false, true) {
		return
	}
	l.setState("closing")
	s.dispatchTerminal(l.AgentID, &vespercv1.TerminalControl{
			Action: &vespercv1.TerminalControl_Close{
				Close: &vespercv1.TerminalCloseSpec{SessionId: l.SID, CloseReason: reason},
			},
		})
	l.push(wsFrame{Type: "closed", Reason: reason})
	l.closeOut() // pump drains the closed frame, then hangs up gracefully
	s.db.Model(&db.TerminalSession{}).Where("id = ?", l.SID).Updates(map[string]any{
		"status": "closed", "close_reason": reason, "closed_by": closedBy,
		"bytes_up": l.bytesUp.Load(), "bytes_down": l.bytesDown.Load(),
	})
	target := map[string]any{
		"session_id": l.SID, "close_reason": reason, "duration_ms": time.Since(l.OpenedAt).Milliseconds(),
		"bytes_up": l.bytesUp.Load(), "bytes_down": l.bytesDown.Load(),
	}
	if closedBy != "" {
		target["closed_by"] = closedBy
	}
	s.audit(actorInfo{ID: l.UserID, Name: l.UserName, IP: l.ActorIP}, "terminal.session.closed", l.ServerID, target, "success", l.CorrID)
	s.liveMu.Lock()
	delete(s.live, l.SID)
	s.liveMu.Unlock()
	slog.Info("terminal: session closed", "session", l.SID, "reason", reason, "by", closedBy)
}

// KillSession is the admin path (④).
func (s *Service) KillSession(sid, operator string) bool {
	s.liveMu.Lock()
	l := s.live[sid]
	s.liveMu.Unlock()
	if l != nil {
		s.closeLive(l, "admin_killed", "user:"+operator)
		return true
	}
	// Not live here (central restarted, or lane never opened): mark the row.
	var row db.TerminalSession
	if err := s.db.First(&row, "id = ?", sid).Error; err != nil {
		return false
	}
	if row.Status != "pending" && row.Status != "active" {
		return false
	}
	s.db.Model(&row).Updates(map[string]any{"status": "closed", "close_reason": "admin_killed", "closed_by": "user:" + operator})
	s.audit(actorInfo{ID: operator, Name: operator}, "terminal.session.killed", row.ServerID, map[string]any{
		"session_id": sid, "operator": operator,
	}, "success", row.CorrelationID)
	return true
}

// finishShell needs the service for DB+audit — Live carries a back-pointer
// set at registration.
func (l *Live) finishShell(reason string, code int64, helperRestarted bool) {
	l.setState("closed")
	l.svc.db.Model(&db.TerminalSession{}).Where("id = ?", l.SID).Updates(map[string]any{
		"status": "closed", "close_reason": reason,
		"bytes_up": l.bytesUp.Load(), "bytes_down": l.bytesDown.Load(),
	})
	target := map[string]any{
		"session_id": l.SID, "close_reason": reason, "exit_code": code,
		"duration_ms": time.Since(l.OpenedAt).Milliseconds(),
		"bytes_up":    l.bytesUp.Load(), "bytes_down": l.bytesDown.Load(),
	}
	if helperRestarted {
		target["helper_restarted"] = true
	}
	l.svc.audit(actorInfo{ID: l.UserID, Name: l.UserName, IP: l.ActorIP}, "terminal.session.closed", l.ServerID, target, "success", l.CorrID)
	l.svc.liveMu.Lock()
	delete(l.svc.live, l.SID)
	l.svc.liveMu.Unlock()
	l.closeOut() // write pump drains, then hangs up gracefully
	slog.Info("terminal: lane exited", "session", l.SID, "code", code, "helper_restarted", helperRestarted)
}

// ---- harvester ----------------------------------------------------------------------------

// StartSweeper runs the 15s harvest tick until ctx cancellation.
func (s *Service) StartSweeper(ctx context.Context) {
	go func() {
		tick := time.NewTicker(15 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				s.sweep()
			}
		}
	}()
}

func (s *Service) sweep() {
	now := time.Now()
	s.liveMu.Lock()
	live := make([]*Live, 0, len(s.live))
	for _, l := range s.live {
		live = append(live, l)
	}
	s.liveMu.Unlock()

	for _, l := range live {
		switch {
		case l.idleFor() > idleTimeout:
			s.closeLive(l, "idle", "")
		case now.After(l.OpenedAt.Add(maxAge)):
			s.closeLive(l, "max_age", "")
		case !s.reg.Has(l.AgentID):
			s.closeLive(l, "agent_offline", "")
		}
	}

	// DB sweep: rows stuck pending/active/closing (central restarted and lost
	// the bridge). Mark closed; the pty dies with the shell or the next rootd
	// start (startup sweep) — documented P2 gap.
	var stuck []db.TerminalSession
	s.db.Where("status IN ? AND (expires_at < ? OR last_activity_at < ?)",
		[]string{"pending", "active", "closing"}, now, now.Add(-idleTimeout)).
		Limit(100).Find(&stuck)
	for _, row := range stuck {
		s.db.Model(&db.TerminalSession{}).Where("id = ?", row.ID).Updates(map[string]any{
			"status": "closed", "close_reason": "max_age",
		})
		s.audit(actorInfo{ID: row.UserID}, "terminal.session.closed", row.ServerID, map[string]any{
			"session_id": row.ID, "close_reason": "max_age", "swept": "db",
		}, "success", row.CorrelationID)
	}

	// Lease-row cleanup: 24h-old leases are dead weight.
	s.db.Where("created_at < ?", now.Add(-24*time.Hour)).Delete(&db.TerminalLease{})
}

// ListSessions returns recent sessions for a server (newest first).
func (s *Service) ListSessions(serverID string, limit int) ([]db.TerminalSession, error) {
	var rows []db.TerminalSession
	err := s.db.Where("server_id = ?", serverID).Order("opened_at DESC").Limit(limit).Find(&rows).Error
	return rows, err
}

// ---- helpers --------------------------------------------------------------------------------

func (s *Service) dispatchTerminal(agentID string, tc *vespercv1.TerminalControl) {
	if err := s.reg.Dispatch(agentID, &vespercv1.CentralMessage{
		Payload: &vespercv1.CentralMessage_Terminal{Terminal: tc},
	}); err != nil {
		slog.Warn("terminal: dispatch", "agent", agentID, "error", err)
	}
}

func (s *Service) denySession(serverID string, actor actorInfo, lease *db.TerminalLease, sid, reason string) {
	row := db.TerminalSession{
		ID: sid, ServerID: serverID, UserID: actor.ID, Status: "denied",
		RunAs: defaultRunAs, OpenedAt: time.Now(), LastActivityAt: time.Now(),
		ExpiresAt: time.Now().Add(maxAge), DenyReason: reason,
	}
	if lease != nil {
		row.LeaseID = lease.ID
		row.CorrelationID = lease.CorrelationID
	}
	s.db.Create(&row)
	s.audit(actor, "terminal.session.denied", serverID, map[string]any{
		"session_id": sid, "deny_reason": reason,
	}, "denied", row.CorrelationID)
	slog.Warn("terminal: session denied", "session", sid, "reason", reason, "user", actor.Name)
}

func (s *Service) audit(actor actorInfo, action, serverID string, target map[string]any, result, corrID string) {
	tj, _ := json.Marshal(target)
	sid := serverID
	s.db.Create(&db.AuditLog{
		ID:            newUUID(),
		TS:            time.Now(),
		ActorType:     "user",
		ActorID:       actor.ID,
		ActorName:     actor.Name,
		ActorIP:       actor.IP,
		Source:        "terminal",
		ServerID:      &sid,
		Action:        action,
		Target:        tj,
		Result:        result,
		CorrelationID: corrID,
	})
}

func sha256hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func mustJSON(f wsFrame) []byte {
	b, _ := json.Marshal(f)
	return b
}

func decodeExit(data []byte) int64 {
	if len(data) < 8 {
		return -1
	}
	var v int64
	for _, b := range data[:8] {
		v = v<<8 | int64(b)
	}
	return v
}

func newUUID() string {
	u, err := uuid.NewV7()
	if err != nil {
		return "uuid-" + itoa(int(time.Now().UnixNano()%1e9))
	}
	return u.String()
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