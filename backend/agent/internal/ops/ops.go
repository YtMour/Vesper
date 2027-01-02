// Package ops implements the P1 read-only typed ops (sys.info, sys.uptime,
// sys.disk) and registers them into the op registry. Platform collection is
// dependency-free: /proc on linux, kernel32 on windows, best effort elsewhere.
package ops

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/opregistry"
)

// RegisterAll installs the P1 op set. agentVersion is the build-time version.
func RegisterAll(r *opregistry.Registry, agentVersion string) {
	_ = r.Register(&opregistry.Spec{
		Name:        "sys.info",
		ParamsProto: &vespercv1.SysInfoRequest{},
		ResultProto: &vespercv1.SysInfoResponse{},
		Risk:        "read",
		Privilege:   "agent",
		Handler: func(ctx context.Context, req proto.Message) (proto.Message, error) {
			_ = req.(*vespercv1.SysInfoRequest)
			uptime := UptimeSeconds()
			return &vespercv1.SysInfoResponse{
				Hostname:      hostname(),
				OsInfo:        osInfo(),
				Platform:      runtime.GOOS,
				AgentVersion:  agentVersion,
				UptimeSeconds: int64(uptime),
				BootTime:      bootTime(uptime),
				KernelVersion: kernelVersion(),
				MemTotalBytes: memTotal(),
				CpuCount:      int64(runtime.NumCPU()),
			}, nil
		},
	})
	_ = r.Register(&opregistry.Spec{
		Name:        "sys.uptime",
		ParamsProto: &vespercv1.SysUptimeRequest{},
		ResultProto: &vespercv1.SysUptimeResponse{},
		Risk:        "read",
		Privilege:   "agent",
		Handler: func(ctx context.Context, req proto.Message) (proto.Message, error) {
			_ = req.(*vespercv1.SysUptimeRequest)
			uptime := UptimeSeconds()
			return &vespercv1.SysUptimeResponse{
				UptimeSeconds: int64(uptime),
				BootTime:      bootTime(uptime),
			}, nil
		},
	})
	// Docker op family (M2.1): agent-side mirror declarations. Privilege
	// root — the executor routes every one through rootd (the SDK lives
	// there); the handlers below are never invoked in production and exist
	// only to satisfy the registry's root-op shape. Rootd re-validates the
	// target independently (SECURITY_DESIGN §2).
	registerDockerOps(r)
	registerComposeOps(r)
	registerFirewallOps(r)
	registerCronjobOps(r)
	registerFileOps(r)
	registerProcOps(r)
	registerSnapshotOps(r)
	registerSysinfoOps(r)
	registerDatabaseOps(r)
	registerSecurityOps(r)
	registerNginxOps(r)
	registerSiteOps(r)
	registerNetworkOps(r)
	registerHostOps(r)
	registerDockerExtraOps(r)
	_ = r.Register(&opregistry.Spec{
		Name:        "sys.disk",
		ParamsProto: &vespercv1.SysDiskRequest{},
		ResultProto: &vespercv1.SysDiskResponse{},
		Risk:        "read",
		Privilege:   "agent",
		LockKey:     "disk",
		Handler: func(ctx context.Context, req proto.Message) (proto.Message, error) {
			diskReq := req.(*vespercv1.SysDiskRequest)
			path := diskReq.GetPath()
			if path == "" {
				path = "/"
			}
			total, free, err := DiskUsage(path)
			if err != nil {
				return nil, err
			}
			used := total - free
			pct := 0.0
			if total > 0 {
				pct = float64(used) / float64(total) * 100
			}
			return &vespercv1.SysDiskResponse{
				Path:        path,
				TotalBytes:  total,
				FreeBytes:   free,
				UsedBytes:   used,
				UsedPercent: pct,
			}, nil
		},
	})
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return h
}

func bootTime(uptime float64) int64 {
	if uptime <= 0 {
		return 0
	}
	return time_now() - int64(uptime)
}

// --- platform collection -----------------------------------------------------

// UptimeSeconds returns system uptime; 0 when the platform has no source.
func UptimeSeconds() float64 {
	if runtime.GOOS != "linux" {
		return 0 // > 待确认: windows boot time via GetTickCount64 in the metrics commit
	}
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(fields[0], 64)
	return v
}

