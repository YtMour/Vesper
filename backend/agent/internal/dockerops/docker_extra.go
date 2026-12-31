// docker_extra.go — M2.1.5: the full Docker surface on the dockerops
// Backend (images / networks / volumes + container logs/remove/create).
// Everything lands through the same SDK
// client rootd already owns; validation is rootd-authoritative like the
// M2.1 core seven.
//
// Design notes:
//   - the surface splits into container/image/network/volume modules over
//     one daemon client — module split, not code;
//   - log demultiplexing happens HERE (8-byte frame headers stripped at the
//     trust boundary, same discipline as InspectDTO's whitelist projection);
//   - pull progress is reduced to the last status line — the JSONL stream
//     never leaves rootd whole.

package dockerops

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/docker/docker/api/types/container"
	imagetypes "github.com/docker/docker/api/types/image"
	networktypes "github.com/docker/docker/api/types/network"
	volumetypes "github.com/docker/docker/api/types/volume"
	"github.com/docker/go-connections/nat"
	"regexp"
)

// ---- domain types -----------------------------------------------------------

// LogsResult is the demultiplexed log tail.
type LogsResult struct {
	Logs      string
	Truncated bool
	Bytes     int64
}

// ContainerSpec is the create request after rootd-side validation.
type ContainerSpec struct {
	Name          string
	Image         string
	Cmd           []string
	Env           []string
	Ports         []string // "HOST:CONT[/proto]" / "IP:HOST:CONT[/proto]"
	Volumes       []string // "SRC:DST[:ro]"
	RestartPolicy string
	Network       string
	Privileged    bool
}

// ImageSummary is one list row.
type ImageSummary struct {
	ID         string
	Tags       []string
	Created    int64
	Size       int64
	Containers int64
}

// ImageDTO is the inspect whitelist (Config.Env / RootFS / History stay
// inside rootd — build args and layer blobs never travel further).
type ImageDTO struct {
	ID            string
	Tags          []string
	RepoDigests   []string
	Created       string
	Size          int64
	Architecture  string
	OS            string
	DockerVersion string
	Parent        string
}

// NetworkSubnet is one IPAM pool entry.
type NetworkSubnet struct {
	Subnet  string
	IPRange string
	Gateway string
}

// NetworkSummary / NetworkDTO are the list/inspect projections.
type NetworkSummary struct {
	ID         string
	Name       string
	Driver     string
	Scope      string
	Internal   bool
	EnableIPv6 bool
	Created    string
}

type NetworkDTO struct {
	NetworkSummary
	Subnets []NetworkSubnet
}

// VolumeSummary covers list + inspect (the whitelist is the same shape).
type VolumeSummary struct {
	Name       string
	Driver     string
	Mountpoint string
	CreatedAt  string
}

// ---- validation (rootd-authoritative) ----------------------------------------

