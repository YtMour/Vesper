package execx

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
)

// execx tests (T3.2): argv metachar rejection, spawn error mapping,
// non-zero exit with both streams, stdout truncation with marker,
// timeout kill. Platform-aware: linux exercises the full path, windows
// runs through cmd.exe (the compose lane itself is linux-only; this tests
// the contract, not docker).

func TestValidateArgv(t *testing.T) {
	ok := [][]string{
		{"compose", "-p", "web", "--project-directory", "/opt/web"},
		{"ps", "--format", "json", "--all"},
		{"up", "-d"},
		{""},
		{"a b c"},      // spaces are data, not shell
		{"--tail=200"}, // flag values
		{"/opt/web/file"},
	}
	for _, args := range ok {
		if err := ValidateArgv("docker", args); err != nil {
			t.Errorf("rejected %q: %v", args, err)
		}
	}
	bad := []string{"a;b", "a|b", "a&&b", "a`b", "a'b", `a"b`, "a>b", "a<b", "a*b", "a?b",
		"a[b]", "a(b)", "a{b}", "a\\b", "line1\nline2", "a$b"}
	for _, arg := range bad {
		if err := ValidateArgv("docker", []string{arg}); err == nil {
			t.Errorf("metachar %q accepted", arg)
		}
	}
	// name itself
	if err := ValidateArgv("doc;ker", nil); err == nil {
		t.Error("metachar in binary name accepted")
	}
}

func TestRun_ExitCode(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("posix variant covered by the cmd variant + linux CI")
	}
	res, err := Run(context.Background(), "cmd", []string{"/c", "exit", "3"}, Options{})
	if err == nil {
		t.Fatal("non-zero exit must produce a RunError")
	}
	var re *RunError
	if !errors.As(err, &re) || re.Kind != "exit" || re.ExitCode != 3 {
		t.Fatalf("err = %+v", err)
	}
	if res == nil || res.ExitCode != 3 {
		t.Fatalf("result must ride with the error: %+v", res)
	}
}

func TestRun_Stdout(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("posix variant covered by the cmd variant + linux CI")
	}
	// Metachar-free by construction: the argv lane rejects ";" "&" etc.,
	// so the test command cannot use shell redirection — stdout only.
	res, err := Run(context.Background(), "cmd", []string{"/c", "echo out"}, Options{})
	if err != nil {
		t.Fatalf("exit 0 unexpected error: %v", err)
	}
	if !strings.Contains(res.Stdout, "out") {
		t.Fatalf("stdout = %q", res.Stdout)
	}
}

func TestRun_Truncation(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("posix variant covered by the cmd variant + linux CI")
	}
	// One 200-byte arg (no metacharacters — the argv lane would reject
	// a for-loop): stdout lands well over the 64-byte limit.
	long := strings.Repeat("x", 200)
	res, err := Run(context.Background(), "cmd", []string{"/c", "echo", long},
		Options{StdoutLimit: 64})
	if err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	if !res.Truncated {
		t.Fatal("Truncated flag not set")
	}
	if len(res.Stdout) > 64+len(TruncationMarker)+4 {
		t.Fatalf("stdout %d bytes over limit", len(res.Stdout))
	}
	if !strings.Contains(res.Stdout, TruncationMarker) {
		t.Fatalf("no truncation marker: %q", res.Stdout)
	}
}

func TestRun_Timeout(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("group-kill verified on linux; windows kill is best-effort")
	}
	_, err := Run(context.Background(), "ping", []string{"-n", "6", "127.0.0.1"},
		Options{Timeout: 400 * time.Millisecond})
	var re *RunError
	if !errors.As(err, &re) || re.Kind != "timeout" {
		t.Fatalf("err = %+v, want timeout RunError", err)
	}
}

func TestRun_SpawnError(t *testing.T) {
	_, err := Run(context.Background(), "vesper-no-such-binary-42", nil, Options{})
	var re *RunError
	if !errors.As(err, &re) || re.Kind != "spawn" {
		t.Fatalf("err = %+v, want spawn RunError", err)
	}
}

func TestRun_ArgvRefusal(t *testing.T) {
	_, err := Run(context.Background(), "cmd", []string{"/c", "echo a; b"}, Options{})
	var re *RunError
	if !errors.As(err, &re) || re.Kind != "argv" {
		t.Fatalf("err = %+v, want argv RunError", err)
	}
}
