package rootd

// register_sysinfoops.go — the M2.3 host-tools op family. Five typed ops,
// all privilege: root (/proc of every process, the mount table, the journal
// and the package cache all need it).
//
//   sysinfo.overview — hostname, OS, kernel, uptime, load, memory, root disk
//   sysinfo.disks    — per-filesystem usage
//   sysinfo.network  — interfaces, addresses, default route, resolvers
//   sysinfo.journal  — journalctl tail
//   sysinfo.clean    — journal vacuum / docker prune / apt clean

import (
	"context"
	"strconv"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/sysinfoops"
)

// RegisterSysinfoOps installs the five host-tools ops on the root registry.
func RegisterSysinfoOps(reg *RootRegistry, b sysinfoops.Backend) error {
	if err := reg.Register(&RootSpec{
		Name:   "sysinfo.overview",
		Params: &vespercv1.SysinfoOverviewRequest{},
		Result: &vespercv1.SysinfoOverviewResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			o, err := b.Overview()
			if err != nil {
				return nil, err
			}
			return &vespercv1.SysinfoOverviewResponse{
				Hostname: o.Hostname, OsId: o.OSID, OsName: o.OSName,
				OsVersion: o.OSVersion, Kernel: o.Kernel, Arch: o.Arch,
				UptimeSeconds: strconv.FormatInt(o.UptimeSec, 10), BootTime: o.BootTime,
				CpuModel: o.CPUModel, CpuCores: strconv.FormatInt(o.CPUCores, 10),
				Load1: o.Load1, Load5: o.Load5, Load15: o.Load15,
				MemTotal: strconv.FormatInt(o.MemTotal, 10), MemAvailable: strconv.FormatInt(o.MemAvail, 10), MemUsed: strconv.FormatInt(o.MemUsed, 10),
				SwapTotal: strconv.FormatInt(o.SwapTotal, 10), SwapUsed: strconv.FormatInt(o.SwapUsed, 10),
				DiskTotal: strconv.FormatInt(o.DiskTotal, 10), DiskUsed: strconv.FormatInt(o.DiskUsed, 10), DiskFree: strconv.FormatInt(o.DiskFree, 10),
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "sysinfo.gpu",
		Params: &vespercv1.SysinfoGpuRequest{},
		Result: &vespercv1.SysinfoGpuResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			gpus, driver, err := b.GPU()
			if err != nil {
				return nil, err
			}
			out := &vespercv1.SysinfoGpuResponse{DriverVersion: driver}
			for _, g := range gpus {
				out.Gpus = append(out.Gpus, &vespercv1.GpuItem{
					Name: g.Name, MemTotal: g.MemTotal, MemUsed: g.MemUsed,
					Utilization: g.Utilization, Temperature: g.Temperature,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "sysinfo.disks",
		Params: &vespercv1.SysinfoDisksRequest{},
		Result: &vespercv1.SysinfoDisksResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SysinfoDisksRequest)
			disks, err := b.Disks(r.GetAll())
			if err != nil {
				return nil, err
			}
			out := &vespercv1.SysinfoDisksResponse{}
			for _, d := range disks {
				out.Disks = append(out.Disks, &vespercv1.DiskItem{
					Filesystem: d.Filesystem,
					Size:       strconv.FormatInt(d.Size, 10),
					Used:       strconv.FormatInt(d.Used, 10),
					Avail:      strconv.FormatInt(d.Avail, 10),
					UsePercent: d.UsePercent, Mount: d.Mount,
					Type: d.Type,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "sysinfo.network",
		Params: &vespercv1.SysinfoNetworkRequest{},
		Result: &vespercv1.SysinfoNetworkResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			n, err := b.Network()
			if err != nil {
				return nil, err
			}
			out := &vespercv1.SysinfoNetworkResponse{
				DefaultDev: n.DefaultDev, DefaultVia: n.DefaultVia,
			}
			for _, it := range n.Interfaces {
				out.Interfaces = append(out.Interfaces, &vespercv1.NetInterface{
					Name: it.Name, State: it.State, Mtu: strconv.FormatInt(it.MTU, 10), Mac: it.MAC,
					Addrs4: it.Addrs4, Addrs6: it.Addrs6,
				})
			}
			out.Nameservers = n.Nameservers
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "sysinfo.journal",
		Params: &vespercv1.SysinfoJournalRequest{},
		Result: &vespercv1.SysinfoJournalResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SysinfoJournalRequest)
			content, count, err := b.Journal(ctx, r.GetLines(), r.GetUnit(), r.GetGrep())
			if err != nil {
				return nil, err
			}
			return &vespercv1.SysinfoJournalResponse{Content: content, Lines: count}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "sysinfo.clean",
		Params: &vespercv1.SysinfoCleanRequest{},
		Result: &vespercv1.SysinfoCleanResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SysinfoCleanRequest)
			results, err := b.Clean(ctx, r.GetTargets())
			if err != nil {
				return nil, err
			}
			out := &vespercv1.SysinfoCleanResponse{}
			for _, res := range results {
				out.Results = append(out.Results, &vespercv1.CleanResult{
					Target: res.Target, Output: res.Output, Ok: res.OK,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}
	return nil
}