// imageTargetRe: docker image references — id (sha256:hex), tag,
// repo[:tag], registry/repo[:tag]. Colons, slashes, dots, underscores and
// @ are legal; the charset stays narrow on purpose (no shell, no metachars).
var imageTargetRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/@-]{0,255}$`)

// ValidateImageTarget rejects implausible image references (pure check,
// runs rootd-side before the socket).
func ValidateImageTarget(s string) error {
	if s == "" {
		return &CodeError{Code: CodeInvalid, Msg: "image target: empty"}
	}
	if len(s) > 256 {
		return &CodeError{Code: CodeInvalid, Msg: "image target: longer than 256 bytes"}
	}
	if !imageTargetRe.MatchString(s) {
		return &CodeError{Code: CodeInvalid, Msg: fmt.Sprintf("image target: %q not in docker reference charset", s)}
	}
	return nil
}

// restartPolicyRe-free whitelist: empty means "daemon default" and is
// accepted; everything else must be one of docker's four policy names.
var restartPolicies = map[string]bool{
	"": true, "no": true, "always": true, "on-failure": true, "unless-stopped": true,
}

// ValidateRestartPolicy bounds the policy name.
func ValidateRestartPolicy(p string) error {
	if !restartPolicies[strings.ToLower(p)] {
		return &CodeError{Code: CodeInvalid, Msg: fmt.Sprintf("restart_policy: %q not one of no|always|on-failure|unless-stopped", p)}
	}
	return nil
}

// ValidatePullTimeout bounds the pull timeout: [0, 7200], 0 = default 600.
func ValidatePullTimeout(sec int64) error {
	if sec < 0 || sec > 7200 {
		return &CodeError{Code: CodeInvalid, Msg: fmt.Sprintf("pull timeout: %d seconds out of [0, 7200]", sec)}
	}
	return nil
}

// ParsePortSpec parses one port mapping. Accepted shapes (argv-lane clean,
// docker CLI parity for the subset the panel offers):
//
//	"8080:80"            → host 8080 → cont 80/tcp
//	"8080:80/udp"        → udp
//	"127.0.0.1:8080:80"  → pinned host IP
func ParsePortSpec(s string) (hostIP, hostPort, contPort, proto string, err error) {
	parts := strings.Split(s, "/")
	if len(parts) > 2 {
		return "", "", "", "", fmt.Errorf("%q: too many slashes", s)
	}
	proto = "tcp"
	if len(parts) == 2 {
		proto = strings.ToLower(parts[1])
		if proto != "tcp" && proto != "udp" && proto != "sctp" {
			return "", "", "", "", fmt.Errorf("%q: proto %q not tcp|udp|sctp", s, proto)
		}
	}
	fields := strings.Split(parts[0], ":")
	switch len(fields) {
	case 2:
		hostPort, contPort = fields[0], fields[1]
	case 3:
		hostIP, hostPort, contPort = fields[0], fields[1], fields[2]
	default:
		return "", "", "", "", fmt.Errorf("%q: want HOST:CONTAINER[/proto], got %d fields", s, len(fields))
	}
	if hostPort == "" || contPort == "" {
		return "", "", "", "", fmt.Errorf("%q: empty port", s)
	}
	for _, p := range []string{hostPort, contPort} {
		if _, cerr := strconv.Atoi(p); cerr != nil {
			return "", "", "", "", fmt.Errorf("%q: port %q not numeric", s, p)
		}
	}
	if hostIP != "" && net.ParseIP(hostIP) == nil {
		return "", "", "", "", fmt.Errorf("%q: host IP %q invalid", s, hostIP)
	}
	return hostIP, hostPort, contPort, proto, nil
}

// ParseBindSpec parses one volume spec: "SRC:DST" or "SRC:DST:ro". SRC must
// be an absolute host path (anonymous volumes are a daemon-side concern);
// DST must be absolute.
func ParseBindSpec(s string) (src, dst string, ro bool, err error) {
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return "", "", false, fmt.Errorf("%q: want SRC:DST[:ro]", s)
	}
	src, dst = parts[0], parts[1]
	if len(parts) == 3 {
		if parts[2] != "ro" && parts[2] != "rw" {
			return "", "", false, fmt.Errorf("%q: mode %q not ro|rw", s, parts[2])
		}
		ro = parts[2] == "ro"
	}
	if !strings.HasPrefix(src, "/") {
		return "", "", false, fmt.Errorf("%q: source %q not absolute", s, src)
	}
	if !strings.HasPrefix(dst, "/") {
		return "", "", false, fmt.Errorf("%q: destination %q not absolute", s, dst)
	}
	return src, dst, ro, nil
}

// tagRe: docker tag charset (docker/docker reference grammar, conservative).
var tagRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)

// ValidateTag rejects implausible image tags.
func ValidateTag(s string) error {
	if !tagRe.MatchString(s) {
		return &CodeError{Code: CodeInvalid, Msg: fmt.Sprintf("tag: %q not in docker tag charset", s)}
	}
	return nil
}

// ValidateSubnet checks a CIDR string ("" = none).
func ValidateSubnet(s string) error {
	if s == "" {
		return nil
	}
	if _, _, err := net.ParseCIDR(s); err != nil {
		return &CodeError{Code: CodeInvalid, Msg: fmt.Sprintf("subnet: %q not a CIDR", s)}
	}
	return nil
}

// shortImageID trims sha256:<64hex> to sha256:<12>.
func shortImageID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return "sha256:" + id[:12]
	}
	return "sha256:" + id
}

// ---- SDK backend -------------------------------------------------------------

const (
	logsCap      = 256 * 1024 // 256 KiB, same budget as execx stdout
	logsTailDef  = 200
	logsTailMax  = 5000
	pullTimeoutD = 600 // seconds
)

// BoundLogsTail applies the tail rule: <0 or >5000 rejected, 0 → 200.
func BoundLogsTail(tail int64) (int64, error) {
	if tail < 0 || tail > logsTailMax {
		return 0, &CodeError{Code: CodeInvalid, Msg: fmt.Sprintf("tail: %d out of [0, %d]", tail, logsTailMax)}
	}
	if tail == 0 {
		return logsTailDef, nil
	}
	return tail, nil
}

func (b *SDKBackend) Logs(ctx context.Context, target string, tail int64, timestamps bool) (LogsResult, error) {
	tailN, err := BoundLogsTail(tail)
	if err != nil {
		return LogsResult{}, err
	}
	rc, err := b.cli.ContainerLogs(ctx, target, container.LogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Tail:       strconv.FormatInt(tailN, 10),
		Timestamps: timestamps,
	})
	if err != nil {
		return LogsResult{}, mapSDKError("container logs", err)
	}
	defer rc.Close()
	raw, err := io.ReadAll(io.LimitReader(rc, 4*1024*1024)) // 4 MiB raw ceiling
	if err != nil {
		return LogsResult{}, mapSDKError("container logs", err)
	}
	text, truncated := demuxLogs(raw, logsCap)
	return LogsResult{Logs: text, Truncated: truncated, Bytes: int64(len(text))}, nil
}

// demuxLogs strips the docker stream multiplexer framing (8-byte header:
// stream byte + 3 zero + uint32 BE length) and caps the joined text.
func demuxLogs(raw []byte, capBytes int) (string, bool) {
	var out strings.Builder
	out.Grow(min(len(raw), capBytes))
	truncated := false
	pos := 0
	for pos+8 <= len(raw) {
		size := int(binary.BigEndian.Uint32(raw[pos+4 : pos+8]))
		body := pos + 8
		if body+size > len(raw) {
			// Trailing partial frame (we capped the read): take what's there.
			size = len(raw) - body
		}
		if out.Len()+size >= capBytes {
			keep := capBytes - out.Len()
			if keep > 0 && size > 0 {
				out.Write(raw[body : body+keep])
			}
			truncated = true
			break
		}
		out.Write(raw[body : body+size])
		pos = body + size
	}
	if !truncated && pos < len(raw) {
		// Frame headers consumed everything cleanly but bytes remain: no
		// framing (plain stream) — keep the tail as-is.
		truncated = false
	}
	return out.String(), truncated
}

func (b *SDKBackend) ContainerRemove(ctx context.Context, target string, force, removeVolumes bool) error {
	err := b.cli.ContainerRemove(ctx, target, container.RemoveOptions{
		Force:         force,
		RemoveVolumes: removeVolumes,
	})
	return mapSDKError("container remove", err)
}

func (b *SDKBackend) ContainerCreate(ctx context.Context, spec ContainerSpec) (string, error) {
	cfg := &container.Config{
		Image: spec.Image,
		Env:   spec.Env,
	}
	if len(spec.Cmd) > 0 {
		cfg.Cmd = spec.Cmd
	}
	hc := &container.HostConfig{}
	if len(spec.Ports) > 0 {
		bindings, exposed, err := buildPortBindings(spec.Ports)
		if err != nil {
			return "", err
		}
		hc.PortBindings = bindings
		cfg.ExposedPorts = exposed
	}
	if len(spec.Volumes) > 0 {
		binds, err := buildBinds(spec.Volumes)
		if err != nil {
			return "", err
		}
		hc.Binds = binds
	}
	if spec.RestartPolicy != "" && spec.RestartPolicy != "no" {
		hc.RestartPolicy = container.RestartPolicy{Name: container.RestartPolicyMode(strings.ToLower(spec.RestartPolicy))}
	}
	hc.Privileged = spec.Privileged

	var nc *networktypes.NetworkingConfig
	if spec.Network != "" {
		nc = &networktypes.NetworkingConfig{
			EndpointsConfig: map[string]*networktypes.EndpointSettings{spec.Network: {}},
		}
	}
	resp, err := b.cli.ContainerCreate(ctx, cfg, hc, nc, nil, spec.Name)
	if err != nil {
		return "", mapSDKError("container create", err)
	}
	return resp.ID, nil
}

func buildPortBindings(specs []string) (map[nat.Port][]nat.PortBinding, nat.PortSet, error) {
	bindings := make(map[nat.Port][]nat.PortBinding)
	exposed := make(nat.PortSet)
	for _, s := range specs {
		hostIP, hostPort, contPort, proto, err := ParsePortSpec(s)
		if err != nil {
			return nil, nil, &CodeError{Code: CodeInvalid, Msg: "ports: " + err.Error()}
		}
		cp := nat.Port(contPort + "/" + proto)
		exposed[cp] = struct{}{}
		bindings[cp] = append(bindings[cp], nat.PortBinding{HostIP: hostIP, HostPort: hostPort})
	}
	return bindings, exposed, nil
}

func buildBinds(specs []string) ([]string, error) {
	out := make([]string, 0, len(specs))
	for _, s := range specs {
		src, dst, ro, err := ParseBindSpec(s)
		if err != nil {
			return nil, &CodeError{Code: CodeInvalid, Msg: "volumes: " + err.Error()}
		}
		if ro {
			out = append(out, src+":"+dst+":ro")
			continue
		}
		out = append(out, src+":"+dst)
	}
	return out, nil
}

func (b *SDKBackend) ImageList(ctx context.Context, all bool) ([]ImageSummary, error) {
	rows, err := b.cli.ImageList(ctx, imagetypes.ListOptions{All: all})
	if err != nil {
		return nil, mapSDKError("image list", err)
	}
	out := make([]ImageSummary, 0, len(rows))
	for _, r := range rows {
		out = append(out, ImageSummary{
			ID:         shortImageID(r.ID),
			Tags:       r.RepoTags,
			Created:    r.Created,
			Size:       r.Size,
			Containers: r.Containers,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	return out, nil
}

func (b *SDKBackend) ImageInspect(ctx context.Context, target string) (*ImageDTO, error) {
	insp, _, err := b.cli.ImageInspectWithRaw(ctx, target)
	if err != nil {
		return nil, mapSDKError("image inspect", err)
	}
	return &ImageDTO{
		ID:            shortImageID(insp.ID),
		Tags:          insp.RepoTags,
		RepoDigests:   insp.RepoDigests,
		Created:       insp.Created,
		Size:          insp.Size,
		Architecture:  insp.Architecture,
		OS:            insp.Os,
		DockerVersion: insp.DockerVersion,
		Parent:        insp.Parent,
	}, nil
}

func (b *SDKBackend) ImagePull(ctx context.Context, ref string, timeoutSec int64) (string, error) {
	if timeoutSec <= 0 {
		timeoutSec = pullTimeoutD
	}
	pctx := ctx
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		pctx, cancel = context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
		defer cancel()
	}
	rc, err := b.cli.ImagePull(pctx, ref, imagetypes.PullOptions{})
	if err != nil {
		return "", mapSDKError("image pull", err)
	}
	defer rc.Close()
	// Reduce the JSONL progress stream to the last status line — the stream
	// itself never leaves rootd.
	status := "pulled"
	sc := bufio.NewScanner(rc)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev struct {
			Error  string `json:"error"`
			Status string `json:"status"`
			ID     string `json:"id"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		if ev.Error != "" {
			return "", &CodeError{Code: CodeInternal, Msg: "pull: " + ev.Error}
		}
		if ev.Status != "" {
			status = ev.Status
		}
	}
	return status, nil
}