func osInfo() string {
	if runtime.GOOS != "linux" {
		return runtime.GOOS
	}
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return runtime.GOOS
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			return strings.Trim(strings.TrimPrefix(v, "\""), "\"")
		}
	}
	return runtime.GOOS
}

func kernelVersion() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	data, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func memTotal() int64 {
	if runtime.GOOS != "linux" {
		return 0 // > 待确认: windows GlobalMemoryStatusEx in the metrics commit
	}
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(line, "MemTotal:"); ok {
			fields := strings.Fields(rest)
			if len(fields) > 0 {
				kb, _ := strconv.ParseInt(fields[0], 10, 64)
				return kb * 1024
			}
		}
	}
	return 0
}

// DiskUsage is platform-specific: platform_unix.go / platform_windows.go.

// registerDockerOps mirrors the seven M2.1 docker ops into the agent op
// registry. Risk classes: reads (info/list/inspect/stats) and writes
// (start/stop/restart). Actions take a coarse "docker" lock — two state
// mutations on different containers serializing is acceptable P1 semantics
// (marker #6: per-key locking is future work); reads need no lock.
func registerDockerOps(r *opregistry.Registry) {
	decl := func(name, risk, lock string, req, res proto.Message) {
		_ = r.Register(&opregistry.Spec{
			Name: name, ParamsProto: req, ResultProto: res,
			Risk: risk, Privilege: "root", LockKey: lock,
			Handler: func(ctx context.Context, m proto.Message) (proto.Message, error) {
				return nil, errors.New("docker op routed to rootd")
			},
		})
	}
	decl("docker.info", "read", "", &vespercv1.DockerInfoRequest{}, &vespercv1.DockerInfoResponse{})
	decl("docker.container.list", "read", "", &vespercv1.ContainerListRequest{}, &vespercv1.ContainerListResponse{})
	decl("docker.container.inspect", "read", "", &vespercv1.ContainerInspectRequest{}, &vespercv1.ContainerInspectResponse{})
	decl("docker.container.start", "write", "docker", &vespercv1.ContainerStartRequest{}, &vespercv1.ContainerActionResult{})
	decl("docker.container.stop", "write", "docker", &vespercv1.ContainerStopRequest{}, &vespercv1.ContainerActionResult{})
	decl("docker.container.restart", "write", "docker", &vespercv1.ContainerRestartRequest{}, &vespercv1.ContainerActionResult{})
	decl("docker.container.stats", "read", "", &vespercv1.ContainerStatsRequest{}, &vespercv1.ContainerStatsResponse{})
	// M2.1.5 — the full container surface.
	decl("docker.container.logs", "read", "", &vespercv1.ContainerLogsRequest{}, &vespercv1.ContainerLogsResponse{})
	decl("docker.container.remove", "destructive", "docker", &vespercv1.ContainerRemoveRequest{}, &vespercv1.ContainerRemoveResponse{})
	decl("docker.container.create", "write", "docker", &vespercv1.ContainerCreateRequest{}, &vespercv1.ContainerCreateResponse{})
	decl("docker.image.list", "read", "", &vespercv1.ImageListRequest{}, &vespercv1.ImageListResponse{})
	decl("docker.image.inspect", "read", "", &vespercv1.ImageInspectRequest{}, &vespercv1.ImageInspectResponse{})
	decl("docker.image.pull", "write", "docker", &vespercv1.ImagePullRequest{}, &vespercv1.ImagePullResponse{})
	decl("docker.image.remove", "destructive", "docker", &vespercv1.ImageRemoveRequest{}, &vespercv1.ImageRemoveResponse{})
	decl("docker.image.tag", "write", "docker", &vespercv1.ImageTagRequest{}, &vespercv1.ImageTagResponse{})
	decl("docker.network.list", "read", "", &vespercv1.NetworkListRequest{}, &vespercv1.NetworkListResponse{})
	decl("docker.network.inspect", "read", "", &vespercv1.NetworkInspectRequest{}, &vespercv1.NetworkInspectResponse{})
	decl("docker.network.create", "write", "docker", &vespercv1.NetworkCreateRequest{}, &vespercv1.NetworkCreateResponse{})
	decl("docker.network.remove", "destructive", "docker", &vespercv1.NetworkRemoveRequest{}, &vespercv1.NetworkRemoveResponse{})
	decl("docker.volume.list", "read", "", &vespercv1.VolumeListRequest{}, &vespercv1.VolumeListResponse{})
	decl("docker.volume.inspect", "read", "", &vespercv1.VolumeInspectRequest{}, &vespercv1.VolumeInspectResponse{})
	decl("docker.volume.create", "write", "docker", &vespercv1.VolumeCreateRequest{}, &vespercv1.VolumeCreateResponse{})
	decl("docker.volume.remove", "destructive", "docker", &vespercv1.VolumeRemoveRequest{}, &vespercv1.VolumeRemoveResponse{})
}

