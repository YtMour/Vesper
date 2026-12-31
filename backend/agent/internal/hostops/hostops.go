// Package hostops is the M2.6 host engine (batch 2): hostname/timezone
// via hostnamectl/timedatectl and the apt source files (deb822
// .sources + classic sources.list). Root-only.
//
// Pure parts (unit-tested): hostname validation, timezone validation
// against the known list shape, deb822/sources.list sanity checks.
package hostops

import (
	"fmt"
	"strings"
)

// ValidHostname: RFC1123-ish — labels of [a-z0-9-], dots between, no
// underscore, ≤253 total, each label ≤63.
func ValidHostname(s string) error {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 253 {
		return fmt.Errorf("主机名无效")
	}
	if strings.HasPrefix(s, ".") || strings.HasSuffix(s, ".") || strings.Contains(s, "..") {
		return fmt.Errorf("主机名 %q 含点号问题", s)
	}
	for _, label := range strings.Split(s, ".") {
		if label == "" || len(label) > 63 {
			return fmt.Errorf("主机名 %q 的标签无效", s)
		}
		for _, r := range label {
			ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-'
			if !ok {
				return fmt.Errorf("主机名 %q 含非法字符（小写 + 数字 + -）", s)
			}
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return fmt.Errorf("主机名 %q 的标签以 - 起止", s)
		}
	}
	return nil
}

// ValidTimezone: Area/Location shape (timedatectl's list is the
// authority at apply time; this catches shape errors early).
func ValidTimezone(s string) error {
	s = strings.TrimSpace(s)
	if s == "UTC" || s == "GMT" {
		return nil
	}
	parts := strings.Split(s, "/")
	if len(parts) < 2 || len(parts) > 3 {
		return fmt.Errorf("时区 %q 不是 Area/Location 形状", s)
	}
	for _, p := range parts {
		if p == "" {
			return fmt.Errorf("时区 %q 有空段", s)
		}
		for _, r := range p {
			ok := (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '_' || r == '-' || r == '/'
			if !ok {
				return fmt.Errorf("时区 %q 含非法字符", s)
			}
		}
	}
	return nil
}

// ValidSourceName: a file name under sources.list.d — no slashes, no
// dotdots, .sources or .list suffix.
func ValidSourceName(s string) error {
	if s == "" || len(s) > 255 {
		return fmt.Errorf("源文件名无效")
	}
	if strings.ContainsAny(s, "/\\\n") || strings.Contains(s, "..") {
		return fmt.Errorf("源文件名 %q 含非法字符", s)
	}
	if !strings.HasSuffix(s, ".sources") && !strings.HasSuffix(s, ".list") && !strings.HasSuffix(s, ".save") {
		return fmt.Errorf("源文件 %q 应以 .sources/.list 结尾", s)
	}
	return nil
}

// ValidSourceContent: deb822 or classic — non-empty, no control chars,
// ≤64KB. deb822 files carry Types/URIs/Suites keys; sources.list carry
// deb/deb-src lines. We only sanity-check shape.
func ValidSourceContent(s string) error {
	if strings.TrimSpace(s) == "" {
		return fmt.Errorf("源内容为空")
	}
	if len(s) > 64*1024 {
		return fmt.Errorf("源内容超过 64KB")
	}
	for _, r := range s {
		if r < 0x20 && r != '\n' && r != '\t' {
			return fmt.Errorf("源内容含控制字符")
		}
	}
	return nil
}
