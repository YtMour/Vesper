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
	return registerDockerFullOps(reg, b)
}

// registerDockerFullOps installs the M2.1.5 family — the full Docker
// full container surface: logs/remove/create,
// image list/inspect/pull/remove/tag, network list/inspect/create/remove,
// volume list/inspect/create/remove. Same discipline as the core seven:
// target validation runs rootd-side BEFORE the socket, the four removes are
// Destructive (intent-first audit pair), and port/volume specs are parsed
// by pure functions inside rootd (buildPortBindings/buildBinds — no shell,
// no daemon round-trip on a bad spec).
func registerDockerFullOps(reg *RootRegistry, b dockerops.Backend) error {
	reg1 := func(name string, req, res proto.Message, dest bool,
		h func(context.Context, proto.Message) (proto.Message, error)) error {
		return reg.Register(&RootSpec{
			Name: name, Params: req, Result: res, Destructive: dest,
			Handler: func(ctx context.Context, m proto.Message, _ string) (proto.Message, error) {
				return h(ctx, m)
			},
		})
	}

	// ---- container logs / remove / create ----
	if err := reg1("docker.container.logs",
		&vespercv1.ContainerLogsRequest{}, &vespercv1.ContainerLogsResponse{}, false,
		func(ctx context.Context, m proto.Message) (proto.Message, error) {
			r := m.(*vespercv1.ContainerLogsRequest)
			if err := dockerops.ValidateTarget(r.GetTarget()); err != nil {
				return nil, err
			}
			res, err := b.Logs(ctx, r.GetTarget(), r.GetTail(), r.GetTimestamps())
			if err != nil {
				return nil, err
			}
			return &vespercv1.ContainerLogsResponse{
				Target: r.GetTarget(), Logs: res.Logs,
				Truncated: res.Truncated, Bytes: res.Bytes,
			}, nil
		}); err != nil {
		return err
	}

	if err := reg1("docker.container.remove",
		&vespercv1.ContainerRemoveRequest{}, &vespercv1.ContainerRemoveResponse{}, true,
		func(ctx context.Context, m proto.Message) (proto.Message, error) {
			r := m.(*vespercv1.ContainerRemoveRequest)
			if err := dockerops.ValidateTarget(r.GetTarget()); err != nil {
				return nil, err
			}
			if err := b.ContainerRemove(ctx, r.GetTarget(), r.GetForce(), r.GetRemoveVolumes()); err != nil {
				return nil, err
			}
			return &vespercv1.ContainerRemoveResponse{Target: r.GetTarget()}, nil
		}); err != nil {
		return err
	}

	if err := reg1("docker.container.create",
		&vespercv1.ContainerCreateRequest{}, &vespercv1.ContainerCreateResponse{}, false,
		func(ctx context.Context, m proto.Message) (proto.Message, error) {
			r := m.(*vespercv1.ContainerCreateRequest)
			if err := dockerops.ValidateTarget(r.GetName()); err != nil {
				return nil, err
			}
			if err := dockerops.ValidateImageTarget(r.GetImage()); err != nil {
				return nil, err
			}
			if err := dockerops.ValidateRestartPolicy(r.GetRestartPolicy()); err != nil {
				return nil, err
			}
			// Ports/volumes validate inside buildPortBindings/buildBinds
			// (pure functions, same rootd process — no socket on a bad spec).
			id, err := b.ContainerCreate(ctx, dockerops.ContainerSpec{
				Name: r.GetName(), Image: r.GetImage(),
				Cmd: r.GetCmd(), Env: r.GetEnv(),
				Ports: r.GetPorts(), Volumes: r.GetVolumes(),
				RestartPolicy: r.GetRestartPolicy(), Network: r.GetNetwork(),
				Privileged: r.GetPrivileged(),
			})
			if err != nil {
				return nil, err
			}
			return &vespercv1.ContainerCreateResponse{Target: r.GetName(), ContainerId: id}, nil
		}); err != nil {
		return err
	}

	// ---- images ----
	if err := reg1("docker.image.list",
		&vespercv1.ImageListRequest{}, &vespercv1.ImageListResponse{}, false,
		func(ctx context.Context, m proto.Message) (proto.Message, error) {
			r := m.(*vespercv1.ImageListRequest)
			rows, err := b.ImageList(ctx, r.GetAll())
			if err != nil {
				return nil, err
			}
			out := &vespercv1.ImageListResponse{
				Images: make([]*vespercv1.ImageSummary, 0, len(rows)),
			}
			for _, im := range rows {
				out.Images = append(out.Images, &vespercv1.ImageSummary{
					Id: im.ID, Tags: im.Tags, Created: im.Created,
					Size: im.Size, Containers: im.Containers,
				})
			}
			return out, nil
		}); err != nil {
		return err
	}

	if err := reg1("docker.image.inspect",
		&vespercv1.ImageInspectRequest{}, &vespercv1.ImageInspectResponse{}, false,
		func(ctx context.Context, m proto.Message) (proto.Message, error) {
			r := m.(*vespercv1.ImageInspectRequest)
			if err := dockerops.ValidateImageTarget(r.GetTarget()); err != nil {
				return nil, err
			}
			dto, err := b.ImageInspect(ctx, r.GetTarget())
			if err != nil {
				return nil, err
			}
			return &vespercv1.ImageInspectResponse{
				Id: dto.ID, Tags: dto.Tags, RepoDigests: dto.RepoDigests,
				Created: dto.Created, Size: dto.Size,
				Architecture: dto.Architecture, Os: dto.OS,
				DockerVersion: dto.DockerVersion, Parent: dto.Parent,
			}, nil
		}); err != nil {
		return err
	}

	if err := reg1("docker.image.pull",
		&vespercv1.ImagePullRequest{}, &vespercv1.ImagePullResponse{}, false,
		func(ctx context.Context, m proto.Message) (proto.Message, error) {
			r := m.(*vespercv1.ImagePullRequest)
			if err := dockerops.ValidateImageTarget(r.GetReference()); err != nil {
				return nil, err
			}
			if err := dockerops.ValidatePullTimeout(r.GetTimeout()); err != nil {
				return nil, err
			}
			status, err := b.ImagePull(ctx, r.GetReference(), r.GetTimeout())
			if err != nil {
				return nil, err
			}
			return &vespercv1.ImagePullResponse{Reference: r.GetReference(), Status: status}, nil
		}); err != nil {
		return err
	}

	if err := reg1("docker.image.remove",
		&vespercv1.ImageRemoveRequest{}, &vespercv1.ImageRemoveResponse{}, true,
		func(ctx context.Context, m proto.Message) (proto.Message, error) {
			r := m.(*vespercv1.ImageRemoveRequest)
			if err := dockerops.ValidateImageTarget(r.GetTarget()); err != nil {
				return nil, err
			}
			removed, err := b.ImageRemove(ctx, r.GetTarget(), r.GetForce())
			if err != nil {
				return nil, err
			}
			return &vespercv1.ImageRemoveResponse{Target: r.GetTarget(), Removed: removed}, nil
		}); err != nil {
		return err
	}

	if err := reg1("docker.image.dangling",
		&vespercv1.DockerImageDanglingRequest{}, &vespercv1.DockerImageDanglingResponse{}, false,
		func(ctx context.Context, m proto.Message) (proto.Message, error) {
			dangling, total, err := b.ImageDangling(ctx)
			if err != nil {
				return nil, err
			}
			out := &vespercv1.DockerImageDanglingResponse{Count: int64(len(dangling)), TotalSize: total}
			for _, img := range dangling {
				out.Ids = append(out.Ids, img.ID)
			}
			return out, nil
		}); err != nil {
		return err
	}

	if err := reg1("docker.image.prune",
		&vespercv1.DockerImagePruneRequest{}, &vespercv1.DockerImagePruneResponse{}, true,
		func(ctx context.Context, m proto.Message) (proto.Message, error) {
			r := m.(*vespercv1.DockerImagePruneRequest)
			if !r.GetForce() {
				return nil, &dockerops.CodeError{Code: "guard", Msg: "prune 会删悬空镜像——带 force 确认"}
			}
			reclaimed, ids, err := b.ImagePrune(ctx)
			if err != nil {
				return nil, err
			}
			return &vespercv1.DockerImagePruneResponse{SpaceReclaimed: reclaimed, Ids: ids}, nil
		}); err != nil {
		return err
	}

	if err := reg1("docker.image.tag",
		&vespercv1.ImageTagRequest{}, &vespercv1.ImageTagResponse{}, false,
		func(ctx context.Context, m proto.Message) (proto.Message, error) {
			r := m.(*vespercv1.ImageTagRequest)
			if err := dockerops.ValidateImageTarget(r.GetSource()); err != nil {
				return nil, err
			}
			if err := dockerops.ValidateImageTarget(r.GetRepository()); err != nil {
				return nil, err
			}
			if r.GetTag() != "" {
				if err := dockerops.ValidateTag(r.GetTag()); err != nil {
					return nil, err
				}
			}
			if err := b.ImageTag(ctx, r.GetSource(), r.GetRepository(), r.GetTag()); err != nil {
				return nil, err
			}
			return &vespercv1.ImageTagResponse{
				Source: r.GetSource(), Repository: r.GetRepository(), Tag: r.GetTag(),
			}, nil
		}); err != nil {
		return err
	}

	// ---- networks ----
	if err := reg1("docker.network.list",
		&vespercv1.NetworkListRequest{}, &vespercv1.NetworkListResponse{}, false,
		func(ctx context.Context, m proto.Message) (proto.Message, error) {
			rows, err := b.NetworkList(ctx)
			if err != nil {
				return nil, err
			}
			out := &vespercv1.NetworkListResponse{
				Networks: make([]*vespercv1.NetworkSummary, 0, len(rows)),
			}
			for _, n := range rows {
				out.Networks = append(out.Networks, &vespercv1.NetworkSummary{
					Id: n.ID, Name: n.Name, Driver: n.Driver, Scope: n.Scope,
					Internal: n.Internal, EnableIpv6: n.EnableIPv6, Created: n.Created,
				})
			}
			return out, nil
		}); err != nil {
		return err
	}

	if err := reg1("docker.network.inspect",
		&vespercv1.NetworkInspectRequest{}, &vespercv1.NetworkInspectResponse{}, false,
		func(ctx context.Context, m proto.Message) (proto.Message, error) {
			r := m.(*vespercv1.NetworkInspectRequest)
			if err := dockerops.ValidateTarget(r.GetTarget()); err != nil {
				return nil, err
			}
			dto, err := b.NetworkInspect(ctx, r.GetTarget())
			if err != nil {
				return nil, err
			}
			out := &vespercv1.NetworkInspectResponse{
				Id: dto.ID, Name: dto.Name, Driver: dto.Driver, Scope: dto.Scope,
				Internal: dto.Internal, EnableIpv6: dto.EnableIPv6, Created: dto.Created,
			}
			for _, s := range dto.Subnets {
				out.Subnets = append(out.Subnets, &vespercv1.NetworkSubnet{
					Subnet: s.Subnet, IpRange: s.IPRange, Gateway: s.Gateway,
				})
			}
			return out, nil
		}); err != nil {
		return err
	}

	if err := reg1("docker.network.create",
		&vespercv1.NetworkCreateRequest{}, &vespercv1.NetworkCreateResponse{}, false,
		func(ctx context.Context, m proto.Message) (proto.Message, error) {
			r := m.(*vespercv1.NetworkCreateRequest)
			if err := dockerops.ValidateTarget(r.GetName()); err != nil {
				return nil, err
			}
			if err := dockerops.ValidateSubnet(r.GetSubnet()); err != nil {
				return nil, err
			}
			id, err := b.NetworkCreate(ctx, r.GetName(), r.GetDriver(), r.GetSubnet())
			if err != nil {
				return nil, err
			}
			return &vespercv1.NetworkCreateResponse{Name: r.GetName(), Id: id}, nil
		}); err != nil {
		return err
	}

	if err := reg1("docker.network.remove",
		&vespercv1.NetworkRemoveRequest{}, &vespercv1.NetworkRemoveResponse{}, true,
		func(ctx context.Context, m proto.Message) (proto.Message, error) {
			r := m.(*vespercv1.NetworkRemoveRequest)
			if err := dockerops.ValidateTarget(r.GetTarget()); err != nil {
				return nil, err
			}
			if err := b.NetworkRemove(ctx, r.GetTarget()); err != nil {
				return nil, err
			}
			return &vespercv1.NetworkRemoveResponse{Target: r.GetTarget()}, nil
		}); err != nil {
		return err
	}

	// ---- volumes ----
	if err := reg1("docker.volume.list",
		&vespercv1.VolumeListRequest{}, &vespercv1.VolumeListResponse{}, false,
		func(ctx context.Context, m proto.Message) (proto.Message, error) {
			rows, err := b.VolumeList(ctx)
			if err != nil {
				return nil, err
			}
			out := &vespercv1.VolumeListResponse{
				Volumes: make([]*vespercv1.VolumeSummary, 0, len(rows)),
			}
			for _, v := range rows {
				out.Volumes = append(out.Volumes, &vespercv1.VolumeSummary{
					Name: v.Name, Driver: v.Driver, Mountpoint: v.Mountpoint, CreatedAt: v.CreatedAt,
				})
			}
			return out, nil
		}); err != nil {
		return err
	}

	if err := reg1("docker.volume.inspect",
		&vespercv1.VolumeInspectRequest{}, &vespercv1.VolumeInspectResponse{}, false,
		func(ctx context.Context, m proto.Message) (proto.Message, error) {
			r := m.(*vespercv1.VolumeInspectRequest)
			if err := dockerops.ValidateTarget(r.GetTarget()); err != nil {
				return nil, err
			}
			v, err := b.VolumeInspect(ctx, r.GetTarget())
			if err != nil {
				return nil, err
			}
			return &vespercv1.VolumeInspectResponse{
				Name: v.Name, Driver: v.Driver, Mountpoint: v.Mountpoint, CreatedAt: v.CreatedAt,
			}, nil
		}); err != nil {
		return err
	}

	if err := reg1("docker.volume.create",
		&vespercv1.VolumeCreateRequest{}, &vespercv1.VolumeCreateResponse{}, false,
		func(ctx context.Context, m proto.Message) (proto.Message, error) {
			r := m.(*vespercv1.VolumeCreateRequest)
			if err := dockerops.ValidateTarget(r.GetName()); err != nil {
				return nil, err
			}
			if _, err := b.VolumeCreate(ctx, r.GetName()); err != nil {
				return nil, err
			}
			return &vespercv1.VolumeCreateResponse{Name: r.GetName()}, nil
		}); err != nil {
		return err
	}

	if err := reg1("docker.volume.remove",
		&vespercv1.VolumeRemoveRequest{}, &vespercv1.VolumeRemoveResponse{}, true,
		func(ctx context.Context, m proto.Message) (proto.Message, error) {
			r := m.(*vespercv1.VolumeRemoveRequest)
			if err := dockerops.ValidateTarget(r.GetTarget()); err != nil {
				return nil, err
			}
			if err := b.VolumeRemove(ctx, r.GetTarget(), r.GetForce()); err != nil {
				return nil, err
			}
			return &vespercv1.VolumeRemoveResponse{Target: r.GetTarget()}, nil
		}); err != nil {
		return err
	}

	return nil
}
