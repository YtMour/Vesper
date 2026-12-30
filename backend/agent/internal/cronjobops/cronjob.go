// Package cronjobops is the M2.3 cronjob engine: jobs live in a JSON state
// file under rootd's directory; every mutation re-renders /etc/cron.d/vesper
// in one write. The scheduler is the system cron — Vesper owns no scheduler
// loop, so jobs survive agent and panel restarts by definition.
//
// Two disciplines the mini-panel school taught:
//   - the whole file is rewritten on every change (delete-safe, no half
//     state), and
//   - every % in a command becomes \% — cron turns a bare % into a newline
//     and silently truncates the line.
//
// Validation is pure and unit-tested: ValidSchedule (five fields or a macro),
// ValidCommand (one line, bounded), ValidName (display name), Render (the
// cron.d content).
package cronjobops

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	// CronFile is the rendered cron.d entry. A dot in the name would make
	// cron ignore the file — hence no dot.
	CronFile = "/etc/cron.d/vesper"

	MaxJobs     = 100
	MaxCommand  = 1000
	MaxName     = 64
	MaxSchedule = 64
)

// Job is one scheduled command.
type Job struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Spec      string `json:"spec"`
	Command   string `json:"command"`
	Enabled   bool   `json:"enabled"`
	CreatedAt string `json:"createdAt"` // RFC3339
}

var macros = map[string]bool{
	"@hourly": true, "@daily": true, "@weekly": true, "@monthly": true, "@yearly": true,
}

// fieldBounds are the five cron fields: minute hour day-of-month month day-of-week.
var fieldBounds = []struct {
	name string
	min  int
	max  int
}{
	{"分钟", 0, 59}, {"小时", 0, 23}, {"日", 1, 31}, {"月", 1, 12}, {"星期", 0, 7},
}

// itemRe is one comma-separated item of a cron field: *, a number, a range,
// or a number/step. Names like "mon" are not accepted — numbers only, so
// nothing can be misread.
var itemRe = regexp.MustCompile(`^(\*|\d{1,2}(?:-\d{1,2})?)(?:/\d{1,2})?$`)

func checkField(i int, p string) error {
	b := fieldBounds[i]
	if p == "*" {
		return nil
	}
	for _, part := range strings.Split(p, ",") {
		if part == "" || !itemRe.MatchString(part) {
			return fmt.Errorf("%s字段 %q 格式不对——支持 *、数字、范围、/步长、逗号列表", b.name, p)
		}
	}
	for _, part := range strings.Split(p, ",") {
		base := part
		step := 0
		if j := strings.IndexByte(base, '/'); j >= 0 {
			step, _ = atoi(base[j+1:])
			base = base[:j]
		}
		if step < 0 {
			return fmt.Errorf("%s字段 %q 的步长无效", b.name, part)
		}
		lo, hi := base, base
		if j := strings.IndexByte(base, '-'); j >= 0 {
			lo, hi = base[:j], base[j+1:]
		}
		if lo == "*" || hi == "*" {
			continue
		}
		a, _ := atoi(lo)
		bv, _ := atoi(hi)
		if a < b.min || bv > b.max || a > bv {
			return fmt.Errorf("%s字段 %q 要在 %d-%d 之间", b.name, part, b.min, b.max)
		}
	}
	return nil
}

func atoi(s string) (int, error) {
	n := 0
	if s == "" {
		return 0, fmt.Errorf("empty")
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("bad digit")
		}
		n = n*10 + int(r-'0')
		if n > 99999 {
			return 0, fmt.Errorf("huge")
		}
	}
	return n, nil
}

// ValidSchedule checks a schedule: five fields (minute hour day month weekday)
// or @hourly/@daily/@weekly/@monthly/@yearly.
func ValidSchedule(s string) error {
	if len(s) > MaxSchedule {
		return fmt.Errorf("调度表达式超过 %d 字符", MaxSchedule)
	}
	if strings.HasPrefix(s, "@") {
		if !macros[s] {
			return fmt.Errorf("%q 不是 @hourly、@daily、@weekly、@monthly、@yearly 之一", s)
		}
		return nil
	}
	parts := strings.Fields(s)
	if len(parts) != 5 || strings.Join(parts, " ") != s {
		return fmt.Errorf("调度是五个字段，一个空格分隔：分 时 日 月 星期")
	}
	for i, p := range parts {
		if err := checkField(i, p); err != nil {
			return err
		}
	}
	return nil
}

// ValidCommand checks a command: one line, bounded, no leading/trailing
// space. A line break would end the cron line and start another one.
func ValidCommand(c string) error {
	switch {
	case strings.TrimSpace(c) == "":
		return fmt.Errorf("命令为空")
	case len(c) > MaxCommand:
		return fmt.Errorf("命令超过 %d 字符", MaxCommand)
	case !utf8.ValidString(c) || strings.ContainsAny(c, "\r\n\x00"):
		return fmt.Errorf("命令必须是一行文本")
	case c != strings.TrimSpace(c):
		return fmt.Errorf("命令首尾不能有空格")
	}
	return nil
}

// ValidName checks the display name: 1-64 chars, one line.
func ValidName(n string) error {
	n = strings.TrimSpace(n)
	switch {
	case n == "":
		return fmt.Errorf("名称为空")
	case utf8.RuneCountInString(n) > MaxName:
		return fmt.Errorf("名称超过 %d 字符", MaxName)
	case !utf8.ValidString(n) || strings.ContainsAny(n, "\r\n\x00"):
		return fmt.Errorf("名称必须是一行文本")
	}
	return nil
}

// Escape makes a command safe for a cron line: cron turns every % into a
// line break unless it is written \%.
func Escape(c string) string { return strings.ReplaceAll(c, "%", `\%`) }

// Render makes the content of /etc/cron.d/vesper from the enabled jobs.
// root runs them (the jobs are root ops by definition) and every line's
// output is redirected into the job's log file so cronjob.logs has
// something to tail — without the redirect a cron tick leaves no trace.
func Render(jobs []Job, logDir string) string {
	var b strings.Builder
	b.WriteString("# Made by vesper. Changes made here are overwritten; use the panel.\n")
	b.WriteString("SHELL=/bin/sh\n")
	b.WriteString("PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\n")
	b.WriteString("MAILTO=\"\"\n")
	for _, j := range jobs {
		if !j.Enabled {
			continue
		}
		fmt.Fprintf(&b, "%s root %s >> %s 2>&1\n", j.Spec, Escape(j.Command), LogPath(logDir, j.ID))
	}
	return b.String()
}

// LogPath is the job's output log (created by cron's redirect on first run).
// Forward slashes regardless of host: these paths only ever exist on Linux.
func LogPath(logDir string, id int64) string {
	return strings.TrimRight(logDir, "/") + "/" + fmt.Sprintf("%d.log", id)
}
