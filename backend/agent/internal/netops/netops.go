// Package netops is the M2.3 network engine (batch 9): a minimal
// YAML-subset parser for netplan configs (indent-based mappings,
// block sequences at the parent key's indent, inline lists) and the
// netplan apply path. Root-only.
//
// No YAML dependency — netplan files are machine-generated and narrow:
// two-space indents, scalar keys, block sequences, inline [a, b] lists.
// The parser covers exactly that and is unit-tested against the
// cloud-init shape (block sequences at the parent key's indent, nested
// nameservers.addresses, routes as map items).
package netops

import (
	"strconv"
	"strings"
)

// NetIface is one parsed interface block.
type NetIface struct {
	Name        string
	Section     string
	MatchMAC    string
	Addresses   []string
	Nameservers []string
	Gateway4    string
	Gateway6    string
	DHCP4       bool
	DHCP6       bool
	MTU         int
	Routes      []string // "to via scope" renderings
}

// NetplanConfig is one parsed file.
type NetplanConfig struct {
	Version    int
	Renderer   string
	Interfaces []NetIface
}

// nline is a preprocessed line.
type nline struct {
	indent int
	text   string // comment-stripped, trimmed right
	isItem bool   // starts with "- "
}

// ParseNetplan parses one netplan YAML file.
func ParseNetplan(text string) NetplanConfig {
	var cfg NetplanConfig
	lines := preprocess(text)
	if len(lines) == 0 {
		return cfg
	}
	// root: "network:" at indent 0
	node, _ := parseBlock(lines, 0, lines[0].indent)
	net := node.nodes["network"]
	if net == nil {
		return cfg
	}
	if v, ok := net.scalars["version"]; ok {
		cfg.Version, _ = strconv.Atoi(v)
	}
	cfg.Renderer = net.scalars["renderer"]
	// sections: ethernets, wlans, bridges, etc. — anything that is a node
	for section, sectNode := range net.nodes {
		if section == "version" || section == "renderer" {
			continue
		}
		for name, ifaceNode := range sectNode.nodes {
			it := NetIface{Name: name, Section: section}
			if m, ok := ifaceNode.nodes["match"]; ok {
				it.MatchMAC = m.scalars["macaddress"]
			}
			it.Addresses = ifaceNode.scalarsList("addresses")
			if ns, ok := ifaceNode.nodes["nameservers"]; ok {
				it.Nameservers = ns.scalarsList("addresses")
			}
			it.Gateway4 = ifaceNode.scalars["gateway4"]
			it.Gateway6 = ifaceNode.scalars["gateway6"]
			it.DHCP4 = ifaceNode.scalars["dhcp4"] == "true"
			it.DHCP6 = ifaceNode.scalars["dhcp6"] == "true"
			if mtu := ifaceNode.scalars["mtu"]; mtu != "" {
				it.MTU, _ = strconv.Atoi(mtu)
			}
			if items, ok := ifaceNode.lists["routes"]; ok {
				for _, item := range items {
					to := item.scalars["to"]
					via := item.scalars["via"]
					scope := item.scalars["scope"]
					render := to + " via " + via
					if scope != "" {
						render += " " + scope
					}
					it.Routes = append(it.Routes, render)
				}
			}
			cfg.Interfaces = append(cfg.Interfaces, it)
		}
	}
	return cfg
}

// ---- generic YAML-subset tree -------------------------------------------------

type ynode struct {
	scalars map[string]string
	nodes   map[string]*ynode          // key → child mapping
	lists   map[string][]*ynode        // key → list items (map items)
	listScalars map[string][]string    // key → list of scalar items
}

func newYnode() *ynode {
	return &ynode{
		scalars: map[string]string{},
		nodes:   map[string]*ynode{},
		lists:   map[string][]*ynode{},
		listScalars: map[string][]string{},
	}
}

func (n *ynode) scalarsList(key string) []string {
	if v, ok := n.listScalars[key]; ok {
		return v
	}
	if child, ok := n.nodes[key]; ok {
		return child.listScalars["addresses"]
	}
	return nil
}

