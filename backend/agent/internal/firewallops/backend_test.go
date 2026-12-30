package firewallops

import (
	"context"
	"os"
	"strings"
	"testing"
)

// fakeRunner records nft invocations and flips table state, so the whole
// state machine (add → pending → apply → clean) runs without root.
type fakeRunner struct {
	tables   map[string]string // table → rendered script ("" = absent)
	loadFile map[string]bool
}

func newFake() *fakeRunner {
	return &fakeRunner{tables: map[string]string{}, loadFile: map[string]bool{}}
}

func (f *fakeRunner) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if name != "nft" {
		// ufw / systemctl probes: not installed.
		return nil, errFakeNotFound
	}
	joined := strings.Join(args, " ")
	switch {
	case strings.HasPrefix(joined, "list table"):
		if _, ok := f.tables[Table]; ok {
			return []byte("table " + Table + " { ... }"), nil
		}
		return nil, errFakeNotFound
	case joined == "-f":
		// the apply script is the file argument — the backend writes it
		// first; we re-read it from disk via the last write.
		return nil, nil
	}
	return nil, nil
}

var errFakeNotFound = &fakeExit{}

type fakeExit struct{}

func (e *fakeExit) Error() string { return "not found" }

// The Runner signature receives args only (the script path), so the test
// records loads by intercepting the file write: simpler — wrap around the
// real backend by reading the script from Dir inside the runner.
func (f *fakeRunner) runnerWithDir(dir string) func(context.Context, string, ...string) ([]byte, error) {
	return func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name != "nft" {
			return nil, errFakeNotFound
		}
		if len(args) >= 1 && args[0] == "-f" {
			raw := readFileAll(args[len(args)-1])
			if raw == "" {
				return nil, errFakeNotFound
			}
			if strings.Contains(raw, "hook input") {
				f.tables[Table] = raw // the apply script loads the chain
			} else {
				delete(f.tables, Table) // the unload script removes it
			}
			return nil, nil
		}
		if strings.HasPrefix(strings.Join(args, " "), "list table") {
			if _, ok := f.tables[Table]; ok {
				return []byte("table " + Table + " { ... }"), nil
			}
			return nil, errFakeNotFound
		}
		return nil, nil
	}
}

func readFileAll(p string) string {
	raw, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return string(raw)
}

func newTestBackend(t *testing.T) (*NFTBackend, *fakeRunner) {
	t.Helper()
	dir := t.TempDir()
	f := newFake()
	b := NewNFTBackend(dir, []int{30081, 30080, 38443})
	b.Runner = f.runnerWithDir(dir)
	return b, f
}

func TestStateFlow(t *testing.T) {
	ctx := context.Background()
	b, f := newTestBackend(t)

	// pristine: no table, no rules, nothing pending
	st, err := b.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.TableExists || st.PendingChanges || st.RuleCount != 0 {
		t.Errorf("pristine status = %+v", st)
	}

	// add a rule → pending
	r, pend, err := b.Add(ctx, Rule{Action: Allow, Proto: "tcp", Port: "443"})
	if err != nil {
		t.Fatal(err)
	}
	if r.ID != 1 || !pend {
		t.Errorf("add = %+v pend=%v", r, pend)
	}

	// apply → table appears, pending clears
	if _, err := b.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	st, _ = b.Status(ctx)
	if !st.TableExists || st.PendingChanges {
		t.Errorf("after apply = %+v", st)
	}
	if !strings.Contains(f.tables[Table], "tcp dport 443 accept") {
		t.Error("loaded table missing the rule")
	}

	// remove by id → pending again, then apply
	if _, err := b.Remove(ctx, 1); err != nil {
		t.Fatal(err)
	}
	st, _ = b.Status(ctx)
	if !st.PendingChanges {
		t.Error("after remove should be pending")
	}
	if _, err := b.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	st, _ = b.Status(ctx)
	if st.PendingChanges || st.RuleCount != 0 {
		t.Errorf("after remove+apply = %+v", st)
	}

	// reset → table gone, hash cleared
	existed, err := b.Reset(ctx)
	if err != nil || !existed {
		t.Fatalf("reset = %v %v", existed, err)
	}
	st, _ = b.Status(ctx)
	if st.TableExists {
		t.Error("table should be gone after reset")
	}

	// remove unknown id → coded error
	_, err = b.Remove(ctx, 99)
	if code, ok := ErrorCodeOf(err); !ok || code != CodeNotFound {
		t.Errorf("remove unknown code = %q %v", code, err)
	}
}

func TestAddValidation(t *testing.T) {
	ctx := context.Background()
	b, _ := newTestBackend(t)

	// lockout guard at add time
	_, _, err := b.Add(ctx, Rule{Action: Deny, Proto: "tcp", Port: "22"})
	if err == nil {
		t.Error("deny ssh for everyone should be refused")
	}
	if code, ok := ErrorCodeOf(err); !ok || code != CodeValidation {
		t.Errorf("lockout code = %q %v", code, err)
	}

	// bad proto refused
	if _, _, err := b.Add(ctx, Rule{Action: Allow, Proto: "icmp", Port: "443"}); err == nil {
		t.Error("bad proto should be refused")
	}

	// good rule with source lands
	r, pend, err := b.Add(ctx, Rule{Action: Deny, Proto: "tcp", Port: "22", Source: "198.51.100.7"})
	if err != nil {
		t.Fatal(err)
	}
	if r.ID != 1 || r.Source != "198.51.100.7" || !pend {
		t.Errorf("sourced deny = %+v pend=%v", r, pend)
	}
}

func TestReloadPersists(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	f := newFake()
	b1 := NewNFTBackend(dir, []int{30081})
	b1.Runner = f.runnerWithDir(dir)
	if _, _, err := b1.Add(ctx, Rule{Action: Allow, Proto: "tcp", Port: "443"}); err != nil {
		t.Fatal(err)
	}
	// fresh backend on the same dir sees the state
	b2 := NewNFTBackend(dir, []int{30081})
	b2.Runner = f.runnerWithDir(dir)
	rules, _, err := b2.List(ctx)
	if err != nil || len(rules) != 1 || rules[0].Port != "443" {
		t.Fatalf("reload = %+v %v", rules, err)
	}
}

// ErrorCodeOf mirrors rootd's coded-error unwrap.
func ErrorCodeOf(err error) (string, bool) {
	var coded interface{ VesperErrorCode() string }
	for err != nil {
		if c, ok := err.(interface{ VesperErrorCode() string }); ok {
			return c.VesperErrorCode(), true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return "", false
		}
		err = u.Unwrap()
	}
	_ = coded
	return "", false
}
