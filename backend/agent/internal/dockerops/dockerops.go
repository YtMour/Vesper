// Package dockerops is the rootd-side Docker Engine surface (M2.1,
// PHASE2_DOCKER_DESIGN Part A). The Docker socket is opened ONLY here — the
// low-privilege agent process never imports the SDK and is never in the
// docker group (SECURITY_DESIGN §2 / ADR-0011). rootd handlers call the
// Backend interface; the SDK implementation is the sole production backend
// and every test injects a fake.
//
// Error contract: every failure leaves the package as a *CodeError carrying
// a stable code (docker_daemon_unavailable / container_not_found /
// validation_failed / docker_timeout / docker_conflict / docker_error) that
// rootd copies into PrivilegedResponse.error_code. The SDK layer maps raw
// client errors onto those codes once, at the boundary; handlers above
// never string-match.
package dockerops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"runtime"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
)

// Typed error codes (PrivilegedResponse.error_code values).
const (
	CodeDaemonDown = "docker_daemon_unavailable"
	CodeNotFound   = "container_not_found"
	CodeInvalid    = "validation_failed"
	CodeTimeout    = "docker_timeout"
	CodeConflict   = "docker_conflict"
	CodeInternal   = "docker_error"
)

// CodeError is the package's typed error. VesperErrorCode() lets rootd's
// Invoke copy the code into the response instead of the generic "internal".
type CodeError struct {
	Code string
	Msg  string
	Err  error
}

func (e *CodeError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Msg, e.Err)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Msg)
}

func (e *CodeError) Unwrap() error { return e.Err }

// VesperErrorCode implements the rootd-side coded-error interface.
func (e *CodeError) VesperErrorCode() string { return e.Code }

// codedError is the interface rootd's Invoke unwraps.
type codedError interface{ VesperErrorCode() string }

// ErrorCode extracts the typed code from an error chain ("" = no code).
func ErrorCode(err error) string {
	var ce codedError
	if errors.As(err, &ce) {
		return ce.VesperErrorCode()
	}
	return ""
}

// ---- domain types -----------------------------------------------------------

// DockerInfo is the daemon liveness snapshot.
type DockerInfo struct {
	Version           string
	ContainersTotal   int64
	ContainersRunning int64
	Images            int64
	Driver            string
}

// ContainerSummary is one list-view row.
type ContainerSummary struct {
	ID      string
	Names   []string
	Image   string
	State   string
	Status  string
	Ports   []string
	Created int64
}

// Stats is one resource snapshot (docker CLI formulas).
type Stats struct {
	CPUPct   float64
	MemUsage int64
	MemLimit int64
	MemPct   float64
	RXBytes  int64
	TXBytes  int64
	PIDs     int64
}

// InspectDTO is the Vesper field-whitelist projection of the docker
// inspect blob (P0 review). The raw JSON — which carries Config.Env
// (DB passwords, tokens), the full HostConfig privilege surface, Mounts
// host paths and NetworkSettings internals — is projected HERE, inside
// rootd, at the trust boundary. Nothing sensitive travels further down the
// chain (agent → central task result → REST), so no redaction layer can be
// forgotten downstream.
//
// Mounts keep source/destination (host paths are the operational point of
// the view); Config.Env, Config.Labels, Config.User, HostConfig, Mounts
// (raw) and NetworkSettings (raw) are deliberately dropped.
type InspectDTO struct {
	ID            string
	Name          string
	Image         string
	ImageID       string
	State         string
	Status        string
	StartedAt     int64
	FinishedAt    int64
	ExitCode      int64
	RestartPolicy string
	Cmd           []string
	Args          []string
	Entrypoint    string
	WorkingDir    string
	Ports         []string
	Mounts        []InspectMount
	Networks      []InspectNetwork
	Created       int64
	Platform      string
}

// InspectMount is one whitelisted mount row.
type InspectMount struct {
	Type        string // bind|volume|tmpfs
	Name        string
	Source      string
	Destination string
	Mode        string // rw|ro
}

// InspectNetwork is one whitelisted network row.
type InspectNetwork struct {
	Name      string
	NetworkID string
	IPAddress string
}

