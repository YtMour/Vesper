package rootd

// docker_test.go — M2.1 docker op family through the real rootd Invoke path
// (registry → admission → intent audit → handler → result audit) with a fake
// Backend. Coverage per the owner's §5 matrix: daemon up/down, container
// absent, state transitions, illegal ids, timeout bounds, typed error codes,
// audit completeness (intent-first pair for destructive ops), and the
// validate-before-socket rule.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/dockerops"
)

// fakeBackend is a scriptable dockerops.Backend. calls records the op
// sequence so tests can prove validation runs before the backend.
type fakeBackend struct {
	info         dockerops.DockerInfo
	infoErr      error
	list         []dockerops.ContainerSummary
	listErr      error
	inspect      *dockerops.InspectDTO
	inspectID    string
	inspErr      error
	startState   string
	startDone    bool // already running
	startErr     error
	stopState    string
	stopDone     bool // already stopped
	stopErr      error
	restartState string
	restartErr   error
	stats        dockerops.Stats
	statsErr     error

	calls []string
	// stopTimeoutLast records the timeout passed to the last Stop.
	stopTimeoutLast int64

	// ---- M2.1.5 surface (scriptable) ----
	logsRes      dockerops.LogsResult
	logsErr      error
	rmErr        error
	createID     string
	createErr    error
	images       []dockerops.ImageSummary
	imagesErr    error
	imgInsp      *dockerops.ImageDTO
	imgInspErr   error
	pullStatus   string
	pullErr      error
	imgRemoved   []string
	imgRmErr     error
	tagErr       error
	nets         []dockerops.NetworkSummary
	netsErr      error
	netInsp      *dockerops.NetworkDTO
	netInspErr   error
	netCreateID  string
	netCreateErr error
	netRmErr     error
	vols         []dockerops.VolumeSummary
	volsErr      error
	volInsp      *dockerops.VolumeSummary
	volInspErr   error
	volCreate    *dockerops.VolumeSummary
	volRmErr     error
}

func (f *fakeBackend) Logs(_ context.Context, target string, tail int64, ts bool) (dockerops.LogsResult, error) {
	f.calls = append(f.calls, fmt.Sprintf("logs:%s:%d:%v", target, tail, ts))
	return f.logsRes, f.logsErr
}

func (f *fakeBackend) ContainerRemove(_ context.Context, target string, force, rmVols bool) error {
	f.calls = append(f.calls, fmt.Sprintf("containerRemove:%s:%v:%v", target, force, rmVols))
	return f.rmErr
}

func (f *fakeBackend) ContainerCreate(_ context.Context, spec dockerops.ContainerSpec) (string, error) {
	f.calls = append(f.calls, "containerCreate:"+spec.Name+":"+spec.Image)
	return f.createID, f.createErr
}

func (f *fakeBackend) ImageList(_ context.Context, all bool) ([]dockerops.ImageSummary, error) {
	f.calls = append(f.calls, fmt.Sprintf("imageList:%v", all))
	return f.images, f.imagesErr
}

func (f *fakeBackend) ImageInspect(_ context.Context, target string) (*dockerops.ImageDTO, error) {
	f.calls = append(f.calls, "imageInspect:"+target)
	return f.imgInsp, f.imgInspErr
}

func (f *fakeBackend) ImagePull(_ context.Context, ref string, timeout int64) (string, error) {
	f.calls = append(f.calls, fmt.Sprintf("imagePull:%s:%d", ref, timeout))
	return f.pullStatus, f.pullErr
}

func (f *fakeBackend) ImageRemove(_ context.Context, target string, force bool) ([]string, error) {
	f.calls = append(f.calls, fmt.Sprintf("imageRemove:%s:%v", target, force))
	return f.imgRemoved, f.imgRmErr
}

func (f *fakeBackend) ImageTag(_ context.Context, source, repo, tag string) error {
	f.calls = append(f.calls, fmt.Sprintf("imageTag:%s:%s:%s", source, repo, tag))
	return f.tagErr
}

