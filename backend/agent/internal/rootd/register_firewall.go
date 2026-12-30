package rootd

// register_firewall.go — the M2.3 firewall op family. Six fixed typed ops,
// all privilege: root: nft(8) is root-only and the rule state lives under
// rootd's directory. The engine (firewallops) is declarative — the whole
// table is rendered and loaded in one `nft -f`, delete + recreate included,
// so a failed load leaves the previous table standing.
//
// rootd-side validation (SECURITY_DESIGN §2): add re-validates the rule and
// re-runs the lockout guard BEFORE persisting — a bad rule never reaches the
// state file, let alone nft. Audit: apply/reset are Destructive (policy drop
// can cut the operator off) → intent-first + result pair; the rule writes
// and reads journal their result only.

import (
	"context"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/firewallops"
)

// RegisterFirewallOps installs the six firewall ops on the root registry.
// b is the backend surface — NFTBackend in production, a fake in tests.
func RegisterFirewallOps(reg *RootRegistry, b firewallops.Backend) error {
	ruleDTO := func(r firewallops.Rule) *vespercv1.FirewallRule {
		return &vespercv1.FirewallRule{
			Id: r.ID, Action: r.Action, Proto: r.Proto,
			Port: r.Port, Source: r.Source, Comment: r.Comment,
		}
	}

	if err := reg.Register(&RootSpec{
		Name:   "firewall.status",
		Params: &vespercv1.FirewallStatusRequest{},
		Result: &vespercv1.FirewallStatusResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			st, err := b.Status(ctx)
			if err != nil {
				return nil, err
			}
			out := &vespercv1.FirewallStatusResponse{
				TableExists:     st.TableExists,
				PendingChanges:  st.PendingChanges,
				RuleCount:       int32(st.RuleCount),
				UfwActive:       st.UFWActive,
				FirewalldActive: st.FirewalldActive,
				NextId:          st.NextID,
			}
			for _, p := range st.SSHPorts {
				out.SshPorts = append(out.SshPorts, int32(p))
			}
			for _, p := range st.PanelPorts {
				out.PanelPorts = append(out.PanelPorts, int32(p))
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "firewall.rules.list",
		Params: &vespercv1.FirewallRuleListRequest{},
		Result: &vespercv1.FirewallRuleListResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			rules, pend, err := b.List(ctx)
			if err != nil {
				return nil, err
			}
			out := &vespercv1.FirewallRuleListResponse{PendingChanges: pend}
			for _, r := range rules {
				out.Rules = append(out.Rules, ruleDTO(r))
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "firewall.rules.add",
		Params: &vespercv1.FirewallRuleAddRequest{},
		Result: &vespercv1.FirewallRuleAddResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.FirewallRuleAddRequest)
			saved, pend, err := b.Add(ctx, firewallops.Rule{
				Action: r.GetAction(), Proto: r.GetProto(), Port: r.GetPort(),
				Source: r.GetSource(), Comment: r.GetComment(),
			})
			if err != nil {
				return nil, err
			}
			return &vespercv1.FirewallRuleAddResponse{
				Rule: ruleDTO(saved), PendingChanges: pend,
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "firewall.rules.remove",
		Params: &vespercv1.FirewallRuleRemoveRequest{},
		Result: &vespercv1.FirewallRuleRemoveResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.FirewallRuleRemoveRequest)
			pend, err := b.Remove(ctx, r.GetId())
			if err != nil {
				return nil, err
			}
			return &vespercv1.FirewallRuleRemoveResponse{Id: r.GetId(), PendingChanges: pend}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "firewall.apply",
		Params: &vespercv1.FirewallApplyRequest{},
		Result: &vespercv1.FirewallApplyResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			n, err := b.Apply(ctx)
			if err != nil {
				return nil, err
			}
			return &vespercv1.FirewallApplyResponse{RuleCount: int32(n)}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "firewall.reset",
		Params: &vespercv1.FirewallResetRequest{},
		Result: &vespercv1.FirewallResetResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			existed, err := b.Reset(ctx)
			if err != nil {
				return nil, err
			}
			return &vespercv1.FirewallResetResponse{TableExistsBefore: existed}, nil
		},
	}); err != nil {
		return err
	}

	return nil
}
