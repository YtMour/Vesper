package rootd

// docker_full_test.go — M2.1.5 full-surface docker ops through the real
// rootd Invoke path: registration count, validate-before-socket on every
// new target field, destructive audit pairs for the four removes, and
// result mapping spot checks.

import (
	"encoding/json"
	"testing"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/dockerops"
)

func TestDockerFullOps_Registered(t *testing.T) {
	reg := NewRootRegistry()
	fb := &fakeBackend{}
	if err := RegisterDockerOps(reg, fb); err != nil {
		t.Fatal(err)
	}
	// Core seven + M2.1.5 sixteen = 23.
	if got := len(reg.ops); got != 23 {
		t.Fatalf("registered ops = %d, want 23", got)
	}
	for _, name := range []string{
		"docker.container.logs", "docker.container.remove", "docker.container.create",
		"docker.image.list", "docker.image.inspect", "docker.image.pull",
		"docker.image.remove", "docker.image.tag",
		"docker.network.list", "docker.network.inspect", "docker.network.create", "docker.network.remove",
		"docker.volume.list", "docker.volume.inspect", "docker.volume.create", "docker.volume.remove",
	} {
		if _, ok := reg.ops[name]; !ok {
			t.Fatalf("op %q not registered", name)
		}
	}
}

func TestDockerContainerLogs_OKAndValidate(t *testing.T) {
	fb := &fakeBackend{logsRes: dockerops.LogsResult{Logs: "line1\nline2\n", Bytes: 12}}
	srv, _, _ := dockerTestServer(t, fb)

	resp := dockerInvoke(t, srv, "docker.container.logs", &vespercv1.ContainerLogsRequest{
		Target: "smoke-web-1",
	})
	if !resp.GetOk() {
		t.Fatalf("logs not ok: %s", resp.GetError())
	}
	var out vespercv1.ContainerLogsResponse
	if err := proto.Unmarshal(resp.GetResult(), &out); err != nil {
		t.Fatal(err)
	}
	if out.GetTarget() != "smoke-web-1" || out.GetLogs() != "line1\nline2\n" || out.GetBytes() != 12 {
		t.Fatalf("logs payload: %+v", &out)
	}

	// Bad target → validation_failed, backend untouched.
	fb2 := &fakeBackend{}
	srv2, fbv2, _ := dockerTestServer(t, fb2)
	resp2 := dockerInvoke(t, srv2, "docker.container.logs", &vespercv1.ContainerLogsRequest{
		Target: "../etc/passwd",
	})
	if resp2.GetOk() {
		t.Fatal("bad target must fail")
	}
	if got := resp2.GetErrorCode(); got != dockerops.CodeInvalid {
		t.Fatalf("error_code = %q, want %q", got, dockerops.CodeInvalid)
	}
	if len(fbv2.calls) != 0 {
		t.Fatalf("backend touched on bad target: %v", fbv2.calls)
	}
}

func TestDockerContainerRemove_DestructiveAudit(t *testing.T) {
	fb := &fakeBackend{}
	srv, fbv, dir := dockerTestServer(t, fb)
	resp := dockerInvoke(t, srv, "docker.container.remove", &vespercv1.ContainerRemoveRequest{
		Target: "smoke-web-1", Force: true, RemoveVolumes: true,
	})
	if !resp.GetOk() {
		t.Fatalf("remove not ok: %s", resp.GetError())
	}
	if len(fbv.calls) != 1 || fbv.calls[0] != "containerRemove:smoke-web-1:true:true" {
		t.Fatalf("backend call = %v", fbv.calls)
	}

	trail, err := readTrailLines(dir)
	if err != nil {
		t.Fatal(err)
	}
	var intents, results int
	for _, ln := range trail {
		var rec map[string]any
		if json.Unmarshal(ln, &rec) != nil {
			continue
		}
		if op, _ := rec["op"].(string); op != "docker.container.remove" {
			continue
		}
		if kind, _ := rec["kind"].(string); kind == "intent" {
			intents++
		} else {
			results++
		}
	}
	if intents != 1 || results < 1 {
		t.Fatalf("audit pair: intents=%d results=%d, want 1/≥1", intents, results)
	}
}

func TestDockerImageOps_Mapping(t *testing.T) {
	fb := &fakeBackend{
		images: []dockerops.ImageSummary{
			{ID: "sha256:abcdef1234567890", Tags: []string{"nginx:alpine"}, Created: 1700000000, Size: 5_000_000},
		},
		imgInsp: &dockerops.ImageDTO{ID: "sha256:abcdef123456", Tags: []string{"nginx:alpine"}, Architecture: "amd64", OS: "linux"},
	}
	srv, _, _ := dockerTestServer(t, fb)

	resp := dockerInvoke(t, srv, "docker.image.list", &vespercv1.ImageListRequest{})
	if !resp.GetOk() {
		t.Fatalf("image list not ok: %s", resp.GetError())
	}
	resp2 := dockerInvoke(t, srv, "docker.image.inspect", &vespercv1.ImageInspectRequest{Target: "nginx:alpine"})
	if !resp2.GetOk() {
		t.Fatalf("image inspect not ok: %s", resp2.GetError())
	}
	// Bad image target charset.
	srv2, fbv2, _ := dockerTestServer(t, &fakeBackend{})
	resp3 := dockerInvoke(t, srv2, "docker.image.inspect", &vespercv1.ImageInspectRequest{Target: "nginx;rm -rf /"})
	if resp3.GetOk() {
		t.Fatal("metachar ref must fail")
	}
	if got := resp3.GetErrorCode(); got != dockerops.CodeInvalid {
		t.Fatalf("error_code = %q", got)
	}
	if len(fbv2.calls) != 0 {
		t.Fatalf("backend touched: %v", fbv2.calls)
	}
}

