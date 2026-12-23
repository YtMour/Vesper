package rootd

// register_docker.go — the M2.1 Docker op family (PHASE2_DOCKER_DESIGN Part
// A). Seven fixed typed ops, all privilege: root: the SDK client lives in
// rootd and the socket is opened by root alone. The agent process forwards
// frames; it never imports the SDK and never joins the docker group.
//
// rootd-side validation (SECURITY_DESIGN §2: rootd is the authority, not the
// agent):
//   - every container op re-validates its target through dockerops.
//     ValidateTarget BEFORE the backend call — a bad name never reaches the
//     socket;
//   - stop/restart bound their timeout (0..3600s);
//   - the typed error contract rides PrivilegedResponse.error_code (rootd's
//     Invoke unwraps *dockerops.CodeError via the coded-error interface).
//
// Audit: start/stop/restart are Destructive → intent-first + result pair in
// the JSONL trail (the read ops journal their result only).

import (
	"context"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/dockerops"
)

// RegisterDockerOps installs the seven Docker ops on the root registry.
// b is the backend surface — SDKBackend in production, a fake in tests.
func RegisterDockerOps(reg *RootRegistry, b dockerops.Backend) error {
	register := func(spec *RootSpec) error { return reg.Register(spec) }

	if err := register(&RootSpec{
		Name:   "docker.info",
		Params: &vespercv1.DockerInfoRequest{},
		Result: &vespercv1.DockerInfoResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			info, err := b.Info(ctx)
			if err != nil {
				return nil, err
			}
			return &vespercv1.DockerInfoResponse{
				DaemonUp:          true,
				Version:           info.Version,
				ContainersTotal:   info.ContainersTotal,
				ContainersRunning: info.ContainersRunning,
				Images:            info.Images,
				Driver:            info.Driver,
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := register(&RootSpec{
		Name:   "docker.container.list",
		Params: &vespercv1.ContainerListRequest{},
		Result: &vespercv1.ContainerListResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.ContainerListRequest)
			rows, err := b.List(ctx, r.GetAll())
			if err != nil {
				return nil, err
			}
			out := &vespercv1.ContainerListResponse{
				Containers: make([]*vespercv1.ContainerSummary, 0, len(rows)),
			}
			for _, c := range rows {
				out.Containers = append(out.Containers, &vespercv1.ContainerSummary{
					ContainerId: c.ID, Names: c.Names, Image: c.Image,
					State: c.State, Status: c.Status, Ports: c.Ports, Created: c.Created,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := register(&RootSpec{
		Name:   "docker.container.inspect",
		Params: &vespercv1.ContainerInspectRequest{},
		Result: &vespercv1.ContainerInspectResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.ContainerInspectRequest)
			if err := dockerops.ValidateTarget(r.GetTarget()); err != nil {
				return nil, err
			}
			// P0 review: the DTO projection happens HERE (rootd, the trust
			// boundary) — Config.Env/HostConfig/Mounts-raw/NetworkSettings
			// never travel past rootd into the task result or REST.
			dto, id, err := b.Inspect(ctx, r.GetTarget())
			if err != nil {
				return nil, err
			}
			protoDTO := &vespercv1.ContainerInspectDTO{
				Id: dto.ID, Name: dto.Name, Image: dto.Image, ImageId: dto.ImageID,
				State: dto.State, Status: dto.Status,
				StartedAt: dto.StartedAt, FinishedAt: dto.FinishedAt, ExitCode: dto.ExitCode,
				RestartPolicy: dto.RestartPolicy,
				Cmd:           dto.Cmd, Args: dto.Args, Entrypoint: dto.Entrypoint,
				WorkingDir: dto.WorkingDir, Ports: dto.Ports,
				Created: dto.Created, Platform: dto.Platform,
			}
			for _, m := range dto.Mounts {
				protoDTO.Mounts = append(protoDTO.Mounts, &vespercv1.InspectMount{
					Type: m.Type, Name: m.Name, Source: m.Source,
					Destination: m.Destination, Mode: m.Mode,
				})
			}
			for _, n := range dto.Networks {
				protoDTO.Networks = append(protoDTO.Networks, &vespercv1.InspectNetwork{
					Name: n.Name, NetworkId: n.NetworkID, IpAddress: n.IPAddress,
				})
			}
			return &vespercv1.ContainerInspectResponse{
				Target: r.GetTarget(), ContainerId: id, Inspect: protoDTO,
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := register(&RootSpec{
		Name:   "docker.container.start",
		Params: &vespercv1.ContainerStartRequest{},
		Result: &vespercv1.ContainerActionResult{},
		// Destructive class: the container state changes → intent-first audit.
		Destructive: true,
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.ContainerStartRequest)
			if err := dockerops.ValidateTarget(r.GetTarget()); err != nil {
				return nil, err
			}
			state, already, err := b.Start(ctx, r.GetTarget())
			if err != nil {
				return nil, err
			}
			return &vespercv1.ContainerActionResult{
				Target: r.GetTarget(), State: state, Already: already,
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := register(&RootSpec{
		Name:        "docker.container.stop",
		Params:      &vespercv1.ContainerStopRequest{},
		Result:      &vespercv1.ContainerActionResult{},
		Destructive: true,
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.ContainerStopRequest)
			if err := dockerops.ValidateTarget(r.GetTarget()); err != nil {
				return nil, err
			}
			if err := dockerops.ValidateTimeout(r.GetTimeout()); err != nil {
				return nil, err
			}
			state, already, err := b.Stop(ctx, r.GetTarget(), r.GetTimeout())
			if err != nil {
				return nil, err
			}
			return &vespercv1.ContainerActionResult{
				Target: r.GetTarget(), State: state, Already: already,
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := register(&RootSpec{
		Name:        "docker.container.restart",
		Params:      &vespercv1.ContainerRestartRequest{},
		Result:      &vespercv1.ContainerActionResult{},
		Destructive: true,
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.ContainerRestartRequest)
			if err := dockerops.ValidateTarget(r.GetTarget()); err != nil {
				return nil, err
			}
			if err := dockerops.ValidateTimeout(r.GetTimeout()); err != nil {
				return nil, err
			}
			state, err := b.Restart(ctx, r.GetTarget(), r.GetTimeout())
			if err != nil {
				return nil, err
			}
			return &vespercv1.ContainerActionResult{
				Target: r.GetTarget(), State: state,
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := register(&RootSpec{
		Name:   "docker.container.stats",
		Params: &vespercv1.ContainerStatsRequest{},
		Result: &vespercv1.ContainerStatsResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.ContainerStatsRequest)
			if err := dockerops.ValidateTarget(r.GetTarget()); err != nil {
				return nil, err
			}
			st, err := b.Stats(ctx, r.GetTarget())
			if err != nil {
				return nil, err
			}
			return &vespercv1.ContainerStatsResponse{
				Target:        r.GetTarget(),
				CpuPct:        st.CPUPct,
				MemUsageBytes: st.MemUsage,
				MemLimitBytes: st.MemLimit,
				MemPct:        st.MemPct,
				RxBytes:       st.RXBytes,
				TxBytes:       st.TXBytes,
				Pids:          st.PIDs,
			}, nil
		},
	}); err != nil {
		return err
	}
	return nil
}
