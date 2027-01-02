package db

import (
	"time"

	"gorm.io/datatypes"
)

// ---------------------------------------------------------------------------
// GORM models mirroring DATABASE_DESIGN §2–§7.
// Conventions: string UUIDv7 primary keys (ADR-0014, app-generated);
// datatypes.JSON for jsonb columns; timestamps are time.Time.
// ---------------------------------------------------------------------------

// --- §2 Identity & permissions -------------------------------------------

// User is a web/API user.
type User struct {
	ID            string     `gorm:"primaryKey;type:uuid" json:"id"`
	Name          string     `gorm:"uniqueIndex;size:64" json:"name"`
	DisplayName   string     `gorm:"size:128" json:"display_name"`
	PasswordHash  string     `gorm:"size:256" json:"-"` // argon2id
	TOTPSecretEnc *string    `gorm:"size:512" json:"-"`
	Status        string     `gorm:"size:16;default:active" json:"status"` // active|disabled|locked
	LastLoginAt   *time.Time `json:"last_login_at"`
	LastLoginIP   string     `gorm:"size:64" json:"last_login_ip"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// Role is a named permission bundle (owner/admin/operator/viewer + custom).
type Role struct {
	ID          string `gorm:"primaryKey;type:uuid" json:"id"`
	Name        string `gorm:"uniqueIndex;size:64" json:"name"`
	Builtin     bool   `gorm:"default:false" json:"builtin"`
	Description string `gorm:"size:256" json:"description"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Permission is a permission code (servers:update, terminal:exec, ...).
// Codes are constants + DB seed, not runtime-registered.
type Permission struct {
	ID          string `gorm:"primaryKey;type:uuid" json:"id"`
	Code        string `gorm:"uniqueIndex;size:64" json:"code"`
	Module      string `gorm:"size:32" json:"module"`
	Description string `gorm:"size:256" json:"description"`
}

// UserRole links users to roles (multi-role union).
type UserRole struct {
	UserID string `gorm:"primaryKey;type:uuid" json:"user_id"`
	RoleID string `gorm:"primaryKey;type:uuid" json:"role_id"`
}

// RolePermission links roles to permission codes.
type RolePermission struct {
	RoleID       string `gorm:"primaryKey;type:uuid" json:"role_id"`
	PermissionID string `gorm:"primaryKey;type:uuid" json:"permission_id"`
}

// ServerGrant is a server-scoped role grant (server_id NULL = all servers).
type ServerGrant struct {
	ID        string     `gorm:"primaryKey;type:uuid" json:"id"`
	UserID    *string    `gorm:"type:uuid;index" json:"user_id"`
	RoleID    *string    `gorm:"type:uuid;index" json:"role_id"`
	ServerID  *string    `gorm:"type:uuid;index" json:"server_id"`
	Role      string     `gorm:"size:16" json:"role"` // admin|operator|viewer
	GrantedBy string     `gorm:"size:64" json:"granted_by"`
	ExpiresAt *time.Time `json:"expires_at"`
	CreatedAt time.Time
}

// Session is a server-side web session. Cookie value = SHA-256 of the
// random 32B id; the row stores the hash (hash-at-rest sessions).
type Session struct {
	ID         string    `gorm:"primaryKey;size:64" json:"id"` // sha256 hex of cookie value
	UserID     string    `gorm:"type:uuid;index" json:"user_id"`
	CSRFToken  string    `gorm:"size:64" json:"csrf_token"`
	Remembered bool      `gorm:"default:false" json:"remembered"`
	IP         string    `gorm:"size:64" json:"ip"`
	UserAgent  string    `gorm:"size:256" json:"user_agent"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `gorm:"index" json:"expires_at"`
	CreatedAt  time.Time `json:"created_at"`
}

// APIKey is a signed HMAC API key (secret stored AES-GCM envelope-encrypted,
// AAD bound to key_id).
type APIKey struct {
	ID           string         `gorm:"primaryKey;type:uuid" json:"id"`
	UserID       string         `gorm:"type:uuid;index" json:"user_id"`
	Name         string         `gorm:"size:128" json:"name"`
	KeyID        string         `gorm:"uniqueIndex;size:32" json:"key_id"` // public identifier
	SecretEnc    []byte         `json:"-"`
	Scopes       datatypes.JSON `json:"scopes"`
	IPLAllowlist datatypes.JSON `json:"ip_allowlist"`
	ExpiresAt    *time.Time     `json:"expires_at"`
	LastUsedAt   *time.Time     `json:"last_used_at"`
	RevokedAt    *time.Time     `json:"revoked_at"`
	CreatedAt    time.Time      `json:"created_at"`
}

// --- §3 Assets: servers & agents -----------------------------------------

// ServerGroup is a tree of server groups (alert routing / canary scope).
type ServerGroup struct {
	ID          string  `gorm:"primaryKey;type:uuid" json:"id"`
	Name        string  `gorm:"size:128" json:"name"`
	ParentID    *string `gorm:"type:uuid;index" json:"parent_id"`
	Description string  `gorm:"size:256" json:"description"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Server is the logical host. Agents are instance history;
// CurrentAgentID points at the live instance.
type Server struct {
	ID             string         `gorm:"primaryKey;type:uuid" json:"id"`
	Name           string         `gorm:"uniqueIndex;size:128" json:"name"`
	Description    string         `gorm:"size:512" json:"description"`
	GroupID        *string        `gorm:"type:uuid;index" json:"group_id"`
	Tags           datatypes.JSON `json:"tags"`
	OSPretty       string         `gorm:"size:128" json:"os_pretty"`
	Arch           string         `gorm:"size:16" json:"arch"`
	Kernel         string         `gorm:"size:64" json:"kernel"`
	CPUCores       int            `json:"cpu_cores"`
	MemTotalMB     int64          `json:"mem_total_mb"`
	DiskTotalGB    int64          `json:"disk_total_gb"`
	Status         string         `gorm:"size:16;default:offline;index" json:"status"` // online|offline|degraded
	LastSeenAt     *time.Time     `json:"last_seen_at"`
	Timezone       string         `gorm:"size:64" json:"timezone"`
	Labels         datatypes.JSON `json:"labels"`
	CurrentAgentID *string        `gorm:"type:uuid" json:"current_agent_id"`
	CreatedBy      string         `gorm:"size:64" json:"created_by"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

// Enrollment is a one-shot enrollment token record.
type Enrollment struct {
	ID                string         `gorm:"primaryKey;type:uuid" json:"id"`
	TokenHash         string         `gorm:"size:64;uniqueIndex" json:"-"` // sha256 of token
	ServerHint        string         `gorm:"size:128" json:"server_hint"`
	Scope             datatypes.JSON `json:"scope"`
	CreatedBy         string         `gorm:"size:64" json:"created_by"`
	ExpiresAt         time.Time      `gorm:"index" json:"expires_at"`
	ConsumedAt        *time.Time     `json:"consumed_at"`
	ConsumedByAgentID *string        `gorm:"type:uuid" json:"consumed_by_agent_id"`
	MaxUses           int            `gorm:"default:1" json:"max_uses"`
	Uses              int            `gorm:"default:0" json:"uses"`
}

// AgentCertificate is a per-agent certificate in its lifecycle.
type AgentCertificate struct {
	ID                string     `gorm:"primaryKey;type:uuid" json:"id"`
	AgentID           string     `gorm:"type:uuid;index" json:"agent_id"`
	Serial            string     `gorm:"size:64" json:"serial"`
	Subject           string     `gorm:"size:256" json:"subject"`
	SANURI            string     `gorm:"size:128;index" json:"san_uri"` // vesper://agent/<id>
	NotBefore         time.Time  `json:"not_before"`
	NotAfter          time.Time  `gorm:"index" json:"not_after"`
	FingerprintSHA256 string     `gorm:"size:64;uniqueIndex" json:"fingerprint_sha256"`
	Status            string     `gorm:"size:16;index" json:"status"` // issued|rotated|superseded|revoked|expired
	RevokedAt         *time.Time `json:"revoked_at"`
	RevokeReason      string     `gorm:"size:128" json:"revoke_reason"`
	// SupersededAt anchors the 24h grace for the superseded sweep (M2.1.2
	// task F4). Additive column; automigrate adds it in place.
	SupersededAt *time.Time `json:"superseded_at"`
	IssuedBy     string     `gorm:"size:128" json:"issued_by"`
	ParentCertID *string    `gorm:"type:uuid" json:"parent_cert_id"`
}

// Agent is an agent instance (a server may re-enroll many times).
type Agent struct {
	ID              string         `gorm:"primaryKey;type:uuid" json:"id"`
	ServerID        string         `gorm:"type:uuid;index" json:"server_id"`
	AgentVersion    string         `gorm:"size:32" json:"agent_version"`
	Capabilities    datatypes.JSON `json:"capabilities"`
	ProtocolVersion int            `gorm:"default:1" json:"protocol_version"`
	Status          string         `gorm:"size:16;index;default:disconnected" json:"status"` // connected|disconnected|enrolling|revoked
	StartedAt       *time.Time     `json:"started_at"`
	LastHeartbeatAt *time.Time     `gorm:"index" json:"last_heartbeat_at"`
	JournalSeqLast  int64          `gorm:"default:0" json:"journal_seq_last"` // reconcile anchor
	EnrollmentID    *string        `gorm:"type:uuid" json:"enrollment_id"`
	CurrentCertID   *string        `gorm:"type:uuid" json:"current_cert_id"`
}

// --- §4 Credentials -------------------------------------------------------

// Credential stores envelope-encrypted secrets (master key encrypts the data
// key, data key encrypts the secret).
type Credential struct {
	ID        string         `gorm:"primaryKey;type:uuid" json:"id"`
	Name      string         `gorm:"size:128" json:"name"`
	Type      string         `gorm:"size:32;index" json:"type"` // ssh_key|password|api_token|db_password|registry|webhook_secret|s3
	Scope     datatypes.JSON `json:"scope"`                     // {server_id?, project?, global}
	SecretEnc []byte         `json:"-"`
	Meta      datatypes.JSON `json:"meta"`
	RotatedAt *time.Time     `json:"rotated_at"`
	CreatedBy string         `gorm:"size:64" json:"created_by"`
	CreatedAt time.Time      `json:"created_at"`
}

// --- §5 Tasks --------------------------------------------------------------

// Task is a dispatched operation instance.
type Task struct {
	ID             string         `gorm:"primaryKey;type:uuid" json:"id"`
	ParentID       *string        `gorm:"type:uuid;index" json:"parent_id"`
	Type           string         `gorm:"size:64;index" json:"type"` // task family
	Op             string         `gorm:"size:64;index" json:"op"`
	ScopeServerID  *string        `gorm:"type:uuid;index" json:"scope_server_id"`
	IdempotencyKey string         `gorm:"uniqueIndex;size:128" json:"idempotency_key"`
	Params         datatypes.JSON `json:"params"` // redacted storage copy
	Status         string         `gorm:"size:16;index;default:pending" json:"status"`
	Deadline       *time.Time     `gorm:"index" json:"deadline"`
	Timeout        int            `json:"timeout"` // seconds
	Priority       int            `gorm:"default:0" json:"priority"`
	CreatedBy      string         `gorm:"size:64" json:"created_by"` // user:id|api_key|cron|system
	ScheduleID     *string        `gorm:"type:uuid" json:"schedule_id"`
	DispatchedAt   *time.Time     `json:"dispatched_at"`
	StartedAt      *time.Time     `json:"started_at"`
	FinishedAt     *time.Time     `json:"finished_at"`
	ErrorCode      string         `gorm:"size:64" json:"error_code"`
	ErrorMessage   string         `gorm:"size:1024" json:"error_message"`
	Result         datatypes.JSON `json:"result"`
	CorrelationID  string         `gorm:"size:64;index" json:"correlation_id"`
	Risk           string         `gorm:"size:16" json:"risk"` // read|write|destructive
	RunAs          string         `gorm:"size:16;default:agent" json:"run_as"`
	CreatedAt      time.Time      `gorm:"index" json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

// TaskLog is a task output line (monthly partition target).
type TaskLog struct {
	ID     int64     `gorm:"primaryKey;autoIncrement" json:"id"`
	TaskID string    `gorm:"type:uuid;index" json:"task_id"`
	Seq    int       `json:"seq"`
	TS     time.Time `json:"ts"`
	Level  string    `gorm:"size:8" json:"level"`
	Stream string    `gorm:"size:8;default:stdout" json:"stream"` // stdout|stderr|audit
	Line   string    `json:"line"`
}

// Schedule is a cron-driven task generator.
type Schedule struct {
	ID            string         `gorm:"primaryKey;type:uuid" json:"id"`
	Name          string         `gorm:"size:128" json:"name"`
	CronExpr      string         `gorm:"size:64" json:"cron_expr"`
	TZ            string         `gorm:"size:64" json:"tz"`
	Op            string         `gorm:"size:64" json:"op"`
	ScopeServerID *string        `gorm:"type:uuid" json:"scope_server_id"`
	Params        datatypes.JSON `json:"params"`
	Enabled       bool           `gorm:"default:true" json:"enabled"`
	Concurrency   int            `json:"concurrency"`
	NextRunAt     *time.Time     `gorm:"index" json:"next_run_at"`
	LastRunAt     *time.Time     `json:"last_run_at"`
	LastTaskID    *string        `gorm:"type:uuid" json:"last_task_id"`
	CreatedBy     string         `gorm:"size:64" json:"created_by"`
}

// TerminalLease is a single-use terminal lease (atomic consumption).
type TerminalLease struct {
	ID                  string     `gorm:"primaryKey;type:uuid" json:"id"`
	ServerID            string     `gorm:"type:uuid;index" json:"server_id"`
	UserID              string     `gorm:"type:uuid" json:"user_id"`
	TokenHash           string     `gorm:"size:64;uniqueIndex" json:"-"`
	TTL                 int        `gorm:"default:60" json:"ttl"` // seconds
	ExpiresAt           time.Time  `gorm:"index" json:"expires_at"`
	ConsumedAt          *time.Time `json:"consumed_at"`
	ConsumedBySessionID *string    `gorm:"type:uuid" json:"consumed_by_session_id"`
	CorrelationID       string     `gorm:"size:64;index" json:"correlation_id"`
	CreatedAt           time.Time  `json:"created_at"`
}

// TerminalSession is an independent terminal session (not a task).
type TerminalSession struct {
	ID             string    `gorm:"primaryKey;type:uuid" json:"id"`
	ServerID       string    `gorm:"type:uuid;index" json:"server_id"`
	UserID         string    `gorm:"type:uuid" json:"user_id"`
	LeaseID        string    `gorm:"type:uuid" json:"lease_id"`
	Status         string    `gorm:"size:16;index" json:"status"` // pending|active|closing|closed|denied
	RunAs          string    `gorm:"size:64;default:root" json:"run_as"`
	OpenedAt       time.Time `json:"opened_at"`
	LastActivityAt time.Time `gorm:"index" json:"last_activity_at"`
	ExpiresAt      time.Time `gorm:"index" json:"expires_at"`
	CloseReason    string    `gorm:"size:24" json:"close_reason"`
	DenyReason     string    `gorm:"size:24" json:"deny_reason"`
	ClosedBy       *string   `gorm:"size:64" json:"closed_by"`
	BytesUp        int64     `json:"bytes_up"`
	BytesDown      int64     `json:"bytes_down"`
	Cols           int       `json:"cols"`
	Rows           int       `json:"rows"`
	CaptureEnabled bool      `json:"capture_enabled"`
	CorrelationID  string    `gorm:"size:64;index" json:"correlation_id"`
}

// --- §6 Metrics (P1: raw only) ---------------------------------------------

// MetricSample is one metric point. Partitioned by ts daily; dedup via
// unique index (server_id, metric, labels_hash, ts) + ON CONFLICT DO NOTHING.
type MetricSample struct {
	ServerID   string         `gorm:"primaryKey;type:uuid;index:idx_samples_server_metric_ts,priority:1" json:"server_id"`
	Metric     string         `gorm:"primaryKey;size:128;index:idx_samples_server_metric_ts,priority:2" json:"metric"`
	LabelsHash string         `gorm:"primaryKey;size:64" json:"labels_hash"`
	TS         int64          `gorm:"primaryKey;index:idx_samples_server_metric_ts,priority:3" json:"ts"` // unix ms
	Value      float64        `json:"value"`
	Labels     datatypes.JSON `json:"labels"`
}

// TableName overrides the pluralized default.
func (MetricSample) TableName() string { return "metric_samples" }

// --- §7 Audit & settings ----------------------------------------------------

// AuditLog is the audit trail (monthly partition target).
type AuditLog struct {
	ID             string         `gorm:"primaryKey;type:uuid" json:"id"`
	TS             time.Time      `gorm:"index" json:"ts"`
	ActorType      string         `gorm:"size:16;index" json:"actor_type"` // user|api_key|agent|system
	ActorID        string         `gorm:"size:64" json:"actor_id"`
	ActorName      string         `gorm:"size:128" json:"actor_name"`
	ActorIP        string         `gorm:"size:64" json:"actor_ip"`
	Source         string         `gorm:"size:16;index" json:"source"` // web|api|cron|agent|agent_rootd
	ServerID       *string        `gorm:"type:uuid;index" json:"server_id"`
	Action         string         `gorm:"size:128;index" json:"action"`
	Target         datatypes.JSON `json:"target"`
	ParamsRedacted datatypes.JSON `json:"params_redacted"`
	Result         string         `gorm:"size:16" json:"result"` // success|denied|error
	Error          string         `gorm:"size:1024" json:"error"`
	DurationMS     int64          `json:"duration_ms"`
	CorrelationID  string         `gorm:"size:64;index" json:"correlation_id"`
	SourceEventID  *string        `gorm:"size:64" json:"source_event_id"` // agent_rootd dedup key
}

// TableName overrides the pluralized default.
func (AuditLog) TableName() string { return "audit_logs" }

// Setting is system-level key-value config.
type Setting struct {
	Key       string         `gorm:"primaryKey;size:64" json:"key"`
	Value     datatypes.JSON `json:"value"`
	About     string         `gorm:"size:256" json:"about"`
	UpdatedAt time.Time      `json:"updated_at"`
	UpdatedBy string         `gorm:"size:64" json:"updated_by"`
}

// ComposeProject is the compose registry row (M2.2, PHASE2_DOCKER_DESIGN
// A.9/B.3): one纳管 project per server. Containers/images stay daemon-side
// (Docker Engine is the only source of truth); this table is the registry
// half of the merged project list — working_dir is the rootd jail root and
// file_name the compose file inside it.
type ComposeProject struct {
	ID             string     `gorm:"primaryKey;type:uuid" json:"id"`
	ServerID       string     `gorm:"type:uuid;uniqueIndex:ux_compose_projects_server_name" json:"server_id"`
	Name           string     `gorm:"size:63;uniqueIndex:ux_compose_projects_server_name" json:"name"`
	WorkingDir     string     `gorm:"size:512" json:"working_dir"`
	FileName       string     `gorm:"size:256;default:docker-compose.yml" json:"file_name"`
	Status         string     `gorm:"size:16;default:registered" json:"status"` // registered|up|down|unknown
	LastVersion    int        `gorm:"default:0" json:"last_version"`
	LastDeployedAt *time.Time `json:"last_deployed_at"`
	LastDeployedBy string     `gorm:"size:64" json:"last_deployed_by"`
	CreatedBy      string     `gorm:"size:64" json:"created_by"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// ComposeFileVersion is one deployment's file content (rollback anchor,
// B.7): monotonic per project, rollback is itself a version (note
// "rollback: vN"). Full YAML lives HERE — the rootd audit trail carries
// only content_sha256 + size + path (B.6 separation: audit layer vs
// content layer).
type ComposeFileVersion struct {
	ID            string    `gorm:"primaryKey;type:uuid" json:"id"`
	ProjectID     string    `gorm:"type:uuid;uniqueIndex:ux_compose_file_versions_project_version;index" json:"project_id"`
	Version       int       `gorm:"uniqueIndex:ux_compose_file_versions_project_version" json:"version"`
	Content       string    `gorm:"type:text" json:"-"` // full YAML; explicit GET only
	ContentSHA256 string    `gorm:"size:64" json:"content_sha256"`
	Bytes         int64     `json:"bytes"`
	Note          string    `gorm:"size:256" json:"note"` // "deploy" / "rollback: v3"
	CreatedBy     string    `gorm:"size:64" json:"created_by"`
	CreatedAt     time.Time `json:"created_at"`
}

// SqlQueryHistory is one SQL console execution (M2.7). Capped per user
// by the service (list newest N); the table itself just accumulates.
type SqlQueryHistory struct {
	ID        string    `gorm:"primaryKey;type:uuid" json:"id"`
	UserID    string    `gorm:"type:uuid;index" json:"user_id"`
	ServerID  string    `gorm:"type:uuid;index" json:"server_id"`
	Engine    string    `gorm:"size:16" json:"engine"`
	Database  string    `gorm:"size:128" json:"database"`
	SQL       string    `gorm:"type:text" json:"sql"`
	Ok        bool      `json:"ok"`
	ErrorMsg  string    `gorm:"size:512" json:"error_msg"`
	CreatedAt time.Time `json:"created_at"`
}

// FileShare is a public file-share link (M2.16, 1Panel file share).
// Metadata lives central-side (queryable); the agent only verifies the
// file exists and serves its content via the normal read op. Token is
// the public id — 32 hex chars, no enumeration value beyond that.
type FileShare struct {
	Token     string    `gorm:"primaryKey;size:64" json:"token"`
	ServerID  string    `gorm:"type:uuid;index" json:"server_id"`
	Path      string    `gorm:"size:1024" json:"path"`
	Size      int64     `json:"size"`
	Downloads int64     `json:"downloads"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedBy string    `gorm:"size:64" json:"created_by"`
}

// Notification is a bell notification (M2.16). UserID nil = broadcast to
// everyone; the engine writes one when a task settles failed/cancelled or
// its deadline sweeps — the task list already shows everything, the bell
// only carries the things that need a look.
type Notification struct {
	ID      string     `gorm:"primaryKey;type:uuid" json:"id"`
	UserID  *string    `gorm:"type:uuid;index" json:"user_id"`
	Kind    string     `gorm:"size:64" json:"kind"`
	Title   string     `gorm:"size:256" json:"title"`
	Body    string     `gorm:"size:1024" json:"body"`
	TaskID  string     `gorm:"size:64;index" json:"task_id"`
	ReadAt  *time.Time `json:"read_at"`
	TS      time.Time  `json:"ts"`
}
