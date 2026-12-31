package dbops

// backend.go — the exec half: engine detection, the psql direct/sudo
// auth chain, database/user listing, create/drop guards and the dump
// writers. Rootd runs it.

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// EngineInstance is one row of db.list.
type EngineInstance struct {
	Engine    string
	Installed bool
	Running   bool
	Version   string
	Port      int
}

// DatabaseInfo is one row of db.databases.
type DatabaseInfo struct {
	Name string
	Size int64 // bytes; for redis this is the key count
}

// UserInfo is one row of db.users.
type UserInfo struct {
	Name string
	Host string
}

// DumpInfo is db.dump's result.
type DumpInfo struct {
	File string
	Size int64
}

// Backend is the surface register_databaseops.go drives.
type Backend interface {
	List() ([]EngineInstance, error)
	Databases(ctx context.Context, engine string) ([]DatabaseInfo, error)
	Users(ctx context.Context, engine string) ([]UserInfo, error)
	Create(ctx context.Context, engine, name string) error
	Drop(ctx context.Context, engine, name string) error
	Dump(ctx context.Context, engine, name string) (DumpInfo, error)
	Query(ctx context.Context, engine, database, sql string) (string, error)
	UserCreate(ctx context.Context, engine, name, password string) error
	UserDrop(ctx context.Context, engine, name string) error
	UserGrant(ctx context.Context, engine, name, database, privileges string) error
}

// DbBackend is the production Backend. Dir is the dump directory.
type DbBackend struct {
	Dir string
}

func NewDbBackend(dir string) *DbBackend { return &DbBackend{Dir: dir} }

// ---- detection ----------------------------------------------------------------

func (b *DbBackend) List() ([]EngineInstance, error) {
	var out []EngineInstance
	for _, eng := range []string{EnginePostgres, EngineMySQL, EngineRedis} {
		it := EngineInstance{Engine: eng, Port: DefaultPorts[eng]}
		it.Installed = b.cliInstalled(eng)
		if it.Installed {
			it.Running = b.portOpen(it.Port)
			if it.Running {
				it.Version = b.version(eng)
			}
		}
		out = append(out, it)
	}
	return out, nil
}

func (b *DbBackend) cliInstalled(engine string) bool {
	_, err := exec.LookPath(CLIs[engine])
	return err == nil
}

