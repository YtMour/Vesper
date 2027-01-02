// API types mirroring the central REST surface (frontend productization).
// Every interface matches a db model or a docker op DTO 1:1 — no invented
// fields. If the backend does not return it, the UI must show an
// unavailable state instead.

export interface Server {
  id: string;
  name: string;
  description: string;
  group_id: string | null;
  tags: unknown;
  os_pretty: string;
  arch: string;
  kernel: string;
  cpu_cores: number;
  mem_total_mb: number;
  disk_total_gb: number;
  status: "online" | "offline" | "degraded";
  last_seen_at: string | null;
  timezone: string;
  current_agent_id: string | null;
  created_by: string;
  created_at: string;
  updated_at: string;
}

export interface Agent {
  id: string;
  server_id: string;
  agent_version: string;
  capabilities: unknown;
  protocol_version: number;
  status: "connected" | "disconnected" | "enrolling" | "revoked";
  started_at: string | null;
  last_heartbeat_at: string | null;
  journal_seq_last: number;
  enrollment_id: string | null;
  current_cert_id: string | null;
}

export interface Task {
  id: string;
  parent_id: string | null;
  type: string;
  op: string;
  scope_server_id: string | null;
  idempotency_key: string;
  params: unknown;
  status: string;
  deadline: string | null;
  timeout: number;
  priority: number;
  created_by: string;
  schedule_id: string | null;
  dispatched_at: string | null;
  started_at: string | null;
  finished_at: string | null;
  error_code: string;
  error_message: string;
  result: unknown;
  correlation_id: string;
  risk: string;
  run_as: string;
  created_at: string;
  updated_at: string;
}

export interface AuditLog {
  id: string;
  ts: string;
  actor_type: string;
  actor_id: string;
  actor_name: string;
  actor_ip: string;
  source: string;
  server_id: string | null;
  action: string;
  target: unknown;
  params_redacted: unknown;
  result: string;
  error: string;
  duration_ms: number;
  correlation_id: string;
  source_event_id: string | null;
}

export interface Enrollment {
  id: string;
  server_hint: string;
  uses_max: number;
  uses_used: number;
  expires_at: string;
  consumed_at: string | null;
  created_at: string;
  token?: string;
}

export interface MetricSample {
  metric: string;
  labels: string;
  ts: number;
  value: number;
}

export interface Me {
  id: string;
  name: string;
  display_name: string;
  csrf_token: string;
  permissions: string[];
  totp_enabled?: boolean;
}

// ---- Docker (M2.1 op DTOs) -------------------------------------------------

/** docker.info result — every counter is a string by daemon convention. */
export interface DockerInfo {
  containersRunning: string;
  containersTotal: string;
  daemonUp: boolean;
  driver: string;
  images: string;
  version: string;
}

export interface DockerPort {
  IP?: string;
  PrivatePort?: number;
  PublicPort?: number;
  Type?: string;
}

/** docker.container.list item (summary, not inspect). */
export interface DockerContainer {
  containerId: string;
  created: number;
  image: string;
  names: string[];
  ports: DockerPort[] | null;
  state: string;
  status: string;
}

export interface DockerInspectMount {
  type: string;
  name?: string;
  source?: string;
  destination: string;
  mode?: string;
}

export interface DockerInspectNetwork {
  name: string;
  networkId?: string;
  ipAddress?: string;
}

/** docker.container.inspect DTO — protojson camelCase, rootd-projected
 *  whitelist. State is a plain state string ("running"/"exited"/…);
 *  timestamps and exitCode are proto int64 → JSON strings. Config.Env /
 *  Labels never travel past rootd; the REST layer re-projects the same
 *  whitelist, so the UI must not ask for raw inspect JSON. */
export interface DockerInspect {
  id: string;
  name: string;
  image: string;
  imageId?: string;
  state: string;
  status: string;
  startedAt?: string;
  finishedAt?: string;
  exitCode?: string;
  restartPolicy?: string;
  workingDir?: string;
  created: string;
  platform?: string;
  ports?: string[];
  mounts?: DockerInspectMount[];
  networks?: DockerInspectNetwork[];
}

