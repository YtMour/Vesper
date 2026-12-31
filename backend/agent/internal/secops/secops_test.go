package secops

import (
	"strings"
	"testing"
)

func TestParseSSHDConfig(t *testing.T) {
	text := `# comment line
Port 22
PermitRootLogin yes
KbdInteractiveAuthentication no
Subsystem	sftp	/usr/lib/openssh/sftp-server
AcceptEnv LANG LC_*
UsePAM yes # inline comment
`
	dirs := ParseSSHDConfig(text, "/etc/ssh/sshd_config")
	if len(dirs) != 6 {
		t.Fatalf("got %d: %+v", len(dirs), dirs)
	}
	if dirs[0].Key != "port" || dirs[0].Value != "22" {
		t.Fatalf("port: %+v", dirs[0])
	}
	// tab-separated subsystem
	if dirs[3].Key != "subsystem" || dirs[3].Value != "sftp /usr/lib/openssh/sftp-server" {
		t.Fatalf("subsystem: %+v", dirs[3])
	}
	// inline comment stripped
	last := dirs[len(dirs)-1]
	if last.Key != "usepam" || last.Value != "yes" {
		t.Fatalf("inline comment: %+v", last)
	}
}

func TestEffectiveSSHD(t *testing.T) {
	dirs := []SshdDirective{
		{Key: "port", Value: "22", File: "a"},
		{Key: "permitrootlogin", Value: "prohibit-password", File: "a"},
		{Key: "port", Value: "2222", File: "b"}, // later wins
	}
	eff := EffectiveSSHD(dirs)
	if eff["port"] != "2222" {
		t.Fatalf("port: %v", eff["port"])
	}
	if eff["permitrootlogin"] != "prohibit-password" {
		t.Fatal("merge lost a key")
	}
}

func TestParseF2BJailList(t *testing.T) {
	text := `Status
|- Number of jail:	2
` + "`- Jail list:\tsshd, [ssh-ddos], nginx[sshd]\n"
	jails := ParseF2BJailList(text)
	if len(jails) != 3 || jails[0] != "sshd" || jails[1] != "ssh-ddos" || jails[2] != "nginx" {
		t.Fatalf("got %v", jails)
	}
	if ParseF2BJailList("nothing here") != nil {
		t.Fatal("no jail list → nil")
	}
}

func TestParseF2BJailStatus(t *testing.T) {
	text := "Status for the jail: sshd\n" +
		"|- Filter\n" +
		"|  |- Currently failed:\t3\n" +
		"|  |- Total failed:\t17\n" +
		"|  `- File list:\t/var/log/auth.log\n" +
		"`- Actions\n" +
		"   |- Currently banned:\t2\n" +
		"   |- Total banned:\t9\n" +
		"   `- Banned IP list:\t203.0.113.7 198.51.100.3\n"
	st := ParseF2BJailStatus(text)
	if st.CurrentlyFailed != "3" || st.TotalFailed != "17" {
		t.Fatalf("failed: %+v", st)
	}
	if st.CurrentlyBanned != "2" || st.TotalBanned != "9" {
		t.Fatalf("banned: %+v", st)
	}
	if len(st.BannedIPs) != 2 || st.BannedIPs[0] != "203.0.113.7" || st.BannedIPs[1] != "198.51.100.3" {
		t.Fatalf("ips: %v", st.BannedIPs)
	}
}

func TestValidators(t *testing.T) {
	if ValidJailName("ssh-ddos_1") != nil {
		t.Fatal("valid jail rejected")
	}
	if ValidJailName("bad;name") == nil {
		t.Fatal("injection jail accepted")
	}
	if ValidJailName("") == nil {
		t.Fatal("empty jail accepted")
	}
	if ValidAction("ban") != nil || ValidAction("unban") != nil {
		t.Fatal("actions rejected")
	}
	if ValidAction("unbanip") == nil {
		t.Fatal("unbanip accepted")
	}
	if ValidSshdAction("reload") != nil || ValidSshdAction("restart") != nil {
		t.Fatal("sshd actions rejected")
	}
	if ValidSshdAction("stop") == nil {
		t.Fatal("stop accepted")
	}
}

func TestParseCertbotCertificates(t *testing.T) {
	text := `
- - - - - - - - - - - - - - - - - - - - - - - - - - -
Found the following certificates:
Certificate Name: example.com
  Key Type: rsa
  Domains: example.com
  Subject Sans: www.example.com
  Serial Number: 0e:f9
  Paths: /etc/letsencrypt/live/example.com/cert.pem
  Expiry Date: 2026-03-30 12:00:00+00:00 (VALID: 89 days)
  Certificate Path: /etc/letsencrypt/live/example.com/fullchain.pem
  Private Key Path: /etc/letsencrypt/live/example.com/privkey.pem
Certificate Name: expired.test
  Domains: expired.test
  Expiry Date: 2026-01-01 00:00:00+00:00 (EXPIRED)
  Certificate Path: /etc/letsencrypt/live/expired.test/fullchain.pem
  Private Key Path: /etc/letsencrypt/live/expired.test/privkey.pem
`
	certs := ParseCertbotCertificates(text)
	if len(certs) != 2 {
		t.Fatalf("got %d", len(certs))
	}
	c0 := certs[0]
	if c0.Domain != "example.com" || c0.CertPath != "/etc/letsencrypt/live/example.com/fullchain.pem" {
		t.Fatalf("c0: %+v", c0)
	}
	if len(c0.SANs) != 1 || c0.SANs[0] != "www.example.com" {
		t.Fatalf("sans: %v", c0.SANs)
	}
	if c0.Status != "VALID" {
		t.Fatalf("status: %q", c0.Status)
	}
	if c1 := certs[1]; c1.Status != "EXPIRED" || c1.Domain != "expired.test" {
		t.Fatalf("c1: %+v", c1)
	}
}

func TestValidDomainName(t *testing.T) {
	if ValidDomainName("example.com") != nil {
		t.Fatal("valid rejected")
	}
	if ValidDomainName("exa mple.com") == nil {
		t.Fatal("space accepted")
	}
	if ValidDomainName("example") == nil {
		t.Fatal("no dot accepted")
	}
}

func TestSshdSetDirectiveShape(t *testing.T) {
	// The drop-in writer lives in the backend (exec side); this covers the
	// validation shape it applies: lowercase key, [a-z0-9_], ≤64, value
	// without control chars.
	valid := func(k, v string) bool {
		k = strings.ToLower(strings.TrimSpace(k))
		if k == "" || len(k) > 64 {
			return false
		}
		for _, r := range k {
			ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_'
			if !ok {
				return false
			}
		}
		if len(v) > 4096 {
			return false
		}
		for _, r := range v {
			if r < 0x20 {
				return false
			}
		}
		return true
	}
	if !valid("MaxAuthTries", "3") {
		t.Fatal("valid rejected")
	}
	if valid("Max Auth", "3") {
		t.Fatal("space accepted")
	}
	if valid("MaxAuthTries;rm", "3") {
		t.Fatal("semicolon accepted")
	}
	if valid("X", "a\x00b") {
		t.Fatal("NUL accepted")
	}
}