func (f *fakeBackend) NetworkList(context.Context) ([]dockerops.NetworkSummary, error) {
	f.calls = append(f.calls, "networkList")
	return f.nets, f.netsErr
}

func (f *fakeBackend) NetworkInspect(_ context.Context, target string) (*dockerops.NetworkDTO, error) {
	f.calls = append(f.calls, "networkInspect:"+target)
	return f.netInsp, f.netInspErr
}

func (f *fakeBackend) NetworkCreate(_ context.Context, name, driver, subnet string) (string, error) {
	f.calls = append(f.calls, fmt.Sprintf("networkCreate:%s:%s:%s", name, driver, subnet))
	return f.netCreateID, f.netCreateErr
}

func (f *fakeBackend) NetworkRemove(_ context.Context, target string) error {
	f.calls = append(f.calls, "networkRemove:"+target)
	return f.netRmErr
}

func (f *fakeBackend) VolumeList(context.Context) ([]dockerops.VolumeSummary, error) {
	f.calls = append(f.calls, "volumeList")
	return f.vols, f.volsErr
}

func (f *fakeBackend) VolumeInspect(_ context.Context, target string) (*dockerops.VolumeSummary, error) {
	f.calls = append(f.calls, "volumeInspect:"+target)
	return f.volInsp, f.volInspErr
}

func (f *fakeBackend) VolumeCreate(_ context.Context, name string) (*dockerops.VolumeSummary, error) {
	f.calls = append(f.calls, "volumeCreate:"+name)
	if f.volCreate != nil {
		return f.volCreate, f.volRmErr
	}
	return &dockerops.VolumeSummary{Name: name, Driver: "local"}, f.volRmErr
}

func (f *fakeBackend) VolumeRemove(_ context.Context, target string, force bool) error {
	f.calls = append(f.calls, fmt.Sprintf("volumeRemove:%s:%v", target, force))
	return f.volRmErr
}

func (f *fakeBackend) Info(context.Context) (dockerops.DockerInfo, error) {
	f.calls = append(f.calls, "info")
	return f.info, f.infoErr
}

func (f *fakeBackend) List(_ context.Context, all bool) ([]dockerops.ContainerSummary, error) {
	f.calls = append(f.calls, fmt.Sprintf("list:%v", all))
	return f.list, f.listErr
}

func (f *fakeBackend) Inspect(_ context.Context, target string) (*dockerops.InspectDTO, string, error) {
	f.calls = append(f.calls, "inspect:"+target)
	return f.inspect, f.inspectID, f.inspErr
}

func (f *fakeBackend) Start(_ context.Context, target string) (string, bool, error) {
	f.calls = append(f.calls, "start:"+target)
	return f.startState, f.startDone, f.startErr
}

func (f *fakeBackend) Stop(_ context.Context, target string, timeout int64) (string, bool, error) {
	f.calls = append(f.calls, fmt.Sprintf("stop:%s:%d", target, timeout))
	f.stopTimeoutLast = timeout
	return f.stopState, f.stopDone, f.stopErr
}

func (f *fakeBackend) Restart(_ context.Context, target string, timeout int64) (string, error) {
	f.calls = append(f.calls, fmt.Sprintf("restart:%s:%d", target, timeout))
	return f.restartState, f.restartErr
}

func (f *fakeBackend) Stats(_ context.Context, target string) (dockerops.Stats, error) {
	f.calls = append(f.calls, "stats:"+target)
	return f.stats, f.statsErr
}

// ---- test harness ---------------------------------------------------------------

func dockerTestServer(t *testing.T, b *fakeBackend) (*Server, *fakeBackend, string) {
	t.Helper()
	dir := t.TempDir()
	aw, err := NewAuditWriter(dir, DefaultRotationBytes, DefaultReserveBytes)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(aw.Close)
	reg := NewRootRegistry()
	if err := RegisterDockerOps(reg, b); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(reg, aw, nil) // nil whitelist = any peer
	return srv, b, dir
}