// registerComposeOps mirrors the nine M2.2 compose ops into the agent op
// registry (the tenth, compose.file.read, is a Central DB read and never
// reaches the agent). Same discipline as docker: privilege root — the
// executor routes every one through rootd, where the compose CLI runs via
// the execx argv lane. Mutations take the coarse "compose" lock (same
// P1 semantics as the docker lock: two compose mutations serialize,
// per-project locking is future work); reads need no lock.
func registerComposeOps(r *opregistry.Registry) {
	decl := func(name, risk, lock string, req, res proto.Message) {
		_ = r.Register(&opregistry.Spec{
			Name: name, ParamsProto: req, ResultProto: res,
			Risk: risk, Privilege: "root", LockKey: lock,
			Handler: func(ctx context.Context, m proto.Message) (proto.Message, error) {
				return nil, errors.New("compose op routed to rootd")
			},
		})
	}
	decl("compose.project.list", "read", "", &vespercv1.ComposeProjectListRequest{}, &vespercv1.ComposeProjectListResponse{})
	decl("compose.project.status", "read", "", &vespercv1.ComposeProjectStatusRequest{}, &vespercv1.ComposeProjectStatusResponse{})
	decl("compose.project.up", "destructive", "compose", &vespercv1.ComposeProjectUpRequest{}, &vespercv1.ComposeActionResult{})
	decl("compose.project.down", "destructive", "compose", &vespercv1.ComposeProjectDownRequest{}, &vespercv1.ComposeActionResult{})
	decl("compose.project.restart", "write", "compose", &vespercv1.ComposeProjectRestartRequest{}, &vespercv1.ComposeActionResult{})
	decl("compose.project.pull", "write", "compose", &vespercv1.ComposeProjectPullRequest{}, &vespercv1.ComposeActionResult{})
	decl("compose.project.logs", "read", "", &vespercv1.ComposeProjectLogsRequest{}, &vespercv1.ComposeProjectLogsResponse{})
	decl("compose.file.write", "destructive", "compose", &vespercv1.ComposeFileWriteRequest{}, &vespercv1.ComposeFileWriteResponse{})
	decl("compose.file.validate", "read", "", &vespercv1.ComposeFileValidateRequest{}, &vespercv1.ComposeFileValidateResponse{})
}

// registerFirewallOps mirrors the six M2.3 firewall ops into the agent op
// registry. Same discipline as docker/compose: privilege root — nft(8) runs
// inside rootd, where the rule state also lives. Rule add/remove take the
// coarse "firewall" lock (two rule edits serializing is fine P1 semantics);
// apply/reset are destructive (policy drop can cut the operator off) and
// audit intent-first.
func registerFirewallOps(r *opregistry.Registry) {
	decl := func(name, risk, lock string, req, res proto.Message) {
		_ = r.Register(&opregistry.Spec{
			Name: name, ParamsProto: req, ResultProto: res,
			Risk: risk, Privilege: "root", LockKey: lock,
			Handler: func(ctx context.Context, m proto.Message) (proto.Message, error) {
				return nil, errors.New("firewall op routed to rootd")
			},
		})
	}
	decl("firewall.status", "read", "", &vespercv1.FirewallStatusRequest{}, &vespercv1.FirewallStatusResponse{})
	decl("firewall.rules.list", "read", "", &vespercv1.FirewallRuleListRequest{}, &vespercv1.FirewallRuleListResponse{})
	decl("firewall.rules.add", "write", "firewall", &vespercv1.FirewallRuleAddRequest{}, &vespercv1.FirewallRuleAddResponse{})
	decl("firewall.rules.remove", "write", "firewall", &vespercv1.FirewallRuleRemoveRequest{}, &vespercv1.FirewallRuleRemoveResponse{})
	decl("firewall.apply", "destructive", "firewall", &vespercv1.FirewallApplyRequest{}, &vespercv1.FirewallApplyResponse{})
	decl("firewall.reset", "destructive", "firewall", &vespercv1.FirewallResetRequest{}, &vespercv1.FirewallResetResponse{})
}