func (b *SDKBackend) ImageRemove(ctx context.Context, target string, force bool) ([]string, error) {
	deleted, err := b.cli.ImageRemove(ctx, target, imagetypes.RemoveOptions{Force: force})
	if err != nil {
		return nil, mapSDKError("image remove", err)
	}
	out := make([]string, 0, len(deleted))
	for _, d := range deleted {
		if d.Untagged != "" {
			out = append(out, d.Untagged)
		}
		if d.Deleted != "" {
			out = append(out, shortImageID(d.Deleted))
		}
	}
	return out, nil
}

func (b *SDKBackend) ImageTag(ctx context.Context, source, repo, tag string) error {
	target := repo
	if tag != "" {
		target = repo + ":" + tag
	}
	if err := b.cli.ImageTag(ctx, source, target); err != nil {
		return mapSDKError("image tag", err)
	}
	return nil
}

func (b *SDKBackend) NetworkList(ctx context.Context) ([]NetworkSummary, error) {
	rows, err := b.cli.NetworkList(ctx, networktypes.ListOptions{})
	if err != nil {
		return nil, mapSDKError("network list", err)
	}
	out := make([]NetworkSummary, 0, len(rows))
	for _, r := range rows {
		// network.Summary is an alias of Inspect — same fields.
		out = append(out, networkSummaryOf(r))
	}
	return out, nil
}

