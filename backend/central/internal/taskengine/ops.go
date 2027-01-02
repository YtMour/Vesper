package taskengine

import (
	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
)

// OpSpec is the central-side view of one typed op: the seven-element
// declaration minus the handler (the agent executes). The central registry
// validates params at creation and resolves risk/privilege for dispatch.
type OpSpec struct {
	Name         string
	Risk         string // read | write | destructive
	Privilege    string // agent | root
	RequestProto proto.Message
	ResultProto  proto.Message
}

// CentralOpRegistry is the P1 op table. It must stay in sync with the agent
// op registry (backend/agent/internal/ops) — the acceptance E2E is the guard.
func CentralOpRegistry() map[string]*OpSpec {
	return map[string]*OpSpec{
		"sys.info": {
			Name: "sys.info", Risk: "read", Privilege: "agent",
			RequestProto: &vespercv1.SysInfoRequest{},
			ResultProto:  &vespercv1.SysInfoResponse{},
		},
		"sys.uptime": {
			Name: "sys.uptime", Risk: "read", Privilege: "agent",
			RequestProto: &vespercv1.SysUptimeRequest{},
			ResultProto:  &vespercv1.SysUptimeResponse{},
		},
		"sys.disk": {
			Name: "sys.disk", Risk: "read", Privilege: "agent",
			RequestProto: &vespercv1.SysDiskRequest{},
			ResultProto:  &vespercv1.SysDiskResponse{},
		},
		// canary.whoami: the ADR-0011 root-Helper probe (runs inside
		// rootd, not the agent). Declared here because the central table
		// mirrors every op the dispatch API accepts.
		"canary.whoami": {
			Name: "canary.whoami", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.CanaryWhoamiRequest{},
			ResultProto:  &vespercv1.CanaryWhoamiResponse{},
		},
		// Docker op family (M2.1): privilege root — the SDK lives in
		// rootd and the socket is root-only. Risk: read (info/list/
		// inspect/stats) and write (start/stop/restart, rootd-side
		// Destructive for intent-first audit).
		"docker.info": {
			Name: "docker.info", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.DockerInfoRequest{},
			ResultProto:  &vespercv1.DockerInfoResponse{},
		},
		"docker.container.list": {
			Name: "docker.container.list", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.ContainerListRequest{},
			ResultProto:  &vespercv1.ContainerListResponse{},
		},
		"docker.container.inspect": {
			Name: "docker.container.inspect", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.ContainerInspectRequest{},
			ResultProto:  &vespercv1.ContainerInspectResponse{},
		},
		"docker.container.start": {
			Name: "docker.container.start", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.ContainerStartRequest{},
			ResultProto:  &vespercv1.ContainerActionResult{},
		},
		"docker.container.stop": {
			Name: "docker.container.stop", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.ContainerStopRequest{},
			ResultProto:  &vespercv1.ContainerActionResult{},
		},
		"docker.container.restart": {
			Name: "docker.container.restart", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.ContainerRestartRequest{},
			ResultProto:  &vespercv1.ContainerActionResult{},
		},
		"docker.container.stats": {
			Name: "docker.container.stats", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.ContainerStatsRequest{},
			ResultProto:  &vespercv1.ContainerStatsResponse{},
		},
		// M2.1.5 — full Docker surface.
		"docker.container.logs": {
			Name: "docker.container.logs", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.ContainerLogsRequest{},
			ResultProto:  &vespercv1.ContainerLogsResponse{},
		},
		"docker.container.remove": {
			Name: "docker.container.remove", Risk: "destructive", Privilege: "root",
			RequestProto: &vespercv1.ContainerRemoveRequest{},
			ResultProto:  &vespercv1.ContainerRemoveResponse{},
		},
		"docker.container.create": {
			Name: "docker.container.create", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.ContainerCreateRequest{},
			ResultProto:  &vespercv1.ContainerCreateResponse{},
		},
		"docker.image.list": {
			Name: "docker.image.list", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.ImageListRequest{},
			ResultProto:  &vespercv1.ImageListResponse{},
		},
		"docker.image.inspect": {
			Name: "docker.image.inspect", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.ImageInspectRequest{},
			ResultProto:  &vespercv1.ImageInspectResponse{},
		},
		"docker.image.pull": {
			Name: "docker.image.pull", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.ImagePullRequest{},
			ResultProto:  &vespercv1.ImagePullResponse{},
		},
		"docker.image.remove": {
			Name: "docker.image.remove", Risk: "destructive", Privilege: "root",
			RequestProto: &vespercv1.ImageRemoveRequest{},
			ResultProto:  &vespercv1.ImageRemoveResponse{},
		},
		"docker.image.tag": {
			Name: "docker.image.tag", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.ImageTagRequest{},
			ResultProto:  &vespercv1.ImageTagResponse{},
		},
		"docker.network.list": {
			Name: "docker.network.list", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.NetworkListRequest{},
			ResultProto:  &vespercv1.NetworkListResponse{},
		},
		"docker.network.inspect": {
			Name: "docker.network.inspect", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.NetworkInspectRequest{},
			ResultProto:  &vespercv1.NetworkInspectResponse{},
		},
		"docker.network.create": {
			Name: "docker.network.create", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.NetworkCreateRequest{},
			ResultProto:  &vespercv1.NetworkCreateResponse{},
		},
		"docker.network.remove": {
			Name: "docker.network.remove", Risk: "destructive", Privilege: "root",
			RequestProto: &vespercv1.NetworkRemoveRequest{},
			ResultProto:  &vespercv1.NetworkRemoveResponse{},
		},
		"docker.volume.list": {
			Name: "docker.volume.list", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.VolumeListRequest{},
			ResultProto:  &vespercv1.VolumeListResponse{},
		},
		"docker.volume.inspect": {
			Name: "docker.volume.inspect", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.VolumeInspectRequest{},
			ResultProto:  &vespercv1.VolumeInspectResponse{},
		},
		"docker.volume.create": {
			Name: "docker.volume.create", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.VolumeCreateRequest{},
			ResultProto:  &vespercv1.VolumeCreateResponse{},
		},
		"docker.volume.remove": {
			Name: "docker.volume.remove", Risk: "destructive", Privilege: "root",
			RequestProto: &vespercv1.VolumeRemoveRequest{},
			ResultProto:  &vespercv1.VolumeRemoveResponse{},
		},
		// Compose op family (M2.2): privilege root — the compose CLI runs
		// in rootd through the execx argv lane. The tenth op
		// (compose.file.read) is a Central DB read and never dispatches.
		"compose.project.list": {
			Name: "compose.project.list", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.ComposeProjectListRequest{},
			ResultProto:  &vespercv1.ComposeProjectListResponse{},
		},
		"compose.project.status": {
			Name: "compose.project.status", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.ComposeProjectStatusRequest{},
			ResultProto:  &vespercv1.ComposeProjectStatusResponse{},
		},
		"compose.project.up": {
			Name: "compose.project.up", Risk: "destructive", Privilege: "root",
			RequestProto: &vespercv1.ComposeProjectUpRequest{},
			ResultProto:  &vespercv1.ComposeActionResult{},
		},
		"compose.project.down": {
			Name: "compose.project.down", Risk: "destructive", Privilege: "root",
			RequestProto: &vespercv1.ComposeProjectDownRequest{},
			ResultProto:  &vespercv1.ComposeActionResult{},
		},
		"compose.project.restart": {
			Name: "compose.project.restart", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.ComposeProjectRestartRequest{},
			ResultProto:  &vespercv1.ComposeActionResult{},
		},
		"compose.project.pull": {
			Name: "compose.project.pull", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.ComposeProjectPullRequest{},
			ResultProto:  &vespercv1.ComposeActionResult{},
		},
		"compose.project.logs": {
			Name: "compose.project.logs", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.ComposeProjectLogsRequest{},
			ResultProto:  &vespercv1.ComposeProjectLogsResponse{},
		},
		"compose.file.write": {
			Name: "compose.file.write", Risk: "destructive", Privilege: "root",
			RequestProto: &vespercv1.ComposeFileWriteRequest{},
			ResultProto:  &vespercv1.ComposeFileWriteResponse{},
		},
		"compose.file.validate": {
			Name: "compose.file.validate", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.ComposeFileValidateRequest{},
			ResultProto:  &vespercv1.ComposeFileValidateResponse{},
		},
		// M2.3 — firewall family (declarative nftables, rootd-owned state).
		"firewall.status": {
			Name: "firewall.status", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.FirewallStatusRequest{},
			ResultProto:  &vespercv1.FirewallStatusResponse{},
		},
		"firewall.rules.list": {
			Name: "firewall.rules.list", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.FirewallRuleListRequest{},
			ResultProto:  &vespercv1.FirewallRuleListResponse{},
		},
		"firewall.rules.add": {
			Name: "firewall.rules.add", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.FirewallRuleAddRequest{},
			ResultProto:  &vespercv1.FirewallRuleAddResponse{},
		},
		"firewall.rules.remove": {
			Name: "firewall.rules.remove", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.FirewallRuleRemoveRequest{},
			ResultProto:  &vespercv1.FirewallRuleRemoveResponse{},
		},
		"firewall.apply": {
			Name: "firewall.apply", Risk: "destructive", Privilege: "root",
			RequestProto: &vespercv1.FirewallApplyRequest{},
			ResultProto:  &vespercv1.FirewallApplyResponse{},
		},
		"firewall.reset": {
			Name: "firewall.reset", Risk: "destructive", Privilege: "root",
			RequestProto: &vespercv1.FirewallResetRequest{},
			ResultProto:  &vespercv1.FirewallResetResponse{},
		},
		// M2.3 — cronjob family (rootd state + /etc/cron.d/vesper render).
		"cronjob.list": {
			Name: "cronjob.list", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.CronjobListRequest{},
			ResultProto:  &vespercv1.CronjobListResponse{},
		},
		"cronjob.create": {
			Name: "cronjob.create", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.CronjobCreateRequest{},
			ResultProto:  &vespercv1.CronjobCreateResponse{},
		},
		"cronjob.update": {
			Name: "cronjob.update", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.CronjobUpdateRequest{},
			ResultProto:  &vespercv1.CronjobUpdateResponse{},
		},
		"cronjob.toggle": {
			Name: "cronjob.toggle", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.CronjobToggleRequest{},
			ResultProto:  &vespercv1.CronjobToggleResponse{},
		},
		"cronjob.remove": {
			Name: "cronjob.remove", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.CronjobRemoveRequest{},
			ResultProto:  &vespercv1.CronjobRemoveResponse{},
		},
		"cronjob.run": {
			Name: "cronjob.run", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.CronjobRunRequest{},
			ResultProto:  &vespercv1.CronjobRunResponse{},
		},
		"cronjob.logs": {
			Name: "cronjob.logs", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.CronjobLogsRequest{},
			ResultProto:  &vespercv1.CronjobLogsResponse{},
		},
		// M2.3 — file manager family (whole filesystem, root-level).
		"file.list": {
			Name: "file.list", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.FileListRequest{},
			ResultProto:  &vespercv1.FileListResponse{},
		},
		"file.stat": {
			Name: "file.stat", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.FileStatRequest{},
			ResultProto:  &vespercv1.FileStatResponse{},
		},
		"file.read": {
			Name: "file.read", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.FileReadRequest{},
			ResultProto:  &vespercv1.FileReadResponse{},
		},
		"file.write": {
			Name: "file.write", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.FileWriteRequest{},
			ResultProto:  &vespercv1.FileWriteResponse{},
		},
		"file.mkdir": {
			Name: "file.mkdir", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.FileMkdirRequest{},
			ResultProto:  &vespercv1.FileMkdirResponse{},
		},
		"file.remove": {
			Name: "file.remove", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.FileRemoveRequest{},
			ResultProto:  &vespercv1.FileRemoveResponse{},
		},
		"file.move": {
			Name: "file.move", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.FileMoveRequest{},
			ResultProto:  &vespercv1.FileMoveResponse{},
		},
		"file.share": {
			Name: "file.share", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.FileShareRequest{},
			ResultProto:  &vespercv1.FileShareResponse{},
		},
		"file.history.list": {
			Name: "file.history.list", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.FileHistoryListRequest{},
			ResultProto:  &vespercv1.FileHistoryListResponse{},
		},
		"file.history.restore": {
			Name: "file.history.restore", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.FileHistoryRestoreRequest{},
			ResultProto:  &vespercv1.FileHistoryRestoreResponse{},
		},
		"sysinfo.gpu": {
			Name: "sysinfo.gpu", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.SysinfoGpuRequest{},
			ResultProto:  &vespercv1.SysinfoGpuResponse{},
		},
		"file.copy": {
			Name: "file.copy", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.FileCopyRequest{},
			ResultProto:  &vespercv1.FileCopyResponse{},
		},
		"file.chmod": {
			Name: "file.chmod", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.FileChmodRequest{},
			ResultProto:  &vespercv1.FileChmodResponse{},
		},
		"file.chown": {
			Name: "file.chown", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.FileChownRequest{},
			ResultProto:  &vespercv1.FileChownResponse{},
		},
		"file.compress": {
			Name: "file.compress", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.FileCompressRequest{},
			ResultProto:  &vespercv1.FileCompressResponse{},
		},
		"file.decompress": {
			Name: "file.decompress", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.FileDecompressRequest{},
			ResultProto:  &vespercv1.FileDecompressResponse{},
		},
		"file.upload": {
			Name: "file.upload", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.FileUploadRequest{},
			ResultProto:  &vespercv1.FileUploadResponse{},
		},
		"file.download": {
			Name: "file.download", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.FileDownloadRequest{},
			ResultProto:  &vespercv1.FileDownloadResponse{},
		},
		"file.recycle": {
			Name: "file.recycle", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.FileRecycleRequest{},
			ResultProto:  &vespercv1.FileRecycleResponse{},
		},
		"file.recycle.list": {
			Name: "file.recycle.list", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.FileRecycleListRequest{},
			ResultProto:  &vespercv1.FileRecycleListResponse{},
		},
		"file.recycle.purge": {
			Name: "file.recycle.purge", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.FileRecyclePurgeRequest{},
			ResultProto:  &vespercv1.FileRecyclePurgeResponse{},
		},
		// M2.3 — process & unit family (/proc, ss, systemctl).
		"process.list": {
			Name: "process.list", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.ProcessListRequest{},
			ResultProto:  &vespercv1.ProcessListResponse{},
		},
		"process.ports": {
			Name: "process.ports", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.ProcessPortsRequest{},
			ResultProto:  &vespercv1.ProcessPortsResponse{},
		},
		"process.info": {
			Name: "process.info", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.ProcessInfoRequest{},
			ResultProto:  &vespercv1.ProcessInfoResponse{},
		},
		"process.kill": {
			Name: "process.kill", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.ProcessKillRequest{},
			ResultProto:  &vespercv1.ProcessKillResponse{},
		},
		"unit.list": {
			Name: "unit.list", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.UnitListRequest{},
			ResultProto:  &vespercv1.UnitListResponse{},
		},
		"unit.action": {
			Name: "unit.action", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.UnitActionRequest{},
			ResultProto:  &vespercv1.UnitActionResponse{},
		},
		// M2.3 — snapshot family (stamp dirs, manifest last, MAC signed).
		"snapshot.create": {
			Name: "snapshot.create", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.SnapshotCreateRequest{},
			ResultProto:  &vespercv1.SnapshotCreateResponse{},
		},
		"snapshot.list": {
			Name: "snapshot.list", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.SnapshotListRequest{},
			ResultProto:  &vespercv1.SnapshotListResponse{},
		},
		"snapshot.delete": {
			Name: "snapshot.delete", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.SnapshotDeleteRequest{},
			ResultProto:  &vespercv1.SnapshotDeleteResponse{},
		},
		"snapshot.manifest": {
			Name: "snapshot.manifest", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.SnapshotManifestRequest{},
			ResultProto:  &vespercv1.SnapshotManifestResponse{},
		},
		"snapshot.recover": {
			Name: "snapshot.recover", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.SnapshotRecoverRequest{},
			ResultProto:  &vespercv1.SnapshotRecoverResponse{},
		},
		"snapshot.upload": {
			Name: "snapshot.upload", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.SnapshotUploadRequest{},
			ResultProto:  &vespercv1.SnapshotUploadResponse{},
		},
		"snapshot.s3.check": {
			Name: "snapshot.s3.check", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.SnapshotS3CheckRequest{},
			ResultProto:  &vespercv1.SnapshotS3CheckResponse{},
		},
		// M2.3 — host-tools family (overview/disks/network/journal/clean).
		"sysinfo.overview": {
			Name: "sysinfo.overview", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.SysinfoOverviewRequest{},
			ResultProto:  &vespercv1.SysinfoOverviewResponse{},
		},
		"sysinfo.disks": {
			Name: "sysinfo.disks", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.SysinfoDisksRequest{},
			ResultProto:  &vespercv1.SysinfoDisksResponse{},
		},
		"sysinfo.network": {
			Name: "sysinfo.network", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.SysinfoNetworkRequest{},
			ResultProto:  &vespercv1.SysinfoNetworkResponse{},
		},
		"sysinfo.journal": {
			Name: "sysinfo.journal", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.SysinfoJournalRequest{},
			ResultProto:  &vespercv1.SysinfoJournalResponse{},
		},
		"sysinfo.clean": {
			Name: "sysinfo.clean", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.SysinfoCleanRequest{},
			ResultProto:  &vespercv1.SysinfoCleanResponse{},
		},
		// M2.3 batch 2 — database family (detection + databases/users/create/
		// drop/dump through the CLIs).
		"db.list": {
			Name: "db.list", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.DbListRequest{},
			ResultProto:  &vespercv1.DbListResponse{},
		},
		"db.databases": {
			Name: "db.databases", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.DbDatabasesRequest{},
			ResultProto:  &vespercv1.DbDatabasesResponse{},
		},
		"db.users": {
			Name: "db.users", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.DbUsersRequest{},
			ResultProto:  &vespercv1.DbUsersResponse{},
		},
		"db.create": {
			Name: "db.create", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.DbCreateRequest{},
			ResultProto:  &vespercv1.DbCreateResponse{},
		},
		"db.drop": {
			Name: "db.drop", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.DbDropRequest{},
			ResultProto:  &vespercv1.DbDropResponse{},
		},
		"db.dump": {
			Name: "db.dump", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.DbDumpRequest{},
			ResultProto:  &vespercv1.DbDumpResponse{},
		},
		"db.query": {
			Name: "db.query", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.DbQueryRequest{},
			ResultProto:  &vespercv1.DbQueryResponse{},
		},
		"db.user.create": {
			Name: "db.user.create", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.DbUserCreateRequest{},
			ResultProto:  &vespercv1.DbUserCreateResponse{},
		},
		"db.user.drop": {
			Name: "db.user.drop", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.DbUserDropRequest{},
			ResultProto:  &vespercv1.DbUserDropResponse{},
		},
		"db.user.grant": {
			Name: "db.user.grant", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.DbUserGrantRequest{},
			ResultProto:  &vespercv1.DbUserGrantResponse{},
		},
		// M2.3 batch 3 — security family (sshd config/validate/action +
		// fail2ban status/action).
		"sshd.config": {
			Name: "sshd.config", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.SshdConfigRequest{},
			ResultProto:  &vespercv1.SshdConfigResponse{},
		},
		"sshd.validate": {
			Name: "sshd.validate", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.SshdValidateRequest{},
			ResultProto:  &vespercv1.SshdValidateResponse{},
		},
		"sshd.action": {
			Name: "sshd.action", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.SshdActionRequest{},
			ResultProto:  &vespercv1.SshdActionResponse{},
		},
		"sshd.set": {
			Name: "sshd.set", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.SshdSetRequest{},
			ResultProto:  &vespercv1.SshdSetResponse{},
		},
		"fail2ban.status": {
			Name: "fail2ban.status", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.Fail2BanStatusRequest{},
			ResultProto:  &vespercv1.Fail2BanStatusResponse{},
		},
		"fail2ban.action": {
			Name: "fail2ban.action", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.Fail2BanActionRequest{},
			ResultProto:  &vespercv1.Fail2BanActionResponse{},
		},
		"cert.list": {
			Name: "cert.list", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.CertListRequest{},
			ResultProto:  &vespercv1.CertListResponse{},
		},
		"cert.issue": {
			Name: "cert.issue", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.CertIssueRequest{},
			ResultProto:  &vespercv1.CertIssueResponse{},
		},
		"fail2ban.install": {
			Name: "fail2ban.install", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.Fail2BanInstallRequest{},
			ResultProto:  &vespercv1.Fail2BanInstallResponse{},
		},
		// M2.3 batch 4 — nginx family (status/vhosts/action, the site
		// surface's first slice).
		"nginx.status": {
			Name: "nginx.status", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.NginxStatusRequest{},
			ResultProto:  &vespercv1.NginxStatusResponse{},
		},
		"nginx.vhosts": {
			Name: "nginx.vhosts", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.NginxVhostsRequest{},
			ResultProto:  &vespercv1.NginxVhostsResponse{},
		},
		"nginx.action": {
			Name: "nginx.action", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.NginxActionRequest{},
			ResultProto:  &vespercv1.NginxActionResponse{},
		},
		// M2.3 batch 5 — site family (vhost create/remove/read).
		"site.create": {
			Name: "site.create", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.SiteCreateRequest{},
			ResultProto:  &vespercv1.SiteCreateResponse{},
		},
		"site.remove": {
			Name: "site.remove", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.SiteRemoveRequest{},
			ResultProto:  &vespercv1.SiteRemoveResponse{},
		},
		"site.read": {
			Name: "site.read", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.SiteReadRequest{},
			ResultProto:  &vespercv1.SiteReadResponse{},
		},
		"site.recycle.list": {
			Name: "site.recycle.list", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.SiteRecycleListRequest{},
			ResultProto:  &vespercv1.SiteRecycleListResponse{},
		},
		"site.recycle.purge": {
			Name: "site.recycle.purge", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.SiteRecyclePurgeRequest{},
			ResultProto:  &vespercv1.SiteRecyclePurgeResponse{},
		},
		"site.proxy": {
			Name: "site.proxy", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.SiteProxyRequest{},
			ResultProto:  &vespercv1.SiteProxyResponse{},
		},
		"site.domains": {
			Name: "site.domains", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.SiteDomainsRequest{},
			ResultProto:  &vespercv1.SiteDomainsResponse{},
		},
		"site.certbot": {
			Name: "site.certbot", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.SiteCertbotRequest{},
			ResultProto:  &vespercv1.SiteCertbotResponse{},
		},
		"nginx.logs": {
			Name: "nginx.logs", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.NginxLogsRequest{},
			ResultProto:  &vespercv1.NginxLogsResponse{},
		},
		"nginx.logrotate": {
			Name: "nginx.logrotate", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.NginxLogrotateRequest{},
			ResultProto:  &vespercv1.NginxLogrotateResponse{},
		},
		"site.update": {
			Name: "site.update", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.SiteUpdateRequest{},
			ResultProto:  &vespercv1.SiteUpdateResponse{},
		},
		"site.logs": {
			Name: "site.logs", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.SiteLogsRequest{},
			ResultProto:  &vespercv1.SiteLogsResponse{},
		},
		"site.ssl": {
			Name: "site.ssl", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.SiteSSLRequest{},
			ResultProto:  &vespercv1.SiteSSLResponse{},
		},
		"site.ssl.off": {
			Name: "site.ssl.off", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.SiteSSLOffRequest{},
			ResultProto:  &vespercv1.SiteSSLOffResponse{},
		},
		// M2.3 batch 9 — network family (netplan read/apply).
		"net.read": {
			Name: "net.read", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.NetReadRequest{},
			ResultProto:  &vespercv1.NetReadResponse{},
		},
		"net.apply": {
			Name: "net.apply", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.NetApplyRequest{},
			ResultProto:  &vespercv1.NetApplyResponse{},
		},
		// M2.6 batch 2 — host family (hostname/timezone + apt sources).
		"host.info": {
			Name: "host.info", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.HostInfoRequest{},
			ResultProto:  &vespercv1.HostInfoResponse{},
		},
		"host.set": {
			Name: "host.set", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.HostSetRequest{},
			ResultProto:  &vespercv1.HostSetResponse{},
		},
		"apt.sources": {
			Name: "apt.sources", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.AptSourcesRequest{},
			ResultProto:  &vespercv1.AptSourcesResponse{},
		},
		"apt.source.write": {
			Name: "apt.source.write", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.AptSourceWriteRequest{},
			ResultProto:  &vespercv1.AptSourceWriteResponse{},
		},
		// M2.6 batch 3 — docker extras (dangling detection + prune).
		"docker.image.dangling": {
			Name: "docker.image.dangling", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.DockerImageDanglingRequest{},
			ResultProto:  &vespercv1.DockerImageDanglingResponse{},
		},
		"docker.image.prune": {
			Name: "docker.image.prune", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.DockerImagePruneRequest{},
			ResultProto:  &vespercv1.DockerImagePruneResponse{},
		},
		"net.set": {
			Name: "net.set", Risk: "write", Privilege: "root",
			RequestProto: &vespercv1.NetSetRequest{},
			ResultProto:  &vespercv1.NetSetResponse{},
		},
		"net.diff": {
			Name: "net.diff", Risk: "read", Privilege: "root",
			RequestProto: &vespercv1.NetDiffRequest{},
			ResultProto:  &vespercv1.NetDiffResponse{},
		},
		// canary.mark: the safe root WRITE op — appends one JSON line to
		// canary-marks.jsonl (append-only). Destructive risk class so the
		// dispatch rides intent-first + admission + reserve (ADR-0011).
		"canary.mark": {
			Name: "canary.mark", Risk: "destructive", Privilege: "root",
			RequestProto: &vespercv1.CanaryMarkRequest{},
			ResultProto:  &vespercv1.CanaryMarkResponse{},
		},
	}
}