// registerCronjobOps mirrors the seven M2.3 cronjob ops into the agent op
// registry. Privilege root — the state and /etc/cron.d/vesper are
// root-owned. Mutations take the coarse "cronjob" lock (whole-file render
// serializes anyway); run is write (a command about to execute now), logs
// and list are reads.
func registerCronjobOps(r *opregistry.Registry) {
	decl := func(name, risk, lock string, req, res proto.Message) {
		_ = r.Register(&opregistry.Spec{
			Name: name, ParamsProto: req, ResultProto: res,
			Risk: risk, Privilege: "root", LockKey: lock,
			Handler: func(ctx context.Context, m proto.Message) (proto.Message, error) {
				return nil, errors.New("cronjob op routed to rootd")
			},
		})
	}
	decl("cronjob.list", "read", "", &vespercv1.CronjobListRequest{}, &vespercv1.CronjobListResponse{})
	decl("cronjob.create", "write", "cronjob", &vespercv1.CronjobCreateRequest{}, &vespercv1.CronjobCreateResponse{})
	decl("cronjob.update", "write", "cronjob", &vespercv1.CronjobUpdateRequest{}, &vespercv1.CronjobUpdateResponse{})
	decl("cronjob.toggle", "write", "cronjob", &vespercv1.CronjobToggleRequest{}, &vespercv1.CronjobToggleResponse{})
	decl("cronjob.remove", "write", "cronjob", &vespercv1.CronjobRemoveRequest{}, &vespercv1.CronjobRemoveResponse{})
	decl("cronjob.run", "write", "cronjob", &vespercv1.CronjobRunRequest{}, &vespercv1.CronjobRunResponse{})
	decl("cronjob.logs", "read", "", &vespercv1.CronjobLogsRequest{}, &vespercv1.CronjobLogsResponse{})
}

// registerFileOps mirrors the eight M2.3 fileops into the agent op registry.
// Privilege root — the whole filesystem. Mutations take the coarse "fileops"
// lock; read/list are lockless (Lstat is cheap).
func registerFileOps(r *opregistry.Registry) {
	decl := func(name, risk, lock string, req, res proto.Message) {
		_ = r.Register(&opregistry.Spec{
			Name: name, ParamsProto: req, ResultProto: res,
			Risk: risk, Privilege: "root", LockKey: lock,
			Handler: func(ctx context.Context, m proto.Message) (proto.Message, error) {
				return nil, errors.New("file op routed to rootd")
			},
		})
	}
	decl("file.list", "read", "", &vespercv1.FileListRequest{}, &vespercv1.FileListResponse{})
	decl("file.stat", "read", "", &vespercv1.FileStatRequest{}, &vespercv1.FileStatResponse{})
	decl("file.read", "read", "", &vespercv1.FileReadRequest{}, &vespercv1.FileReadResponse{})
	decl("file.write", "write", "fileops", &vespercv1.FileWriteRequest{}, &vespercv1.FileWriteResponse{})
	decl("file.mkdir", "write", "fileops", &vespercv1.FileMkdirRequest{}, &vespercv1.FileMkdirResponse{})
	decl("file.remove", "write", "fileops", &vespercv1.FileRemoveRequest{}, &vespercv1.FileRemoveResponse{})
	decl("file.move", "write", "fileops", &vespercv1.FileMoveRequest{}, &vespercv1.FileMoveResponse{})
	decl("file.copy", "write", "fileops", &vespercv1.FileCopyRequest{}, &vespercv1.FileCopyResponse{})
	decl("file.share", "read", "", &vespercv1.FileShareRequest{}, &vespercv1.FileShareResponse{})
	decl("file.history.list", "read", "", &vespercv1.FileHistoryListRequest{}, &vespercv1.FileHistoryListResponse{})
	decl("file.history.restore", "write", "fileops", &vespercv1.FileHistoryRestoreRequest{}, &vespercv1.FileHistoryRestoreResponse{})
	decl("file.chmod", "write", "fileops", &vespercv1.FileChmodRequest{}, &vespercv1.FileChmodResponse{})
	decl("file.chown", "write", "fileops", &vespercv1.FileChownRequest{}, &vespercv1.FileChownResponse{})
	decl("file.compress", "write", "fileops", &vespercv1.FileCompressRequest{}, &vespercv1.FileCompressResponse{})
	decl("file.decompress", "write", "fileops", &vespercv1.FileDecompressRequest{}, &vespercv1.FileDecompressResponse{})
	decl("file.upload", "write", "fileops", &vespercv1.FileUploadRequest{}, &vespercv1.FileUploadResponse{})
	decl("file.download", "read", "", &vespercv1.FileDownloadRequest{}, &vespercv1.FileDownloadResponse{})
	decl("file.recycle", "write", "fileops", &vespercv1.FileRecycleRequest{}, &vespercv1.FileRecycleResponse{})
	decl("file.recycle.list", "read", "", &vespercv1.FileRecycleListRequest{}, &vespercv1.FileRecycleListResponse{})
	decl("file.recycle.purge", "write", "fileops", &vespercv1.FileRecyclePurgeRequest{}, &vespercv1.FileRecyclePurgeResponse{})
}

