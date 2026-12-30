package firewallops

// backend.go — the side-effecting half: the JSON rule state under rootd's
// directory, the nft(8) loads, and host detection (sshd port, panel ports,
// conflicting backends). Everything here runs as root inside rootd.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// State is the persisted firewall state.
type State struct {
	Rules       []Rule `json:"rules"`
	NextID      int64  `json:"nextId"`
	AppliedHash string `json:"appliedHash"` // RenderHash of the loaded table; "" = never applied
	AppliedAt   string `json:"appliedAt,omitempty"`
}

// Status is the read model for firewall.status.
type Status struct {
	TableExists     bool
	PendingChanges  bool
	RuleCount       int
	SSHPorts        []int
	PanelPorts      []int
	UFWActive       bool
	FirewalldActive bool
	NextID          int64
}

// Backend is the surface register_firewall.go drives; the fake in tests
// implements the same shape.
type Backend interface {
	Status(ctx context.Context) (Status, error)
	List(ctx context.Context) ([]Rule, bool, error) // rules, pending, err
	Add(ctx context.Context, r Rule) (Rule, bool, error)
	Remove(ctx context.Context, id int64) (bool, error) // pending, err
	Apply(ctx context.Context) (int, error)             // rule count
	Reset(ctx context.Context) (bool, error)            // table existed before
}

// NFTBackend is the production Backend: JSON state file + nft(8) argv.
type NFTBackend struct {
	Dir        string // state directory (rootd-owned)
	PanelPorts []int
	// Runner is swappable for tests; nil = exec.CommandContext.
	Runner func(ctx context.Context, name string, args ...string) ([]byte, error)
}

func NewNFTBackend(dir string, panelPorts []int) *NFTBackend {
	if len(panelPorts) == 0 {
		panelPorts = []int{30081, 30080, 38443}
	}
	return &NFTBackend{Dir: dir, PanelPorts: panelPorts, Runner: nil}
}

func (b *NFTBackend) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if b.Runner != nil {
		return b.Runner(ctx, name, args...)
	}
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

func (b *NFTBackend) statePath() string { return filepath.Join(b.Dir, "state.json") }

func (b *NFTBackend) load() (State, error) {
	raw, err := os.ReadFile(b.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return State{NextID: 1}, nil
	}
	if err != nil {
		return State{}, err
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		return State{}, fmt.Errorf("firewall state: %w", err)
	}
	if st.NextID < 1 {
		st.NextID = 1
	}
	return st, nil
}

func (b *NFTBackend) save(st State) error {
	if err := os.MkdirAll(b.Dir, 0o750); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := b.statePath() + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, b.statePath())
}

func (b *NFTBackend) locked() Locked {
	return Locked{SSH: SSHPorts(), Panel: b.PanelPorts}
}

// pending compares the stored rules against the hash of the last loaded
// table. A never-applied state counts as pending only when a table is
// actually loaded (manual nft or drift); a pristine empty state is not.
func (b *NFTBackend) pending(st State, tableExists bool) bool {
	if st.AppliedHash == "" {
		// Never loaded by us: pending when rules wait in the state file,
		// or when a table is loaded by hand (drift).
		return tableExists || len(st.Rules) > 0
	}
	return RenderHash(b.locked(), st.Rules) != st.AppliedHash
}

func (b *NFTBackend) tableExists(ctx context.Context) bool {
	_, err := b.run(ctx, "nft", "list", "table", Table)
	return err == nil
}

// Status implements Backend.
func (b *NFTBackend) Status(ctx context.Context) (Status, error) {
	st, err := b.load()
	if err != nil {
		return Status{}, err
	}
	exists := b.tableExists(ctx)
	return Status{
		TableExists:     exists,
		PendingChanges:  b.pending(st, exists),
		RuleCount:       len(st.Rules),
		SSHPorts:        SSHPorts(),
		PanelPorts:      b.PanelPorts,
		UFWActive:       b.ufwActive(),
		FirewalldActive: b.backendActive(ctx, "active", "systemctl", "is-active", "firewalld"),
		NextID:          st.NextID,
	}, nil
}

// backendActive runs a probe and looks for the want substring in its output
// (a non-nil error just means "not installed" → false).
func (b *NFTBackend) backendActive(ctx context.Context, want, name string, args ...string) bool {
	out, err := b.run(ctx, name, args...)
	if err != nil {
		return false
	}
	return strings.Contains(string(out), want)
}

// List implements Backend.
func (b *NFTBackend) List(ctx context.Context) ([]Rule, bool, error) {
	st, err := b.load()
	if err != nil {
		return nil, false, err
	}
	rules := st.Rules
	if rules == nil {
		rules = []Rule{}
	}
	return rules, b.pending(st, b.tableExists(ctx)), nil
}

