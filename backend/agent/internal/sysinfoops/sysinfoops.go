// Package sysinfoops is the M2.3 host-tools engine: the overview numbers
// (/proc, /etc/os-release, uname), the mount table (df), the network
// (ip -j addr), the journal (journalctl) and the cleanup trio (journal
// vacuum, docker prune, apt clean). Root-only.
//
// Pure parts (unit-tested): meminfo, loadavg, os-release, uptime, df line,
// ip-address JSON, journal cap. The side-effecting half (exec) lives in
// backend.go.
package sysinfoops

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// MaxJournalBytes caps one journal response.
const MaxJournalBytes = 256 * 1024

// Overview is sysinfo.overview's payload.
type Overview struct {
	Hostname    string
	OSID        string
	OSName      string
	OSVersion   string
	Kernel      string
	Arch        string
	UptimeSec   int64
	BootTime    string // RFC3339
	CPUModel    string
	CPUCores    int64
	Load1       float64
	Load5       float64
	Load15      float64
	MemTotal    int64 // bytes
	MemAvail    int64
	MemUsed     int64
	SwapTotal   int64
	SwapUsed    int64
	DiskTotal   int64
	DiskUsed    int64
	DiskFree    int64
}

// Disk is one row of sysinfo.disks.
type Disk struct {
	Filesystem string
	Size       int64 // bytes
	Used       int64
	Avail      int64
	UsePercent string
	Mount      string
	Type       string
}

// NetIface is one row of sysinfo.network.
type NetIface struct {
	Name   string
	State  string
	MTU    int64
	MAC    string
	Addrs4 []string
	Addrs6 []string
}

// Network is sysinfo.network's payload.
type Network struct {
	Interfaces   []NetIface
	DefaultDev   string
	DefaultVia   string
	Nameservers  []string
}

// ParseMeminfo reads /proc/meminfo. Values are kB.
func ParseMeminfo(text string) (memTotal, memFree, memAvail, swapTotal, swapFree int64) {
	for _, line := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		n, _ := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), " kB")), 10, 64)
		switch k {
		case "MemTotal":
			memTotal = n
		case "MemFree":
			memFree = n
		case "MemAvailable":
			memAvail = n
		case "SwapTotal":
			swapTotal = n
		case "SwapFree":
			swapFree = n
		}
	}
	return
}

// ParseLoadavg reads /proc/loadavg.
func ParseLoadavg(text string) (l1, l5, l15 float64, err error) {
	f := strings.Fields(text)
	if len(f) < 3 {
		return 0, 0, 0, fmt.Errorf("loadavg 字段不够")
	}
	l1, _ = strconv.ParseFloat(f[0], 64)
	l5, _ = strconv.ParseFloat(f[1], 64)
	l15, _ = strconv.ParseFloat(f[2], 64)
	return
}

// ParseUptime reads /proc/uptime.
func ParseUptime(text string) (float64, error) {
	f := strings.Fields(text)
	if len(f) < 1 {
		return 0, fmt.Errorf("uptime 为空")
	}
	v, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0, err
	}
	return v, nil
}

// ParseOSRelease reads /etc/os-release (shell-ish KEY="value" lines).
func ParseOSRelease(text string) (id, name, version string) {
	for _, line := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"`)
		switch k {
		case "ID":
			id = v
		case "PRETTY_NAME":
			name = v
		case "VERSION_ID":
			version = v
		}
	}
	return
}

// ParseCPUInfo reads /proc/cpuinfo: model name + core count.
func ParseCPUInfo(text string) (model string, cores int64) {
	cores = 1
	for _, line := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "model name":
			if model == "" {
				model = v
			}
		case "processor":
			cores++
		}
	}
	return
}

// ParseBootTime reads the btime line of /proc/stat (epoch seconds).
func ParseBootTime(text string) (int64, error) {
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "btime ") {
			return strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "btime ")), 10, 64)
		}
	}
	return 0, fmt.Errorf("btime 缺失")
}

