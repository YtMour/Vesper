// API types mirroring the central REST surface (Phase 1 slice).

export interface Server {
  id: string;
  name: string;
  description: string;
  status: "online" | "offline" | "degraded";
  os_pretty: string;
  arch: string;
  kernel: string;
  cpu_cores: number;
  mem_total_mb: number;
  disk_total_gb: number;
  last_seen_at: string | null;
  created_at: string;
  created_by: string;
}

export interface Agent {
  id: string;
  server_id: string;
  agent_version: string;
  hostname: string;
  status: string;
  helper_healthy?: boolean;
  journal_seq_last?: number;
  last_heartbeat_at: string | null;
}

export interface Task {
  id: string;
  op: string;
  status: string;
  scope_server_id: string | null;
  idempotency_key: string;
  correlation_id: string;
  created_by: string;
  error_code?: string;
  error_message?: string;
  result?: unknown;
  created_at: string;
  finished_at: string | null;
}

export interface AuditLog {
  id: string;
  ts: string;
  actor_type: string;
  actor_name: string;
  actor_ip: string;
  source: string;
  action: string;
  server_id: string | null;
  result: string;
  error: string;
  duration_ms: number;
}

export interface Enrollment {
  id: string;
  server_hint: string;
  uses_max: number;
  uses_used: number;
  expires_at: string;
  consumed_at: string | null;
  created_at: string;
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
}