// registerProcOps mirrors the six M2.3 procops into the agent op registry.
// Privilege root. Kill takes the "process" lock, unit actions the "unit"
// lock; list/ports/info are lockless reads.
func registerProcOps(r *opregistry.Registry) {
	decl := func(name, risk, lock string, req, res proto.Message) {
		_ = r.Register(&opregistry.Spec{
			Name: name, ParamsProto: req, ResultProto: res,
			Risk: risk, Privilege: "root", LockKey: lock,
			Handler: func(ctx context.Context, m proto.Message) (proto.Message, error) {
				return nil, errors.New("proc op routed to rootd")
			},
		})
	}
	decl("process.list", "read", "", &vespercv1.ProcessListRequest{}, &vespercv1.ProcessListResponse{})
	decl("process.ports", "read", "", &vespercv1.ProcessPortsRequest{}, &vespercv1.ProcessPortsResponse{})
	decl("process.info", "read", "", &vespercv1.ProcessInfoRequest{}, &vespercv1.ProcessInfoResponse{})
	decl("process.kill", "write", "process", &vespercv1.ProcessKillRequest{}, &vespercv1.ProcessKillResponse{})
	decl("unit.list", "read", "", &vespercv1.UnitListRequest{}, &vespercv1.UnitListResponse{})
	decl("unit.action", "write", "unit", &vespercv1.UnitActionRequest{}, &vespercv1.UnitActionResponse{})
}

// registerSnapshotOps mirrors the four M2.3 snapshot ops into the agent op
// registry. Privilege root. create/delete take the "snapshot" lock;
// list/manifest are lockless reads.
func registerSnapshotOps(r *opregistry.Registry) {
	decl := func(name, risk, lock string, req, res proto.Message) {
		_ = r.Register(&opregistry.Spec{
			Name: name, ParamsProto: req, ResultProto: res,
			Risk: risk, Privilege: "root", LockKey: lock,
			Handler: func(ctx context.Context, m proto.Message) (proto.Message, error) {
				return nil, errors.New("snapshot op routed to rootd")
			},
		})
	}
	decl("snapshot.create", "write", "snapshot", &vespercv1.SnapshotCreateRequest{}, &vespercv1.SnapshotCreateResponse{})
	decl("snapshot.list", "read", "", &vespercv1.SnapshotListRequest{}, &vespercv1.SnapshotListResponse{})
	decl("snapshot.delete", "write", "snapshot", &vespercv1.SnapshotDeleteRequest{}, &vespercv1.SnapshotDeleteResponse{})
	decl("snapshot.manifest", "read", "", &vespercv1.SnapshotManifestRequest{}, &vespercv1.SnapshotManifestResponse{})
	decl("snapshot.recover", "write", "snapshot", &vespercv1.SnapshotRecoverRequest{}, &vespercv1.SnapshotRecoverResponse{})
	decl("snapshot.upload", "write", "snapshot", &vespercv1.SnapshotUploadRequest{}, &vespercv1.SnapshotUploadResponse{})
	decl("snapshot.s3.check", "read", "", &vespercv1.SnapshotS3CheckRequest{}, &vespercv1.SnapshotS3CheckResponse{})
}

