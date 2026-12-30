// Package authsvc is the web auth surface (SECURITY_DESIGN §4): argon2id
// passwords, server-side sessions (cookie = 32B random, row stores its
// SHA-256), CSRF double-submit, login throttle, RBAC permission codes and
// the REST audit hook.
package authsvc

// Permission codes. Constants + DB seed (models.Permission), never
// runtime-registered (AGENTS.md §3).
const (
	PermServersRead   = "servers:read"
	PermServersUpdate = "servers:update"
	PermAgentsRead    = "agents:read"
	PermAgentsManage  = "agents:manage" // certificate revocation + lifecycle actions
	PermTasksRead     = "tasks:read"
	// PermTasksReadAll is the EXPLICIT global task-read grant (final
	// review item 2): task polling authorization checks this code — not
	// users:manage/agents:manage — so global task visibility is a declared
	// permission, never an implicit side effect of an unrelated code.
	PermTasksReadAll = "tasks:read:all"
	PermTasksCreate  = "tasks:create"
	PermTasksCancel  = "tasks:cancel"
	// PermTasksCancelAll is the EXPLICIT global task-cancel grant
	// (closure round P1-1): tasks:read:all must NOT imply the ability to
	// cancel — cancel authorization is its own declared permission.
	// Scoped cancels ride tasks:cancel + the server scope check; only
	// this code cancels across every server without a grant.
	PermTasksCancelAll = "tasks:cancel:all"
	PermEnrollRead     = "enrollments:read"
	PermEnrollManage   = "enrollments:manage"
	PermAuditRead      = "audit:read"
	PermMetricsRead    = "metrics:read"
	PermEventsRead     = "events:read"
	PermUsersRead      = "users:read"
	PermUsersManage    = "users:manage"
	PermRolesRead      = "roles:read"
	PermRolesManage    = "roles:manage"
	PermSettingsRead   = "settings:read"
	PermSettingsManage = "settings:manage"
	PermTerminalExec   = "terminal:exec" // P2: seeded, not in default roles
	// Docker (M2.1): read = info/list/inspect/stats; admin = start/stop/
	// restart. Viewer keeps read-only visibility into containers.
	PermDockerRead  = "docker:read"
	PermDockerAdmin = "docker:admin"
	// Docker privileged gate (M2.2 security review): container create
	// privileged fields AND compose privileged sections (build / privileged /
	// pid:host / network_mode:host / cap_add / devices / sensitive bind
	// sources). Resolved central-side into the op's allow_privileged flag;
	// rootd enforces (validate: warning, write: reject).
	PermDockerPrivileged = "docker:privileged"
	// Compose (M2.2): read gates the whole group (list/status/logs/file/
	// versions/validate); admin narrows to registry + actions (register/
	// up/down/restart/pull/file.write/rollback).
	PermComposeRead  = "compose:read"
	PermComposeAdmin = "compose:admin"
	// Firewall (M2.3): read = status/rules.list; admin = rules.add/
	// rules.remove/apply/reset. Viewer keeps read-only visibility.
	PermFirewallRead  = "firewall:read"
	PermFirewallAdmin = "firewall:admin"
	// Cronjob (M2.3): read = list/logs; admin = create/update/toggle/
	// remove/run. Viewer keeps read-only visibility.
	PermCronRead  = "cronjob:read"
	PermCronAdmin = "cronjob:admin"
	// File manager (M2.3): read = list/stat/read; admin = write/mkdir/
	// remove/move/chmod. Viewer keeps read-only browsing: a root file
	// manager is visible to every operator.
	PermFileRead  = "file:read"
	PermFileAdmin = "file:admin"
	// Process & units (M2.3): read = list/ports/info; admin = kill and
	// unit actions. Viewer gets read (browsing processes is not risky).
	PermProcRead  = "process:read"
	PermProcAdmin = "process:admin"
	// Snapshots (M2.3): read = list/manifest; admin = create/delete.
	PermSnapshotRead  = "snapshot:read"
	PermSnapshotAdmin = "snapshot:admin"
	// Host tools (M2.3): read = overview/disks/network/journal; admin =
	// clean. Viewer gets read — watching the machine is not risky.
	PermSystemRead  = "system:read"
	PermSystemAdmin = "system:admin"
	// Databases (M2.3 batch 2): read = list/databases/users; admin =
	// create/drop/dump.
	PermDbRead  = "database:read"
	PermDbAdmin = "database:admin"
	// Security (M2.3 batch 3): read = sshd.config + fail2ban.status;
	// admin = sshd validate/action + fail2ban ban/unban.
	PermSecRead  = "security:read"
	PermSecAdmin = "security:admin"
	// Sites (M2.3 batch 4): read = nginx status/vhosts; admin = actions.
	// Batch 5 adds the write surface (create/remove) under the same pair.
	PermSiteRead  = "site:read"
	PermSiteAdmin = "site:admin"
)

