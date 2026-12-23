package dockerops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
	"testing"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/containerd/errdefs/pkg/errhttp"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/go-connections/nat"
)

func TestValidateTarget(t *testing.T) {
	good := []string{"web", "nginx", "my_app-1", "a", "0", "x.y_z-1.2",
		"b8f3a2c1d4e5", strings.Repeat("a", 128)}
	for _, g := range good {
		if err := ValidateTarget(g); err != nil {
			t.Errorf("ValidateTarget(%q) = %v, want nil", g, err)
		}
	}
	bad := []string{"", "my container", "../etc/passwd", "web;rm", "a/b", ".hidden",
		"-leading", "_under_start_ok?", "tab\there", strings.Repeat("a", 129)}
	for _, b := range bad {
		err := ValidateTarget(b)
		if err == nil {
			t.Errorf("ValidateTarget(%q) = nil, want error", b)
			continue
		}
		var ce *CodeError
		if !errors.As(err, &ce) || ce.Code != CodeInvalid {
			t.Errorf("ValidateTarget(%q) code = %v", b, err)
		}
	}
}

func TestValidateTimeout(t *testing.T) {
	for _, ok := range []int64{0, 1, 3600} {
		if err := ValidateTimeout(ok); err != nil {
			t.Errorf("ValidateTimeout(%d) = %v", ok, err)
		}
	}
	for _, bad := range []int64{-1, 3601, math.MaxInt64} {
		if err := ValidateTimeout(bad); err == nil {
			t.Errorf("ValidateTimeout(%d) = nil", bad)
		}
	}
}

func TestErrorCodeExtraction(t *testing.T) {
	inner := &CodeError{Code: CodeNotFound, Msg: "inspect", Err: errors.New("boom")}
	// errors.As through a plain string wrap loses the code (documented);
	// direct chain keeps it.
	if got := ErrorCode(inner); got != CodeNotFound {
		t.Errorf("direct: %q", got)
	}
	chain := fmt.Errorf("rootd: %w", inner)
	if got := ErrorCode(chain); got != CodeNotFound {
		t.Errorf("chained: %q", got)
	}
	if got := ErrorCode(errors.New("plain")); got != "" {
		t.Errorf("plain: %q", got)
	}
	if got := ErrorCode(nil); got != "" {
		t.Errorf("nil: %q", got)
	}
}

func TestMapSDKError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"socket missing", errors.New("dial unix /var/run/docker.sock: connect: no such file or directory"), CodeDaemonDown},
		{"refused", errors.New("dial unix: connection refused"), CodeDaemonDown},
		{"perm denied", errors.New("dial unix: permission denied"), CodeDaemonDown},
		{"cannot connect", errors.New("Cannot connect to the Docker daemon at unix:///var/run/docker.sock"), CodeDaemonDown},
		{"no such container", errors.New("Error response from daemon: No such container: ghost"), CodeNotFound},
		{"no such id", errors.New("Error response from daemon: No such id: abc"), CodeNotFound},
		{"404", errors.New("Error response from daemon: Code=404"), CodeNotFound},
		{"already started", errors.New("Error response from daemon: Conflict. The container name /web is already in use by container. Container already started"), CodeConflict},
		{"409", errors.New("Code=409"), CodeConflict},
		{"not modified", errors.New("304 Not Modified"), CodeConflict},
		{"deadline", context.DeadlineExceeded, CodeTimeout},
		{"cancelled", context.Canceled, CodeTimeout},
		{"unknown", errors.New("some weird daemon failure"), CodeInternal},
		{"nil", nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := mapSDKError("inspect", tc.err)
			if got == nil {
				if tc.want != "" {
					t.Fatalf("nil error, want %s", tc.want)
				}
				return
			}
			var ce *CodeError
			if !errors.As(got, &ce) {
				t.Fatalf("not a CodeError: %v", got)
			}
			if ce.Code != tc.want {
				t.Fatalf("code = %q, want %q (err: %v)", ce.Code, tc.want, tc.err)
			}
		})
	}
}