// registerSysinfoOps mirrors the five M2.3 host-tools ops into the agent op
// registry. Privilege root. clean takes the "clean" lock; the rest are
// lockless reads.
func registerSysinfoOps(r *opregistry.Registry) {
	decl := func(name, risk, lock string, req, res proto.Message) {
		_ = r.Register(&opregistry.Spec{
			Name: name, ParamsProto: req, ResultProto: res,
			Risk: risk, Privilege: "root", LockKey: lock,
			Handler: func(ctx context.Context, m proto.Message) (proto.Message, error) {
				return nil, errors.New("sysinfo op routed to rootd")
			},
		})
	}
	decl("sysinfo.overview", "read", "", &vespercv1.SysinfoOverviewRequest{}, &vespercv1.SysinfoOverviewResponse{})
	decl("sysinfo.gpu", "read", "", &vespercv1.SysinfoGpuRequest{}, &vespercv1.SysinfoGpuResponse{})
	decl("sysinfo.disks", "read", "", &vespercv1.SysinfoDisksRequest{}, &vespercv1.SysinfoDisksResponse{})
	decl("sysinfo.network", "read", "", &vespercv1.SysinfoNetworkRequest{}, &vespercv1.SysinfoNetworkResponse{})
	decl("sysinfo.journal", "read", "", &vespercv1.SysinfoJournalRequest{}, &vespercv1.SysinfoJournalResponse{})
	decl("sysinfo.clean", "write", "clean", &vespercv1.SysinfoCleanRequest{}, &vespercv1.SysinfoCleanResponse{})
}

// registerDatabaseOps mirrors the six M2.3 database ops into the agent op
// registry. Privilege root. create/drop/dump take the "dbops" lock;
// list/databases/users are lockless reads.
func registerDatabaseOps(r *opregistry.Registry) {
	decl := func(name, risk, lock string, req, res proto.Message) {
		_ = r.Register(&opregistry.Spec{
			Name: name, ParamsProto: req, ResultProto: res,
			Risk: risk, Privilege: "root", LockKey: lock,
			Handler: func(ctx context.Context, m proto.Message) (proto.Message, error) {
				return nil, errors.New("database op routed to rootd")
			},
		})
	}
	decl("db.list", "read", "", &vespercv1.DbListRequest{}, &vespercv1.DbListResponse{})
	decl("db.databases", "read", "", &vespercv1.DbDatabasesRequest{}, &vespercv1.DbDatabasesResponse{})
	decl("db.users", "read", "", &vespercv1.DbUsersRequest{}, &vespercv1.DbUsersResponse{})
	decl("db.create", "write", "dbops", &vespercv1.DbCreateRequest{}, &vespercv1.DbCreateResponse{})
	decl("db.drop", "write", "dbops", &vespercv1.DbDropRequest{}, &vespercv1.DbDropResponse{})
	decl("db.dump", "write", "dbops", &vespercv1.DbDumpRequest{}, &vespercv1.DbDumpResponse{})
	decl("db.query", "write", "dbops", &vespercv1.DbQueryRequest{}, &vespercv1.DbQueryResponse{})
	decl("db.user.create", "write", "dbops", &vespercv1.DbUserCreateRequest{}, &vespercv1.DbUserCreateResponse{})
	decl("db.user.drop", "write", "dbops", &vespercv1.DbUserDropRequest{}, &vespercv1.DbUserDropResponse{})
	decl("db.user.grant", "write", "dbops", &vespercv1.DbUserGrantRequest{}, &vespercv1.DbUserGrantResponse{})
}

