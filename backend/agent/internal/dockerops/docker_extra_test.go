package dockerops

// docker_extra_test.go — M2.1.5 pure-function coverage: reference
// validation, port/bind spec parsing, tail bounds, id shortening, and the
// log demultiplexer (the frame-header stripper is the part most likely to
// be subtly wrong).

import (
	"encoding/binary"
	"strings"
	"testing"
)

func TestValidateImageTarget(t *testing.T) {
	good := []string{"nginx:alpine", "nginx", "sha256:abcdef1234567890", "registry.local:5000/app/img:v1.2", "my_app@sha256:abc"}
	bad := []string{"", "nginx;rm -rf /", strings.Repeat("a", 257), "/leading", "nginx rm", "-dash"}
	for _, s := range good {
		if err := ValidateImageTarget(s); err != nil {
			t.Errorf("%q should pass: %v", s, err)
		}
	}
	for _, s := range bad {
		if err := ValidateImageTarget(s); err == nil {
			t.Errorf("%q should fail", s)
		}
	}
}

func TestValidateTag(t *testing.T) {
	for _, s := range []string{"v1.0", "latest", "abc_def-1.2"} {
		if err := ValidateTag(s); err != nil {
			t.Errorf("%q should pass: %v", s, err)
		}
	}
	for _, s := range []string{"", "bad tag", "-lead", strings.Repeat("x", 129)} {
		if err := ValidateTag(s); err == nil {
			t.Errorf("%q should fail", s)
		}
	}
}

func TestParsePortSpec(t *testing.T) {
	ip, hp, cp, pr, err := ParsePortSpec("8080:80")
	if err != nil || ip != "" || hp != "8080" || cp != "80" || pr != "tcp" {
		t.Fatalf("8080:80 → %q %q %q %q %v", ip, hp, cp, pr, err)
	}
	_, _, _, pr, err = ParsePortSpec("53:53/udp")
	if err != nil || pr != "udp" {
		t.Fatalf("udp: %q %v", pr, err)
	}
	ip, hp, cp, _, err = ParsePortSpec("127.0.0.1:8080:80")
	if err != nil || ip != "127.0.0.1" || hp != "8080" || cp != "80" {
		t.Fatalf("pinned: %q %q %q %v", ip, hp, cp, err)
	}
	for _, bad := range []string{"", "8080", "8080:80:90:100", "999.1.1.1:80:80", "8080:abc", "8080:80/sctp/x", "8080:"} {
		if _, _, _, _, err := ParsePortSpec(bad); err == nil {
			t.Errorf("%q should fail", bad)
		}
	}
}

func TestParseBindSpec(t *testing.T) {
	src, dst, ro, err := ParseBindSpec("/opt/smoke:/usr/share/nginx/html")
	if err != nil || src != "/opt/smoke" || dst != "/usr/share/nginx/html" || ro {
		t.Fatalf("bind: %q %q %v %v", src, dst, ro, err)
	}
	_, _, ro, err = ParseBindSpec("/data:/data:ro")
	if err != nil || !ro {
		t.Fatalf("ro: %v %v", ro, err)
	}
	for _, bad := range []string{"/only", "rel:/abs", "/src:rel", "/src:/dst:ro:extra", "/src:/dst:x"} {
		if _, _, _, err := ParseBindSpec(bad); err == nil {
			t.Errorf("%q should fail", bad)
		}
	}
}

func TestBoundLogsTail(t *testing.T) {
	if n, err := BoundLogsTail(0); err != nil || n != 200 {
		t.Fatalf("0 → %d %v", n, err)
	}
	if n, err := BoundLogsTail(5000); err != nil || n != 5000 {
		t.Fatalf("5000 → %d %v", n, err)
	}
	for _, bad := range []int64{-1, 5001} {
		if _, err := BoundLogsTail(bad); err == nil {
			t.Errorf("%d should fail", bad)
		}
	}
}

func TestShortImageID(t *testing.T) {
	if got := shortImageID("sha256:abcdef1234567890abcdef"); got != "sha256:abcdef123456" {
		t.Fatalf("got %q", got)
	}
	if got := shortImageID("sha256:abc"); got != "sha256:abc" {
		t.Fatalf("got %q", got)
	}
}

func frame(stream byte, payload string) []byte {
	h := make([]byte, 8)
	h[0] = stream
	binary.BigEndian.PutUint32(h[4:], uint32(len(payload)))
	return append(h, payload...)
}

func TestDemuxLogs(t *testing.T) {
	raw := append(frame(1, "hello "), frame(2, "world\n")...)
	text, truncated := demuxLogs(raw, logsCap)
	if text != "hello world\n" || truncated {
		t.Fatalf("got %q truncated=%v", text, truncated)
	}

	// Cap: one big frame over the limit → truncated with a partial keep.
	big := frame(2, strings.Repeat("x", 300))
	text2, truncated2 := demuxLogs(big, 100)
	if !truncated2 || len(text2) != 100 {
		t.Fatalf("cap: len=%d truncated=%v", len(text2), truncated2)
	}

	// Empty stream.
	text3, truncated3 := demuxLogs(nil, logsCap)
	if text3 != "" || truncated3 {
		t.Fatalf("empty: %q %v", text3, truncated3)
	}
}
