package rootd

// register_networkops.go — the M2.3 network op family (batch 9). Two
// typed ops, all privilege: root (/etc/netplan is root-readable and
// netplan apply needs root).
//
//   net.read  — files + parsed interface summary
//   net.apply — netplan apply, force required (a bad apply drops the
//               remote network)

import (
	"context"
	"strconv"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/netops"
)

// RegisterNetworkOps installs the two network ops on the root registry.
func RegisterNetworkOps(reg *RootRegistry, b netops.Backend) error {
	if err := reg.Register(&RootSpec{
		Name:   "net.read",
		Params: &vespercv1.NetReadRequest{},
		Result: &vespercv1.NetReadResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			res, err := b.Read()
			if err != nil {
				return nil, err
			}
			out := &vespercv1.NetReadResponse{}
			for _, f := range res.Files {
				out.Files = append(out.Files, &vespercv1.NetplanFile{Path: f.Path, Content: f.Content})
			}
			for _, it := range res.Interfaces {
				out.Interfaces = append(out.Interfaces, &vespercv1.NetIfaceSummary{
					Name: it.Name, Section: it.Section, MatchMac: it.MatchMAC,
					Addresses: it.Addresses, Nameservers: it.Nameservers,
					Gateway4: it.Gateway4, Gateway6: it.Gateway6,
					Dhcp4: it.DHCP4, Dhcp6: it.DHCP6,
					Mtu: strconv.Itoa(it.MTU), Routes: it.Routes,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "net.set",
		Params: &vespercv1.NetSetRequest{},
		Result: &vespercv1.NetSetResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.NetSetRequest)
			itf := r.GetInterface()
			cfg := netops.NetIfaceConfig{
				Name: itf.GetName(), Addresses: itf.GetAddresses(),
				Nameservers: itf.GetNameservers(), Gateway4: itf.GetGateway4(),
				Gateway6: itf.GetGateway6(), DHCP4: itf.GetDhcp4(), DHCP6: itf.GetDhcp6(),
				MTU: itf.GetMtu(), MatchMAC: itf.GetMatchMac(),
			}
			content, err := b.Set(r.GetFile(), cfg)
			if err != nil {
				return nil, err
			}
			return &vespercv1.NetSetResponse{File: r.GetFile(), Content: content}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "net.diff",
		Params: &vespercv1.NetDiffRequest{},
		Result: &vespercv1.NetDiffResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.NetDiffRequest)
			itf := r.GetInterface()
			cfg := netops.NetIfaceConfig{
				Name: itf.GetName(), Addresses: itf.GetAddresses(),
				Nameservers: itf.GetNameservers(), Gateway4: itf.GetGateway4(),
				Gateway6: itf.GetGateway6(), DHCP4: itf.GetDhcp4(), DHCP6: itf.GetDhcp6(),
				MTU: itf.GetMtu(), MatchMAC: itf.GetMatchMac(),
			}
			cur, rend, err := b.Diff(r.GetFile(), cfg)
			if err != nil {
				return nil, err
			}
			return &vespercv1.NetDiffResponse{Current: cur, Rendered: rend}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "net.apply",
		Params: &vespercv1.NetApplyRequest{},
		Result: &vespercv1.NetApplyResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.NetApplyRequest)
			out, err := b.Apply(ctx, r.GetForce())
			if err != nil {
				return nil, err
			}
			return &vespercv1.NetApplyResponse{Output: out}, nil
		},
	}); err != nil {
		return err
	}
	return nil
}