func (b *DbBackend) portOpen(port int) bool {
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 800*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func (b *DbBackend) version(engine string) string {
	switch engine {
	case EnginePostgres:
		out, err := b.pgQuery("select version()")
		if err != nil {
			return ""
		}
		return ParsePGVersion(out)
	case EngineMySQL:
		out, err := b.mysqlQuery("select version()")
		if err != nil {
			return ""
		}
		return ParseMySQLVersion(out)
	case EngineRedis:
		out, err := b.redisCmd("info", "server")
		if err != nil {
			return ""
		}
		return ParseRedisInfo(out)["redis_version"]
	}
	return ""
}

// ---- auth chains -----------------------------------------------------------------

// pgQuery runs a psql -tAc query. Direct first (trust/scram), then
// `sudo -u postgres` (peer). Returns trimmed stdout.
func (b *DbBackend) pgQuery(sql string) (string, error) {
	out, err := exec.Command("psql", "-X", "-U", "postgres", "-h", "127.0.0.1", "-tAc", sql).Output()
	if err == nil {
		return strings.TrimSpace(string(out)), nil
	}
	out2, err2 := exec.Command("sudo", "-u", "postgres", "psql", "-X", "-tAc", sql).CombinedOutput()
	if err2 != nil {
		return "", fmt.Errorf("psql: %v / sudo: %v", err, strings.TrimSpace(string(out2)))
	}
	return strings.TrimSpace(string(out2)), nil
}

// pgExec runs a psql statement (no -tA) through the same chain.
func (b *DbBackend) pgExec(sql string) error {
	err := exec.Command("psql", "-X", "-U", "postgres", "-h", "127.0.0.1", "-q", "-c", sql).Run()
	if err == nil {
		return nil
	}
	out, err2 := exec.Command("sudo", "-u", "postgres", "psql", "-X", "-q", "-c", sql).CombinedOutput()
	if err2 != nil {
		return fmt.Errorf("psql exec: %v / sudo: %v", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (b *DbBackend) mysqlQuery(sql string) (string, error) {
	out, err := exec.Command("mysql", "-NBe", sql).CombinedOutput()
	if err == nil {
		return strings.TrimSpace(string(out)), nil
	}
	out2, err2 := exec.Command("sudo", "mysql", "-NBe", sql).CombinedOutput()
	if err2 != nil {
		return "", fmt.Errorf("mysql: %v / sudo: %v", err, strings.TrimSpace(string(out2)))
	}
	return strings.TrimSpace(string(out2)), nil
}

func (b *DbBackend) mysqlExec(sql string) error {
	err := exec.Command("mysql", "-e", sql).Run()
	if err == nil {
		return nil
	}
	out, err2 := exec.Command("sudo", "mysql", "-e", sql).CombinedOutput()
	if err2 != nil {
		return fmt.Errorf("mysql exec: %v / sudo: %v", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (b *DbBackend) redisCmd(args ...string) (string, error) {
	out, err := exec.Command("redis-cli", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("redis-cli: %v", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// ---- databases ---------------------------------------------------------------------

func (b *DbBackend) Databases(ctx context.Context, engine string) ([]DatabaseInfo, error) {
	eng, err := NormalizeEngine(engine)
	if err != nil {
		return nil, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	switch eng {
	case EnginePostgres:
		out, err := b.pgQuery("select datname || '|' || pg_database_size(datname) from pg_database where not datistemplate order by 1")
		if err != nil {
			return nil, &CodeError{Code: CodeDb, Msg: err.Error()}
		}
		var list []DatabaseInfo
		for _, line := range strings.Split(out, "\n") {
			name, size, ok := strings.Cut(strings.TrimSpace(line), "|")
			if !ok || name == "" {
				continue
			}
			var n int64
			fmt.Sscanf(size, "%d", &n)
			list = append(list, DatabaseInfo{Name: name, Size: n})
		}
		return list, nil
	case EngineMySQL:
		out, err := b.mysqlQuery("select table_schema, coalesce(sum(data_length+index_length),0) from information_schema.tables group by table_schema order by 1")
		if err != nil {
			return nil, &CodeError{Code: CodeDb, Msg: err.Error()}
		}
		var list []DatabaseInfo
		for _, line := range strings.Split(out, "\n") {
			f := strings.SplitN(strings.TrimSpace(line), "\t", 2)
			if len(f) < 2 || f[0] == "" {
				continue
			}
			var n int64
			fmt.Sscanf(f[1], "%d", &n)
			list = append(list, DatabaseInfo{Name: f[0], Size: n})
		}
		return list, nil
	case EngineRedis:
		out, err := b.redisCmd("info", "keyspace")
		if err != nil {
			return nil, &CodeError{Code: CodeDb, Msg: err.Error()}
		}
		counts := ParseRedisKeyspace(ParseRedisInfo(out))
		var list []DatabaseInfo
		for name, n := range counts {
			list = append(list, DatabaseInfo{Name: name, Size: n})
		}
		// stable order
		for i := 0; i < len(list); i++ {
			for j := i + 1; j < len(list); j++ {
				if list[j].Name < list[i].Name {
					list[i], list[j] = list[j], list[i]
				}
			}
		}
		return list, nil
	}
	return nil, &CodeError{Code: CodeValidation, Msg: "未知引擎"}
}

// ---- users ---------------------------------------------------------------------------

func (b *DbBackend) Users(ctx context.Context, engine string) ([]UserInfo, error) {
	eng, err := NormalizeEngine(engine)
	if err != nil {
		return nil, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	switch eng {
	case EnginePostgres:
		out, err := b.pgQuery("select usename from pg_user order by 1")
		if err != nil {
			return nil, &CodeError{Code: CodeDb, Msg: err.Error()}
		}
		var list []UserInfo
		for _, line := range strings.Split(out, "\n") {
			if s := strings.TrimSpace(line); s != "" {
				list = append(list, UserInfo{Name: s})
			}
		}
		return list, nil
	case EngineMySQL:
		out, err := b.mysqlQuery("select user, host from mysql.user order by 1, 2")
		if err != nil {
			return nil, &CodeError{Code: CodeDb, Msg: err.Error()}
		}
		var list []UserInfo
		for _, line := range strings.Split(out, "\n") {
			f := strings.SplitN(strings.TrimSpace(line), "\t", 2)
			if len(f) < 2 || f[0] == "" {
				continue
			}
			list = append(list, UserInfo{Name: f[0], Host: f[1]})
		}
		return list, nil
	case EngineRedis:
		out, err := b.redisCmd("acl", "list")
		if err != nil {
			// redis < 6: no ACL — empty is fine
			return nil, nil
		}
		var list []UserInfo
		for _, name := range ParseAclList(out) {
			list = append(list, UserInfo{Name: name})
		}
		return list, nil
	}
	return nil, &CodeError{Code: CodeValidation, Msg: "未知引擎"}
}

// ---- create / drop ---------------------------------------------------------------------

func (b *DbBackend) Create(ctx context.Context, engine, name string) error {
	eng, err := NormalizeEngine(engine)
	if err != nil {
		return &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if err := ValidDbName(eng, name); err != nil {
		return &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if IsSystemDb(eng, name) {
		return &CodeError{Code: CodeGuard, Msg: "系统库 " + name}
	}
	switch eng {
	case EnginePostgres:
		if err := b.pgExec(`CREATE DATABASE "` + name + `" ENCODING 'UTF8'`); err != nil {
			return &CodeError{Code: CodeDb, Msg: err.Error()}
		}
	case EngineMySQL:
		if err := b.mysqlExec("CREATE DATABASE `" + name + "`"); err != nil {
			return &CodeError{Code: CodeDb, Msg: err.Error()}
		}
	}
	return nil
}

func (b *DbBackend) Drop(ctx context.Context, engine, name string) error {
	eng, err := NormalizeEngine(engine)
	if err != nil {
		return &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if err := ValidDbName(eng, name); err != nil {
		return &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if IsSystemDb(eng, name) {
		return &CodeError{Code: CodeGuard, Msg: "系统库 " + name + " 不允许 drop"}
	}
	switch eng {
	case EnginePostgres:
		if err := b.pgExec(`DROP DATABASE IF EXISTS "` + name + `"`); err != nil {
			return &CodeError{Code: CodeDb, Msg: err.Error()}
		}
	case EngineMySQL:
		if err := b.mysqlExec("DROP DATABASE IF EXISTS `" + name + "`"); err != nil {
			return &CodeError{Code: CodeDb, Msg: err.Error()}
		}
	}
	return nil
}

// ---- query (SQL console) ----------------------------------------------------------------

func (b *DbBackend) Query(ctx context.Context, engine, database, sql string) (string, error) {
	eng, err := NormalizeEngine(engine)
	if err != nil {
		return "", &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	sql = strings.TrimSpace(sql)
	if sql == "" {
		return "", &CodeError{Code: CodeValidation, Msg: "SQL 为空"}
	}
	if len(sql) > MaxQueryBytes {
		return "", &CodeError{Code: CodeValidation, Msg: "SQL 超过 64KB"}
	}
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	var out []byte
	switch eng {
	case EnginePostgres:
		if database == "" {
			return "", &CodeError{Code: CodeValidation, Msg: "database 必填"}
		}
		out, err = exec.CommandContext(ctx, "sudo", "-u", "postgres", "psql", "-X", "-d", database, "-c", sql).CombinedOutput()
		if len(out) == 0 && err != nil {
			out, err = exec.CommandContext(ctx, "psql", "-X", "-U", "postgres", "-h", "127.0.0.1", "-d", database, "-c", sql).CombinedOutput()
		}
	case EngineMySQL:
		if database == "" {
			return "", &CodeError{Code: CodeValidation, Msg: "database 必填"}
		}
		out, err = exec.CommandContext(ctx, "mysql", database, "-e", sql).CombinedOutput()
		if len(out) == 0 && err != nil {
			out, err = exec.CommandContext(ctx, "sudo", "mysql", database, "-e", sql).CombinedOutput()
		}
	case EngineRedis:
		out, err = exec.CommandContext(ctx, "redis-cli", sql).CombinedOutput()
	}
	if err != nil && len(out) == 0 {
		return "", &CodeError{Code: CodeDb, Msg: fmt.Sprintf("query: %v", err)}
	}
	text := string(out)
	if len(text) > MaxQueryOutput {
		text = text[len(text)-MaxQueryOutput:]
	}
	return text, nil
}

// ---- user create / drop -------------------------------------------------------------------

func (b *DbBackend) UserCreate(ctx context.Context, engine, name, password string) error {
	eng, err := NormalizeEngine(engine)
	if err != nil {
		return &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if err := ValidDbUserName(eng, name); err != nil {
		return &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if password == "" || len(password) < 8 {
		return &CodeError{Code: CodeValidation, Msg: "密码至少 8 位"}
	}
	if IsSystemUser(eng, name) {
		return &CodeError{Code: CodeGuard, Msg: "系统用户 " + name}
	}
	esc := EscapeSQLStr(password)
	switch eng {
	case EnginePostgres:
		stmt := `CREATE ROLE "` + name + `" LOGIN PASSWORD '` + esc + `'`
		if err := b.pgExec(stmt); err != nil {
			return &CodeError{Code: CodeDb, Msg: err.Error()}
		}
	case EngineMySQL:
		stmt := "CREATE USER IF NOT EXISTS '" + name + "'@'localhost' IDENTIFIED BY '" + esc + "'"
		if err := b.mysqlExec(stmt); err != nil {
			return &CodeError{Code: CodeDb, Msg: err.Error()}
		}
	}
	return nil
}

func (b *DbBackend) UserDrop(ctx context.Context, engine, name string) error {
	eng, err := NormalizeEngine(engine)
	if err != nil {
		return &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if err := ValidDbUserName(eng, name); err != nil {
		return &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if IsSystemUser(eng, name) {
		return &CodeError{Code: CodeGuard, Msg: "系统用户 " + name + " 不允许 drop"}
	}
	switch eng {
	case EnginePostgres:
		err := b.pgExec(`DROP ROLE "` + name + `"`)
		if err != nil {
			// dependency: database-level grants from a previous user.grant.
			// Revoke CONNECT/TEMPORARY/CREATE on every non-template database
			// and retry once.
			dbs, _ := b.pgQuery("select datname from pg_database where not datistemplate")
			for _, db := range strings.Split(dbs, "\n") {
				db = strings.TrimSpace(db)
				if db == "" {
					continue
				}
				_ = b.pgExec(`REVOKE CONNECT, TEMPORARY, CREATE ON DATABASE "` + db + `" FROM "` + name + `"`)
			}
			if err2 := b.pgExec(`DROP ROLE "` + name + `"`); err2 != nil {
				return &CodeError{Code: CodeDb, Msg: err.Error() + " / " + err2.Error()}
			}
		}
	case EngineMySQL:
		if err := b.mysqlExec("DROP USER IF EXISTS '" + name + "'@'localhost'"); err != nil {
			return &CodeError{Code: CodeDb, Msg: err.Error()}
		}
	}
	return nil
}

// ---- user grant -------------------------------------------------------------------------

func (b *DbBackend) UserGrant(ctx context.Context, engine, name, database, privileges string) error {
	eng, err := NormalizeEngine(engine)
	if err != nil {
		return &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if err := ValidDbUserName(eng, name); err != nil {
		return &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if err := ValidDbName(eng, database); err != nil {
		return &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	// privileges: comma-separated list of known verbs
	var privs []string
	for _, p := range strings.Split(privileges, ",") {
		p = strings.ToUpper(strings.TrimSpace(p))
		if p == "" {
			continue
		}
		switch p {
		case "ALL", "ALL PRIVILEGES", "SELECT", "INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "REFERENCES", "TRIGGER", "TEMPORARY":
			privs = append(privs, p)
		default:
			return &CodeError{Code: CodeValidation, Msg: "未知权限：" + p}
		}
	}
	if len(privs) == 0 {
		return &CodeError{Code: CodeValidation, Msg: "权限列表为空"}
	}
	joined := strings.Join(privs, ", ")
	switch eng {
	case EnginePostgres:
		// postgres DATABASE-level privileges are CONNECT / TEMPORARY /
		// CREATE — table-level verbs (SELECT/INSERT/...) need schema-level
		// GRANT. Map the common table verbs onto the database-level grant
		// (CONNECT + CREATE covers the practical case) and keep the
		// database-level ones as-is.
		dbLevel := map[string]bool{"ALL": true, "ALL PRIVILEGES": true, "CONNECT": true, "TEMPORARY": true, "CREATE": true}
		var parts []string
		for _, p := range privs {
			if dbLevel[p] {
				parts = append(parts, p)
			}
		}
		if len(parts) == 0 {
			parts = []string{"CONNECT"}
		}
		stmt := "GRANT " + strings.Join(parts, ", ") + " ON DATABASE \"" + database + "\" TO \"" + name + "\""
		if err := b.pgExec(stmt); err != nil {
			return &CodeError{Code: CodeDb, Msg: err.Error()}
		}
	case EngineMySQL:
		stmt := "GRANT " + joined + " ON `" + database + "`.* TO '" + name + "'@'localhost'"
		if err := b.mysqlExec(stmt); err != nil {
			return &CodeError{Code: CodeDb, Msg: err.Error()}
		}
	}
	return nil
}

// ---- dump ------------------------------------------------------------------------------

func (b *DbBackend) Dump(ctx context.Context, engine, name string) (DumpInfo, error) {
	eng, err := NormalizeEngine(engine)
	if err != nil {
		return DumpInfo{}, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if err := ValidDbName(eng, name); err != nil {
		return DumpInfo{}, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if eng == EngineRedis {
		return b.redisDump()
	}
	if err := os.MkdirAll(b.Dir, 0o755); err != nil {
		return DumpInfo{}, &CodeError{Code: CodeDb, Msg: err.Error()}
	}
	stamp := time.Now().UTC().Format("20060102-150405")
	file := filepath.Join(b.Dir, fmt.Sprintf("%s-%s.sql", name, stamp))

	var data []byte
	if eng == EnginePostgres {
		out, err := exec.Command("sudo", "-u", "postgres", "pg_dump", name).Output()
		if err != nil {
			out2, err2 := exec.Command("pg_dump", "-h", "127.0.0.1", "-U", "postgres", name).CombinedOutput()
			if err2 != nil {
				return DumpInfo{}, &CodeError{Code: CodeDb, Msg: fmt.Sprintf("pg_dump: %v / direct: %v", err, strings.TrimSpace(string(out2)))}
			}
			out = out2
		}
		data = out
	} else {
		out, err := exec.Command("mysqldump", name).Output()
		if err != nil {
			out2, err2 := exec.Command("sudo", "mysqldump", name).CombinedOutput()
			if err2 != nil {
				return DumpInfo{}, &CodeError{Code: CodeDb, Msg: fmt.Sprintf("mysqldump: %v / sudo: %v", err, strings.TrimSpace(string(out2)))}
			}
			out = out2
		}
		data = out
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return DumpInfo{}, &CodeError{Code: CodeDb, Msg: err.Error()}
	}
	if err := os.Rename(tmp, file); err != nil {
		return DumpInfo{}, &CodeError{Code: CodeDb, Msg: err.Error()}
	}
	return DumpInfo{File: file, Size: int64(len(data))}, nil
}

// redisDump triggers BGSAVE and copies the RDB into the dump directory.
func (b *DbBackend) redisDump() (DumpInfo, error) {
	if err := os.MkdirAll(b.Dir, 0o755); err != nil {
		return DumpInfo{}, &CodeError{Code: CodeDb, Msg: err.Error()}
	}
	if _, err := b.redisCmd("bgsave"); err != nil {
		return DumpInfo{}, &CodeError{Code: CodeDb, Msg: "bgsave: " + err.Error()}
	}
	// wait for the save to finish
	for i := 0; i < 50; i++ {
		info, err := b.redisCmd("info", "persistence")
		if err == nil && strings.Contains(info, "rdb_bgsave_in_progress:0") {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	dirOut, err := b.redisCmd("config", "get", "dir")
	if err != nil {
		return DumpInfo{}, &CodeError{Code: CodeDb, Msg: "config get dir: " + err.Error()}
	}
	nameOut, err := b.redisCmd("config", "get", "dbfilename")
	if err != nil {
		return DumpInfo{}, &CodeError{Code: CodeDb, Msg: "config get dbfilename: " + err.Error()}
	}
	dir := strings.TrimSpace(strings.SplitN(dirOut, " ", 2)[1])
	dbfile := strings.TrimSpace(strings.SplitN(nameOut, " ", 2)[1])
	src := filepath.Join(dir, dbfile)
	stamp := time.Now().UTC().Format("20060102-150405")
	dst := filepath.Join(b.Dir, "redis-"+stamp+".rdb")
	data, err := os.ReadFile(src)
	if err != nil {
		return DumpInfo{}, &CodeError{Code: CodeDb, Msg: "读 rdb: " + err.Error()}
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return DumpInfo{}, &CodeError{Code: CodeDb, Msg: err.Error()}
	}
	if err := os.Rename(tmp, dst); err != nil {
		return DumpInfo{}, &CodeError{Code: CodeDb, Msg: err.Error()}
	}
	return DumpInfo{File: dst, Size: int64(len(data))}, nil
}

// ---- typed errors ------------------------------------------------------------------------

const (
	CodeDb         = "db_error"
	CodeValidation = "validation_failed"
	CodeGuard      = "guard"
)

// CodeError is a typed dbops error (rootd unwraps VesperErrorCode).
type CodeError struct {
	Code string
	Msg  string
}

func (e *CodeError) Error() string           { return e.Msg }
func (e *CodeError) Unwrap() error           { return nil }
func (e *CodeError) VesperErrorCode() string { return e.Code }