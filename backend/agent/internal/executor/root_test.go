package executor

import (
	"context"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/journal"
	"github.com/vesper/vesper/backend/agent/internal/opregistry"
	"github.com/vesper/vesper/backend/agent/internal/ops"
	"github.com/vesper/vesper/backend/agent/internal/store"
)

// fakeRootd answers every Invoke with a canned result.
type fakeRootd struct {
	calls  int
	ok     bool
	errMsg string
}

func (f *fakeRootd) Invoke(ctx context.Context, op string, params, result proto.Message, idem, sessionID string) (*vespercv1.PrivilegedResponse, error) {
	f.calls++
	if f.ok {
		who := result.(*vespercv1.CanaryWhoamiResponse)
		who.Hostname = "root-host"
		who.Uid = "0"
		return &vespercv1.PrivilegedResponse{Ok: true, DurationMs: 3}, nil
	}
	return &vespercv1.PrivilegedResponse{Ok: false, Error: f.errMsg, ErrorCode: "internal"}, nil
}

func newRootExec(t *testing.T) (*Executor, *fakeSender) {
	t.Helper()
	stores, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stores.Close() })
	jr := journal.New(stores.Vesper)
	reg := opregistry.New()
	ops.RegisterAll(reg, "test")
	_ = reg.Register(&opregistry.Spec{
		Name: "canary.whoami", ParamsProto: &vespercv1.CanaryWhoamiRequest{},
		ResultProto: &vespercv1.CanaryWhoamiResponse{}, Risk: "read", Privilege: "root",
	})
	sender := &fakeSender{resultCh: make(chan *vespercv1.TaskResult, 8)}
	ex := New(reg, jr, stores, sender, "test", 4)
	return ex, sender
}

func TestRootOpRoutesToHelper(t *testing.T) {
	ex, sender := newRootExec(t)
	rootd := &fakeRootd{ok: true}
	ex.SetRootd(rootd)

	ex.Handle(context.Background(), &vespercv1.DispatchTask{
		TaskId: "r1", Op: "canary.whoami", IdempotencyKey: "rk1",
	})
	select {
	case res := <-sender.resultCh:
		if res.State != vespercv1.TaskState_TASK_STATE_SUCCEEDED {
			t.Errorf("state: %v err=%s", res.State, res.Error)
		}
		if res.OutputRef == "" {
			t.Error("no result bytes")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no result")
	}
	if rootd.calls != 1 {
		t.Errorf("helper calls: %d", rootd.calls)
	}
}

func TestRootOpHelperUnavailable(t *testing.T) {
	ex, sender := newRootExec(t)
	// No SetRootd: fast-fail helper_unavailable reject.
	ex.Handle(context.Background(), &vespercv1.DispatchTask{
		TaskId: "r2", Op: "canary.whoami", IdempotencyKey: "rk2",
	})
	acks := sender.acks()
	if len(acks) != 1 || acks[0].RejectReason != "helper_unavailable" {
		t.Fatalf("reject: %+v", acks)
	}
}

func TestRootOpHelperFails(t *testing.T) {
	ex, sender := newRootExec(t)
	ex.SetRootd(&fakeRootd{ok: false, errMsg: "boom"})
	ex.Handle(context.Background(), &vespercv1.DispatchTask{
		TaskId: "r3", Op: "canary.whoami", IdempotencyKey: "rk3",
	})
	select {
	case res := <-sender.resultCh:
		if res.State != vespercv1.TaskState_TASK_STATE_FAILED || res.Error == "" {
			t.Errorf("state: %v err=%s", res.State, res.Error)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no result")
	}
}

// ---- docker op routing (M2.1) ------------------------------------------------

// fakeDockerRootd answers docker ops with a canned ContainerActionResult.
type fakeDockerRootd struct {
	calls   int
	errMsg  string
	errCode string
}

func (f *fakeDockerRootd) Invoke(ctx context.Context, op string, params, result proto.Message, idem, sessionID string) (*vespercv1.PrivilegedResponse, error) {
	f.calls++
	switch r := result.(type) {
	case *vespercv1.ContainerActionResult:
		if f.errMsg != "" {
			return &vespercv1.PrivilegedResponse{Ok: false, Error: f.errMsg, ErrorCode: f.errCode}, nil
		}
		r.State = "running"
		r.Target = "web"
		return &vespercv1.PrivilegedResponse{Ok: true, DurationMs: 1}, nil
	default:
		return &vespercv1.PrivilegedResponse{Ok: false, Error: "unexpected result", ErrorCode: "internal"}, nil
	}
}

func TestDockerOpRoutesToHelper(t *testing.T) {
	ex, sender := newRootExec(t)
	rootd := &fakeDockerRootd{}
	ex.SetRootd(rootd)

	ex.Handle(context.Background(), &vespercv1.DispatchTask{
		TaskId: "d1", Op: "docker.container.start", IdempotencyKey: "dk1",
	})
	select {
	case res := <-sender.resultCh:
		if res.State != vespercv1.TaskState_TASK_STATE_SUCCEEDED {
			t.Errorf("state: %v err=%s", res.State, res.Error)
		}
		if res.OutputRef == "" {
			t.Error("no result bytes")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no result")
	}
	if rootd.calls != 1 {
		t.Errorf("helper calls: %d", rootd.calls)
	}
}

func TestDockerOpHelperUnavailable(t *testing.T) {
	ex, sender := newRootExec(t)
	// No SetRootd: the docker op is privilege root → fast-fail reject.
	ex.Handle(context.Background(), &vespercv1.DispatchTask{
		TaskId: "d2", Op: "docker.container.start", IdempotencyKey: "dk2",
	})
	acks := sender.acks()
	if len(acks) != 1 || acks[0].RejectReason != "helper_unavailable" {
		t.Fatalf("reject: %+v", acks)
	}
}

func TestDockerOpErrorCodePropagation(t *testing.T) {
	ex, sender := newRootExec(t)
	rootd := &fakeDockerRootd{errMsg: "Error response from daemon: No such container: ghost", errCode: "container_not_found"}
	ex.SetRootd(rootd)

	ex.Handle(context.Background(), &vespercv1.DispatchTask{
		TaskId: "d3", Op: "docker.container.start", IdempotencyKey: "dk3",
	})
	select {
	case res := <-sender.resultCh:
		if res.State != vespercv1.TaskState_TASK_STATE_FAILED {
			t.Fatalf("state: %v", res.State)
		}
		// The typed code must survive into the failure message (executor
		// formats "%s (%s)" from resp.Error/ErrorCode).
		if !strings.Contains(res.Error, "container_not_found") {
			t.Errorf("error = %q, want container_not_found inside", res.Error)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no result")
	}
}
