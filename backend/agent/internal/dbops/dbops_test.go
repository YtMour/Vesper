package dbops

import (
	"strings"
	"testing"
)

func TestNormalizeEngine(t *testing.T) {
	cases := map[string]string{
		"postgres": EnginePostgres, "PostgreSQL": EnginePostgres, "pg": EnginePostgres,
		"mysql": EngineMySQL, "mariadb": EngineMySQL, "MariaDB": EngineMySQL,
		"redis": EngineRedis, "REDIS": EngineRedis,
	}
	for in, want := range cases {
		got, err := NormalizeEngine(in)
		if err != nil || got != want {
			t.Errorf("%q → %q, %v", in, got, err)
		}
	}
	if _, err := NormalizeEngine("mongodb"); err == nil {
		t.Error("mongodb should fail")
	}
}

func TestValidDbName(t *testing.T) {
	ok := []struct{ eng, name string }{
		{EnginePostgres, "vesper"},
		{EnginePostgres, "my_db-1"},
		{EngineMySQL, "Vesper"},
		{EngineMySQL, "app$test"},
	}
	for _, c := range ok {
		if err := ValidDbName(c.eng, c.name); err != nil {
			t.Errorf("%s/%s: %v", c.eng, c.name, err)
		}
	}
	bad := []struct{ eng, name string }{
		{EnginePostgres, "Vesper"},      // uppercase
		{EnginePostgres, "db;drop"},     // injection
		{EnginePostgres, ""},            // empty
		{EngineMySQL, "db`name"},        // backtick
		{EngineRedis, "db0"},            // redis has no named dbs
	}
	for _, c := range bad {
		if err := ValidDbName(c.eng, c.name); err == nil {
			t.Errorf("%s/%q should fail", c.eng, c.name)
		}
	}
}

func TestIsSystemDb(t *testing.T) {
	yes := []struct{ eng, name string }{
		{EnginePostgres, "postgres"}, {EnginePostgres, "template1"},
		{EngineMySQL, "information_schema"}, {EngineMySQL, "mysql"}, {EngineMySQL, "sys"},
	}
	for _, c := range yes {
		if !IsSystemDb(c.eng, c.name) {
			t.Errorf("%s/%s should be system", c.eng, c.name)
		}
	}
	if IsSystemDb(EnginePostgres, "vesper") {
		t.Error("vesper is not system")
	}
	if IsSystemDb(EngineRedis, "db0") {
		t.Error("redis has no system guard")
	}
}

func TestParsePGVersion(t *testing.T) {
	got := ParsePGVersion("PostgreSQL 16.16 (Ubuntu 16.16-0ubuntu0.24.04.1) on x86_64-pc-linux-gnu, compiled by gcc, 64-bit")
	if got != "16.16" {
		t.Fatalf("got %q", got)
	}
	if ParsePGVersion("garbage") != "" {
		t.Fatal("garbage should be empty")
	}
}

func TestParseMySQLVersion(t *testing.T) {
	got := ParseMySQLVersion("mysql  Ver 8.0.40-0ubuntu0.22.04.1 for Linux on x86_64")
	if got != "8.0.40-0ubuntu0.22.04.1" {
		t.Fatalf("got %q", got)
	}
}

func TestParseRedisInfoAndKeyspace(t *testing.T) {
	info := ParseRedisInfo("redis_version:7.0.15\r\nkeyspace\r\ndb0:keys=5,expires=0,avg_ttl=0\r\ndb2:keys=17,expires=1\r\n")
	if info["redis_version"] != "7.0.15" {
		t.Fatalf("version: %q", info["redis_version"])
	}
	counts := ParseRedisKeyspace(info)
	if counts["db0"] != 5 || counts["db2"] != 17 {
		t.Fatalf("counts: %v", counts)
	}
}

func TestParseAclList(t *testing.T) {
	out := ParseAclList("user default on ~* &* +@all\nuser alice on >secret ~cache* +@all\nuser bob on ~* &* +@read\n")
	if len(out) != 2 || out[0] != "alice" || out[1] != "bob" {
		t.Fatalf("got %v", out)
	}
}

func TestValidDbUserName(t *testing.T) {
	ok := []struct{ eng, name string }{
		{EnginePostgres, "vesper_app"},
		{EnginePostgres, "_x"},
		{EngineMySQL, "app-user"},
		{EngineMySQL, "App"},
	}
	for _, c := range ok {
		if err := ValidDbUserName(c.eng, c.name); err != nil {
			t.Errorf("%s/%s: %v", c.eng, c.name, err)
		}
	}
	bad := []struct{ eng, name string }{
		{EnginePostgres, "Vesper"},     // uppercase
		{EnginePostgres, "1x"},         // digit first
		{EnginePostgres, "a'b"},        // quote injection
		{EngineMySQL, "a@b"},           // at
		{EnginePostgres, ""},           // empty
	}
	for _, c := range bad {
		if err := ValidDbUserName(c.eng, c.name); err == nil {
			t.Errorf("%s/%q accepted", c.eng, c.name)
		}
	}
}

func TestIsSystemUser(t *testing.T) {
	yes := []struct{ eng, name string }{
		{EnginePostgres, "postgres"}, {EnginePostgres, "pg_monitor"},
		{EngineMySQL, "root"}, {EngineMySQL, "mysql.sys"}, {EngineMySQL, "debian-sys-maint"},
	}
	for _, c := range yes {
		if !IsSystemUser(c.eng, c.name) {
			t.Errorf("%s/%s should be system", c.eng, c.name)
		}
	}
	if IsSystemUser(EnginePostgres, "vesper") {
		t.Fatal("vesper is not system")
	}
}

func TestEscapeSQLStr(t *testing.T) {
	if EscapeSQLStr("ab'cd") != "ab''cd" {
		t.Fatal("quote not doubled")
	}
	if EscapeSQLStr("plain") != "plain" {
		t.Fatal("plain changed")
	}
}

func TestGrantPrivilegeParsing(t *testing.T) {
	// the grant whitelist is applied in the backend; this covers the shape
	parse := func(s string) []string {
		var out []string
		known := map[string]bool{"ALL": true, "ALL PRIVILEGES": true, "SELECT": true, "INSERT": true, "UPDATE": true, "DELETE": true, "CREATE": true, "DROP": true, "REFERENCES": true, "TRIGGER": true, "TEMPORARY": true}
		for _, p := range strings.Split(s, ",") {
			p = strings.ToUpper(strings.TrimSpace(p))
			if p == "" {
				continue
			}
			if known[p] {
				out = append(out, p)
			}
		}
		return out
	}
	got := parse("select, insert, DROP")
	if len(got) != 3 || got[0] != "SELECT" || got[2] != "DROP" {
		t.Fatalf("got %v", got)
	}
	if len(parse("select, evil;drop")) != 1 {
		t.Fatal("unknown privilege should be dropped")
	}
}
