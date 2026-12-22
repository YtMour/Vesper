package journal

import (
	"testing"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/store"
)

func TestAppendLastRead(t *testing.T) {
	dir := t.TempDir()
	stores, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer stores.Close()
	w := New(stores.Vesper)

	if seq, err := w.LastSeq(); err != nil || seq != 0 {
		t.Fatalf("empty last seq: %d %v", seq, err)
	}
	s1, err := w.Append("task-1", "sys.info", "k1", StateName(vespercv1.TaskState_TASK_STATE_DISPATCHED), "c1")
	if err != nil {
		t.Fatal(err)
	}
	s2, err := w.Append("task-1", "sys.info", "k1", StateName(vespercv1.TaskState_TASK_STATE_SUCCEEDED), "c1")
	if err != nil {
		t.Fatal(err)
	}
	if s2 <= s1 {
		t.Errorf("seq not monotonic: %d %d", s1, s2)
	}
	last, err := w.LastSeq()
	if err != nil || last != s2 {
		t.Errorf("last: %d %v", last, err)
	}

	entries, latest, err := w.ReadFrom(0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || latest != s2 {
		t.Errorf("readfrom: %d entries, latest %d", len(entries), latest)
	}
	if entries[0].State != vespercv1.TaskState_TASK_STATE_DISPATCHED ||
		entries[1].State != vespercv1.TaskState_TASK_STATE_SUCCEEDED {
		t.Errorf("states: %v %v", entries[0].State, entries[1].State)
	}
	if entries[0].CorrelationId != "c1" {
		t.Errorf("corr: %q", entries[0].CorrelationId)
	}

	// Incremental read from s1.
	entries, latest, err = w.ReadFrom(s1, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || latest != s2 {
		t.Errorf("incremental: %d %d", len(entries), latest)
	}
}

func TestStateMapping(t *testing.T) {
	for _, s := range []vespercv1.TaskState{
		vespercv1.TaskState_TASK_STATE_DISPATCHED,
		vespercv1.TaskState_TASK_STATE_SUCCEEDED,
		vespercv1.TaskState_TASK_STATE_FAILED,
		vespercv1.TaskState_TASK_STATE_REJECTED,
		vespercv1.TaskState_TASK_STATE_CANCELLED,
	} {
		if got := TaskStateFromName(StateName(s)); got != s {
			t.Errorf("roundtrip %v -> %v", s, got)
		}
	}
}
