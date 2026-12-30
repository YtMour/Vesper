package firewallops

import (
	"strings"
	"testing"
)

var testLocked = Locked{SSH: []int{22}, Panel: []int{30081, 30080, 38443}}

func TestValidPort(t *testing.T) {
	ok := []string{"", "443", "8000-8100", "1-65535"}
	bad := []string{"0", "443-", "8100-8000", "0-100", "1-65536", "8000-8100-8200", "abc", "80x"}
	for _, p := range ok {
		if err := ValidPort(p); err != nil {
			t.Errorf("ValidPort(%q) = %v, want nil", p, err)
		}
	}
	for _, p := range bad {
		if err := ValidPort(p); err == nil {
			t.Errorf("ValidPort(%q) = nil, want error", p)
		}
	}
}

func TestParseSource(t *testing.T) {
	cases := []struct {
		in   string
		out  string
		fam  int
		want bool // ok
	}{
		{"", "", 0, true},
		{"203.0.113.7", "203.0.113.7", 4, true},
		{"203.0.113.0/24", "203.0.113.0/24", 4, true},
		{"fe80::1", "fe80::1", 6, true},
		{"2001:db8::/32", "2001:db8::/32", 6, true},
		{"::ffff:203.0.113.7", "203.0.113.7", 4, true},
		{"203.0.113.0/33", "", 0, false},
		{"hello", "", 0, false},
		{"203.0.113.7%eth0", "", 0, false},
	}
	for _, c := range cases {
		got, fam, err := ParseSource(c.in)
		if c.want && err != nil {
			t.Errorf("ParseSource(%q) err = %v", c.in, err)
			continue
		}
		if !c.want && err == nil {
			t.Errorf("ParseSource(%q) = nil err, want error", c.in)
			continue
		}
		if c.want && (got != c.out || fam != c.fam) {
			t.Errorf("ParseSource(%q) = %q/%d, want %q/%d", c.in, got, fam, c.out, c.fam)
		}
	}
}

func TestValidRule(t *testing.T) {
	good := []Rule{
		{Action: Allow, Proto: "tcp", Port: "443"},
		{Action: Deny, Proto: "both", Port: "", Source: "203.0.113.0/24"},
		{Action: Allow, Proto: "udp", Port: "123", Source: "", Comment: "ntp 内网"},
		{Action: Deny, Proto: "tcp", Port: "22", Source: "198.51.100.9"}, // lock port but sourced
	}
	for _, r := range good {
		if _, err := ValidRule(r); err != nil {
			t.Errorf("ValidRule(%+v) = %v, want nil", r, err)
		}
	}
	bad := []Rule{
		{Action: "reject", Proto: "tcp", Port: "443"},           // bad action
		{Action: Allow, Proto: "icmp", Port: ""},                // bad proto
		{Action: Allow, Proto: "tcp", Port: "80x"},              // bad port
		{Action: Allow, Proto: "tcp", Port: "", Source: "nope"}, // bad source
		{Action: Allow, Proto: "tcp", Port: "", Source: ""},     // pointless allow-all
		{Action: Deny, Proto: "tcp", Port: "", Source: ""},      // pointless deny-all
		{Action: Allow, Proto: "tcp", Port: "443", Comment: strings.Repeat("x", MaxComment+1)},
	}
	for _, r := range bad {
		if _, err := ValidRule(r); err == nil {
			t.Errorf("ValidRule(%+v) = nil, want error", r)
		}
	}
}

func TestCheckLockout(t *testing.T) {
	lockout := []Rule{
		{Action: Deny, Proto: "tcp", Port: "22"},                  // blocks ssh for everyone
		{Action: Deny, Proto: "tcp", Port: "30081"},               // panel port
		{Action: Deny, Proto: "tcp", Port: "20-31"},               // range covering ssh
		{Action: Deny, Proto: "both", Port: ""},                   // wait — deny-all for everyone; ValidRule catches it first, but lockout also fires
		{Action: Deny, Proto: "tcp", Port: "1-65535", Source: ""}, // same
	}
	for _, r := range lockout {
		if err := CheckLockout(r, testLocked); err == nil {
			t.Errorf("CheckLockout(%+v) = nil, want lockout", r)
		}
	}
	safe := []Rule{
		{Action: Allow, Proto: "tcp", Port: "22"},                   // allow never locks out
		{Action: Deny, Proto: "tcp", Port: "22", Source: "1.2.3.4"}, // sourced deny
		{Action: Deny, Proto: "tcp", Port: "8080"},                  // non-lock port
		{Action: Deny, Proto: "tcp", Port: "2000-2010"},             // range clear of 22
	}
	for _, r := range safe {
		if err := CheckLockout(r, testLocked); err != nil {
			t.Errorf("CheckLockout(%+v) = %v, want nil", r, err)
		}
	}
}

