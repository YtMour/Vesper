package dockerops

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
	"testing"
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