/** docker.container.stats result (one-shot sample). */
export interface DockerStats {
  target: string;
  /** protojson omits zero values — an exited container's sample has
   *  nothing but target. Every field below is optional for that reason. */
  cpuPct?: number;
  memLimitBytes?: string;
  memPct?: number;
  memUsageBytes?: string;
  pids?: string;
}

/** start/stop/restart result. */
export interface DockerActionResult {
  state: string;
  target: string;
  already?: boolean;
}

// ---- Docker M2.1.5 (images / networks / volumes / logs) ---------------------
// protojson: int64 走 string，字段 camelCase。

export interface DockerImage {
  id: string;
  tags: string[] | null;
  created: string; // unix seconds, string
  size: string;    // bytes, string
  containers: string;
}

export interface DockerImageInspect {
  id: string;
  tags: string[] | null;
  repoDigests: string[] | null;
  created: string;
  size: string;
  architecture: string;
  os: string;
  dockerVersion: string;
  parent: string;
}

export interface DockerNetwork {
  id: string;
  name: string;
  driver: string;
  scope: string;
  internal?: boolean;
  enableIpv6?: boolean;
  created: string; // RFC3339
}

export interface DockerNetworkSubnet {
  subnet?: string;
  ipRange?: string;
  gateway?: string;
}

export interface DockerNetworkInspect extends DockerNetwork {
  subnets: DockerNetworkSubnet[] | null;
}

export interface DockerVolume {
  name: string;
  driver: string;
  mountpoint: string;
  createdAt: string;
}

export interface DockerContainerLogs {
  target: string;
  logs: string;
  truncated?: boolean;
  bytes: string;
}

// ---- sys.info (task-engine read op) ------------------------------------------

/** sys.info result — int64 走 string. */
export interface SysInfo {
  hostname: string;
  osInfo: string;
  platform: string;
  agentVersion: string;
  uptimeSeconds: string;
  bootTime: string;
  kernelVersion: string;
  memTotalBytes: string;
  cpuCount: string;
}

/** Envelope shared by every docker REST route (runDockerOp). */
export interface DockerOpResponse<T> {
  task_id: string;
  status: "succeeded" | "failed" | "expired" | "cancelled" | "pending" | "dispatched" | "running";
  result?: T;
  error?: string;
  error_code?: string;
  accepted?: boolean;
  poll?: string;
}

// ---- SSE --------------------------------------------------------------------

export interface BusEvent {
  type: string;
  topic: "servers" | "tasks" | "audit";
  server_id?: string;
  payload: unknown;
  seq: number;
}
// ---- Compose (M2.2 op DTOs) ------------------------------------------------
// Task results ride protojson → camelCase keys; the REST layer (registry,
// file, versions) is hand-written gin.H → snake_case. Both shapes noted.

export interface ComposeProjectItem {
  name: string;
  managed: boolean;
  working_dir?: string;
  file_name?: string;
  containers_total: number;
  containers_running: number;
  status?: string;
  last_version?: number;
  last_deployed_at?: string | null;
}

export interface ComposeProjectListResponse {
  items: ComposeProjectItem[];
  discovery: "ok" | "error";
  discovery_error?: string;
  task_id?: string;
}

/** compose.project.status result row (protojson camelCase). */
export interface ComposeServiceStatus {
  service: string;
  containerId?: string;
  name?: string;
  image?: string;
  state?: string;
  status?: string;
  ports?: string;
}

/** up/down/restart/pull result (protojson camelCase). */
export interface ComposeActionResult {
  project?: string;
  action?: string;
  /** protojson int64 rides as a string. */
  exitCode?: number | string;
  output?: string;
  truncated?: boolean;
}

