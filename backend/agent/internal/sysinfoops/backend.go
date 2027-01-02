package sysinfoops

// backend.go — the side-effecting half: /proc reads and the exec'd tools
// (df, ip, journalctl, journalctl vacuum, docker, apt-get). Rootd runs it.

import (
	"strconv"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Backend is the surface register_sysinfoops.go drives.
type Backend interface {
	Overview() (Overview, error)
	Disks(all bool) ([]Disk, error)
	Network() (Network, error)
	Journal(ctx context.Context, lines int32, unit, grep string) (string, int64, error)
	GPU() ([]Gpu, string, error)
	Clean(ctx context.Context, targets []string) ([]CleanResult, error)
}

// CleanResult is one cleanup target's outcome.
type CleanResult struct {
	Target string
	Output string
	OK     bool
}

// SysBackend is the production Backend.
type SysBackend struct{}

func NewSysBackend() *SysBackend { return &SysBackend{} }

// ---- overview -----------------------------------------------------------------

func (b *SysBackend) Overview() (Overview, error) {
	var o Overview
	host, err := os.Hostname()
	if err == nil {
		o.Hostname = host
	}
	if raw, err := os.ReadFile("/etc/os-release"); err == nil {
		o.OSID, o.OSName, o.OSVersion = ParseOSRelease(string(raw))
	}
	if raw, err := os.ReadFile("/proc/uptime"); err == nil {
		if up, err := ParseUptime(string(raw)); err == nil {
			o.UptimeSec = int64(up)
		}
	}
	if raw, err := os.ReadFile("/proc/stat"); err == nil {
		if bt, err := ParseBootTime(string(raw)); err == nil {
			o.BootTime = time.Unix(bt, 0).UTC().Format(time.RFC3339)
		}
	}
	if raw, err := os.ReadFile("/proc/loadavg"); err == nil {
		o.Load1, o.Load5, o.Load15, _ = ParseLoadavg(string(raw))
	}
	if raw, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		o.CPUModel, o.CPUCores = ParseCPUInfo(string(raw))
	}
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		mt, _, ma, st, sf := ParseMeminfo(string(raw))
		o.MemTotal = mt * 1024
		o.MemAvail = ma * 1024
		o.MemUsed = (mt - ma) * 1024
		o.SwapTotal = st * 1024
		o.SwapUsed = (st - sf) * 1024
	}
	// uname
	if out, err := exec.Command("uname", "-mr").Output(); err == nil {
		f := strings.Fields(string(out))
		if len(f) >= 2 {
			o.Kernel, o.Arch = f[0], f[1]
		}
	}
	// root disk via df -kP /
	if out, err := exec.Command("df", "-kP", "/").Output(); err == nil {
		ds := ParseDF(string(out))
		if len(ds) > 0 {
			o.DiskTotal, o.DiskUsed, o.DiskFree = ds[0].Size, ds[0].Used, ds[0].Avail
		}
	}
	return o, nil
}

// ---- disks --------------------------------------------------------------------

func (b *SysBackend) Disks(all bool) ([]Disk, error) {
	out, err := exec.Command("df", "-kP").Output()
	if err != nil {
		return nil, &CodeError{Code: CodeSysinfo, Msg: err.Error()}
	}
	disks := ParseDF(string(out))
	// enrich with findmnt types when available
	if t, err := exec.Command("findmnt", "-o", "TARGET,SOURCE,FSTYPE", "-r", "-n").Output(); err == nil {
		types := map[string]string{}
		for _, line := range strings.Split(string(t), "\n") {
			f := strings.Fields(line)
			if len(f) >= 3 {
				types[f[0]] = f[2]
			}
		}
		for i := range disks {
			if ty, ok := types[disks[i].Mount]; ok {
				disks[i].Type = ty
			}
		}
	}
	if !all {
		var kept []Disk
		for _, d := range disks {
			if d.Type == "disk" || isRealFS(d.Type) {
				kept = append(kept, d)
			}
		}
		disks = kept
	}
	return disks, nil
}

func isRealFS(t string) bool {
	switch t {
	case "ext4", "ext3", "ext2", "xfs", "btrfs", "zfs", "vfat", "exfat", "ntfs", "f2fs":
		return true
	}
	return false
}

// ---- network ------------------------------------------------------------------

func (b *SysBackend) Network() (Network, error) {
	var n Network
	out, err := exec.Command("ip", "-j", "-d", "addr", "show").Output()
	if err == nil {
		n.Interfaces = ParseIPAddr(string(out))
	}
	if out, err := exec.Command("ip", "route", "show", "default").Output(); err == nil {
		n.DefaultDev, n.DefaultVia = ParseIPRoute(string(out))
	}
	if raw, err := os.ReadFile("/etc/resolv.conf"); err == nil {
		n.Nameservers = ParseResolvConf(string(raw))
	}
	return n, nil
}