func (b *SDKBackend) NetworkInspect(ctx context.Context, target string) (*NetworkDTO, error) {
	insp, err := b.cli.NetworkInspect(ctx, target, networktypes.InspectOptions{})
	if err != nil {
		return nil, mapSDKError("network inspect", err)
	}
	dto := &NetworkDTO{NetworkSummary: networkSummaryOf(insp)}
	for _, cfg := range insp.IPAM.Config {
		dto.Subnets = append(dto.Subnets, NetworkSubnet{Subnet: cfg.Subnet, IPRange: cfg.IPRange, Gateway: cfg.Gateway})
	}
	return dto, nil
}

func (b *SDKBackend) NetworkCreate(ctx context.Context, name, driver, subnet string) (string, error) {
	opts := networktypes.CreateOptions{}
	if driver != "" {
		opts.Driver = driver
	}
	if subnet != "" {
		opts.IPAM = &networktypes.IPAM{
			Driver: "default",
			Config: []networktypes.IPAMConfig{{Subnet: subnet}},
		}
	}
	resp, err := b.cli.NetworkCreate(ctx, name, opts)
	if err != nil {
		return "", mapSDKError("network create", err)
	}
	return resp.ID, nil
}

func (b *SDKBackend) NetworkRemove(ctx context.Context, target string) error {
	if err := b.cli.NetworkRemove(ctx, target); err != nil {
		return mapSDKError("network remove", err)
	}
	return nil
}