/** compose.project.logs result. */
export interface ComposeLogsResult {
  project?: string;
  logs?: string;
  truncated?: boolean;
  bytes?: number;
}

/** GET/PUT file envelope (REST snake_case). */
export interface ComposeFile {
  project: string;
  working_dir?: string;
  file_name?: string;
  version: number;
  content: string;
  content_sha256?: string | null;
  bytes?: number;
  note?: string;
  created_by?: string;
  created_at?: string;
}

/** Version history row (metadata only). */
export interface ComposeVersion {
  version: number;
  note: string;
  bytes: number;
  content_sha256: string;
  created_by: string;
  created_at: string;
}

export interface ComposeValidateIssue {
  severity: "error" | "warning";
  path?: string;
  line?: number;
  message: string;
}

/** PUT file response (deploy chain; up branch optional). */
export interface ComposeWriteResponse {
  task_id?: string;
  version?: number;
  content_sha256?: string;
  bytes?: number;
  note?: string;
  up?: { task_id?: string; status?: string; result?: ComposeActionResult; poll?: string };
  status?: string;
  error?: string;
  error_code?: string;
}

// ---- firewall (M2.3) -------------------------------------------------------

/** 防火墙规则（rootd 状态文件里的行）。 */
export interface FirewallRule {
  id: string; // protojson int64 → string
  action: "allow" | "deny";
  proto: string; // tcp | udp | both
  port: string; // "" = all
  source: string; // "" = any | ip | cidr
  comment: string;
}

export interface FirewallStatus {
  tableExists: boolean;
  pendingChanges: boolean;
  ruleCount: number;
  sshPorts: number[];
  panelPorts: number[];
  ufwActive: boolean;
  firewalldActive: boolean;
  nextId: string;
}

export interface FirewallRulesResult {
  rules: FirewallRule[];
  pendingChanges: boolean;
}

// ---- cronjob (M2.3) ---------------------------------------------------------

/** 计划任务（rootd 状态文件里的行）。 */
export interface Cronjob {
  id: string; // protojson int64 → string
  name: string;
  spec: string;
  command: string;
  enabled: boolean;
  createdAt: string;
}

export interface CronjobListResult {
  jobs: Cronjob[];
  fileSynced: boolean;
  nextId: string;
}

export interface CronjobRunResult {
  id: string;
  exitCode: number;
  output: string;
  truncated: boolean;
  durationMs: string;
}

export interface CronjobLogsResult {
  id: string;
  lines: string[];
  truncated: boolean;
  sizeBytes: string;
  modifiedAt: string;
}

// ---- file manager (M2.3) ----------------------------------------------------

export interface FileEntry {
  name: string;
  isDir: boolean;
  isLink: boolean;
  size: string; // protojson int64
  mode: number;
  modTime: string;
}

export interface FileListResult {
  path: string;
  parent: string;
  entries: FileEntry[];
  truncated: boolean;
}

export interface FileReadResult {
  path: string;
  content: string;
  size: string;
  truncated: boolean;
  modTime: string;
}

// ---- process & unit manager (M2.3) ------------------------------------------

export interface ProcessItem {
  pid: string; // protojson int64
  name: string;
  user: string;
  cpuPercent: number;
  memRss: string; // protojson int64
  cmd: string;
  started: string;
}

export interface PortItem {
  proto: string;
  port: number;
  address: string;
  pid: string;
  process: string;
}

export interface UnitItem {
  name: string;
  load: string;
  active: string;
  sub: string;
  description: string;
  state: string;
}

// ---- snapshots (M2.3) ---------------------------------------------------------

export interface SnapshotItem {
  stamp: string;
  name: string;
  created: string;
  size: string; // protojson int64
  files: string; // protojson int64
  hasManifest: boolean;
  macValid: boolean;
}

// ---- sysinfo / host tools (M2.3) ------------------------------------------------

