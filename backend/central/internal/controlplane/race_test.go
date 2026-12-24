package controlplane

import (
	"context"
	"io"
	"runtime"
	"sync"
	"testing"
	"time"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
)

// --- M2.1.2-A.1 final concurrency verification: Send-channel lifecycle ---
//
// These tests race Dispatch/Remove/Register against each other. Run with
// -race: a send-on-closed-channel race (Dispatch's `h.Send <- msg` against
// Remove's close, or the §4 replace close against a concurrent Remove) shows
// up as a race report or a panic.

// TestSendCloseRace: Dispatch sender vs Remove closer on the same handle.
func TestSendCloseRace(t *testing.T) {
	reg := NewRegistry()
	for i := 0; i < 500; i++ {
		h, _ := reg.Register("a", 64)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				reg.Dispatch("a", &vespercv1.CentralMessage{})
			}
		}()
		go func() {
			defer wg.Done()
			reg.Remove("a", h)
		}()
		wg.Wait()
		// Drain whatever made it into the buffer (non-blocking: Send is
		// never closed post-fix — range would block forever).
	drain:
		for {
			select {
			case _, ok := <-h.Send:
				if !ok {
					break drain // closed (pre-fix Remove semantics)
				}
			default:
				break drain
			}
		}
	}
}

// TestReconnectCloseRace: the reconnect window — the old stream's error path
// (Remove, which closes h.Send when still current) racing the new stream's
// Register + §4 replace-close on the same old handle. Pre-fix this is a
// potential double close (Remove close + §4 close); post-fix both closers
// are once-guarded kicks.
func TestReconnectCloseRace(t *testing.T) {
	reg := NewRegistry()
	for i := 0; i < 500; i++ {
		hA, _ := reg.Register("a", 64)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			reg.Remove("a", hA) // old stream error path
		}()
		go func() {
			defer wg.Done()
			reg.Register("a", 64) // new stream (kicks the replaced handle)
		}()
		wg.Wait()
	}
}

// TestRecvSendUnblock is the deterministic recv-goroutine lifecycle check:
// the recv goroutine pushes into a size-1 msgCh; the handler stops consuming
// (kick path) while a message parks in the buffer; the next (error) send
// would block forever without the streamDone escape. Pre-fix pattern: the
// goroutine leaks. Post-fix: streamDone releases it.
func TestRecvSendUnblock(t *testing.T) {
	base := runtime.NumGoroutine()
	for iter := 0; iter < 50; iter++ {
		msgCh := make(chan struct{ e error }, 1)
		done := make(chan struct{})
		go func() {
			for i := 0; i < 2; i++ {
				select {
				case msgCh <- struct{ e error }{}:
				case <-done:
					return
				}
			}
			// Error send with the buffer full: blocks without streamDone.
			select {
			case msgCh <- struct{ e error }{e: io.EOF}:
			case <-done:
				return
			}
		}()
		<-msgCh // handler consumes one message, then stops (kick)
		close(done)
	}
	// Settle: leaked goroutines stay blocked on the channel send forever.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		time.Sleep(50 * time.Millisecond)
		if runtime.NumGoroutine() <= base+2 {
			return
		}
	}
	t.Fatalf("recv goroutine leak: baseline %d, now %d", base, runtime.NumGoroutine())
}

// TestKickFlowNoGoroutineLeak runs the real Stream handler through a kick
// during active message flow and checks the goroutine count settles (the
// recv goroutine must exit via streamDone, not block on a full msgCh).
func TestKickFlowNoGoroutineLeak(t *testing.T) {
	d := newStreamDB(t)
	seedAgent(t, d, "agent-leak", "cert-leak", "issued")
	s := New(d, NewRegistry())
	s.PeerAgentID = func(ctx context.Context) (string, error) { return "agent-leak", nil }

	runtime.GC()
	time.Sleep(100 * time.Millisecond)
	base := runtime.NumGoroutine()

	for iter := 0; iter < 30; iter++ {
		m := newMockStreamServer()
		m.recvAgentID = "agent-leak"
		done := make(chan error, 1)
		go func() { done <- s.Stream(m) }()
		m.recv <- helloMsg("agent-leak") // Hello -> accepted
		<-m.sent                         // HelloAck
		s.reg.Kick("agent-leak")         // kick during flow
		m.recv <- &vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_Heartbeat{
			Heartbeat: &vespercv1.Heartbeat{},
		}} // message parks / races the kick
		close(m.recv) // wire closes -> recv error path
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("stream error: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("iter %d: stream did not terminate", iter)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		time.Sleep(50 * time.Millisecond)
		now := runtime.NumGoroutine()
		if now <= base+3 {
			return
		}
		_ = now
	}
	t.Fatalf("goroutine leak after kick flow: baseline %d, now %d", base, runtime.NumGoroutine())
}