func TestCovers(t *testing.T) {
	if !Covers("", "203.0.113.7") {
		t.Error("empty source should cover everything")
	}
	if !Covers("203.0.113.7", "203.0.113.7") {
		t.Error("exact ip should cover itself")
	}
	if Covers("203.0.113.7", "203.0.113.8") {
		t.Error("different ip should not be covered")
	}
	if !Covers("203.0.113.0/24", "203.0.113.42") {
		t.Error("cidr should cover member")
	}
	if Covers("203.0.113.0/24", "203.0.114.42") {
		t.Error("cidr should not cover outsider")
	}
}

func TestRender(t *testing.T) {
	rules := []Rule{
		{ID: 1, Action: Deny, Proto: "tcp", Port: "4444", Source: "203.0.113.0/24"},
		{ID: 2, Action: Allow, Proto: "tcp", Port: "8080"},
		{ID: 3, Action: Allow, Proto: "both", Port: "123"},
	}
	out := Render(testLocked, rules)

	for _, want := range []string{
		"table inet vesper_fw",
		"delete table inet vesper_fw",
		"type filter hook input priority filter; policy drop;",
		"iif lo accept",
		"ct state established,related accept",
		"ip saddr 203.0.113.0/24 tcp dport 4444 drop",
		"tcp dport 8080 accept",
		"tcp dport 123 accept",
		"udp dport 123 accept",
		"tcp dport { 22 } accept",
		"tcp dport { 30080, 30081, 38443 } accept",
		"udp sport 67 udp dport 68 accept",
		"ip protocol icmp accept",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("render missing %q", want)
		}
	}
	// deny block sits before the locked-port accepts (deny wins on ties
	// only by evaluation order here — document the layout)
	denyIdx := strings.Index(out, "tcp dport 4444 drop")
	sshIdx := strings.Index(out, "tcp dport { 22 } accept")
	if denyIdx > sshIdx {
		t.Error("deny rules should render before the locked ports")
	}
}

func TestRenderBothAnyPort(t *testing.T) {
	out := Render(testLocked, []Rule{{ID: 1, Action: Deny, Proto: "both", Source: "198.51.100.0/24"}})
	if !strings.Contains(out, "ip saddr 198.51.100.0/24 drop") {
		t.Errorf("both+any-port should render a bare verdict line:\n%s", out)
	}
}

func TestRenderIPv6Source(t *testing.T) {
	out := Render(testLocked, []Rule{{ID: 1, Action: Allow, Proto: "tcp", Port: "443", Source: "2001:db8::/32"}})
	if !strings.Contains(out, "ip6 saddr 2001:db8::/32 tcp dport 443 accept") {
		t.Errorf("ipv6 source should use ip6 saddr:\n%s", out)
	}
}

func TestRenderHash(t *testing.T) {
	rules := []Rule{{ID: 1, Action: Allow, Proto: "tcp", Port: "443"}}
	h1 := RenderHash(testLocked, rules)
	h2 := RenderHash(testLocked, rules)
	if h1 != h2 || len(h1) != 64 {
		t.Errorf("RenderHash unstable: %q vs %q", h1, h2)
	}
	rules[0].Port = "80"
	if RenderHash(testLocked, rules) == h1 {
		t.Error("RenderHash should change with the rules")
	}
}

func TestUnload(t *testing.T) {
	if !strings.Contains(Unload, "table inet vesper_fw") || !strings.Contains(Unload, "delete table inet vesper_fw") {
		t.Errorf("Unload malformed: %q", Unload)
	}
}