// Add implements Backend: validate → lockout-check → persist. The rule
// lands as PENDING; Apply pushes it.
func (b *NFTBackend) Add(ctx context.Context, r Rule) (Rule, bool, error) {
	st, err := b.load()
	if err != nil {
		return Rule{}, false, err
	}
	if len(st.Rules) >= MaxRules {
		return Rule{}, false, &CodeError{Code: CodeValidation, Msg: fmt.Sprintf("规则数已达上限 %d", MaxRules)}
	}
	r, err = ValidRule(r)
	if err != nil {
		return Rule{}, false, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if err := CheckLockout(r, b.locked()); err != nil {
		return Rule{}, false, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	r.ID = st.NextID
	st.NextID++
	st.Rules = append(st.Rules, r)
	if err := b.save(st); err != nil {
		return Rule{}, false, err
	}
	return r, b.pending(st, b.tableExists(ctx)), nil
}

// Remove implements Backend.
func (b *NFTBackend) Remove(ctx context.Context, id int64) (bool, error) {
	st, err := b.load()
	if err != nil {
		return false, err
	}
	out := st.Rules[:0]
	found := false
	for _, r := range st.Rules {
		if r.ID == id {
			found = true
			continue
		}
		out = append(out, r)
	}
	if !found {
		return false, &CodeError{Code: CodeNotFound, Msg: fmt.Sprintf("规则 %d 不存在", id)}
	}
	st.Rules = out
	if err := b.save(st); err != nil {
		return false, err
	}
	return b.pending(st, b.tableExists(ctx)), nil
}

// Apply implements Backend: render → write temp script → nft -f.
func (b *NFTBackend) Apply(ctx context.Context) (int, error) {
	st, err := b.load()
	if err != nil {
		return 0, err
	}
	script := Render(b.locked(), st.Rules)
	tmp := filepath.Join(b.Dir, "apply.nft")
	if err := os.MkdirAll(b.Dir, 0o750); err != nil {
		return 0, err
	}
	if err := os.WriteFile(tmp, []byte(script), 0o600); err != nil {
		return 0, err
	}
	defer os.Remove(tmp)
	if _, err := b.run(ctx, "nft", "-f", tmp); err != nil {
		return 0, fmt.Errorf("nft -f: %w", err)
	}
	st.AppliedHash = RenderHash(b.locked(), st.Rules)
	st.AppliedAt = time.Now().UTC().Format(time.RFC3339)
	if err := b.save(st); err != nil {
		return 0, err
	}
	return len(st.Rules), nil
}

// Reset implements Backend: delete the table (the console escape hatch).
func (b *NFTBackend) Reset(ctx context.Context) (bool, error) {
	existed := true
	if _, err := b.run(ctx, "nft", "list", "table", Table); err != nil {
		existed = false
	}
	if existed {
		tmp := filepath.Join(b.Dir, "reset.nft")
		if err := os.MkdirAll(b.Dir, 0o750); err != nil {
			return false, err
		}
		if err := os.WriteFile(tmp, []byte(Unload), 0o600); err != nil {
			return false, err
		}
		defer os.Remove(tmp)
		if _, err := b.run(ctx, "nft", "-f", tmp); err != nil {
			return false, fmt.Errorf("nft -f (reset): %w", err)
		}
	}
	st, err := b.load()
	if err != nil {
		return existed, err
	}
	st.AppliedHash = ""
	st.AppliedAt = ""
	if err := b.save(st); err != nil {
		return existed, err
	}
	return existed, nil
}

// ---- host detection ---------------------------------------------------------

// SSHPorts reads the listening SSH ports from sshd_config (+ sshd_config.d),
// defaulting to 22 when nothing says otherwise.
func SSHPorts() []int {
	seen := map[int]bool{}
	var out []int
	add := func(p int) {
		if p >= 1 && p <= 65535 && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	readPort := func(path string) {
		raw, err := os.ReadFile(path)
		if err != nil {
			return
		}
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			f := strings.Fields(line)
			if len(f) >= 2 && strings.EqualFold(f[0], "port") {
				if p, err := strconv.Atoi(f[1]); err == nil {
					add(p)
				}
			}
		}
	}
	readPort("/etc/ssh/sshd_config")
	if entries, err := filepath.Glob("/etc/ssh/sshd_config.d/*.conf"); err == nil {
		for _, e := range entries {
			readPort(e)
		}
	}
	if len(out) == 0 {
		add(22)
	}
	return out
}

// ufwActive detects a running ufw without probing the ufw binary: inside
// rootd's systemd sandbox /run is read-only and `ufw status` dies writing
// /run/ufw.lock. Two file-based signals instead: ENABLED=yes in
// /etc/ufw/ufw.conf, or ufw's own chains present in the nft ruleset (ufw
// inserts ufw-before-input on enable and removes it on disable).
func (b *NFTBackend) ufwActive() bool {
	if raw, err := os.ReadFile("/etc/ufw/ufw.conf"); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.TrimSpace(line) == "ENABLED=yes" {
				return true
			}
		}
	}
	out, err := exec.Command("nft", "list", "ruleset").Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), "ufw-before-input")
}

// ---- typed errors -------------------------------------------------------------

// Error codes riding PrivilegedResponse.error_code (same coded-error
// interface rootd unwraps: VesperErrorCode() string).
const (
	CodeValidation = "validation_failed"
	CodeNotFound   = "rule_not_found"
	CodeFirewall   = "firewall_error"
)

// CodeError is a typed firewall error.
type CodeError struct {
	Code string
	Msg  string
}

func (e *CodeError) Error() string           { return e.Msg }
func (e *CodeError) Unwrap() error           { return nil }
func (e *CodeError) VesperErrorCode() string { return e.Code }
