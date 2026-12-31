package rootd

// register_hostops.go — the M2.6 host op family (batch 2). Three typed
// ops, all privilege: root (hostnamectl, timedatectl and the apt source
// files are all root).
//
//   host.info   — hostname/machine/boot/virt/timezone/clock/uptime
//   host.set    — hostname and/or timezone
//   apt.sources — list + write the apt source files

import (
	"context"
	"strconv"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/hostops"
)

// RegisterHostOps installs the three host ops on the root registry.
func RegisterHostOps(reg *RootRegistry, b hostops.Backend) error {
	if err := reg.Register(&RootSpec{
		Name:   "host.info",
		Params: &vespercv1.HostInfoRequest{},
		Result: &vespercv1.HostInfoResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			res, err := b.Info()
			if err != nil {
				return nil, err
			}
			return &vespercv1.HostInfoResponse{
				Hostname: res.Hostname, MachineId: res.MachineID, BootId: res.BootID,
				Virtualization: res.Virtualization, Timezone: res.Timezone,
				ClockSync: res.ClockSync, UptimeSeconds: strconv.FormatInt(res.UptimeSec, 10),
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "host.set",
		Params: &vespercv1.HostSetRequest{},
		Result: &vespercv1.HostSetResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.HostSetRequest)
			hn, tz, err := b.Set(ctx, r.GetHostname(), r.GetTimezone())
			if err != nil {
				return nil, err
			}
			return &vespercv1.HostSetResponse{Hostname: hn, Timezone: tz}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "apt.source.write",
		Params: &vespercv1.AptSourceWriteRequest{},
		Result: &vespercv1.AptSourceWriteResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.AptSourceWriteRequest)
			path, err := b.WriteSource(r.GetName(), r.GetContent())
			if err != nil {
				return nil, err
			}
			return &vespercv1.AptSourceWriteResponse{Name: r.GetName(), Path: path}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "apt.sources",
		Params: &vespercv1.AptSourcesRequest{},
		Result: &vespercv1.AptSourcesResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			res, err := b.Sources()
			if err != nil {
				return nil, err
			}
			out := &vespercv1.AptSourcesResponse{SourcesList: res.SourcesList}
			for _, f := range res.Files {
				out.Files = append(out.Files, &vespercv1.AptSourceFile{Name: f.Name, Content: f.Content})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}
	return nil
}
