package dockerops

// Final-review item 3: the start/stop 304/409/404 semantics tested against
// a REAL docker client pointed at an httptest daemon stub. The client wire
// path (status codes, error bodies, re-inspect round trips) is exercised
// end to end — this is the layer the fakeBackend tests could not reach.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/docker/docker/client"
)

// stubDaemon routes the client calls the action methods make.
type stubDaemon struct {
	mux *http.ServeMux
	// inspectState is what GET /containers/<id>/json reports; when
	// flipAfter >= 1 and the inspect call count exceeds it, secondState
	// takes over (the 304-re-inspect scenario: running at pre-check,
	// exited at confirmation).
	inspectState  string
	secondState   string
	flipAfter     int
	startStatus   int // status for POST /containers/<id>/start
	stopStatus    int // status for POST /containers/<id>/stop
	inspectCalls  atomic.Int64
	startCalls    atomic.Int64
	stopCalls     atomic.Int64
	restartCalls  atomic.Int64
	lastStopQuery string
}

func newStubDaemon(t *testing.T, inspectState string) (*stubDaemon, *SDKBackend) {
	t.Helper()
	d := &stubDaemon{mux: new(http.ServeMux), inspectState: inspectState}
	d.mux.HandleFunc("/v1.51/containers/", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.HasSuffix(path, "/json"):
			n := d.inspectCalls.Add(1)
			state := d.inspectState
			if d.flipAfter > 0 && int(n) > d.flipAfter && d.secondState != "" {
				state = d.secondState
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"Id":"cid64","Name":"/web","State":{"Status":"` + state + `","Running":` + boolJSON(state == "running") + `}}`))
		case strings.HasSuffix(path, "/start"):
			d.startCalls.Add(1)
			writeStatus(w, d.startStatus)
		case strings.HasSuffix(path, "/stop"):
			d.stopCalls.Add(1)
			d.lastStopQuery = r.URL.RawQuery
			writeStatus(w, d.stopStatus)
		case strings.HasSuffix(path, "/restart"):
			d.restartCalls.Add(1)
			writeStatus(w, d.startStatus)
		default:
			writeStatus(w, 404)
		}
	})
	srv := httptest.NewServer(d.mux)
	t.Cleanup(srv.Close)
	cli, err := client.NewClientWithOpts(
		client.WithHost(srv.URL), client.WithVersion("1.51"),
	)
	if err != nil {
		t.Fatal(err)
	}
	return d, &SDKBackend{cli: cli}
}

func boolJSON(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func writeStatus(w http.ResponseWriter, status int) {
	if status == 0 {
		status = http.StatusOK
	}
	if status >= 400 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(`{"message":"daemon said no"}`))
		return
	}
	w.WriteHeader(status)
}

// TestSDKBackend_Start_ConflictNotAlready: a 409 on start (the racing
// "already started" case) must NOT be absorbed into already — the review
// rule: 409 defaults to docker_conflict; only the pre-check produces
// already=true.
func TestSDKBackend_Start_ConflictNotAlready(t *testing.T) {
	// Pre-check sees exited (start proceeds); the daemon answers 409.
	d, b := newStubDaemon(t, "exited")
	d.startStatus = http.StatusConflict
	state, already, err := b.Start(context.Background(), "web")
	if err == nil {
		t.Fatal("409 on start must surface, not already")
	}
	if ErrorCode(err) != CodeConflict {
		t.Errorf("code = %q, want docker_conflict", ErrorCode(err))
	}
	if already || state != "" {
		t.Errorf("already=%v state=%q", already, state)
	}
	if !strings.Contains(err.Error(), "daemon said no") {
		t.Errorf("diagnostic lost: %v", err)
	}
}

// TestSDKBackend_Start_PreCheckAlready: container already running →
// pre-check hits, start never reaches the daemon.
func TestSDKBackend_Start_PreCheckAlready(t *testing.T) {
	d, b := newStubDaemon(t, "running")
	state, already, err := b.Start(context.Background(), "web")
	if err != nil || !already || state != "running" {
		t.Fatalf("state=%q already=%v err=%v", state, already, err)
	}
	if d.startCalls.Load() != 0 {
		t.Error("pre-check hit but start still called the daemon")
	}
}

// TestSDKBackend_Stop_304SwallowedConfirmed: the docker client swallows 304
// into success (checkResponseErr: status < 400 → nil), so a swallowed 304
// lands on the success path. The returned state comes from the post-call
// re-inspect (inspect calls ≥ 2: pre-check + post), and the timeout param
// rode through.
func TestSDKBackend_Stop_304SwallowedConfirmed(t *testing.T) {
	d, b := newStubDaemon(t, "running")
	d.secondState = "exited"
	d.flipAfter = 1
	d.stopStatus = http.StatusNotModified
	state, _, err := b.Stop(context.Background(), "web", 10)
	if err != nil {
		t.Fatalf("swallowed 304 is a success path: %v", err)
	}
	if state != "exited" {
		t.Errorf("state = %q, want exited (post-call re-inspect)", state)
	}
	if d.inspectCalls.Load() < 2 {
		t.Errorf("post-call re-inspect missing, inspect calls = %d", d.inspectCalls.Load())
	}
	if !strings.Contains(d.lastStopQuery, "t=10") {
		t.Errorf("timeout param lost: %q", d.lastStopQuery)
	}
}

// TestSDKBackend_Stop_409ConfirmedAlready: 409 already-stopped surfaces as
// a typed conflict → the confirm gate re-inspects → the daemon confirms
// exited → already=true. The 409 claim alone was never proof.
func TestSDKBackend_Stop_409ConfirmedAlready(t *testing.T) {
	d, b := newStubDaemon(t, "running")
	d.secondState = "exited"
	d.flipAfter = 1
	d.stopStatus = http.StatusConflict
	state, already, err := b.Stop(context.Background(), "web", 10)
	if err != nil || !already {
		t.Fatalf("state=%q already=%v err=%v", state, already, err)
	}
	if state != "exited" {
		t.Errorf("state = %q, want exited", state)
	}
	if d.inspectCalls.Load() < 2 {
		t.Errorf("409 must trigger the confirming re-inspect, calls = %d", d.inspectCalls.Load())
	}
}

// TestSDKBackend_Stop_409UnconfirmedConflicts: 409 but the re-inspect says
// the container is STILL RUNNING → not already; the typed conflict with its
// diagnostic survives (unknown conflict stays diagnosable).
func TestSDKBackend_Stop_409UnconfirmedConflicts(t *testing.T) {
	d, b := newStubDaemon(t, "running")
	d.stopStatus = http.StatusConflict
	state, already, err := b.Stop(context.Background(), "web", 10)
	if err == nil {
		t.Fatal("unconfirmed 409 must surface as conflict")
	}
	if ErrorCode(err) != CodeConflict {
		t.Errorf("code = %q, want docker_conflict", ErrorCode(err))
	}
	if already || state != "" {
		t.Errorf("already=%v state=%q", already, state)
	}
	if !strings.Contains(err.Error(), "daemon said no") {
		t.Errorf("diagnostic lost: %v", err)
	}
}

// TestSDKBackend_Stop_409Conflict: 409 on stop → docker_conflict (no
// absorption — only 304-with-confirmation is already).
func TestSDKBackend_Stop_409Conflict(t *testing.T) {
	d, b := newStubDaemon(t, "running")
	d.stopStatus = http.StatusConflict
	_, _, err := b.Stop(context.Background(), "web", 10)
	if ErrorCode(err) != CodeConflict {
		t.Errorf("code = %q, want docker_conflict", ErrorCode(err))
	}
}

// TestSDKBackend_Stop_404NotFound: 404 → container_not_found (checked
// before anything else).
func TestSDKBackend_Stop_404NotFound(t *testing.T) {
	d, b := newStubDaemon(t, "running")
	d.stopStatus = http.StatusNotFound
	_, _, err := b.Stop(context.Background(), "web", 10)
	if ErrorCode(err) != CodeNotFound {
		t.Errorf("code = %q, want container_not_found", ErrorCode(err))
	}
}

// TestSDKBackend_Restart_NeverAbsorbs: restart on a 409/304-style response
// surfaces the typed error even when the container is already in the target
// state (the pre-check is start/stop only).
func TestSDKBackend_Restart_NeverAbsorbs(t *testing.T) {
	d, b := newStubDaemon(t, "running")
	d.startStatus = http.StatusConflict // restart shares the stub's status
	_, err := b.Restart(context.Background(), "web", 10)
	if err == nil {
		t.Fatal("restart 409 must surface")
	}
	if ErrorCode(err) != CodeConflict {
		t.Errorf("code = %q, want docker_conflict", ErrorCode(err))
	}
	if d.restartCalls.Load() != 1 {
		t.Errorf("restart calls = %d", d.restartCalls.Load())
	}
}
