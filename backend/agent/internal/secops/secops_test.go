package secops

import "testing"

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