// ---- journal --------------------------------------------------------------------

func (b *SysBackend) Journal(ctx context.Context, lines int32, unit, grep string) (string, int64, error) {
	if lines <= 0 {
		lines = 200
	}
	if lines > 2000 {
		lines = 2000
	}
	args := []string{"-n", fmt.Sprint(lines), "--no-pager", "-o", "short-iso"}
	if unit != "" {
		args = append(args, "-u", unit)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return "", 0, &CodeError{Code: CodeSysinfo, Msg: fmt.Sprintf("journalctl: %v", err)}
	}
	text := JournalCap(string(out))
	if grep != "" {
		g := strings.ToLower(grep)
		var kept []string
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(strings.ToLower(line), g) {
				kept = append(kept, line)
			}
		}
		text = strings.Join(kept, "\n")
	}
	count := int64(strings.Count(strings.TrimSpace(text), "\n")) + 1
	if strings.TrimSpace(text) == "" {
		count = 0
	}
	return text, count, nil
}

// ---- clean ----------------------------------------------------------------------

var cleanTargets = map[string]func(ctx context.Context) (string, error){
	"journal": func(ctx context.Context) (string, error) {
		return run(ctx, "journalctl", "--vacuum", "--vacuum-size=200M")
	},
	"docker": func(ctx context.Context) (string, error) {
		return run(ctx, "docker", "system", "prune", "-f")
	},
	"apt": func(ctx context.Context) (string, error) {
		return run(ctx, "apt-get", "clean")
	},
}

// Gpu is one row of sysinfo.gpu.
type Gpu struct {
	Name        string
	MemTotal    string // bytes
	MemUsed     string // bytes
	Utilization float64
	Temperature int64
}

// GPU queries nvidia-smi (M2.14, 1Panel gpu absorption). No driver present is
// not an error — empty list, empty driver, nil error; the UI renders the
// honest "未检测到". Driver version rides along from /proc/driver/nvidia.
func (b *SysBackend) GPU() ([]Gpu, string, error) {
	out, err := run(context.Background(), "nvidia-smi",
		"--query-gpu=name,memory.total,memory.used,utilization.gpu,temperature.gpu",
		"--format=csv,noheader,nounits")
	if err != nil {
		return nil, "", nil // no nvidia-smi → no GPUs, honestly
	}
	var gpus []Gpu
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		f := strings.Split(line, ",")
		if len(f) < 5 {
			continue
		}
		miB, _ := strconv.ParseFloat(strings.TrimSpace(f[1]), 64)
		usedMiB, _ := strconv.ParseFloat(strings.TrimSpace(f[2]), 64)
		util, _ := strconv.ParseFloat(strings.TrimSpace(f[3]), 64)
		temp, _ := strconv.ParseInt(strings.TrimSpace(f[4]), 10, 64)
		gpus = append(gpus, Gpu{
			Name:        strings.TrimSpace(f[0]),
			MemTotal:    strconv.FormatInt(int64(miB*1024*1024), 10),
			MemUsed:     strconv.FormatInt(int64(usedMiB*1024*1024), 10),
			Utilization: util,
			Temperature: temp,
		})
	}
	driver := ""
	if raw, err := os.ReadFile("/proc/driver/nvidia/version"); err == nil {
		// "NVRM version: NVIDIA UNIX x86_64 Kernel Module  550.90.07  ..."
		for _, w := range strings.Fields(string(raw)) {
			if strings.Count(w, ".") == 2 && strings.HasPrefix(w, "5") || strings.HasPrefix(w, "4") {
				driver = w
				break
			}
		}
	}
	return gpus, driver, nil
}

func run(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if len(text) > 4096 {
		text = text[len(text)-4096:]
	}
	return text, err
}

func (b *SysBackend) Clean(ctx context.Context, targets []string) ([]CleanResult, error) {
	if len(targets) == 0 {
		targets = []string{"journal", "docker", "apt"}
	}
	var results []CleanResult
	for _, t := range targets {
		fn, ok := cleanTargets[t]
		if !ok {
			return nil, &CodeError{Code: CodeValidation, Msg: "清理目标 " + t + " 不是 journal/docker/apt 之一"}
		}
		out, err := fn(ctx)
		results = append(results, CleanResult{Target: t, Output: out, OK: err == nil})
	}
	return results, nil
}

// ---- typed errors -----------------------------------------------------------------

const (
	CodeSysinfo    = "sysinfo_error"
	CodeValidation = "validation_failed"
)

// CodeError is a typed sysinfoops error (rootd unwraps VesperErrorCode).
type CodeError struct {
	Code string
	Msg  string
}

func (e *CodeError) Error() string           { return e.Msg }
func (e *CodeError) Unwrap() error           { return nil }
func (e *CodeError) VesperErrorCode() string { return e.Code }