// ParseDF parses "df -kP" output. Columns: Filesystem 1024-blocks Used
// Available Capacity Mounted on — the mount point may contain spaces, so
// everything after column 5 is the mount. Returns bytes.
func ParseDF(text string) []Disk {
	var out []Disk
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Filesystem") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 6 {
			continue
		}
		blocks, _ := strconv.ParseInt(f[1], 10, 64)
		used, _ := strconv.ParseInt(f[2], 10, 64)
		avail, _ := strconv.ParseInt(f[3], 10, 64)
		// df -kP wraps long device names onto a second line; the wrapped
		// line carries only 5 fields — fields < 6 already skipped.
		mount := strings.Join(f[5:], " ")
		out = append(out, Disk{
			Filesystem: f[0],
			Size:       blocks * 1024,
			Used:       used * 1024,
			Avail:      avail * 1024,
			UsePercent: f[4],
			Mount:      mount,
			Type:       dfType(f[0]),
		})
	}
	return out
}

// dfType maps the device column to a filesystem type guess (df -kP has no
// type column; the backend enriches with findmnt when available).
func dfType(dev string) string {
	if strings.HasPrefix(dev, "/dev/") {
		return "disk"
	}
	return "pseudo"
}

// ---- ip -j addr show ---------------------------------------------------------

type ipAddrInfo struct {
	Family     string `json:"family"` // inet / inet6
	Local      string `json:"local"`
	PrefixLen  int    `json:"prefixlen"`
	Broadcast  string `json:"broadcast"`
	Scope      string `json:"scope"`
	Label      string `json:"label"`
}

type ipAddr struct {
	IfName    string       `json:"ifname"`
	Operstate string       `json:"operstate"`
	LinkType  string       `json:"link_type"`
	Address   string       `json:"address"` // top-level MAC on modern iproute2
	MTU       int          `json:"mtu"`
	Addresses []ipAddrInfo `json:"addr_info"`
}

type ipAddrMAC struct {
	Attributes struct {
		Kind string `json:"kind"`
		Data struct {
			Address string `json:"address"`
		} `json:"data"`
	} `json:"attributes"`
}

// ParseIPAddr parses "ip -j -d addr show" (with -d the link kind/mac live
// in info). Returns interfaces keyed by name.
func ParseIPAddr(text string) []NetIface {
	var raw []struct {
		IfName    string       `json:"ifname"`
		Operstate string       `json:"operstate"`
		LinkType  string       `json:"link_type"`
		Address   string       `json:"address"`
		MTU       int          `json:"mtu"`
		AddrInfo  []ipAddrInfo `json:"addr_info"`
		Info      []ipAddrMAC  `json:"info"` // older iproute2 -d shape
	}
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		return nil
	}
	var out []NetIface
	for _, r := range raw {
		it := NetIface{Name: r.IfName, State: r.Operstate, MTU: int64(r.MTU)}
		if r.LinkType == "ether" {
			it.MAC = r.Address
		}
		for _, inf := range r.Info {
			if inf.Attributes.Kind == "ether" && it.MAC == "" {
				it.MAC = inf.Attributes.Data.Address
			}
		}
		for _, a := range r.AddrInfo {
			cidr := a.Local
			if a.PrefixLen > 0 {
				cidr = fmt.Sprintf("%s/%d", a.Local, a.PrefixLen)
			}
			if a.Family == "inet" {
				it.Addrs4 = append(it.Addrs4, cidr)
			} else if a.Family == "inet6" && a.Scope != "host" {
				it.Addrs6 = append(it.Addrs6, cidr)
			}
		}
		out = append(out, it)
	}
	return out
}

// ParseIPRoute finds the default route in "ip route show default" output.
func ParseIPRoute(text string) (dev, via string) {
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) >= 3 && f[0] == "default" {
			for i, tok := range f {
				if tok == "via" && i+1 < len(f) {
					via = f[i+1]
				}
				if tok == "dev" && i+1 < len(f) {
					dev = f[i+1]
				}
			}
			if dev != "" {
				return
			}
		}
	}
	return
}

// ParseResolvConf reads nameserver lines.
func ParseResolvConf(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if ns, ok := strings.CutPrefix(strings.TrimSpace(line), "nameserver "); ok {
			out = append(out, strings.TrimSpace(ns))
		}
	}
	return out
}

// JournalCap truncates journal output to MaxJournalBytes (keeping the TAIL).
func JournalCap(s string) string {
	if len(s) <= MaxJournalBytes {
		return s
	}
	return s[len(s)-MaxJournalBytes:]
}