// Backend is the dockerops surface rootd handlers drive. The SDK client is
// one implementation; tests inject fakes.
type Backend interface {
	Info(ctx context.Context) (DockerInfo, error)
	List(ctx context.Context, all bool) ([]ContainerSummary, error)
	Inspect(ctx context.Context, target string) (dto *InspectDTO, containerID string, err error)
	Start(ctx context.Context, target string) (state string, already bool, err error)
	Stop(ctx context.Context, target string, timeoutSec int64) (state string, already bool, err error)
	Restart(ctx context.Context, target string, timeoutSec int64) (state string, err error)
	Stats(ctx context.Context, target string) (Stats, error)
	// M2.1.5 — the full container surface.
	Logs(ctx context.Context, target string, tail int64, timestamps bool) (LogsResult, error)
	ContainerRemove(ctx context.Context, target string, force, removeVolumes bool) error
	ContainerCreate(ctx context.Context, spec ContainerSpec) (string, error)
	ImageList(ctx context.Context, all bool) ([]ImageSummary, error)
	ImageInspect(ctx context.Context, target string) (*ImageDTO, error)
	ImagePull(ctx context.Context, ref string, timeoutSec int64) (string, error)
	ImageRemove(ctx context.Context, target string, force bool) ([]string, error)
	ImageTag(ctx context.Context, source, repo, tag string) error
	NetworkList(ctx context.Context) ([]NetworkSummary, error)
	NetworkInspect(ctx context.Context, target string) (*NetworkDTO, error)
	NetworkCreate(ctx context.Context, name, driver, subnet string) (string, error)
	NetworkRemove(ctx context.Context, target string) error
	VolumeList(ctx context.Context) ([]VolumeSummary, error)
	VolumeInspect(ctx context.Context, target string) (*VolumeSummary, error)
	VolumeCreate(ctx context.Context, name string) (*VolumeSummary, error)
	VolumeRemove(ctx context.Context, target string, force bool) error
	// M2.6 — dangling image detection + prune.
	ImageDangling(ctx context.Context) ([]ImageSummary, int64, error)
	ImagePrune(ctx context.Context) (int64, []string, error)
}

// ---- validation (rootd-authoritative) ----------------------------------------

// targetRe is the container name/id whitelist: docker's own name charset
// (alnum plus . _ -). Slashes, spaces, metachars, empty and oversized values
// all fail; the check is pure (no SDK, no daemon) and runs in rootd BEFORE
// any socket call.
var targetRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

// ValidateTarget rejects anything that is not a plausible container name or
// id prefix.
func ValidateTarget(s string) error {
	if s == "" {
		return &CodeError{Code: CodeInvalid, Msg: "target: empty"}
	}
	if len(s) > 128 {
		return &CodeError{Code: CodeInvalid, Msg: "target: longer than 128 bytes"}
	}
	if !targetRe.MatchString(s) {
		return &CodeError{Code: CodeInvalid, Msg: fmt.Sprintf("target: %q not in docker name charset", s)}
	}
	return nil
}

// ValidateTimeout bounds the graceful-stop timeout (docker clamps at 0;
// absurd values are operator mistakes worth rejecting).
func ValidateTimeout(sec int64) error {
	if sec < 0 || sec > 3600 {
		return &CodeError{Code: CodeInvalid, Msg: fmt.Sprintf("timeout: %d seconds out of [0, 3600]", sec)}
	}
	return nil
}

// ---- SDK backend ---------------------------------------------------------------

// SDKBackend drives the Docker Engine over the unix socket. Constructed once
// in rootd's assembly; the client holds no connection until the first call,
// so a missing socket surfaces as CodeDaemonDown on the first op, not at
// startup.
type SDKBackend struct {
	cli *client.Client
}

// NewSDKBackend builds the production backend against the given socket path.
func NewSDKBackend(sockPath string) (*SDKBackend, error) {
	cli, err := client.NewClientWithOpts(
		client.WithHost("unix://"+sockPath),
		client.WithAPIVersionNegotiation(),
	)
	if err != nil {
		return nil, &CodeError{Code: CodeInternal, Msg: "docker client", Err: err}
	}
	return &SDKBackend{cli: cli}, nil
}

func (b *SDKBackend) Info(ctx context.Context) (DockerInfo, error) {
	info, err := b.cli.Info(ctx)
	if err != nil {
		return DockerInfo{}, mapSDKError("info", err)
	}
	return DockerInfo{
		Version:           info.ServerVersion,
		ContainersTotal:   int64(info.Containers),
		ContainersRunning: int64(info.ContainersRunning),
		Images:            int64(info.Images),
		Driver:            info.Driver,
	}, nil
}

