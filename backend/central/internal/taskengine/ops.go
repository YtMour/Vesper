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