export interface SysinfoOverview {
  hostname: string;
  osId: string;
  osName: string;
  osVersion: string;
  kernel: string;
  arch: string;
  uptimeSeconds: string; // protojson int64
  bootTime: string;
  cpuModel: string;
  cpuCores: string; // protojson int64
  load1: number;
  load5: number;
  load15: number;
  memTotal: string;
  memAvailable: string;
  memUsed: string;
  swapTotal: string;
  swapUsed: string;
  diskTotal: string;
  diskUsed: string;
  diskFree: string;
}

export interface DiskItem {
  filesystem: string;
  size: string;
  used: string;
  avail: string;
  usePercent: string;
  mount: string;
  type: string;
}

export interface NetInterface {
  name: string;
  state: string;
  mtu: string;
  mac: string;
  addrs4: string[];
  addrs6: string[];
}

export interface SysinfoNetwork {
  interfaces: NetInterface[];
  defaultDev: string;
  defaultVia: string;
  nameservers: string[];
}

export interface SysinfoJournal {
  content: string;
  lines: string; // protojson int64
}

export interface CleanResult {
  target: string;
  output: string;
  ok: boolean;
}

// ---- databases (M2.3 batch 2) ------------------------------------------------

export interface DbEngineInstance {
  engine: string;
  installed: boolean;
  running: boolean;
  version: string;
  port: string; // protojson int64
}

export interface DbDatabaseInfo {
  name: string;
  size: string; // bytes (redis: key count)
}

export interface DbUserInfo {
  name: string;
  host: string;
}

export interface DbDumpResult {
  engine: string;
  name: string;
  file: string;
  size: string;
}

// ---- security (M2.3 batch 3) ------------------------------------------------

export interface SshdDirective {
  key: string;
  value: string;
  file: string;
}

export interface SshdConfig {
  directives: SshdDirective[];
  effective: Record<string, string>;
  configPath: string;
}

export interface SshdValidateResult {
  ok: boolean;
  output: string;
}

export interface F2BJail {
  name: string;
  currentlyFailed: string;
  totalFailed: string;
  currentlyBanned: string;
  totalBanned: string;
  bannedIps: string[];
}

export interface Fail2banStatus {
  installed: boolean;
  running: boolean;
  version: string;
  jails: F2BJail[];
}

// ---- nginx / sites (M2.3 batch 4) ----------------------------------------------

export interface NginxStatus {
  installed: boolean;
  running: boolean;
  version: string;
  configPath: string;
  unit: string;
}

export interface NginxVhost {
  listen: string;
  serverName: string;
  root: string;
  ssl: boolean;
  file: string;
}

export interface SiteCreateResult {
  domain: string;
  file: string;
  root: string;
  listen: string;
}

export interface SiteReadResult {
  domain: string;
  file: string;
  content: string;
}

// ---- network (M2.3 batch 9) ---------------------------------------------------

export interface NetIfaceSummary {
  name: string;
  section: string;
  matchMac: string;
  addresses: string[];
  nameservers: string[];
  gateway4: string;
  gateway6: string;
  dhcp4: boolean;
  dhcp6: boolean;
  mtu: string;
  routes: string[];
}

export interface NetReadResult {
  files: { path: string; content: string }[];
  interfaces: NetIfaceSummary[];
}

export interface CertInfo {
  domain: string;
  sans: string[];
  certPath: string;
  keyPath: string;
  expiry: string;
  status: string;
}

export interface CertListResult {
  certs: CertInfo[];
  installed: boolean;
}

// ---- host (M2.6 batch 2) -------------------------------------------------------

export interface HostInfo {
  hostname: string;
  machineId: string;
  bootId: string;
  virtualization: string;
  timezone: string;
  clockSync: boolean;
  uptimeSeconds: string;
}

export interface AptSourceFile {
  name: string;
  content: string;
}

export interface AptSources {
  files: AptSourceFile[];
  sourcesList: string;
}

export interface DbHistoryItem {
  id: string;
  engine: string;
  database: string;
  sql: string;
  ok: boolean;
  errorMsg: string;
  createdAt: string;
}
