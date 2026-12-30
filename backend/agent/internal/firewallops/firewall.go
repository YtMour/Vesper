// Package firewallops is the M2.3 firewall engine: Vesper keeps its own
// rule table in nftables — "inet vesper_fw" — that filters what comes in and
// touches nothing else. The SSH and panel ports are always open and are not
// rules a person can delete, because a mistake here would cut the person off
// from the machine they are managing.
//
// Design is declarative: rules live in a JSON state file under rootd's
// directory; Apply renders the ENTIRE table (delete + recreate in one
// `nft -f` load, so no half-applied moment exists) and loads it. Every
// function here is pure — validation and rendering take rules and return
// text or errors, no side effects — so the whole surface is unit-testable.
package firewallops

import (
	"crypto/sha256"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	Allow = "allow"
	Deny  = "deny"

	// Table is Vesper's own nftables table — its own namespace, no conflict
	// with ufw's or firewalld's tables (they may coexist; Status reports
	// them as conflicting backends rather than fighting them).
	Table     = "inet vesper_fw"
	TableName = "vesper_fw"

	MaxRules   = 200
	MaxComment = 80
)

// Rule is one line a person added.
type Rule struct {
	ID      int64  `json:"id"`
	Action  string `json:"action"`  // allow or deny
	Proto   string `json:"proto"`   // tcp, udp or both
	Port    string `json:"port"`    // "" for every port, "443" or "8000-8100"
	Source  string `json:"source"`  // "" for every address, or an ip / network such as 203.0.113.0/24
	Comment string `json:"comment"` // operator-facing; never written to nft
}

// Locked are the ports that stay open whatever the rules say.
type Locked struct {
	SSH   []int `json:"ssh"`
	Panel []int `json:"panel"`
}

// ValidPort checks "" (every port), a port or a range of ports.
func ValidPort(p string) error {
	if p == "" {
		return nil
	}
	lo, hi := p, p
	if i := strings.IndexByte(p, '-'); i >= 0 {
		lo, hi = p[:i], p[i+1:]
	}
	a, err1 := strconv.Atoi(lo)
	b, err2 := strconv.Atoi(hi)
	if err1 != nil || err2 != nil || strconv.Itoa(a) != lo || strconv.Itoa(b) != hi || a < 1 || b > 65535 || a > b {
		return fmt.Errorf("端口 %q 必须是 1-65535 的数字，或 8000-8100 这样的范围", p)
	}
	return nil
}

// ParseSource reads an address or a network and returns it in plain form
// with its family (4 or 6).
func ParseSource(s string) (string, int, error) {
	if s == "" {
		return "", 0, nil
	}
	if ip := net.ParseIP(s); ip != nil && !strings.ContainsAny(s, "%/") {
		if v4 := ip.To4(); v4 != nil {
			return v4.String(), 4, nil
		}
		return ip.String(), 6, nil
	}
	if _, n, err := net.ParseCIDR(s); err == nil && !strings.ContainsAny(s, "%") {
		if n.IP.To4() != nil {
			return n.String(), 4, nil
		}
		return n.String(), 6, nil
	}
	return "", 0, fmt.Errorf("来源 %q 必须是 IP 地址或 203.0.113.0/24 这样的网段", s)
}

// ValidRule checks every part of a rule and returns it with the source in
// plain form. The pointless-rule guards: allow-everything from everywhere
// makes the firewall a no-op; deny-everything cuts everyone off.
func ValidRule(r Rule) (Rule, error) {
	if r.Action != Allow && r.Action != Deny {
		return r, fmt.Errorf("动作 %q 必须是 allow 或 deny", r.Action)
	}
	if r.Proto != "tcp" && r.Proto != "udp" && r.Proto != "both" {
		return r, fmt.Errorf("协议 %q 必须是 tcp、udp 或 both", r.Proto)
	}
	if err := ValidPort(r.Port); err != nil {
		return r, err
	}
	src, _, err := ParseSource(r.Source)
	if err != nil {
		return r, err
	}
	r.Source = src
	switch {
	case !utf8.ValidString(r.Comment) || strings.ContainsAny(r.Comment, "\r\n\x00"):
		return r, fmt.Errorf("备注必须是一行文本")
	case utf8.RuneCountInString(r.Comment) > MaxComment:
		return r, fmt.Errorf("备注超过 %d 个字符", MaxComment)
	}
	r.Comment = strings.TrimSpace(r.Comment)
	if r.Port == "" && r.Source == "" {
		if r.Action == Allow {
			return r, fmt.Errorf("全端口全来源的 allow 会让防火墙形同虚设——至少给出端口或来源")
		}
		return r, fmt.Errorf("全端口全来源的 deny 会把所有人挡在外面——至少给出端口或来源")
	}
	return r, nil
}

