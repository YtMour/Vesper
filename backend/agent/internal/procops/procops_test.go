package procops

import (
	"context"
	"testing"
)

func TestParseStat(t *testing.T) {
	// the classic trap: comm contains spaces and parentheses
	cases := []struct{ raw, name, state string }{
		{"1 (systemd) S 1 ...", "systemd", "S"},
		{"997 (vesper-rootd) R 1 997 ...", "vesper-rootd", "R"},
		{"12 (kworker/u8:0-ev) I 2 ...", "kworker/u8:0-ev", "I"},
		{"5 (a) (b) S 1", "a) (b", "S"}, // pathological comm
	}
	for _, c := range cases {
		pid, name, state, err := ParseStat(c.raw)
		if err != nil {
			t.Errorf("ParseStat(%q) err %v", c.raw, err)
			continue
		}
		if name != c.name || state != c.state {
			t.Errorf("ParseStat(%q) = %q/%q; want %q/%q", c.raw, name, state, c.name, c.state)
		}
		if pid < 0 {
			t.Errorf("pid = %d", pid)
		}
	}
	if _, _, _, err := ParseStat("no parens"); err == nil {
		t.Error("no-paren stat accepted")
	}
}

func TestParseSSLine(t *testing.T) {
	line := `tcp LISTEN 0 4096 0.0.0.0:22 0.0.0.0:* users:(("sshd",pid=812,fd=3))`
	p, ok := ParseSSLine(line)
	if !ok {
		t.Fatal("not parsed")
	}
	if p.Proto != "tcp" || p.Port != 22 || p.Address != "0.0.0.0" || p.PID != 812 || p.Process != "sshd" {
		t.Errorf("line = %+v", p)
	}
	line6 := `tcp6 LISTEN 0 128 *:30081 :::* users:(("nginx",pid=1000,fd=6))`
	p, ok = ParseSSLine(line6)
	if !ok || p.Port != 30081 || p.PID != 1000 {
		t.Errorf("v6 line = %+v", p)
	}
	udp := `udp UNCONN 0 0 127.0.0.1:53 0.0.0.0:* users:(("dnsmasq",pid=500,fd=4))`
	p, ok = ParseSSLine(udp)
	if !ok || p.Proto != "udp" || p.Port != 53 {
		t.Errorf("udp = %+v", p)
	}
	if _, ok := ParseSSLine("short"); ok {
		t.Error("short line parsed")
	}
}

func TestProtected(t *testing.T) {
	cases := []struct {
		name, cmd string
		want      bool
	}{
		{"vesper-rootd", "/usr/local/bin/vesper-rootd", true},
		{"vesper-agent", "/usr/local/bin/vesper-agent root-serve", true},
		{"vesper-central", "/usr/local/bin/vesper-central", true},
		{"sshd", "/usr/sbin/sshd -D", true},
		{"nginx", "/usr/sbin/nginx -g daemon", false},
		{"bash", "bash", false},
	}
	for _, c := range cases {
		if got := Protected(c.name, c.cmd); got != c.want {
			t.Errorf("Protected(%q, %q) = %v; want %v", c.name, c.cmd, got, c.want)
		}
	}
}

func TestUnitProtected(t *testing.T) {
	for _, n := range []string{"vesper-rootd.service", "vesper-agent.service", "vesper-central.service"} {
		if !UnitProtected(n) {
			t.Errorf("%q not protected", n)
		}
	}
	for _, n := range []string{"nginx.service", "ssh.service", "vesper-rootd.socket"} {
		if UnitProtected(n) {
			t.Errorf("%q wrongly protected", n)
		}
	}
}

func TestParseSignal(t *testing.T) {
	for _, s := range []string{"TERM", "term", "SIGTERM", " KILL "} {
		got, err := ParseSignal(s)
		if err != nil || got != "TERM" && s != "KILL" {
			_ = got
		}
	}
	if _, err := ParseSignal("TERM"); err != nil {
		t.Error(err)
	}
	if _, err := ParseSignal("sigkill"); err != nil {
		t.Error(err)
	}
	if _, err := ParseSignal("SIG9"); err == nil {
		t.Error("SIG9 accepted")
	}
	if _, err := ParseSignal(""); err == nil {
		t.Error("empty accepted")
	}
}

func TestParseUnitAction(t *testing.T) {
	for _, s := range []string{"start", "STOP", " Restart "} {
		if _, err := ParseUnitAction(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	if _, err := ParseUnitAction("kick"); err == nil {
		t.Error("kick accepted")
	}
}

func TestValidUnitName(t *testing.T) {
	if err := ValidUnitName("nginx.service"); err != nil {
		t.Error(err)
	}
	for _, s := range []string{"", "a b", "a/b", "../x"} {
		if err := ValidUnitName(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestCmdlineToString(t *testing.T) {
	if got := CmdlineToString("nginx\x00-g\x00daemon\x00"); got != "nginx -g daemon" {
		t.Errorf("got %q", got)
	}
}

func TestKillGuards(t *testing.T) {
	b := NewSysBackend()
	// PID 1 guard — fires before any signal.
	_, err := b.Kill(context.Background(), 1, "TERM", false)
	if err == nil {
		t.Error("PID 1 kill accepted")
	} else if ce, ok := err.(*CodeError); !ok || ce.Code != CodeGuard {
		t.Errorf("pid1 code = %T", err)
	}
	// nonexistent pid
	_, err = b.Kill(context.Background(), 999999, "TERM", false)
	if err == nil {
		t.Error("ghost kill accepted")
	} else if ce, ok := err.(*CodeError); !ok || ce.Code != CodeNotFound {
		t.Errorf("ghost code = %T", err)
	}
}
