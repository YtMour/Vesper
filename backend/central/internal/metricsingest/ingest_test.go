package metricsingest

import "testing"

func TestLabelsHashCanonical(t *testing.T) {
	h1 := LabelsHash(map[string]string{"a": "1", "b": "2"})
	h2 := LabelsHash(map[string]string{"b": "2", "a": "1"})
	if h1 != h2 {
		t.Error("hash order-dependent")
	}
	if h1 == LabelsHash(map[string]string{"a": "1"}) {
		t.Error("different label sets collide")
	}
	if h1 == LabelsHash(nil) {
		t.Error("nil labels collide with a set")
	}
	if len(h1) != 64 {
		t.Errorf("hash length: %d", len(h1))
	}
}
