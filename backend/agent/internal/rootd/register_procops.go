package rootd

// register_procops.go — the M2.3 process & unit op family. Six typed ops,
// all privilege: root (/proc of every process, the systemd system bus).
//
// Guards live in procops (Protected / UnitProtected): vesper-rootd,
// vesper-agent, vesper-central, sshd and PID 1 refuse kill and unit
// stop/disable unless force is set — the mini-panel lockout philosophy.

import (
	"context"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/procops"
)

// RegisterProcOps installs the six procops on the root registry.
func RegisterProcOps(reg *RootRegistry, b procops.Backend) error {
	if err := reg.Register(&RootSpec{
		Name:   "process.list",
		Params: &vespercv1.ProcessListRequest{},
		Result: &vespercv1.ProcessListResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			limit := req.(*vespercv1.ProcessListRequest).GetLimit()
			procs, total, err := b.List(limit)
			if err != nil {
				return nil, err
			}
			out := &vespercv1.ProcessListResponse{Total: total}
			for _, p := range procs {
				out.Processes = append(out.Processes, &vespercv1.ProcessItem{
					Pid: p.PID, Name: p.Name, User: p.User,
					CpuPercent: p.CPUPercent, MemRss: p.MemRSS, Cmd: p.Cmd, Started: p.Started,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "process.ports",
		Params: &vespercv1.ProcessPortsRequest{},
		Result: &vespercv1.ProcessPortsResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			ports, err := b.Ports()
			if err != nil {
				return nil, err
			}
			out := &vespercv1.ProcessPortsResponse{}
			for _, p := range ports {
				out.Ports = append(out.Ports, &vespercv1.PortItem{
					Proto: p.Proto, Port: p.Port, Address: p.Address,
					Pid: p.PID, Process: p.Process,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "process.info",
		Params: &vespercv1.ProcessInfoRequest{},
		Result: &vespercv1.ProcessInfoResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			pid := req.(*vespercv1.ProcessInfoRequest).GetPid()
			info, err := b.Info(pid)
			if err != nil {
				return nil, err
			}
			return &vespercv1.ProcessInfoResponse{
				Pid: info.PID, Name: info.Name, User: info.User, Cmd: info.Cmd,
				Exe: info.Exe, Cwd: info.Cwd, State: info.State,
				VmRss: info.VmRSS, Threads: info.Threads, Started: info.Started,
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "process.kill",
		Params: &vespercv1.ProcessKillRequest{},
		Result: &vespercv1.ProcessKillResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.ProcessKillRequest)
			forced, err := b.Kill(ctx, r.GetPid(), r.GetSignal(), r.GetForce())
			if err != nil {
				return nil, err
			}
			return &vespercv1.ProcessKillResponse{Pid: r.GetPid(), Signal: r.GetSignal(), Forced: forced}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "unit.list",
		Params: &vespercv1.UnitListRequest{},
		Result: &vespercv1.UnitListResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			units, err := b.Units(req.(*vespercv1.UnitListRequest).GetAll())
			if err != nil {
				return nil, err
			}
			out := &vespercv1.UnitListResponse{}
			for _, u := range units {
				out.Units = append(out.Units, &vespercv1.UnitItem{
					Name: u.Name, Load: u.Load, Active: u.Active,
					Sub: u.Sub, Description: u.Description, State: u.State,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "unit.action",
		Params: &vespercv1.UnitActionRequest{},
		Result: &vespercv1.UnitActionResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.UnitActionRequest)
			forced, output, err := b.UnitAction(ctx, r.GetName(), r.GetAction(), r.GetForce())
			if err != nil {
				return nil, err
			}
			return &vespercv1.UnitActionResponse{
				Name: r.GetName(), Action: r.GetAction(), Forced: forced, Output: output,
			}, nil
		},
	}); err != nil {
		return err
	}

	return nil
}