func (b *SDKBackend) VolumeList(ctx context.Context) ([]VolumeSummary, error) {
	resp, err := b.cli.VolumeList(ctx, volumetypes.ListOptions{})
	if err != nil {
		return nil, mapSDKError("volume list", err)
	}
	out := make([]VolumeSummary, 0, len(resp.Volumes))
	for _, v := range resp.Volumes {
		out = append(out, volumeSummaryOf(*v))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (b *SDKBackend) VolumeInspect(ctx context.Context, target string) (*VolumeSummary, error) {
	v, err := b.cli.VolumeInspect(ctx, target)
	if err != nil {
		return nil, mapSDKError("volume inspect", err)
	}
	summary := volumeSummaryOf(v)
	return &summary, nil
}

func (b *SDKBackend) VolumeCreate(ctx context.Context, name string) (*VolumeSummary, error) {
	v, err := b.cli.VolumeCreate(ctx, volumetypes.CreateOptions{Name: name})
	if err != nil {
		return nil, mapSDKError("volume create", err)
	}
	summary := volumeSummaryOf(v)
	return &summary, nil
}

func (b *SDKBackend) VolumeRemove(ctx context.Context, target string, force bool) error {
	if err := b.cli.VolumeRemove(ctx, target, force); err != nil {
		return mapSDKError("volume remove", err)
	}
	return nil
}

// ---- shared mappers -----------------------------------------------------------

func networkSummaryOf(in networktypes.Inspect) NetworkSummary {
	return NetworkSummary{
		ID:         shortNetID(in.ID),
		Name:       in.Name,
		Driver:     in.Driver,
		Scope:      in.Scope,
		Internal:   in.Internal,
		EnableIPv6: in.EnableIPv6,
		Created:    in.Created.UTC().Format(time.RFC3339),
	}
}

func volumeSummaryOf(v volumetypes.Volume) VolumeSummary {
	return VolumeSummary{Name: v.Name, Driver: v.Driver, Mountpoint: v.Mountpoint, CreatedAt: v.CreatedAt}
}

func shortNetID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// ---- M2.6: dangling images + prune ------------------------------------------------

// ImageDangling lists the <none>:<none> images with their sizes.
func (b *SDKBackend) ImageDangling(ctx context.Context) ([]ImageSummary, int64, error) {
	rows, err := b.cli.ImageList(ctx, imagetypes.ListOptions{All: true})
	if err != nil {
		return nil, 0, mapSDKError("image.dangling", err)
	}
	var dangling []ImageSummary
	var total int64
	for _, r := range rows {
		tags := r.RepoTags
		if len(tags) == 0 || (len(tags) == 1 && (tags[0] == "<none>:<none>" || tags[0] == "")) {
			dangling = append(dangling, ImageSummary{
				ID: shortImageID(r.ID), Tags: tags, Size: r.Size, Created: r.Created,
			})
			total += r.Size
		}
	}
	return dangling, total, nil
}

// ImagePrune removes the dangling images (docker image prune -f shape).
func (b *SDKBackend) ImagePrune(ctx context.Context) (int64, []string, error) {
	dangling, _, err := b.ImageDangling(ctx)
	if err != nil {
		return 0, nil, err
	}
	var reclaimed int64
	var ids []string
	for _, img := range dangling {
		deleted, err := b.cli.ImageRemove(ctx, img.ID, imagetypes.RemoveOptions{Force: false})
		if err != nil {
			continue // in use or raced: skip, report the rest
		}
		for _, d := range deleted {
			ids = append(ids, d.Deleted)
		}
		reclaimed += img.Size
	}
	return reclaimed, ids, nil
}