func (b *SDKBackend) List(ctx context.Context, all bool) ([]ContainerSummary, error) {
	rows, err := b.cli.ContainerList(ctx, container.ListOptions{All: all})
	if err != nil {
		return nil, mapSDKError("list", err)
	}
	out := make([]ContainerSummary, 0, len(rows))
	for _, c := range rows {
		names := make([]string, 0, len(c.Names))
		for _, n := range c.Names {
			names = append(names, strings.TrimPrefix(n, "/"))
		}
		ports := make([]string, 0, len(c.Ports))
		for _, p := range c.Ports {
			ports = append(ports, formatPort(p))
		}
		out = append(out, ContainerSummary{
			ID: shortID(c.ID), Names: names, Image: c.Image,
			State: c.State, Status: c.Status, Ports: ports, Created: c.Created,
		})
	}
	return out, nil
}

func (b *SDKBackend) Inspect(ctx context.Context, target string) (*InspectDTO, string, error) {
	insp, err := b.cli.ContainerInspect(ctx, target)
	if err != nil {
		return nil, "", mapSDKError("inspect", err)
	}
	return ProjectInspect(&insp), insp.ID, nil
}

// ProjectInspect is the whitelist projection, exported so the tests drive
// it with a synthetic InspectResponse (unit-testable without a daemon).
//
// The 256KB-cap story changed with the DTO: the raw blob never leaves
// rootd anymore, so there is nothing to cap downstream — an oversized
// Config.Env or HostConfig inflates only rootd-local memory during decode.
// The projection reads whitelisted fields only; everything sensitive is
// dropped AT the trust boundary.
func ProjectInspect(insp *container.InspectResponse) *InspectDTO {
	dto := &InspectDTO{
		ID:       insp.ID,
		Name:     strings.TrimPrefix(insp.Name, "/"),
		Platform: insp.Platform,
		ImageID:  insp.Image,
	}
	if ts, err := time.Parse(time.RFC3339Nano, insp.Created); err == nil {
		dto.Created = ts.Unix()
	}
	if insp.Config != nil {
		// Final review: Config.Cmd/Args/Entrypoint are NOT projected —
		// startup arguments routinely carry --password=secret, --token,
		// --api-key and DATABASE_URL postgres://user:pass@host values,
		// and the DTO is readable by plain docker:read users. WorkingDir
		// is a path, not a secret, and stays.
		dto.Image = insp.Config.Image
		dto.WorkingDir = insp.Config.WorkingDir
	}
	if insp.State != nil {
		dto.State = insp.State.Status
		dto.Status = insp.State.Status
		dto.ExitCode = int64(insp.State.ExitCode)
		if insp.State.StartedAt != "" && !strings.HasPrefix(insp.State.StartedAt, "0001-01-01") {
			if ts, err := time.Parse(time.RFC3339Nano, insp.State.StartedAt); err == nil {
				dto.StartedAt = ts.Unix()
			}
		}
		// Docker writes the zero time for never-finished; keep 0.
		if insp.State.FinishedAt != "" && !strings.HasPrefix(insp.State.FinishedAt, "0001-01-01") {
			if ts, err := time.Parse(time.RFC3339Nano, insp.State.FinishedAt); err == nil {
				dto.FinishedAt = ts.Unix()
			}
		}
	}
	if insp.HostConfig != nil {
		dto.RestartPolicy = string(insp.HostConfig.RestartPolicy.Name)
		for port, bindings := range insp.HostConfig.PortBindings {
			for _, b2 := range bindings {
				host := b2.HostPort
				if host == "" {
					host = " "
				}
				dto.Ports = append(dto.Ports, host+":"+string(port))
			}
		}
	}
	for _, m := range insp.Mounts {
		mode := "rw"
		if !m.RW {
			mode = "ro"
		}
		dto.Mounts = append(dto.Mounts, InspectMount{
			Type: string(m.Type), Name: m.Name, Source: m.Source,
			Destination: m.Destination, Mode: mode,
		})
	}
	if insp.NetworkSettings != nil {
		for name, nw := range insp.NetworkSettings.Networks {
			dto.Networks = append(dto.Networks, InspectNetwork{
				Name: name, NetworkID: nw.NetworkID, IPAddress: nw.IPAddress,
			})
		}
	}
	return dto
}

