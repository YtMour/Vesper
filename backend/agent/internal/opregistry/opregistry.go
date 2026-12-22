// Package opregistry is the typed operation registry (AGENTS.md §3: every
// machine mutation is a typed op — no generic shell). Each op declares its
// seven elements: name, params proto, result proto, risk level, privilege
// level, lock key and audit template (the audit template is carried by the
// central dispatcher; the agent side validates params and privilege).
package opregistry

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"google.golang.org/protobuf/proto"
)

// Spec is one registered operation.
type Spec struct {
	Name string
	// ParamsProto is an empty instance of the op request message (prototype
	// for unmarshaling DispatchTask.params Any).
	ParamsProto proto.Message
	// ResultProto is an empty instance of the op result message.
	ResultProto proto.Message
	// Risk: read | write | destructive.
	Risk string
	// Privilege: agent | root (root ops route through the Helper).
	Privilege string
	// LockKey: "" = no lock; otherwise the exclusive lock coordinate
	// (e.g. "disk:/var" for sys.disk on a mount).
	LockKey string
	// Handler executes the op.
	Handler func(ctx context.Context, req proto.Message) (proto.Message, error)
}

// Registry is the op name -> spec map.
type Registry struct {
	mu  sync.RWMutex
	ops map[string]*Spec
}

// New builds an empty registry.
func New() *Registry { return &Registry{ops: make(map[string]*Spec)} }

// Register installs a spec; duplicate names are a wiring bug (error).
func (r *Registry) Register(s *Spec) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.ops[s.Name]; dup {
		return fmt.Errorf("opregistry: duplicate op %q", s.Name)
	}
	r.ops[s.Name] = s
	return nil
}

// Get looks up one op.
func (r *Registry) Get(op string) (*Spec, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.ops[op]
	return s, ok
}

// Names returns sorted op names.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.ops))
	for n := range r.ops {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