// registerSecurityOps mirrors the five M2.3 security ops into the agent op
// registry. Privilege root. sshd.action and fail2ban.action take their
// locks; sshd.config and fail2ban.status are lockless reads.
func registerSecurityOps(r *opregistry.Registry) {
	decl := func(name, risk, lock string, req, res proto.Message) {
		_ = r.Register(&opregistry.Spec{
			Name: name, ParamsProto: req, ResultProto: res,
			Risk: risk, Privilege: "root", LockKey: lock,
			Handler: func(ctx context.Context, m proto.Message) (proto.Message, error) {
				return nil, errors.New("security op routed to rootd")
			},
		})
	}
	decl("sshd.config", "read", "", &vespercv1.SshdConfigRequest{}, &vespercv1.SshdConfigResponse{})
	decl("sshd.validate", "write", "sshd", &vespercv1.SshdValidateRequest{}, &vespercv1.SshdValidateResponse{})
	decl("sshd.action", "write", "sshd", &vespercv1.SshdActionRequest{}, &vespercv1.SshdActionResponse{})
	decl("sshd.set", "write", "sshd", &vespercv1.SshdSetRequest{}, &vespercv1.SshdSetResponse{})
	decl("fail2ban.status", "read", "", &vespercv1.Fail2BanStatusRequest{}, &vespercv1.Fail2BanStatusResponse{})
	decl("fail2ban.action", "write", "fail2ban", &vespercv1.Fail2BanActionRequest{}, &vespercv1.Fail2BanActionResponse{})
	decl("cert.list", "read", "", &vespercv1.CertListRequest{}, &vespercv1.CertListResponse{})
	decl("cert.issue", "write", "certbot", &vespercv1.CertIssueRequest{}, &vespercv1.CertIssueResponse{})
	decl("fail2ban.install", "write", "fail2ban", &vespercv1.Fail2BanInstallRequest{}, &vespercv1.Fail2BanInstallResponse{})
}

// registerNginxOps mirrors the three M2.3 nginx ops into the agent op
// registry. Privilege root. action takes the "nginx" lock; status/vhosts
// are lockless reads.
func registerNginxOps(r *opregistry.Registry) {
	decl := func(name, risk, lock string, req, res proto.Message) {
		_ = r.Register(&opregistry.Spec{
			Name: name, ParamsProto: req, ResultProto: res,
			Risk: risk, Privilege: "root", LockKey: lock,
			Handler: func(ctx context.Context, m proto.Message) (proto.Message, error) {
				return nil, errors.New("nginx op routed to rootd")
			},
		})
	}
	decl("nginx.status", "read", "", &vespercv1.NginxStatusRequest{}, &vespercv1.NginxStatusResponse{})
	decl("nginx.vhosts", "read", "", &vespercv1.NginxVhostsRequest{}, &vespercv1.NginxVhostsResponse{})
	decl("nginx.action", "write", "nginx", &vespercv1.NginxActionRequest{}, &vespercv1.NginxActionResponse{})
	decl("nginx.logs", "read", "", &vespercv1.NginxLogsRequest{}, &vespercv1.NginxLogsResponse{})
	decl("nginx.logrotate", "write", "nginx", &vespercv1.NginxLogrotateRequest{}, &vespercv1.NginxLogrotateResponse{})
}

// registerSiteOps mirrors the three M2.3 site ops into the agent op
// registry. Privilege root. create/remove take the "site" lock; read is
// a lockless read.
func registerSiteOps(r *opregistry.Registry) {
	decl := func(name, risk, lock string, req, res proto.Message) {
		_ = r.Register(&opregistry.Spec{
			Name: name, ParamsProto: req, ResultProto: res,
			Risk: risk, Privilege: "root", LockKey: lock,
			Handler: func(ctx context.Context, m proto.Message) (proto.Message, error) {
				return nil, errors.New("site op routed to rootd")
			},
		})
	}
	decl("site.create", "write", "site", &vespercv1.SiteCreateRequest{}, &vespercv1.SiteCreateResponse{})
	decl("site.remove", "write", "site", &vespercv1.SiteRemoveRequest{}, &vespercv1.SiteRemoveResponse{})
	decl("site.ssl", "write", "site", &vespercv1.SiteSSLRequest{}, &vespercv1.SiteSSLResponse{})
	decl("site.ssl.off", "write", "site", &vespercv1.SiteSSLOffRequest{}, &vespercv1.SiteSSLOffResponse{})
	decl("site.update", "write", "site", &vespercv1.SiteUpdateRequest{}, &vespercv1.SiteUpdateResponse{})
	decl("site.logs", "read", "", &vespercv1.SiteLogsRequest{}, &vespercv1.SiteLogsResponse{})
	decl("site.read", "read", "", &vespercv1.SiteReadRequest{}, &vespercv1.SiteReadResponse{})
	decl("site.recycle.list", "read", "", &vespercv1.SiteRecycleListRequest{}, &vespercv1.SiteRecycleListResponse{})
	decl("site.recycle.purge", "write", "site", &vespercv1.SiteRecyclePurgeRequest{}, &vespercv1.SiteRecyclePurgeResponse{})
	decl("site.proxy", "write", "site", &vespercv1.SiteProxyRequest{}, &vespercv1.SiteProxyResponse{})
	decl("site.domains", "write", "site", &vespercv1.SiteDomainsRequest{}, &vespercv1.SiteDomainsResponse{})
	decl("site.certbot", "write", "site", &vespercv1.SiteCertbotRequest{}, &vespercv1.SiteCertbotResponse{})
}