func preprocess(text string) []nline {
	var out []nline
	for _, raw := range strings.Split(text, "\n") {
		// strip full-line comments and trailing " #" comments (naive:
		// netplan files quote strings containing #)
		trimmed := strings.TrimRight(raw, " \t\r")
		if strings.TrimSpace(trimmed) == "" {
			continue
		}
		st := strings.TrimSpace(trimmed)
		if strings.HasPrefix(st, "#") {
			continue
		}
		if idx := strings.Index(st, " #"); idx > 0 {
			st = strings.TrimSpace(st[:idx])
		}
		indent := len(trimmed) - len(strings.TrimLeft(trimmed, " "))
		isItem := strings.HasPrefix(st, "- ") || st == "-"
		out = append(out, nline{indent: indent, text: st, isItem: isItem})
	}
	return out
}

// parseBlock parses a mapping block at the given indent. Returns the
// node and the next line index.
func parseBlock(lines []nline, start, indent int) (*ynode, int) {
	node := newYnode()
	i := start
	var lastKey string
	for i < len(lines) {
		l := lines[i]
		if l.indent < indent {
			break
		}
		if l.indent > indent {
			// stray deeper line (shouldn't happen at block level) — skip
			i++
			continue
		}
		if l.isItem {
			// list item for lastKey at this indent
			rest := strings.TrimSpace(strings.TrimPrefix(l.text, "-"))
			if rest == "" {
				i++
				continue
			}
			if k, v, ok := cutKey(rest); ok {
				// map item: collect the item's lines (indent+2 continuation)
				item, next := parseItemMap(lines, i, indent, k, v)
				node.lists[lastKey] = append(node.lists[lastKey], item)
				i = next
			} else {
				// scalar item
				val := unquote(rest)
				node.listScalars[lastKey] = append(node.listScalars[lastKey], val)
				i++
			}
			continue
		}
		k, v, ok := cutKey(l.text)
		if !ok {
			i++
			continue
		}
		lastKey = k
		if v != "" {
			// inline list: addresses: [a, b]
			if strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]") {
				inner := strings.TrimSpace(v[1 : len(v)-1])
				if inner != "" {
					for _, part := range strings.Split(inner, ",") {
						node.listScalars[k] = append(node.listScalars[k], unquote(strings.TrimSpace(part)))
					}
				}
				i++
				continue
			}
			node.scalars[k] = unquote(v)
			i++
			continue
		}
		// "key:" — child block or list
		if i+1 < len(lines) {
			next := lines[i+1]
			if next.indent > indent {
				child, ni := parseBlock(lines, i+1, next.indent)
				node.nodes[k] = child
				i = ni
				continue
			}
			if next.indent == indent && next.isItem {
				// list at the parent key's indent (cloud-init style)
				j := i + 1
				for j < len(lines) && lines[j].indent == indent && lines[j].isItem {
					rest := strings.TrimSpace(strings.TrimPrefix(lines[j].text, "-"))
					if kk, vv, ok2 := cutKey(rest); ok2 {
						item, ni := parseItemMap(lines, j, indent, kk, vv)
						node.lists[k] = append(node.lists[k], item)
						j = ni
					} else {
						node.listScalars[k] = append(node.listScalars[k], unquote(rest))
						j++
					}
				}
				i = j
				continue
			}
		}
		// empty value, no children
		node.scalars[k] = ""
		i++
	}
	return node, i
}

// parseItemMap parses a "- key: value" list item whose continuation
// lines sit at indent+2.
func parseItemMap(lines []nline, start, itemIndent int, firstKey, firstVal string) (*ynode, int) {
	item := newYnode()
	i := start
	// first key on the item line
	if firstVal != "" {
		item.scalars[firstKey] = unquote(firstVal)
	} else {
		item.scalars[firstKey] = ""
	}
	i++
	// continuation lines: indent > itemIndent
	for i < len(lines) && lines[i].indent > itemIndent {
		l := lines[i]
		if l.isItem {
			// nested list inside the item (rare) — skip
			i++
			continue
		}
		k, v, ok := cutKey(l.text)
		if !ok {
			i++
			continue
		}
		if v != "" {
			item.scalars[k] = unquote(v)
			i++
			continue
		}
		// nested block under the item key
		if i+1 < len(lines) && lines[i+1].indent > l.indent {
			child, ni := parseBlock(lines, i+1, lines[i+1].indent)
			item.nodes[k] = child
			i = ni
			continue
		}
		item.scalars[k] = ""
		i++
	}
	return item, i
}

func cutKey(s string) (string, string, bool) {
	k, v, ok := strings.Cut(s, ":")
	if !ok {
		return "", "", false
	}
	k = strings.TrimSpace(k)
	v = strings.TrimSpace(v)
	if k == "" {
		return "", "", false
	}
	return k, v, true
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}