func (b *SDKBackend) Start(ctx context.Context, target string) (string, bool, error) {
	// Final review: already=true comes from the PRE-CHECK only. A 409 on
	// start ("already started" race) surfaces as docker_conflict with its
	// diagnostic — the caller re-reads state. Only stop absorbs no-ops,
	// and even there only after a confirming re-inspect.
	if state, running, err := b.currentState(ctx, target); err == nil && running {
		return state, true, nil
	}
	if err := b.cli.ContainerStart(ctx, target, container.StartOptions{}); err != nil {
		return "", false, mapSDKError("start", err)
	}
	state, _, _ := b.currentState(ctx, target)
	return state, false, nil
}

func (b *SDKBackend) Stop(ctx context.Context, target string, timeoutSec int64) (string, bool, error) {
	if state, running, err := b.currentState(ctx, target); err == nil && !running {
		return state, true, nil // stopped/created: no-op success
	}
	opts := container.StopOptions{}
	if timeoutSec > 0 {
		t := int(timeoutSec)
		opts.Timeout = &t
	}
	if err := b.cli.ContainerStop(ctx, target, opts); err != nil {
		mapped := mapSDKError("stop", err)
		if dockeropsCode(mapped) == CodeConflict {
			// 304 Not Modified / 409 already-stopped: the daemon claims
			// the container is not running. FINAL REVIEW rule: that claim
			// is not proof — re-inspect and confirm the target state
			// before returning already. Unconfirmed → the typed conflict
			// with its diagnostic survives (unknown conflicts stay
			// diagnosable). Note: the docker client swallows 304 into
			// success (checkResponseErr: status < 400 → nil), so a
			// swallowed 304 lands on the success path below, which
			// re-inspects for the state value anyway.
			if state, running, cerr := b.currentState(ctx, target); cerr == nil && !running {
				return state, true, nil
			}
		}
		return "", false, mapped
	}
	state, _, _ := b.currentState(ctx, target)
	return state, false, nil
}

func (b *SDKBackend) Restart(ctx context.Context, target string, timeoutSec int64) (string, error) {
	opts := container.StopOptions{}
	if timeoutSec > 0 {
		t := int(timeoutSec)
		opts.Timeout = &t
	}
	if err := b.cli.ContainerRestart(ctx, target, opts); err != nil {
		return "", mapSDKError("restart", err)
	}
	state, _, _ := b.currentState(ctx, target)
	return state, nil
}

func (b *SDKBackend) Stats(ctx context.Context, target string) (Stats, error) {
	resp, err := b.cli.ContainerStatsOneShot(ctx, target)
	if err != nil {
		return Stats{}, mapSDKError("stats", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return Stats{}, &CodeError{Code: CodeInternal, Msg: "stats read", Err: err}
	}
	return computeStats(body)
}

// currentState returns (state, isRunning) for a container.
func (b *SDKBackend) currentState(ctx context.Context, target string) (string, bool, error) {
	insp, err := b.cli.ContainerInspect(ctx, target)
	if err != nil {
		return "", false, mapSDKError("state", err)
	}
	return insp.State.Status, insp.State.Status == "running", nil
}

// ---- error mapping ---------------------------------------------------------------

// mapSDKError converts a raw SDK/client error into the typed contract.
//
// Priority (P1 review: typed first, strings last):
//  1. ctx deadline/cancel → docker_timeout;
//  2. containerd errdefs predicates — the client wraps HTTP statuses into
//     errdef errors (404→IsNotFound, 409→IsConflict, 304→IsNotModified),
//     so not-found/conflict/no-op are TYPED decisions, not string matches;
//  3. daemon-down dial shapes — go-connections dial errors carry no type
//     (plain fmt.Errorf at the socket layer), so the socket-missing /
//     refused / permission-denied family stays a documented string check;
//  4. everything else → docker_error with the raw cause wrapped.
func mapSDKError(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return &CodeError{Code: CodeTimeout, Msg: op + ": deadline exceeded", Err: err}
	}
	switch {
	case cerrdefs.IsNotFound(err):
		return &CodeError{Code: CodeNotFound, Msg: op, Err: err}
	case cerrdefs.IsConflict(err), cerrdefs.IsNotModified(err):
		return &CodeError{Code: CodeConflict, Msg: op, Err: err}
	}
	low := strings.ToLower(err.Error())
	switch {
	case strings.Contains(low, "no such container"),
		strings.Contains(low, "no such id"),
		strings.Contains(low, "code=404"):
		return &CodeError{Code: CodeNotFound, Msg: op, Err: err}
	case strings.Contains(low, "no such file or directory"),
		strings.Contains(low, "connection refused"),
		strings.Contains(low, "permission denied"),
		strings.Contains(low, "dial unix"),
		strings.Contains(low, "cannot connect to the docker daemon"):
		return &CodeError{Code: CodeDaemonDown, Msg: op, Err: err}
	case strings.Contains(low, "already started"),
		strings.Contains(low, "already stopped"),
		strings.Contains(low, "code=409"),
		strings.Contains(low, "not modified"):
		return &CodeError{Code: CodeConflict, Msg: op, Err: err}
	default:
		return &CodeError{Code: CodeInternal, Msg: op, Err: err}
	}
}