func dockerInvoke(t *testing.T, srv *Server, op string, params proto.Message) *vespercv1.PrivilegedResponse {
	t.Helper()
	pb, err := proto.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Invoke(context.Background(), &vespercv1.PrivilegedRequest{
		Op: op, Params: pb, IdempotencyKey: "docker-" + op,
	})
	if err != nil {
		t.Fatalf("invoke %s: %v", op, err)
	}
	return resp
}

// readTrailLines reads every rootd-audit-<gen>.jsonl line in dir.
func readTrailLines(dir string) ([][]byte, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out [][]byte
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "rootd-audit-") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		for _, ln := range strings.Split(string(b), "\n") {
			if strings.TrimSpace(ln) != "" {
				out = append(out, []byte(ln))
			}
		}
	}
	return out, nil
}

// ---- tests ---------------------------------------------------------------------

func TestDockerInfo_UpAndDown(t *testing.T) {
	// Up.
	fb := &fakeBackend{info: dockerops.DockerInfo{
		Version: "28.3.3", ContainersTotal: 5, ContainersRunning: 2,
		Images: 12, Driver: "overlay2",
	}}
	srv, _, _ := dockerTestServer(t, fb)
	resp := dockerInvoke(t, srv, "docker.info", &vespercv1.DockerInfoRequest{})
	if !resp.GetOk() {
		t.Fatalf("info not ok: %s (%s)", resp.GetError(), resp.GetErrorCode())
	}
	var out vespercv1.DockerInfoResponse
	if err := proto.Unmarshal(resp.GetResult(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.GetDaemonUp() || out.GetVersion() != "28.3.3" ||
		out.GetContainersTotal() != 5 || out.GetContainersRunning() != 2 ||
		out.GetImages() != 12 || out.GetDriver() != "overlay2" {
		t.Fatalf("info payload: %+v", &out)
	}

	// Down: daemon error propagates with the typed code.
	fb2 := &fakeBackend{infoErr: &dockerops.CodeError{
		Code: dockerops.CodeDaemonDown, Msg: "info",
		Err: errors.New("dial unix /var/run/docker.sock: connect: connection refused"),
	}}
	srv2, _, _ := dockerTestServer(t, fb2)
	resp2 := dockerInvoke(t, srv2, "docker.info", &vespercv1.DockerInfoRequest{})
	if resp2.GetOk() {
		t.Fatal("daemon-down must fail")
	}
	if got := resp2.GetErrorCode(); got != dockerops.CodeDaemonDown {
		t.Fatalf("error_code = %q, want %q (msg %q)", got, dockerops.CodeDaemonDown, resp2.GetError())
	}
}

func TestDockerContainerList(t *testing.T) {
	fb := &fakeBackend{list: []dockerops.ContainerSummary{
		{ID: "abc123def456", Names: []string{"web"}, Image: "nginx:latest",
			State: "running", Status: "Up 3 hours", Ports: []string{"0.0.0.0:80->80/tcp"}, Created: 1700000000},
		{ID: "999888777666", Names: []string{"worker"}, Image: "redis:7",
			State: "exited", Status: "Exited (0) 2 hours ago", Created: 1699000000},
	}}
	srv, _, _ := dockerTestServer(t, fb)

	resp := dockerInvoke(t, srv, "docker.container.list", &vespercv1.ContainerListRequest{All: true})
	if !resp.GetOk() {
		t.Fatalf("list not ok: %s", resp.GetError())
	}
	var out vespercv1.ContainerListResponse
	_ = proto.Unmarshal(resp.GetResult(), &out)
	if len(out.GetContainers()) != 2 {
		t.Fatalf("containers = %d, want 2", len(out.GetContainers()))
	}
	c0 := out.GetContainers()[0]
	if c0.GetContainerId() != "abc123def456" || c0.GetNames()[0] != "web" || c0.GetState() != "running" {
		t.Fatalf("row 0: %+v", c0)
	}
	// all flag reaches the backend.
	resp2 := dockerInvoke(t, srv, "docker.container.list", &vespercv1.ContainerListRequest{})
	if !resp2.GetOk() {
		t.Fatalf("list2 not ok: %s", resp2.GetError())
	}
	if fb.calls[1] != "list:false" {
		t.Fatalf("list flag: %q", fb.calls[1])
	}
}

func TestDockerInspect_NotFound(t *testing.T) {
	fb := &fakeBackend{inspErr: &dockerops.CodeError{
		Code: dockerops.CodeNotFound, Msg: "inspect",
		Err: errors.New("Error response from daemon: No such container: ghost"),
	}}
	srv, _, _ := dockerTestServer(t, fb)
	resp := dockerInvoke(t, srv, "docker.container.inspect", &vespercv1.ContainerInspectRequest{Target: "ghost"})
	if resp.GetOk() {
		t.Fatal("inspect must fail on missing container")
	}
	if got := resp.GetErrorCode(); got != dockerops.CodeNotFound {
		t.Fatalf("error_code = %q, want container_not_found", got)
	}
}

func TestDockerInspect_BodyAndID(t *testing.T) {
	fb := &fakeBackend{
		inspect: &dockerops.InspectDTO{
			ID: "full-id-64", Name: "web", Image: "nginx:latest", ImageID: "sha256:abc",
			State: "running", Status: "running", RestartPolicy: "always",
			Cmd: []string{"nginx", "-g", "daemon off;"},
			Mounts: []dockerops.InspectMount{
				{Type: "bind", Source: "/srv/web", Destination: "/usr/share/nginx/html", Mode: "ro"},
			},
			Networks: []dockerops.InspectNetwork{
				{Name: "bridge", NetworkID: "net-1", IPAddress: "172.17.0.2"},
			},
		},
		inspectID: "full-id-64",
	}
	srv, _, _ := dockerTestServer(t, fb)
	resp := dockerInvoke(t, srv, "docker.container.inspect", &vespercv1.ContainerInspectRequest{Target: "web"})
	if !resp.GetOk() {
		t.Fatalf("inspect not ok: %s", resp.GetError())
	}
	var out vespercv1.ContainerInspectResponse
	_ = proto.Unmarshal(resp.GetResult(), &out)
	d := out.GetInspect()
	if out.GetTarget() != "web" || out.GetContainerId() != "full-id-64" {
		t.Fatalf("envelope: %+v", &out)
	}
	if d.GetName() != "web" || d.GetImage() != "nginx:latest" || d.GetState() != "running" {
		t.Fatalf("dto basics: %+v", d)
	}
	if len(d.GetMounts()) != 1 || d.GetMounts()[0].GetSource() != "/srv/web" || d.GetMounts()[0].GetMode() != "ro" {
		t.Fatalf("mounts: %+v", d.GetMounts())
	}
	if len(d.GetNetworks()) != 1 || d.GetNetworks()[0].GetName() != "bridge" {
		t.Fatalf("networks: %+v", d.GetNetworks())
	}
	if d.GetRestartPolicy() != "always" || len(d.GetCmd()) != 3 {
		t.Fatalf("policy/cmd: %+v", d)
	}
}

func TestDockerActions_StateTransitions(t *testing.T) {
	fb := &fakeBackend{
		startState:   "running",
		stopState:    "exited",
		restartState: "running",
	}
	srv, fbv, _ := dockerTestServer(t, fb)

	// start fresh (already=false)
	resp := dockerInvoke(t, srv, "docker.container.start", &vespercv1.ContainerStartRequest{Target: "web"})
	if !resp.GetOk() {
		t.Fatalf("start not ok: %s", resp.GetError())
	}
	var out vespercv1.ContainerActionResult
	_ = proto.Unmarshal(resp.GetResult(), &out)
	if out.GetState() != "running" || out.GetAlready() {
		t.Fatalf("start result: %+v", &out)
	}

	// start again → already idempotent
	fbv.startDone = true
	resp = dockerInvoke(t, srv, "docker.container.start", &vespercv1.ContainerStartRequest{Target: "web"})
	_ = proto.Unmarshal(resp.GetResult(), &out)
	if !out.GetAlready() || out.GetState() != "running" {
		t.Fatalf("re-start must be already: %+v", &out)
	}

	// stop with timeout passthrough
	resp = dockerInvoke(t, srv, "docker.container.stop", &vespercv1.ContainerStopRequest{Target: "web", Timeout: 10})
	_ = proto.Unmarshal(resp.GetResult(), &out)
	if !resp.GetOk() || out.GetState() != "exited" {
		t.Fatalf("stop result: %+v err=%s", &out, resp.GetError())
	}
	if fbv.stopTimeoutLast != 10 {
		t.Fatalf("stop timeout = %d, want 10", fbv.stopTimeoutLast)
	}

	// stop already-stopped → already
	fbv.stopDone = true
	resp = dockerInvoke(t, srv, "docker.container.stop", &vespercv1.ContainerStopRequest{Target: "web"})
	_ = proto.Unmarshal(resp.GetResult(), &out)
	if !out.GetAlready() || out.GetState() != "exited" {
		t.Fatalf("re-stop must be already: %+v", &out)
	}

	// restart
	resp = dockerInvoke(t, srv, "docker.container.restart", &vespercv1.ContainerRestartRequest{Target: "web", Timeout: 5})
	_ = proto.Unmarshal(resp.GetResult(), &out)
	if !resp.GetOk() || out.GetState() != "running" || out.GetTarget() != "web" {
		t.Fatalf("restart result: %+v err=%s", &out, resp.GetError())
	}
	if fbv.calls[len(fbv.calls)-1] != "restart:web:5" {
		t.Fatalf("restart call: %q", fbv.calls[len(fbv.calls)-1])
	}
}

func TestDockerActions_DaemonDown(t *testing.T) {
	fb := &fakeBackend{startErr: &dockerops.CodeError{
		Code: dockerops.CodeDaemonDown, Msg: "start",
		Err: errors.New("Cannot connect to the Docker daemon"),
	}}
	srv, _, _ := dockerTestServer(t, fb)
	resp := dockerInvoke(t, srv, "docker.container.start", &vespercv1.ContainerStartRequest{Target: "web"})
	if resp.GetOk() {
		t.Fatal("must fail")
	}
	if got := resp.GetErrorCode(); got != dockerops.CodeDaemonDown {
		t.Fatalf("error_code = %q", got)
	}
}

func TestDockerIllegalTargets(t *testing.T) {
	cases := []struct{ name, target string }{
		{"empty", ""},
		{"space", "my container"},
		{"slash", "../etc/passwd"},
		{"semicol", "web;rm -rf /"},
		{"leading dot", ".hidden"},
		{"oversize", string(make([]byte, 129))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fb := &fakeBackend{}
			srv, fbv, _ := dockerTestServer(t, fb)
			resp := dockerInvoke(t, srv, "docker.container.inspect", &vespercv1.ContainerInspectRequest{Target: tc.target})
			if resp.GetOk() {
				t.Fatal("illegal target must fail")
			}
			if got := resp.GetErrorCode(); got != dockerops.CodeInvalid {
				t.Fatalf("error_code = %q, want validation_failed (msg %q)", got, resp.GetError())
			}
			// Validation ran BEFORE the backend: no backend call recorded.
			if len(fbv.calls) != 0 {
				t.Fatalf("backend touched despite invalid target: %v", fbv.calls)
			}
		})
	}
}

func TestDockerStopTimeoutBounds(t *testing.T) {
	fb := &fakeBackend{}
	srv, fbv, _ := dockerTestServer(t, fb)
	for _, bad := range []int64{-1, 3601} {
		resp := dockerInvoke(t, srv, "docker.container.stop", &vespercv1.ContainerStopRequest{
			Target: "web", Timeout: bad,
		})
		if resp.GetOk() {
			t.Fatalf("timeout %d must fail", bad)
		}
		if got := resp.GetErrorCode(); got != dockerops.CodeInvalid {
			t.Fatalf("timeout %d: error_code = %q", bad, got)
		}
	}
	if len(fbv.calls) != 0 {
		t.Fatalf("backend touched on bad timeout: %v", fbv.calls)
	}
}

func TestDockerStats(t *testing.T) {
	fb := &fakeBackend{stats: dockerops.Stats{
		CPUPct: 12.5, MemUsage: 1 << 28, MemLimit: 1 << 30, MemPct: 25.0,
		RXBytes: 1024, TXBytes: 2048, PIDs: 42,
	}}
	srv, _, _ := dockerTestServer(t, fb)
	resp := dockerInvoke(t, srv, "docker.container.stats", &vespercv1.ContainerStatsRequest{Target: "web"})
	if !resp.GetOk() {
		t.Fatalf("stats not ok: %s", resp.GetError())
	}
	var out vespercv1.ContainerStatsResponse
	_ = proto.Unmarshal(resp.GetResult(), &out)
	if out.GetCpuPct() != 12.5 || out.GetMemUsageBytes() != 1<<28 ||
		out.GetMemPct() != 25.0 || out.GetRxBytes() != 1024 || out.GetTxBytes() != 2048 || out.GetPids() != 42 {
		t.Fatalf("stats payload: %+v", &out)
	}
}

func TestDockerAudit_IntentsAndResults(t *testing.T) {
	fb := &fakeBackend{startState: "running"}
	srv, _, dir := dockerTestServer(t, fb)

	// Destructive op: intent + result pair.
	_ = dockerInvoke(t, srv, "docker.container.start", &vespercv1.ContainerStartRequest{Target: "web"})
	// Read op: result only.
	_ = dockerInvoke(t, srv, "docker.container.list", &vespercv1.ContainerListRequest{})

	trail, err := readTrailLines(dir)
	if err != nil {
		t.Fatal(err)
	}
	var intents, results, starts, lists int
	for _, ln := range trail {
		var rec map[string]any
		if err := json.Unmarshal(ln, &rec); err != nil {
			continue
		}
		op, _ := rec["op"].(string)
		kind, _ := rec["kind"].(string)
		switch kind {
		case "intent":
			intents++
			if op == "docker.container.start" {
				starts++
			}
		default:
			if op == "docker.container.start" {
				results++
			}
			if op == "docker.container.list" {
				lists++
			}
		}
	}
	// Destructive start → intent pair + result; read list → result only.
	if starts == 0 {
		t.Fatalf("intent audit missing for destructive start (intents=%d)", intents)
	}
	if results < 1 {
		t.Fatalf("start result audit missing (results=%d)", results)
	}
	if lists < 1 {
		t.Fatalf("list result audit missing (lists=%d)", lists)
	}
}

// ---- P0 review: inspect chain sensitive-field coverage -------------------------

// TestDockerInspect_ChainSensitiveFields walks the FULL chain shape:
// synthetic InspectResponse (with Env/Labels/HostConfig/Mounts/NetworkSettings
// loaded) → ProjectInspect → rootd Invoke → proto result bytes. The decoded
// proto message must contain no sensitive value anywhere — proving the
// projection happens at rootd, before the task result / REST.
func TestDockerInspect_ChainSensitiveFields(t *testing.T) {
	// A backend whose Inspect runs the real projection on a loaded
	// synthetic response (the SDK path minus the daemon).
	projBackend := &projectingBackend{insp: loadedInspectResponse()}
	reg := NewRootRegistry()
	if err := RegisterDockerOps(reg, projBackend.asFake()); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	aw, err := NewAuditWriter(dir, DefaultRotationBytes, DefaultReserveBytes)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(aw.Close)
	srv := NewServer(reg, aw, nil)

	resp := dockerInvoke(t, srv, "docker.container.inspect",
		&vespercv1.ContainerInspectRequest{Target: "web"})
	if !resp.GetOk() {
		t.Fatalf("inspect not ok: %s (%s)", resp.GetError(), resp.GetErrorCode())
	}
	var out vespercv1.ContainerInspectResponse
	if err := proto.Unmarshal(resp.GetResult(), &out); err != nil {
		t.Fatal(err)
	}
	// Decoded proto → JSON: every sensitive needle must be absent.
	pj, err := protojson.Marshal(&out)
	if err != nil {
		t.Fatal(err)
	}
	s := strings.ToLower(string(pj))
	for _, leak := range []string{
		"s3cret-admin", "ak_live_", "ghp_secrets", "hunter2",
		"db_password", "mysql_root_password",
		"--password=secret", "tok_live_abc123", "--api-key=secret",
		"pgpass", "postgres://admin",
		"com.vesper.vault", "deploy-key-contents",
		"/var/run/docker.sock", "/dev/sda",
		"sys_admin", "seccomp=unconfined",
		"02:42:ac:11:00:02", "ep-1234", "sandbox-64",
	} {
		if strings.Contains(s, leak) {
			t.Errorf("sensitive leak through rootd chain: %q", leak)
		}
	}
	// Basic container info survives.
	d := out.GetInspect()
	if d.GetName() != "web" || d.GetImage() != "nginx:latest" || d.GetState() != "running" {
		t.Errorf("basics lost: %+v", d)
	}
	if len(d.GetMounts()) == 0 || d.GetMounts()[0].GetSource() != "/srv/web" {
		t.Errorf("mount whitelist lost: %+v", d.GetMounts())
	}
}

// projectingBackend adapts a loaded InspectResponse into the fakeBackend
// shape by running the real ProjectInspect.
type projectingBackend struct{ insp *container.InspectResponse }

func (p *projectingBackend) asFake() *fakeBackend {
	dto := dockerops.ProjectInspect(p.insp)
	return &fakeBackend{inspect: dto, inspectID: p.insp.ID}
}

// loadedInspectResponse is the sensitive-laden fixture.
func loadedInspectResponse() *container.InspectResponse {
	return &container.InspectResponse{
		ContainerJSONBase: &container.ContainerJSONBase{
			ID: "c0ffee64", Name: "/web", Image: "sha256:imageid",
			Created: "2026-12-01T00:00:00.000000000Z", Platform: "linux/amd64",
			Args:  []string{"--token", "tok_live_abc123"},
			State: &container.State{Status: "running", Running: true, ExitCode: 0},
			HostConfig: &container.HostConfig{
				RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyAlways},
				Binds:         []string{"/var/run/docker.sock:/var/run/docker.sock"},
				CapAdd:        []string{"SYS_ADMIN"},
				PidMode:       "host",
				NetworkMode:   "host",
				Privileged:    true,
			},
		},
		Config: &container.Config{
			Image:      "nginx:latest",
			Cmd:        []string{"nginx", "--password=secret", "-g", "daemon off;"},
			Entrypoint: []string{"/docker-entrypoint.sh", "--api-key=secret"},
			Env: []string{
				"DB_PASSWORD=s3cret-admin",
				"API_KEY=ak_live_9f8e7d6c",
				"TOKEN=ghp_secrets_all_the_way_down",
				"MYSQL_ROOT_PASSWORD=hunter2",
				"DATABASE_URL=postgres://admin:pgpass@db.host:5432/prod",
			},
			Labels: map[string]string{"com.vesper.vault": "token=admin"},
			User:   "root",
		},
		Mounts: []container.MountPoint{
			{Type: "bind", Source: "/srv/web", Destination: "/usr/share/nginx/html", RW: true},
		},
		NetworkSettings: &container.NetworkSettings{
			NetworkSettingsBase: container.NetworkSettingsBase{
				Bridge: "br-1234", SandboxID: "sandbox-64",
			},
			Networks: map[string]*network.EndpointSettings{
				"bridge": {
					NetworkID: "net-bridge-64", EndpointID: "ep-1234",
					IPAddress: "172.17.0.2", MacAddress: "02:42:ac:11:00:02",
				},
			},
		},
	}
}