func TestComputeStats(t *testing.T) {
	body := `{
		"cpu_stats": {"cpu_usage": {"total_usage": 3000}, "system_cpu_usage": 10000},
		"precpu_stats": {"cpu_usage": {"total_usage": 1000}, "system_cpu_usage": 5000},
		"memory_stats": {"usage": 209715200, "limit": 1073741824, "cache": 52428800, "inactive_file": 10485760},
		"networks": {"eth0": {"rx": 1024, "tx": 2048}},
		"pids_stats": {"current": 42}
	}`
	st, err := computeStats([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	// cpu: delta 2000 / delta 5000 * runtime.NumCPU * 100
	wantCPU := 2000.0 / 5000.0 * float64(runtime.NumCPU()) * 100.0
	if math.Abs(st.CPUPct-wantCPU) > 0.001 {
		t.Errorf("cpu = %v, want %v", st.CPUPct, wantCPU)
	}
	// mem: 200MB - 50MB cache - 10MB inactive = 140MB over 1GB
	if st.MemUsage != 146800640 {
		t.Errorf("mem usage = %d, want 146800640", st.MemUsage)
	}
	if st.MemLimit != 1073741824 {
		t.Errorf("mem limit = %d", st.MemLimit)
	}
	// 140MiB over 1024MiB = 13.671875%
	if math.Abs(st.MemPct-13.671875) > 0.0001 {
		t.Errorf("mem pct = %v, want 13.671875", st.MemPct)
	}
	if st.RXBytes != 1024 || st.TXBytes != 2048 || st.PIDs != 42 {
		t.Errorf("net/pids: %+v", st)
	}
}

func TestComputeStatsZeroDelta(t *testing.T) {
	body := `{"cpu_stats": {"cpu_usage": {"total_usage": 100}, "system_cpu_usage": 100},
		"precpu_stats": {"cpu_usage": {"total_usage": 100}, "system_cpu_usage": 100}}`
	st, err := computeStats([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if st.CPUPct != 0 {
		t.Errorf("zero delta cpu = %v, want 0", st.CPUPct)
	}
}

// ---- P0: inspect projection (sensitive-field whitelist) ----------------------

// TestProjectInspect_DropsSensitiveFields drives the whitelist projection
// with a synthetic InspectResponse carrying every sensitive field a real
// daemon returns: Config.Env (DB password, API key, token), Config.Labels
// (arbitrary secrets), Config.User, HostConfig privilege surface (Binds,
// Devices, CapAdd, SecurityOpt, PidMode, NetworkMode), raw Mounts and
// NetworkSettings internals (MAC, gateways, endpoints).
func TestProjectInspect_DropsSensitiveFields(t *testing.T) {
	insp := &container.InspectResponse{
		ContainerJSONBase: &container.ContainerJSONBase{
			ID:       "c0ffee64",
			Name:     "/web",
			Image:    "sha256:imageid",
			Created:  "2026-12-01T00:00:00.000000000Z",
			Platform: "linux/amd64",
			Args:     []string{"--token", "tok_live_abc123"},
			State: &container.State{
				Status:     "running",
				Running:    true,
				ExitCode:   0,
				StartedAt:  "2026-12-01T00:00:01.000000000Z",
				FinishedAt: "0001-01-01T00:00:00Z",
			},
			HostConfig: &container.HostConfig{
				RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyAlways},
				PortBindings: nat.PortMap{
					"80/tcp": []nat.PortBinding{{HostPort: "8080", HostIP: "0.0.0.0"}},
				},
				Binds: []string{"/srv/web:/usr/share/nginx/html:ro", "/var/run/docker.sock:/var/run/docker.sock"},
				Resources: container.Resources{
					Devices: []container.DeviceMapping{{PathOnHost: "/dev/sda", PathInContainer: "/dev/sda", CgroupPermissions: "rwm"}},
				},
				CapAdd:      []string{"SYS_ADMIN"},
				SecurityOpt: []string{"seccomp=unconfined"},
				PidMode:     "host",
				NetworkMode: "host",
				Privileged:  true,
			},
		},
		Config: &container.Config{
			Image:      "nginx:latest",
			Cmd:        []string{"nginx", "--password=secret", "-g", "daemon off;"},
			Entrypoint: []string{"/docker-entrypoint.sh", "--api-key=secret"},
			WorkingDir: "/srv",
			User:       "root",
			Env: []string{
				"DB_PASSWORD=s3cret-admin",
				"API_KEY=ak_live_9f8e7d6c",
				"TOKEN=ghp_secrets_all_the_way_down",
				"MYSQL_ROOT_PASSWORD=hunter2",
				"DATABASE_URL=postgres://admin:pgpass@db.host:5432/prod",
			},
			Labels: map[string]string{
				"com.vesper.vault": "token=admin",
				"secret":           "deploy-key-contents",
			},
		},
		Mounts: []container.MountPoint{
			{Type: "bind", Name: "", Source: "/srv/web", Destination: "/usr/share/nginx/html", RW: true},
			{Type: "volume", Name: "db-data", Source: "/var/lib/docker/volumes/db-data/_data", Destination: "/var/lib/mysql", RW: false},
		},
		NetworkSettings: &container.NetworkSettings{
			NetworkSettingsBase: container.NetworkSettingsBase{
				Bridge:    "br-1234",
				SandboxID: "sandbox-64",
			},
			DefaultNetworkSettings: container.DefaultNetworkSettings{
				IPAddress: "172.17.0.2",
				Gateway:   "172.17.0.1",
			},
			Networks: map[string]*network.EndpointSettings{
				"bridge": {
					NetworkID:  "net-bridge-64",
					EndpointID: "ep-1234",
					IPAddress:  "172.17.0.2",
					Gateway:    "172.17.0.1",
					MacAddress: "02:42:ac:11:00:02",
				},
			},
		},
	}

	dto := ProjectInspect(insp)

	// Whitelist survives.
	if dto.ID != "c0ffee64" || dto.Name != "web" || dto.Image != "nginx:latest" ||
		dto.ImageID != "sha256:imageid" || dto.State != "running" ||
		dto.RestartPolicy != "always" || dto.Platform != "linux/amd64" {
		t.Errorf("basics: %+v", dto)
	}
	if dto.Created != 1796083200 || dto.StartedAt != 1796083201 || dto.FinishedAt != 0 {
		t.Errorf("timestamps: created=%d started=%d finished=%d", dto.Created, dto.StartedAt, dto.FinishedAt)
	}
	if len(dto.Ports) != 1 || dto.Ports[0] != "8080:80/tcp" {
		t.Errorf("ports: %v", dto.Ports)
	}
	if dto.WorkingDir != "/srv" {
		t.Errorf("working_dir lost: %q", dto.WorkingDir)
	}
	if len(dto.Mounts) != 2 || dto.Mounts[0].Source != "/srv/web" || dto.Mounts[1].Mode != "ro" {
		t.Errorf("mounts: %+v", dto.Mounts)
	}
	if len(dto.Networks) != 1 || dto.Networks[0].Name != "bridge" ||
		dto.Networks[0].IPAddress != "172.17.0.2" || dto.Networks[0].NetworkID != "net-bridge-64" {
		t.Errorf("networks: %+v", dto.Networks)
	}

	// Serialise the whole DTO: no sensitive value may appear anywhere.
	blob, err := json.Marshal(dto)
	if err != nil {
		t.Fatal(err)
	}
	s := string(blob)
	for _, leak := range []string{
		"s3cret-admin", "ak_live_9f8e7d6c", "ghp_secrets", "hunter2", // Config.Env
		"DB_PASSWORD", "MYSQL_ROOT_PASSWORD",
		"--password=secret", "--token", "tok_live_abc123", // startup args
		"--api-key=secret", "pgpass", "postgres://admin", // env url + argv
		"com.vesper.vault", "deploy-key-contents", // Labels
		"\"User\":\"root\"", "USER=root", // Config.User
		"/var/run/docker.sock", "/dev/sda", // HostConfig.Binds/Devices
		"SYS_ADMIN", "seccomp=unconfined", // CapAdd/SecurityOpt
		"02:42:ac:11:00:02", "172.17.0.1", "ep-1234", // NetworkSettings internals
		"privileged", "pidmode", "networkmode",
	} {
		if strings.Contains(strings.ToLower(s), strings.ToLower(leak)) {
			t.Errorf("sensitive leak in DTO: %q", leak)
		}
	}
}

// TestProjectInspect_NilGuards: a partially-populated inspect (no Config,
// no HostConfig, no NetworkSettings, no State) must project without panic.
func TestProjectInspect_NilGuards(t *testing.T) {
	dto := ProjectInspect(&container.InspectResponse{
		ContainerJSONBase: &container.ContainerJSONBase{ID: "x", Name: "/x", Created: "bogus"},
	})
	if dto == nil || dto.ID != "x" || dto.Name != "x" || dto.Created != 0 {
		t.Fatalf("nil-guard projection: %+v", dto)
	}
}

// ---- P1 review: typed error precedence over string matching ---------------------

// TestMapSDKError_TypedErrdefs builds the errors the way the docker client
// actually does — errhttp.ToNative wraps the daemon's status body into a
// containerd errdef error (404→NotFound, 409→Conflict, 304→NotModified) —
// and asserts mapSDKError decides on the TYPE, not the message text. A
// hostile/mysterious message body ("something weird happened") still maps
// by status.
func TestMapSDKError_TypedErrdefs(t *testing.T) {
	cases := []struct {
		status int
		want   string
	}{
		{404, CodeNotFound},
		{409, CodeConflict},
		{304, CodeConflict},
		{400, CodeInternal}, // invalid param — not a state code
		{500, CodeInternal},
	}
	for _, tc := range cases {
		body := fmt.Errorf("something weird happened (no magic words in here)")
		err := errhttp.ToNative(tc.status)
		if err == nil {
			t.Fatalf("status %d: ToNative returned nil", tc.status)
		}
		// Mirror the client's wrap: errhttp error over the body error.
		wrapped := fmt.Errorf("%w: %w", err, body)
		got := mapSDKError("op", wrapped)
		if ErrorCode(got) != tc.want {
			t.Errorf("status %d: got %q, want %q", tc.status, ErrorCode(got), tc.want)
		}
	}
	// NotFound must survive even under a nested opaque body.
	nf := errhttp.ToNative(404)
	if cerrdefs.IsNotFound(nf) != true {
		t.Error("sanity: 404 must be IsNotFound")
	}
}
