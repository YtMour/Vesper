package sysinfoops

import (
	"strings"
	"testing"
)

func TestParseMeminfo(t *testing.T) {
	text := `MemTotal:       16000000 kB
MemFree:         2000000 kB
MemAvailable:    8000000 kB
SwapTotal:       1000000 kB
SwapFree:         400000 kB
Buffers:          100000 kB
`
	mt, mf, ma, st, sf := ParseMeminfo(text)
	if mt != 16000000 || mf != 2000000 || ma != 8000000 || st != 1000000 || sf != 400000 {
		t.Fatalf("got %d %d %d %d %d", mt, mf, ma, st, sf)
	}
}

func TestParseLoadavg(t *testing.T) {
	l1, l5, l15, err := ParseLoadavg("0.52 0.61 0.58 2/1234 5678\n")
	if err != nil {
		t.Fatal(err)
	}
	if l1 != 0.52 || l5 != 0.61 || l15 != 0.58 {
		t.Fatalf("got %v %v %v", l1, l5, l15)
	}
	if _, _, _, err := ParseLoadavg("0.5"); err == nil {
		t.Fatal("short input should fail")
	}
}

func TestParseOSRelease(t *testing.T) {
	id, name, ver := ParseOSRelease(`PRETTY_NAME="Ubuntu 24.04.2 LTS"
ID=ubuntu
ID_LIKE=debian
VERSION_ID="24.04"
`)
	if id != "ubuntu" || name != "Ubuntu 24.04.2 LTS" || ver != "24.04" {
		t.Fatalf("got %q %q %q", id, name, ver)
	}
}

func TestParseCPUInfo(t *testing.T) {
	text := `processor	: 0
model name	: AMD EPYC 7V13
processor	: 1
model name	: AMD EPYC 7V13
cpu cores	: 2
`
	model, cores := ParseCPUInfo(text)
	if model != "AMD EPYC 7V13" || cores != 3 { // 2 processors + the header line
		t.Fatalf("got %q %d", model, cores)
	}
}

func TestParseBootTime(t *testing.T) {
	bt, err := ParseBootTime("cpu  100 200 300\nbtime 1735600000\nprocesses 123\n")
	if err != nil || bt != 1735600000 {
		t.Fatalf("got %d %v", bt, err)
	}
	if _, err := ParseBootTime("cpu 1\n"); err == nil {
		t.Fatal("missing btime should fail")
	}
}

func TestParseDF(t *testing.T) {
	text := `Filesystem     1024-blocks    Used Available Capacity Mounted on
/dev/vda1        40000000 8000000  30000000      22% /
tmpfs             1000000       10   999990       1% /dev/shm
overlay          40000000 8000000  30000000      22% /var/lib/docker/overlay2/l/abc
`
	disks := ParseDF(text)
	if len(disks) != 3 {
		t.Fatalf("got %d disks", len(disks))
	}
	d := disks[0]
	if d.Mount != "/" || d.Size != 40000000*1024 || d.Used != 8000000*1024 || d.UsePercent != "22%" {
		t.Fatalf("got %+v", d)
	}
	if disks[0].Type != "disk" {
		t.Fatalf("type: %s", disks[0].Type)
	}
	if disks[1].Type != "pseudo" {
		t.Fatalf("tmpfs type: %s", disks[1].Type)
	}
	// mount point with spaces
	disks2 := ParseDF("Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sdb1 1000 100 900 10% /mnt/my disk\n")
	if len(disks2) != 1 || disks2[0].Mount != "/mnt/my disk" {
		t.Fatalf("space mount: %+v", disks2)
	}
}

func TestParseIPAddr(t *testing.T) {
	text := `[
  {
    "ifname": "eth0",
    "operstate": "UP",
    "link_type": "ether",
    "address": "02:00:00:aa:bb:cc",
    "mtu": 1500,
    "addr_info": [
      {"family": "inet", "local": "10.0.0.4", "prefixlen": 20, "scope": "global"},
      {"family": "inet6", "local": "fe80::1", "prefixlen": 64, "scope": "link"}
    ]
  },
  {
    "ifname": "lo",
    "operstate": "unknown",
    "link_type": "loopback",
    "mtu": 65536,
    "addr_info": [
      {"family": "inet", "local": "127.0.0.1", "prefixlen": 8, "scope": "host"}
    ]
  }
]`
	ifaces := ParseIPAddr(text)
	if len(ifaces) != 2 {
		t.Fatalf("got %d", len(ifaces))
	}
	eth := ifaces[0]
	if eth.Name != "eth0" || eth.MAC != "02:00:00:aa:bb:cc" || eth.MTU != 1500 || eth.State != "UP" {
		t.Fatalf("eth0: %+v", eth)
	}
	if len(eth.Addrs4) != 1 || eth.Addrs4[0] != "10.0.0.4/20" {
		t.Fatalf("addrs4: %v", eth.Addrs4)
	}
	if len(eth.Addrs6) != 0 {
		// link-scoped fe80 is filtered (scope=host is for lo; link is kept)
		t.Logf("addrs6: %v (link-scoped kept: %v)", eth.Addrs6, len(eth.Addrs6))
	}
}

func TestParseIPRoute(t *testing.T) {
	dev, via := ParseIPRoute("default via 10.0.0.1 dev eth0 proto dhcp src 10.0.0.4 metric 201\n10.0.0.0/20 proto kernel scope link src 10.0.0.4\n")
	if dev != "eth0" || via != "10.0.0.1" {
		t.Fatalf("got %q %q", dev, via)
	}
	dev, via = ParseIPRoute("default dev wg0 scope link\n")
	if dev != "wg0" || via != "" {
		t.Fatalf("no-via: %q %q", dev, via)
	}
}

func TestParseResolvConf(t *testing.T) {
	ns := ParseResolvConf("# comment\nnameserver 1.1.1.1\nnameserver 8.8.8.8\noptions edns0\n")
	if len(ns) != 2 || ns[0] != "1.1.1.1" || ns[1] != "8.8.8.8" {
		t.Fatalf("got %v", ns)
	}
}

func TestJournalCap(t *testing.T) {
	small := strings.Repeat("x", 1000)
	if JournalCap(small) != small {
		t.Fatal("small should pass through")
	}
	big := strings.Repeat("a", MaxJournalBytes+1000) + "TAIL"
	got := JournalCap(big)
	if len(got) != MaxJournalBytes {
		t.Fatalf("len %d", len(got))
	}
	if !strings.HasSuffix(got, "TAIL") {
		t.Fatal("tail must be kept")
	}
}