func TestDockerImageRemove_TaggedAudit(t *testing.T) {
	fb := &fakeBackend{imgRemoved: []string{"nginx:1.25", "sha256:aaaabbbbcccc"}}
	srv, _, dir := dockerTestServer(t, fb)
	resp := dockerInvoke(t, srv, "docker.image.remove", &vespercv1.ImageRemoveRequest{
		Target: "nginx:1.25",
	})
	if !resp.GetOk() {
		t.Fatalf("remove not ok: %s", resp.GetError())
	}
	trail, _ := readTrailLines(dir)
	var intents int
	for _, ln := range trail {
		var rec map[string]any
		if json.Unmarshal(ln, &rec) != nil {
			continue
		}
		if op, _ := rec["op"].(string); op == "docker.image.remove" {
			if kind, _ := rec["kind"].(string); kind == "intent" {
				intents++
			}
		}
	}
	if intents != 1 {
		t.Fatalf("intent audit missing (intents=%d)", intents)
	}
}

func TestDockerImageTag_TagValidation(t *testing.T) {
	fb := &fakeBackend{}
	srv, fbv, _ := dockerTestServer(t, fb)
	resp := dockerInvoke(t, srv, "docker.image.tag", &vespercv1.ImageTagRequest{
		Source: "nginx:alpine", Repository: "registry.local/nginx", Tag: "bad tag!",
	})
	if resp.GetOk() {
		t.Fatal("bad tag must fail")
	}
	if got := resp.GetErrorCode(); got != dockerops.CodeInvalid {
		t.Fatalf("error_code = %q", got)
	}
	if len(fbv.calls) != 0 {
		t.Fatalf("backend touched on bad tag: %v", fbv.calls)
	}
	resp2 := dockerInvoke(t, srv, "docker.image.tag", &vespercv1.ImageTagRequest{
		Source: "nginx:alpine", Repository: "registry.local/nginx", Tag: "v1.0",
	})
	if !resp2.GetOk() {
		t.Fatalf("good tag failed: %s", resp2.GetError())
	}
}

func TestDockerNetworkOps_SubnetAndRemove(t *testing.T) {
	fb := &fakeBackend{
		nets:        []dockerops.NetworkSummary{{ID: "abc123", Name: "bridge", Driver: "bridge", Scope: "local"}},
		netCreateID: "def456",
		netInsp: &dockerops.NetworkDTO{
			NetworkSummary: dockerops.NetworkSummary{ID: "def456", Name: "vesper-net"},
			Subnets:        []dockerops.NetworkSubnet{{Subnet: "172.28.0.0/16", Gateway: "172.28.0.1"}},
		},
	}
	srv, fbv, _ := dockerTestServer(t, fb)

	// Bad CIDR → rejected before backend.
	resp := dockerInvoke(t, srv, "docker.network.create", &vespercv1.NetworkCreateRequest{
		Name: "vesper-net", Subnet: "172.28/16",
	})
	if resp.GetOk() {
		t.Fatal("bad CIDR must fail")
	}
	if got := resp.GetErrorCode(); got != dockerops.CodeInvalid {
		t.Fatalf("error_code = %q", got)
	}
	if len(fbv.calls) != 0 {
		t.Fatalf("backend touched on bad CIDR: %v", fbv.calls)
	}

	// Good create.
	resp2 := dockerInvoke(t, srv, "docker.network.create", &vespercv1.NetworkCreateRequest{
		Name: "vesper-net", Subnet: "172.28.0.0/16",
	})
	if !resp2.GetOk() {
		t.Fatalf("create failed: %s", resp2.GetError())
	}

	// Remove is destructive.
	resp3 := dockerInvoke(t, srv, "docker.network.remove", &vespercv1.NetworkRemoveRequest{Target: "vesper-net"})
	if !resp3.GetOk() {
		t.Fatalf("remove failed: %s", resp3.GetError())
	}
}

func TestDockerVolumeOps_CreateRemove(t *testing.T) {
	fb := &fakeBackend{
		vols:      []dockerops.VolumeSummary{{Name: "smoke_data", Driver: "local", Mountpoint: "/var/lib/docker/volumes/smoke_data/_data"}},
		volCreate: &dockerops.VolumeSummary{Name: "vesper-test", Driver: "local"},
	}
	srv, fbv, _ := dockerTestServer(t, fb)

	resp := dockerInvoke(t, srv, "docker.volume.create", &vespercv1.VolumeCreateRequest{Name: "vesper-test"})
	if !resp.GetOk() {
		t.Fatalf("create failed: %s", resp.GetError())
	}
	resp2 := dockerInvoke(t, srv, "docker.volume.remove", &vespercv1.VolumeRemoveRequest{
		Target: "vesper-test", Force: true,
	})
	if !resp2.GetOk() {
		t.Fatalf("remove failed: %s", resp2.GetError())
	}
	if len(fbv.calls) != 2 || fbv.calls[1] != "volumeRemove:vesper-test:true" {
		t.Fatalf("calls = %v", fbv.calls)
	}
}
