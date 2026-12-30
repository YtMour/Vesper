package cronjobops

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidSchedule(t *testing.T) {
	good := []string{
		"*/5 * * * *", "0 2 * * 1", "@daily", "@hourly", "30 4 1 * *",
		"0,15,30,45 * * * *", "0-30/10 * * * *", "* * * * *", "59 23 31 12 6",
	}
	bad := []string{
		"* * * *",                // four fields
		"0  2 * * *",             // double space
		"60 * * * *",             // minute out of range
		"0 24 * * *",             // hour out of range
		"* * 32 * *",             // dom out of range
		"* * * 13 *",             // month out of range
		"* * * * 8",              // dow out of range
		"@annually",              // unknown macro
		"@DAILY",                 // case matters
		"0 2-1 * * *",            // reversed range
		"abc * * * *",            // not an item
		"*/ * * * *",             // empty step base… (item regex rejects "*/")
		strings.Repeat("1 ", 64), // too long
	}
	for _, s := range good {
		if err := ValidSchedule(s); err != nil {
			t.Errorf("ValidSchedule(%q) = %v, want nil", s, err)
		}
	}
	for _, s := range bad {
		if err := ValidSchedule(s); err == nil {
			t.Errorf("ValidSchedule(%q) = nil, want error", s)
		}
	}
}

func TestValidCommand(t *testing.T) {
	good := []string{"echo hi", "/usr/bin/backup --all", "echo 100%"}
	bad := []string{"", "   ", "echo a\necho b", "echo a\rb", " echo lead", "trail ", strings.Repeat("x", MaxCommand+1)}
	for _, c := range good {
		if err := ValidCommand(c); err != nil {
			t.Errorf("ValidCommand(%q) = %v", c, err)
		}
	}
	for _, c := range bad {
		if err := ValidCommand(c); err == nil {
			t.Errorf("ValidCommand(%q) = nil, want error", c)
		}
	}
}

func TestValidName(t *testing.T) {
	if err := ValidName("每日备份"); err != nil {
		t.Errorf("cjk name rejected: %v", err)
	}
	if err := ValidName(""); err == nil {
		t.Error("empty name accepted")
	}
	if err := ValidName(strings.Repeat("x", MaxName+1)); err == nil {
		t.Error("long name accepted")
	}
	if err := ValidName("a\nb"); err == nil {
		t.Error("multiline name accepted")
	}
}