// BuiltinRole is one built-in role's permission set. The union rule: a user
// with multiple roles gets the union; ServerGrant narrows per-server scope
// (P1: grant presence check only on scoped routes — full scope filtering
// lands with the server-grant chunk).
type BuiltinRole struct {
	Name        string
	Description string
	Perms       []string
}

// BuiltinRoles are the four seeded roles (owner/admin/operator/viewer).
var BuiltinRoles = []BuiltinRole{
	{
		Name: "owner", Description: "Full control including user and role management.",
		Perms: []string{
			PermServersRead, PermServersUpdate, PermAgentsRead, PermAgentsManage,
			PermTasksRead, PermTasksReadAll, PermTasksCreate, PermTasksCancel,
			PermTasksCancelAll,
			PermEnrollRead, PermEnrollManage, PermAuditRead, PermMetricsRead,
			PermEventsRead, PermUsersRead, PermUsersManage,
			PermRolesRead, PermRolesManage, PermSettingsRead, PermSettingsManage,
			PermTerminalExec,
			PermDockerRead, PermDockerAdmin, PermDockerPrivileged,
			PermComposeRead, PermComposeAdmin,
			PermFirewallRead, PermFirewallAdmin,
			PermCronRead, PermCronAdmin,
			PermFileRead, PermFileAdmin,
			PermProcRead, PermProcAdmin,
			PermSnapshotRead, PermSnapshotAdmin,
			PermSystemRead, PermSystemAdmin,
			PermDbRead, PermDbAdmin,
			PermSecRead, PermSecAdmin,
			PermSiteRead, PermSiteAdmin,
		},
	},
	{
		Name: "admin", Description: "Operate everything; manage users and roles.",
		Perms: []string{
			PermServersRead, PermServersUpdate, PermAgentsRead, PermAgentsManage,
			PermTasksRead, PermTasksReadAll, PermTasksCreate, PermTasksCancel,
			PermTasksCancelAll,
			PermEnrollRead, PermEnrollManage, PermAuditRead, PermMetricsRead,
			PermEventsRead, PermUsersRead, PermUsersManage,
			PermRolesRead, PermSettingsRead, PermSettingsManage,
			PermDockerRead, PermDockerAdmin,
			PermFirewallRead, PermFirewallAdmin,
			PermCronRead, PermCronAdmin,
			PermFileRead, PermFileAdmin,
			PermProcRead, PermProcAdmin,
			PermSnapshotRead, PermSnapshotAdmin,
			PermSystemRead, PermSystemAdmin,
			PermDbRead, PermDbAdmin,
			PermSecRead, PermSecAdmin,
			PermSiteRead, PermSiteAdmin,
		},
	},
	{
		Name: "operator", Description: "Run tasks and manage servers day to day.",
		Perms: []string{
			PermServersRead, PermServersUpdate, PermAgentsRead,
			PermTasksRead, PermTasksCreate, PermTasksCancel,
			PermEnrollRead, PermAuditRead, PermMetricsRead, PermEventsRead,
			PermDockerRead, PermDockerAdmin,
			PermComposeRead, PermComposeAdmin,
			PermFirewallRead, PermFirewallAdmin,
			PermCronRead, PermCronAdmin,
			PermFileRead, PermFileAdmin,
			PermProcRead, PermProcAdmin,
			PermSnapshotRead, PermSnapshotAdmin,
			PermSystemRead, PermSystemAdmin,
			PermDbRead, PermDbAdmin,
			PermSecRead, PermSecAdmin,
			PermSiteRead, PermSiteAdmin,
		},
	},
	{
		Name: "viewer", Description: "Read-only visibility.",
		Perms: []string{
			PermServersRead, PermAgentsRead, PermTasksRead,
			PermEnrollRead, PermAuditRead, PermMetricsRead, PermEventsRead,
			PermDockerRead, PermComposeRead, PermFirewallRead, PermCronRead, PermFileRead, PermProcRead, PermSnapshotRead, PermSystemRead, PermDbRead, PermSecRead, PermSiteRead,
		},
	},
}

// RoleByName resolves a builtin role.
func RoleByName(name string) (BuiltinRole, bool) {
	for _, r := range BuiltinRoles {
		if r.Name == name {
			return r, true
		}
	}
	return BuiltinRole{}, false
}

// AllPermissions lists every seeded code (for the DB seed).
func AllPermissions() []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range BuiltinRoles {
		for _, p := range r.Perms {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out
}
