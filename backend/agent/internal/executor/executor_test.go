package executor

import (
	"context"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/journal"
	"github.com/vesper/vesper/backend/agent/internal/opregistry"
	"github.com/vesper/vesper/backend/agent/internal/ops"
	"github.com/vesper/vesper/backend/agent/internal/store"
)

// fakeSender collects messages; resultCh signals the first TaskResult.
type fakeSender struct {
	mu       sync.Mutex
	msgs     []*vespercv1.AgentMessage
	resultCh chan *vespercv1.TaskResult
}

func (f *fakeSender) Send(m *vespercv1.AgentMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgs = append(f.msgs, m)
	if r := m.GetResult(); r != nil && f.resultCh != nil {
		select {
		case f.resultCh <- r:
		default:
		}
	}
	return nil
}

func (f *fakeSender) acks() []*vespercv1.TaskAck {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*vespercv1.TaskAck
	for _, m := range f.msgs {
		if a := m.GetAck(); a != nil {
			out = append(out, a)
		}
	}
	return out
}

func newExec(t *testing.T, maxConc int) (*Executor, *fakeSender) {
	t.Helper()
	stores, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stores.Close() })
	jr := journal.New(stores.Vesper)
	reg := opregistry.New()
	ops.RegisterAll(reg, "test")
	sender := &fakeSender{resultCh: make(chan *vespercv1.TaskResult, 8)}
	ex := New(reg, jr, stores, sender, "test", maxConc)
	return ex, sender
}

func TestSysInfoTask(t *testing.T) {
	ex, sender := newExec(t, 4)
	ex.Handle(context.Background(), &vespercv1.DispatchTask{
		TaskId: "task-1", Op: "sys.info", IdempotencyKey: "k1",
	})
	acks := sender.acks()
	if len(acks) == 0 || !acks[0].Accepted {
		t.Fatalf("ack: %+v", acks)
	}
	if acks[0].JournalSeq == 0 {
		t.Error("ack journal seq missing")
	}
	select {
	case res := <-sender.resultCh:
		if res.State != vespercv1.TaskState_TASK_STATE_SUCCEEDED {
			t.Errorf("state: %v", res.State)
		}
		if res.OutputRef == "" {
			t.Error("output missing")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no result")
	}
}

func TestUnknownOpReject(t *testing.T) {
	ex, sender := newExec(t, 4)
	ex.Handle(context.Background(), &vespercv1.DispatchTask{TaskId: "t2", Op: "ghost.op"})
	acks := sender.acks()
	if len(acks) != 1 || acks[0].Accepted || acks[0].RejectReason != "op_not_found" {
		t.Fatalf("reject: %+v", acks)
	}
}

func TestDuplicateReject(t *testing.T) {
	ex, sender := newExec(t, 4)
	task := &vespercv1.DispatchTask{TaskId: "t3", Op: "sys.uptime", IdempotencyKey: "dup"}
	ex.Handle(context.Background(), task)
	ex.Handle(context.Background(), &vespercv1.DispatchTask{TaskId: "t4", Op: "sys.uptime", IdempotencyKey: "dup"})
	acks := sender.acks()
	if len(acks) != 2 {
		t.Fatalf("acks: %d", len(acks))
	}
	if !acks[0].Accepted {
		t.Errorf("first not accepted: %+v", acks[0])
	}
	if acks[1].Accepted || acks[1].RejectReason != "duplicate" {
		t.Errorf("replay not duplicate: %+v", acks[1])
	}
}

func TestCapacityReject(t *testing.T) {
	stores, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer stores.Close()
	jr := journal.New(stores.Vesper)
	reg := opregistry.New()
	block := make(chan struct{})
	released := make(chan struct{})
	_ = reg.Register(&opregistry.Spec{
		Name: "block.op", ParamsProto: &vespercv1.SysInfoRequest{}, ResultProto: &vespercv1.SysInfoResponse{},
		Risk: "read", Privilege: "agent",
		Handler: func(ctx context.Context, req proto.Message) (proto.Message, error) {
			block <- struct{}{}
			<-released
			return &vespercv1.SysInfoResponse{}, nil
		},
	})
	sender := &fakeSender{}
	ex := New(reg, jr, stores, sender, "test", 1) // capacity 1

	ex.Handle(context.Background(), &vespercv1.DispatchTask{TaskId: "c1", Op: "block.op"})
	<-block // handler running, semaphore held
	ex.Handle(context.Background(), &vespercv1.DispatchTask{TaskId: "c2", Op: "block.op"})
	acks := sender.acks()
	if len(acks) != 2 || acks[1].RejectReason != "capacity" {
		t.Fatalf("capacity: %+v", acks)
	}
	close(released)
}

func TestLockReject(t *testing.T) {
	stores, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer stores.Close()
	jr := journal.New(stores.Vesper)
	reg := opregistry.New()
	block := make(chan struct{})
	released := make(chan struct{})
	_ = reg.Register(&opregistry.Spec{
		Name: "lock.op", ParamsProto: &vespercv1.SysInfoRequest{}, ResultProto: &vespercv1.SysInfoResponse{},
		Risk: "read", Privilege: "agent", LockKey: "shared",
		Handler: func(ctx context.Context, req proto.Message) (proto.Message, error) {
			block <- struct{}{}
			<-released
			return &vespercv1.SysInfoResponse{}, nil
		},
	})
	sender := &fakeSender{}
	ex := New(reg, jr, stores, sender, "test", 4) // capacity 4, lock 1

	ex.Handle(context.Background(), &vespercv1.DispatchTask{TaskId: "l1", Op: "lock.op"})
	<-block
	ex.Handle(context.Background(), &vespercv1.DispatchTask{TaskId: "l2", Op: "lock.op"})
	acks := sender.acks()
	if len(acks) != 2 || acks[1].RejectReason != "lock_rejected" {
		t.Fatalf("lock: %+v", acks)
	}
	close(released)
}
