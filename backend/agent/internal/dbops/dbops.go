// Package dbops is the M2.3 database engine (batch 2): engine detection
// and the database/user/dump surface for postgres, mysql and redis, run
// through their CLIs. Root-only.
//
// Auth reality: rootd runs as root; postgres peer auth wants the postgres
// OS user, mysql socket auth wants root (which works), redis needs no
// auth. The psql path tries a direct connection first and falls back to
// `sudo -u postgres` — that covers trust, scram and peer in one chain.
//
// Pure parts (unit-tested): engine normalization, database-name
// validation, system-database guards, version parsing, redis info and
// ACL parsing.
package dbops

import (
	"fmt"
	"strings"
)

// Engine identifiers.
const (
	EnginePostgres = "postgres"
	EngineMySQL    = "mysql"
	EngineRedis    = "redis"
)

// DefaultPorts maps engine → default TCP port.
var DefaultPorts = map[string]int{
	EnginePostgres: 5432,
	EngineMySQL:    3306,
	EngineRedis:    6379,
}

// CLIs maps engine → the client binary we look for on PATH.
var CLIs = map[string]string{
	EnginePostgres: "psql",
	EngineMySQL:    "mysql",
	EngineRedis:    "redis-cli",
}

// NormalizeEngine accepts the aliases panels use and returns the canonical
// engine name.
func NormalizeEngine(s string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "postgres", "postgresql", "pg":
		return EnginePostgres, nil
	case "mysql", "mariadb":
		return EngineMySQL, nil
	case "redis":
		return EngineRedis, nil
	}
	return "", fmt.Errorf("引擎 %q 不是 postgres/mysql/redis 之一", s)
}

// ValidDbName: postgres allows [a-z0-9_-] up to 63 bytes; mysql allows
// [A-Za-z0-9_$-] up to 64. Redis has no named databases.
func ValidDbName(engine, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("库名为空")
	}
	switch engine {
	case EnginePostgres:
		if len(name) > 63 {
			return fmt.Errorf("库名超过 63 字符")
		}
		for _, r := range name {
			ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-'
			if !ok {
				return fmt.Errorf("库名 %q 含非法字符（postgres 小写 + _ -）", name)
			}
		}
	case EngineMySQL:
		if len(name) > 64 {
			return fmt.Errorf("库名超过 64 字符")
		}
		for _, r := range name {
			ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '$' || r == '-'
			if !ok {
				return fmt.Errorf("库名 %q 含非法字符（mysql）", name)
			}
		}
	case EngineRedis:
		return fmt.Errorf("redis 没有命名数据库")
	}
	return nil
}

// IsSystemDb refuses drops against the engine's built-in databases.
func IsSystemDb(engine, name string) bool {
	switch engine {
	case EnginePostgres:
		switch name {
		case "postgres", "template0", "template1":
			return true
		}
	case EngineMySQL:
		switch name {
		case "information_schema", "mysql", "performance_schema", "sys":
			return true
		}
	}
	return false
}

// ParsePGVersion extracts the server version from
// "PostgreSQL 16.16 (Ubuntu 16.16-...) on x86_64...".
func ParsePGVersion(text string) string {
	_, rest, ok := strings.Cut(text, "PostgreSQL ")
	if !ok {
		return ""
	}
	ver := strings.Fields(rest)
	if len(ver) == 0 {
		return ""
	}
	return ver[0]
}

// ParseMySQLVersion extracts the version from "8.0.40-0ubuntu0.22.04.1"
// style output or a "mysql  Ver 8.0.40" banner.
func ParseMySQLVersion(text string) string {
	for _, line := range strings.Split(text, "\n") {
		_, rest, ok := strings.Cut(line, "Ver ")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) > 0 {
			return f[0]
		}
	}
	return strings.TrimSpace(text)
}

// ParseRedisInfo parses "info"-style output (key: value, \r\n separated).
func ParseRedisInfo(text string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out
}

// ParseRedisKeyspace turns the keyspace section ("db0:keys=5,expires=0,
// avg_ttl=0") into db name → key count.
func ParseRedisKeyspace(info map[string]string) map[string]int64 {
	out := map[string]int64{}
	for k, v := range info {
		if !strings.HasPrefix(k, "db") {
			continue
		}
		var n int64
		for _, part := range strings.Split(v, ",") {
			if kk, vv, ok := strings.Cut(part, "="); ok && kk == "keys" {
				fmt.Sscanf(vv, "%d", &n)
			}
		}
		out[k] = n
	}
	return out
}

// ParseAclList turns "acl list" output into user names. Each line is
// "user <name> <flags>..."; the "default" user is dropped.
func ParseAclList(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if f[0] != "user" {
			continue
		}
		if f[1] == "default" {
			continue
		}
		out = append(out, f[1])
	}
	return out
}
// MaxQueryBytes caps one SQL statement.
const MaxQueryBytes = 64 * 1024

// MaxQueryOutput caps one query response.
const MaxQueryOutput = 256 * 1024

// ValidDbUserName: postgres roles [a-z_][a-z0-9_]* ≤63; mysql users
// [A-Za-z0-9_-] ≤32.
func ValidDbUserName(engine, name string) error {
	switch engine {
	case EnginePostgres:
		if name == "" || len(name) > 63 {
			return fmt.Errorf("用户名无效")
		}
		for i, r := range name {
			ok := (r >= 'a' && r <= 'z') || r == '_' || (r >= '0' && r <= '9' && i > 0)
			if !ok {
				return fmt.Errorf("用户名 %q 含非法字符（postgres 小写 + _ + 数字非首字符）", name)
			}
		}
	case EngineMySQL:
		if name == "" || len(name) > 32 {
			return fmt.Errorf("用户名无效")
		}
		for _, r := range name {
			ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-'
			if !ok {
				return fmt.Errorf("用户名 %q 含非法字符（mysql）", name)
			}
		}
	}
	return nil
}

// IsSystemUser refuses drops against built-in accounts.
func IsSystemUser(engine, name string) bool {
	switch engine {
	case EnginePostgres:
		if name == "postgres" {
			return true
		}
		// pg_* reserved roles
		return strings.HasPrefix(name, "pg_")
	case EngineMySQL:
		switch name {
		case "root", "mysql.sys", "debian-sys-maint", "mysql.session", "repl", "rdsadmin":
			return true
		}
	}
	return false
}

// EscapeSQLStr escapes a string literal for single-quote SQL contexts
// (doubling the quote). Used for passwords in CREATE ROLE/USER.
func EscapeSQLStr(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}
