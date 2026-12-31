package hostops

import "testing"

func TestValidHostname(t *testing.T) {
	ok := []string{"srv-493420", "web01", "a.b.c", "x-1.y-2"}
	for _, h := range ok {
		if err := ValidHostname(h); err != nil {
			t.Errorf("%q rejected: %v", h, err)
		}
	}
	bad := []string{"", "UPPER.com", "has_underscore", ".leading", "trailing.", "a..b", "-lead.com", "lead-.com", "a b"}
	for _, h := range bad {
		if err := ValidHostname(h); err == nil {
			t.Errorf("%q accepted", h)
		}
	}
}

func TestValidTimezone(t *testing.T) {
	ok := []string{"Asia/Shanghai", "Europe/London", "America/New_York", "UTC"}
	for _, tz := range ok {
		if err := ValidTimezone(tz); err != nil {
			t.Errorf("%q rejected: %v", tz, err)
		}
	}
	bad := []string{"", "Asia", "a/b/c/d", "Asia/ Bad"}
	for _, tz := range bad {
		if err := ValidTimezone(tz); err == nil {
			t.Errorf("%q accepted", tz)
		}
	}
}

func TestValidSourceName(t *testing.T) {
	ok := []string{"ubuntu.sources", "vesper.list", "x.save"}
	for _, n := range ok {
		if err := ValidSourceName(n); err != nil {
			t.Errorf("%q rejected: %v", n, err)
		}
	}
	bad := []string{"", "../etc/passwd", "a/b.sources", "noext", "x.txt"}
	for _, n := range bad {
		if err := ValidSourceName(n); err == nil {
			t.Errorf("%q accepted", n)
		}
	}
}

func TestValidSourceContent(t *testing.T) {
	if err := ValidSourceContent("Types: deb\nURIs: http://x\n"); err != nil {
		t.Fatal(err)
	}
	if err := ValidSourceContent(""); err == nil {
		t.Fatal("empty accepted")
	}
	if err := ValidSourceContent("a\x00b"); err == nil {
		t.Fatal("NUL accepted")
	}
}