// PortsInRange reports whether the port, or any port of the range, is one of
// the list. An empty port is every port.
func PortsInRange(port string, list []int) bool {
	if port == "" {
		return len(list) > 0
	}
	lo, hi := port, port
	if i := strings.IndexByte(port, '-'); i >= 0 {
		lo, hi = port[:i], port[i+1:]
	}
	a, _ := strconv.Atoi(lo)
	b, _ := strconv.Atoi(hi)
	for _, p := range list {
		if p >= a && p <= b {
			return true
		}
	}
	return false
}

// CheckLockout refuses a deny rule that would cut the operator off: one that
// blocks a lock port (SSH / panel) for everyone.
func CheckLockout(r Rule, l Locked) error {
	if r.Action != Deny {
		return nil
	}
	way := append(append([]int{}, l.SSH...), l.Panel...)
	if r.Source == "" && PortsInRange(r.Port, way) {
		return fmt.Errorf("这条规则会对所有人挡掉 SSH 或面板端口，你将无法再次登入——至少限定来源")
	}
	return nil
}

// Covers reports whether source (an address, a network, or "" for everyone)
// includes the address ip.
func Covers(source, ip string) bool {
	if source == "" {
		return true
	}
	a := net.ParseIP(ip)
	if a == nil {
		return false
	}
	if p := net.ParseIP(source); p != nil {
		return p.Equal(a)
	}
	if _, n, err := net.ParseCIDR(source); err == nil {
		return n.Contains(a)
	}
	return false
}

func cleanPorts(list []int) []int {
	seen := map[int]bool{}
	var out []int
	for _, p := range list {
		if p >= 1 && p <= 65535 && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Ints(out)
	return out
}

func portSet(list []int) string {
	s := make([]string, len(list))
	for i, p := range list {
		s[i] = strconv.Itoa(p)
	}
	return "{ " + strings.Join(s, ", ") + " }"
}

func ruleLines(r Rule) []string {
	verdict := map[string]string{Allow: "accept", Deny: "drop"}[r.Action]
	_, fam, _ := ParseSource(r.Source)
	src := ""
	if r.Source != "" {
		src = map[int]string{4: "ip saddr ", 6: "ip6 saddr "}[fam] + r.Source + " "
	}
	protos := []string{r.Proto}
	if r.Proto == "both" {
		protos = []string{"tcp", "udp"}
	}
	if r.Port == "" && r.Proto == "both" {
		return []string{src + verdict}
	}
	var out []string
	for _, p := range protos {
		if r.Port == "" {
			out = append(out, fmt.Sprintf("%smeta l4proto %s %s", src, p, verdict))
		} else {
			out = append(out, fmt.Sprintf("%s%s dport %s %s", src, p, r.Port, verdict))
		}
	}
	return out
}

// Render makes the script nft loads: declare, delete (idempotent whether or
// not the table exists), recreate — one file, one load. Deny rules come
// first, then the locked ports, then the allow rules; whatever nothing
// allows is dropped by the chain policy.
func Render(l Locked, rules []Rule) string {
	var b strings.Builder
	b.WriteString("# Made by vesper. Changes made here are overwritten; use the panel.\n")
	b.WriteString("table " + Table + "\n")
	b.WriteString("delete table " + Table + "\n\n")
	b.WriteString("table " + Table + " {\n  chain input {\n")
	b.WriteString("    type filter hook input priority filter; policy drop;\n")
	b.WriteString("    iif lo accept\n")
	b.WriteString("    ct state established,related accept\n")
	b.WriteString("    ct state invalid drop\n")
	for _, r := range rules {
		if r.Action == Deny {
			for _, line := range ruleLines(r) {
				b.WriteString("    " + line + "\n")
			}
		}
	}
	b.WriteString("    ip protocol icmp accept\n")
	b.WriteString("    ip6 nexthdr icmpv6 accept\n")
	b.WriteString("    udp sport 67 udp dport 68 accept\n")
	b.WriteString("    udp dport 546 accept\n")
	if p := cleanPorts(l.SSH); len(p) > 0 {
		b.WriteString("    tcp dport " + portSet(p) + " accept\n")
	}
	if p := cleanPorts(l.Panel); len(p) > 0 {
		b.WriteString("    tcp dport " + portSet(p) + " accept\n")
	}
	for _, r := range rules {
		if r.Action == Allow {
			for _, line := range ruleLines(r) {
				b.WriteString("    " + line + "\n")
			}
		}
	}
	b.WriteString("  }\n}\n")
	return b.String()
}

// RenderHash is the identity of a rendered table — the state file stores the
// hash of what was last loaded so Status can report pending changes.
func RenderHash(l Locked, rules []Rule) string {
	sum := sha256.Sum256([]byte(Render(l, rules)))
	return fmt.Sprintf("%x", sum)
}

// Unload is the script that takes the table away.
const Unload = "table " + Table + "\ndelete table " + Table + "\n"