// registerNetworkOps mirrors the two M2.3 network ops into the agent op
// registry. Privilege root. apply takes the "network" lock and requires
// force; read is a lockless read.
func registerNetworkOps(r *opregistry.Registry) {
	decl := func(name, risk, lock string, req, res proto.Message) {
		_ = r.Register(&opregistry.Spec{
			Name: name, ParamsProto: req, ResultProto: res,
			Risk: risk, Privilege: "root", LockKey: lock,
			Handler: func(ctx context.Context, m proto.Message) (proto.Message, error) {
				return nil, errors.New("network op routed to rootd")
			},
		})
	}
	decl("net.read", "read", "", &vespercv1.NetReadRequest{}, &vespercv1.NetReadResponse{})
	decl("net.apply", "write", "network", &vespercv1.NetApplyRequest{}, &vespercv1.NetApplyResponse{})
	decl("net.set", "write", "network", &vespercv1.NetSetRequest{}, &vespercv1.NetSetResponse{})
	decl("net.diff", "read", "", &vespercv1.NetDiffRequest{}, &vespercv1.NetDiffResponse{})
}

// registerHostOps mirrors the four M2.6 host ops into the agent op
// registry. Privilege root. host.set and apt.source.write take the
// "host" lock; info/sources are lockless reads.
func registerHostOps(r *opregistry.Registry) {
	decl := func(name, risk, lock string, req, res proto.Message) {
		_ = r.Register(&opregistry.Spec{
			Name: name, ParamsProto: req, ResultProto: res,
			Risk: risk, Privilege: "root", LockKey: lock,
			Handler: func(ctx context.Context, m proto.Message) (proto.Message, error) {
				return nil, errors.New("host op routed to rootd")
			},
		})
	}
	decl("host.info", "read", "", &vespercv1.HostInfoRequest{}, &vespercv1.HostInfoResponse{})
	decl("host.set", "write", "host", &vespercv1.HostSetRequest{}, &vespercv1.HostSetResponse{})
	decl("apt.sources", "read", "", &vespercv1.AptSourcesRequest{}, &vespercv1.AptSourcesResponse{})
	decl("apt.source.write", "write", "host", &vespercv1.AptSourceWriteRequest{}, &vespercv1.AptSourceWriteResponse{})
}

// registerDockerExtraOps mirrors the M2.6 docker extras into the agent op
// registry. Privilege root (the docker lane). prune takes the "docker"
// lock; dangling is a lockless read.
func registerDockerExtraOps(r *opregistry.Registry) {
	decl := func(name, risk, lock string, req, res proto.Message) {
		_ = r.Register(&opregistry.Spec{
			Name: name, ParamsProto: req, ResultProto: res,
			Risk: risk, Privilege: "root", LockKey: lock,
			Handler: func(ctx context.Context, m proto.Message) (proto.Message, error) {
				return nil, errors.New("docker op routed to rootd")
			},
		})
	}
	decl("docker.image.dangling", "read", "", &vespercv1.DockerImageDanglingRequest{}, &vespercv1.DockerImageDanglingResponse{})
	decl("docker.image.prune", "write", "docker", &vespercv1.DockerImagePruneRequest{}, &vespercv1.DockerImagePruneResponse{})
}
