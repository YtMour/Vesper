// Package ops implements the P1 read-only typed ops (sys.info, sys.uptime,
// sys.disk) and registers them into the op registry. Platform collection is
// dependency-free: /proc on linux, kernel32 on windows, best effort elsewhere.
package ops

import (
	"context"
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