func TestRender(t *testing.T) {
	jobs := []Job{
		{ID: 1, Name: "备份", Spec: "0 2 * * *", Command: "echo %Y backup", Enabled: true},
		{ID: 2, Name: "禁用", Spec: "*/5 * * * *", Command: "echo disabled", Enabled: false},
	}
	out := Render(jobs, "/var/log/vesper/cron")
	for _, want := range []string{
		"# Made by vesper.",
		"SHELL=/bin/sh",
		`MAILTO=""`,
		`0 2 * * * root echo \%Y backup >> /var/log/vesper/cron/1.log 2>&1`, // % escaped + redirect
	} {
		if !strings.Contains(out, want) {
			t.Errorf("render missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "echo disabled") {
		t.Error("disabled job leaked into the render")
	}
}

func TestEscape(t *testing.T) {
	if Escape("date +%F") != `date +\%F` {
		t.Error("escape failed")
	}
}

func TestStateFlow(t *testing.T) {
	dir := t.TempDir()
	cronDir := t.TempDir()
	logDir := t.TempDir()
	b := NewFileBackend(dir, cronDir, logDir)
	ctx := context.Background()

	// create
	job, err := b.Create(ctx, "每日备份", "0 2 * * *", "echo hi")
	if err != nil {
		t.Fatal(err)
	}
	if job.ID != 1 || !job.Enabled {
		t.Errorf("create = %+v", job)
	}
	raw, err := os.ReadFile(filepath.Join(cronDir, "vesper"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "0 2 * * * root echo hi >> "+logDir+"/1.log 2>&1") {
		t.Errorf("cron.d content:\n%s", raw)
	}

	// list: synced
	jobs, synced, nextID, err := b.List(ctx)
	if err != nil || !synced || nextID != 2 || len(jobs) != 1 {
		t.Fatalf("list = %d jobs synced=%v next=%d err=%v", len(jobs), synced, nextID, err)
	}

	// toggle off → line gone from cron.d
	if _, err := b.Toggle(ctx, 1, false); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(filepath.Join(cronDir, "vesper"))
	if strings.Contains(string(raw), "root echo hi >> ") {
		t.Error("disabled job still in cron.d")
	}

	// toggle on → back
	if _, err := b.Toggle(ctx, 1, true); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(filepath.Join(cronDir, "vesper"))
	if !strings.Contains(string(raw), "root echo hi >> ") {
		t.Error("re-enabled job missing")
	}

	// update → new command in the file
	if _, err := b.Update(ctx, 1, "每日备份 v2", "*/10 * * * *", "echo v2"); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(filepath.Join(cronDir, "vesper"))
	if !strings.Contains(string(raw), "*/10 * * * * root echo v2 >> ") {
		t.Errorf("update not rendered:\n%s", raw)
	}

	// bad schedule refused at create
	if _, err := b.Create(ctx, "坏", "99 * * * *", "echo x"); err == nil {
		t.Error("bad schedule accepted")
	} else if code, ok := errCode(err); !ok || code != CodeValidation {
		t.Errorf("bad schedule code = %q", code)
	}

	// remove
	if err := b.Remove(ctx, 1); err != nil {
		t.Fatal(err)
	}
	jobs, _, _, _ = b.List(ctx)
	if len(jobs) != 0 {
		t.Error("job survived remove")
	}
	if err := b.Remove(ctx, 1); err == nil {
		t.Error("remove twice accepted")
	}

	// unknown id on update/toggle/run/logs → job_not_found
	for _, fn := range []func() error{
		func() error { _, err := b.Update(ctx, 9, "x", "0 2 * * *", "echo x"); return err },
		func() error { _, err := b.Toggle(ctx, 9, true); return err },
		func() error { _, err := b.Run(ctx, 9); return err },
		func() error { _, err := b.Logs(ctx, 9, 0); return err },
	} {
		if err := fn(); err == nil {
			t.Error("unknown id accepted")
		}
	}
}

func TestLogs(t *testing.T) {
	dir := t.TempDir()
	cronDir := t.TempDir()
	logDir := t.TempDir()
	b := NewFileBackend(dir, cronDir, logDir)
	ctx := context.Background()

	job, _ := b.Create(ctx, "日志任务", "@daily", "echo x")

	// missing log file → empty, no error
	res, err := b.Logs(ctx, job.ID, 0)
	if err != nil || len(res.Lines) != 0 || res.SizeBytes != 0 {
		t.Fatalf("missing log = %+v %v", res, err)
	}

	// write a log with 300 lines, tail 50
	var sb strings.Builder
	for i := range 300 {
		sb.WriteString("line ")
		sb.WriteString(strings.Repeat("0", 1))
		sb.WriteByte('\n')
		_ = i
	}
	if err := os.WriteFile(filepath.Join(logDir, "1.log"), []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = b.Logs(ctx, job.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Lines) != 50 {
		t.Errorf("tail lines = %d, want 50", len(res.Lines))
	}
	if res.ModifiedAt == "" {
		t.Error("modified_at empty")
	}
}

func TestRun(t *testing.T) {
	if _, err := exec.LookPath("/bin/sh"); err != nil {
		t.Skip("/bin/sh not available (windows)")
	}
	dir := t.TempDir()
	b := NewFileBackend(dir, t.TempDir(), t.TempDir())
	ctx := context.Background()
	job, _ := b.Create(ctx, "run-me", "@daily", "echo hello-run")
	res, err := b.Run(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 || !strings.Contains(res.Output, "hello-run") {
		t.Errorf("run = %+v", res)
	}
}

func errCode(err error) (string, bool) {
	var ce *CodeError
	if e, ok := err.(*CodeError); ok {
		ce = e
	}
	if ce != nil {
		return ce.VesperErrorCode(), true
	}
	return "", false
}