// dockeropsCode is mapSDKError's counterpart: the code of a mapped error.
func dockeropsCode(err error) string { return ErrorCode(err) }

// ---- stats math (docker CLI formulas) ----------------------------------------------

// computeStats decodes a one-shot StatsJSON body and applies the CLI's cpu
// percent formula (container cpu delta over system cpu delta, scaled by
// online CPUs) and the cache-corrected memory percent.
func computeStats(body []byte) (Stats, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return Stats{}, &CodeError{Code: CodeInternal, Msg: "stats decode", Err: err}
	}

	var cpu, precpu struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemUsage uint64 `json:"system_cpu_usage"`
	}
	if v, ok := raw["cpu_stats"]; ok {
		if err := json.Unmarshal(v, &cpu); err != nil {
			return Stats{}, &CodeError{Code: CodeInternal, Msg: "stats cpu", Err: err}
		}
	}
	if v, ok := raw["precpu_stats"]; ok {
		_ = json.Unmarshal(v, &precpu)
	}

	var mem struct {
		Usage        uint64 `json:"usage"`
		MaxLimit     uint64 `json:"limit"`
		Cache        uint64 `json:"cache"`
		InactiveFile uint64 `json:"inactive_file"`
	}
	if v, ok := raw["memory_stats"]; ok {
		_ = json.Unmarshal(v, &mem)
	}

	var out Stats
	if v, ok := raw["networks"]; ok {
		var nets map[string]struct {
			RX uint64 `json:"rx"`
			TX uint64 `json:"tx"`
		}
		if err := json.Unmarshal(v, &nets); err == nil {
			for _, n := range nets {
				out.RXBytes += int64(n.RX)
				out.TXBytes += int64(n.TX)
			}
		}
	}
	if v, ok := raw["pids_stats"]; ok {
		var ps struct {
			Current uint64 `json:"current"`
		}
		if err := json.Unmarshal(v, &ps); err == nil {
			out.PIDs = int64(ps.Current)
		}
	}

	// CPU percent (CLI formula: delta over delta, scaled by online CPUs).
	cpuDelta := float64(cpu.CPUUsage.TotalUsage - precpu.CPUUsage.TotalUsage)
	sysDelta := float64(cpu.SystemUsage - precpu.SystemUsage)
	if cpuDelta > 0 && sysDelta > 0 {
		out.CPUPct = cpuDelta / sysDelta * float64(runtime.NumCPU()) * 100.0
	}

	// Memory percent (cache-corrected, CLI formula).
	usage := mem.Usage
	if usage > mem.Cache {
		usage -= mem.Cache
	}
	if mem.InactiveFile > 0 && usage > mem.InactiveFile {
		usage -= mem.InactiveFile
	}
	out.MemUsage = int64(usage)
	out.MemLimit = int64(mem.MaxLimit)
	if mem.MaxLimit > 0 {
		out.MemPct = float64(usage) / float64(mem.MaxLimit) * 100.0
	}
	return out, nil
}

// ---- small helpers ---------------------------------------------------------------

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func formatPort(p container.Port) string {
	if p.PublicPort == 0 {
		return fmt.Sprintf("%d/%s", p.PrivatePort, p.Type)
	}
	host := p.IP
	if host == "" {
		host = "0.0.0.0"
	}
	return fmt.Sprintf("%s:%d->%d/%s", host, p.PublicPort, p.PrivatePort, p.Type)
}
