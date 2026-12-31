package netops

import (
	"strings"
	"testing"
)

const cloudInitYAML = `network:
  version: 2
  ethernets:
    ens3:
      match:
        macaddress: "00:cf:80:d4:68:53"
      addresses:
      - "147.125.241.159/24"
      nameservers:
        addresses:
        - 8.8.8.8
        - 1.1.1.1
      gateway4: 147.125.241.2
      routes:
      - scope: "link"
        to: "147.125.241.2"
        via: "0.0.0.0"
`

func TestParseNetplanCloudInit(t *testing.T) {
	cfg := ParseNetplan(cloudInitYAML)
	if cfg.Version != 2 {
		t.Fatalf("version: %d", cfg.Version)
	}
	if len(cfg.Interfaces) != 1 {
		t.Fatalf("interfaces: %d", len(cfg.Interfaces))
	}
	it := cfg.Interfaces[0]
	if it.Name != "ens3" || it.Section != "ethernets" {
		t.Fatalf("name/section: %q %q", it.Name, it.Section)
	}
	if it.MatchMAC != "00:cf:80:d4:68:53" {
		t.Fatalf("mac: %q", it.MatchMAC)
	}
	if len(it.Addresses) != 1 || it.Addresses[0] != "147.125.241.159/24" {
		t.Fatalf("addresses: %v", it.Addresses)
	}
	if len(it.Nameservers) != 2 || it.Nameservers[0] != "8.8.8.8" || it.Nameservers[1] != "1.1.1.1" {
		t.Fatalf("nameservers: %v", it.Nameservers)
	}
	if it.Gateway4 != "147.125.241.2" {
		t.Fatalf("gateway4: %q", it.Gateway4)
	}
	if len(it.Routes) != 1 || it.Routes[0] != `147.125.241.2 via 0.0.0.0 link` {
		t.Fatalf("routes: %v", it.Routes)
	}
}

const dhcpYAML = `network:
  version: 2
  renderer: networkd
  ethernets:
    eth0:
      dhcp4: true
      dhcp6: false
      mtu: 9001
  wlans:
    wifi0:
      access-points:
        "MyNet":
          password: "secret"
`

func TestParseNetplanDHCP(t *testing.T) {
	cfg := ParseNetplan(dhcpYAML)
	if cfg.Renderer != "networkd" {
		t.Fatalf("renderer: %q", cfg.Renderer)
	}
	if len(cfg.Interfaces) != 2 {
		t.Fatalf("interfaces: %d", len(cfg.Interfaces))
	}
	eth := cfg.Interfaces[0]
	if eth.Name != "eth0" || !eth.DHCP4 || eth.DHCP6 {
		t.Fatalf("eth0: %+v", eth)
	}
	if eth.MTU != 9001 {
		t.Fatalf("mtu: %d", eth.MTU)
	}
	wlan := cfg.Interfaces[1]
	if wlan.Name != "wifi0" || wlan.Section != "wlans" {
		t.Fatalf("wifi0: %+v", wlan)
	}
}

func TestParseNetplanInlineList(t *testing.T) {
	text := `network:
  version: 2
  ethernets:
    eth0:
      addresses: [10.0.0.1/24, 10.0.0.2/24]
      nameservers:
        addresses: [1.1.1.1, 8.8.8.8]
        search: [example.com]
`
	cfg := ParseNetplan(text)
	it := cfg.Interfaces[0]
	if len(it.Addresses) != 2 || it.Addresses[0] != "10.0.0.1/24" {
		t.Fatalf("addresses: %v", it.Addresses)
	}
	if len(it.Nameservers) != 2 || it.Nameservers[1] != "8.8.8.8" {
		t.Fatalf("nameservers: %v", it.Nameservers)
	}
}

func TestParseNetplanEmpty(t *testing.T) {
	cfg := ParseNetplan("")
	if len(cfg.Interfaces) != 0 {
		t.Fatal("empty should give nothing")
	}
}

func TestUnquote(t *testing.T) {
	if unquote(`"abc"`) != "abc" || unquote("'abc'") != "abc" || unquote("abc") != "abc" {
		t.Fatal("unquote broken")
	}
}

func TestRenderNetplan(t *testing.T) {
	cfg := NetIfaceConfig{
		Name: "ens3", MatchMAC: "00:cf:80:d4:68:53",
		Addresses: []string{"147.125.241.159/24"},
		Nameservers: []string{"8.8.8.8", "1.1.1.1"},
		Gateway4: "147.125.241.2", MTU: "1500",
	}
	out := RenderNetplan(cfg)
	for _, want := range []string{
		"network:", "version: 2", "ethernets:", "ens3:",
		"macaddress:", "addresses:", `147.125.241.159/24`,
		"nameservers:", "8.8.8.8", "gateway4: 147.125.241.2", "mtu: 1500",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// dhcp variant
	dhcp := RenderNetplan(NetIfaceConfig{Name: "eth0", DHCP4: true})
	if !strings.Contains(dhcp, "dhcp4: true") || strings.Contains(dhcp, "addresses:") {
		t.Fatalf("dhcp render:\n%s", dhcp)
	}
}
