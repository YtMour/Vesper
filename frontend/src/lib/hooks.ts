// TanStack Query hooks — the single data layer. Pages never fetch
// directly (AGENTS.md §3 / productization §6). Docker ops go through
// runDockerRequest which handles the 200/202 contract of runDockerOp:
//   200 {status:"succeeded", result}  → result
//   200 {status:"failed"|…, error}    → throw (typed business error)
//   202 {accepted, poll}              → poll GET /tasks/:id until settled

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { uuidv4 } from "./uuid";
import { useEffect, useRef } from "react";
import { api, ApiError } from "./api";
import { useUi } from "../stores/ui";
import type {
  Agent,
  AuditLog,
  BusEvent,
  ComposeActionResult,
  ComposeFile,
  ComposeLogsResult,
  ComposeProjectItem,
  ComposeProjectListResponse,
  ComposeServiceStatus,
  ComposeValidateIssue,
  ComposeVersion,
  ComposeWriteResponse,
  DockerActionResult,
  DockerContainer,
  DockerContainerLogs,
  DockerImage,
  DockerImageInspect,
  DockerInfo,
  DockerInspect,
  DockerNetwork,
  DockerNetworkInspect,
  DockerOpResponse,
  CronjobListResult,
  CronjobLogsResult,
  CronjobRunResult,
  FileListResult,
  FileReadResult,
  PortItem,
  ProcessItem,
  SnapshotItem,
  SysinfoOverview,
  DiskItem,
  SysinfoNetwork,
  SysinfoJournal,
  CleanResult,
  DbEngineInstance,
  DbDatabaseInfo,
  DbUserInfo,
  SshdConfig,
  SshdValidateResult,
  Fail2banStatus,
  NginxStatus,
  NginxVhost,
  SiteReadResult,
  NetReadResult,
  CertListResult,
  HostInfo,
  AptSources,
  DbHistoryItem,
  UnitItem,
  FirewallRulesResult,
  FirewallStatus,
  DockerStats,
  DockerVolume,
  Enrollment,
  Me,
  MetricSample,
  Server,
  SysInfo,
  Task,
} from "./types";

const ITEMS = <T,>(r: { items?: T[] } | null | undefined): T[] => r?.items ?? [];

// ---- servers / agents / metrics --------------------------------------------

export function useServers() {
  return useQuery({
    queryKey: ["servers"],
    queryFn: async () => ITEMS<Server>(await api.get("/api/v1/servers")),
    refetchInterval: 15_000,
  });
}

// useLocalServer — 单面板形态（owner 决策 2026-12-29）：面板管的就是自己
// 这台机器。面板形态没有「服务器」概念，装在哪管哪。多服务器线（A.1
// 归档）复活前，「本机」= 唯一在线服务器，兜底第一台。
// selector 类 chrome 从页面移除，复活时按 count>1 挂回。
export function useLocalServer() {
  const servers = useServers();
  const list = servers.data ?? [];
  const local = list.find((s) => s.status === "online") ?? list[0] ?? null;
  return { local, loading: servers.data === undefined };
}

export function useServer(id: string | undefined) {
  return useQuery({
    queryKey: ["server", id],
    queryFn: () => api.get<{ server: Server; agents: Agent[] }>(`/api/v1/servers/${id}`),
    refetchInterval: 15_000,
    enabled: !!id,
  });
}

export function useAgents() {
  return useQuery({
    queryKey: ["agents"],
    queryFn: async () => ITEMS<Agent>(await api.get("/api/v1/agents")),
    refetchInterval: 15_000,
  });
}

export function useMetrics(serverId: string | undefined) {
  return useQuery({
    queryKey: ["metrics", serverId],
    queryFn: async () =>
      ITEMS<MetricSample>(
        await api.get(`/api/v1/servers/${serverId}/metrics/latest`),
      ),
    refetchInterval: 20_000,
    enabled: !!serverId,
  });
}

/** Latest value of one metric (optionally matched by a label substring,
 *  e.g. disk metrics carry path=/). null when the sample is absent. */
export function pickMetric(
  samples: MetricSample[] | undefined,
  metric: string,
  labelIncludes?: string,
): number | null {
  if (!samples) return null;
  for (const s of samples) {
    if (s.metric !== metric) continue;
    if (labelIncludes && !s.labels.includes(labelIncludes)) continue;
    return s.value;
  }
  return null;
}

// ---- sys.info -------------------------------------------------------------------

/** sys.info via the generic task route: create → poll → unwrap. Read op on
 *  the agent-privilege lane; a fresh idempotency key per fetch so each
 *  refetch is a real sample, not a replay of the first task. */
export function useSysInfo(serverId: string | undefined) {
  return useQuery({
    queryKey: ["sysinfo", serverId],
    queryFn: async () => {
      if (!serverId) throw new Error("no server");
      const created = await api.post<{ id: string }>("/api/v1/tasks", {
        scope_server_id: serverId,
        op: "sys.info",
        params: {},
        idempotency_key: uuidv4(),
      });
      for (let i = 0; i < 24; i++) {
        const t = await api.get<Task>(`/api/v1/tasks/${created.id}`);
        if (t.status === "succeeded") {
          const res = (t.result ?? {}) as { result?: SysInfo };
          return res.result ?? (t.result as unknown as SysInfo);
        }
        if (["failed", "expired", "cancelled"].includes(t.status)) {
          throw new ApiError(200, t.error_message || t.error_code || "sys.info failed", t.error_code);
        }
        await new Promise((res) => setTimeout(res, 500));
      }
      throw new ApiError(200, "sys.info 任务 12s 未返回", "");
    },
    enabled: !!serverId,
    refetchInterval: 120_000,
    staleTime: 60_000,
    retry: 1,
  });
}

// ---- metrics range (home sparklines) ---------------------------------------------

/** One history point from /metrics/range (ts = unix ms, central-sampled). */
export interface MetricPoint {
  ts: number;
  value: number;
}

/** 24h history for one metric series — the home resource strip draws these.
 *  labelsIncludes disambiguates labelled series (disk uses path=/). */
export function useMetricRange(
  serverId: string | undefined,
  metric: string,
  labelsIncludes?: string,
  hours = 24,
) {
  return useQuery({
    queryKey: ["metrics", "range", serverId, metric, labelsIncludes ?? "", hours],
    queryFn: async () => {
      if (!serverId) throw new Error("no server");
      const q = new URLSearchParams({ metric, hours: String(hours) });
      if (labelsIncludes) q.set("labelsIncludes", labelsIncludes);
      const r = await api.get<{ metric: string; points: MetricPoint[] }>(
        `/api/v1/servers/${serverId}/metrics/range?${q.toString()}`,
      );
      return r.points ?? [];
    },
    enabled: !!serverId && !!metric,
    refetchInterval: 60_000,
    staleTime: 30_000,
  });
}

// ---- tasks -------------------------------------------------------------------

export interface TaskFilter {
  serverId?: string;
  status?: string;
  limit?: number;
}

export function useTasks(filter: TaskFilter = {}) {
  const { serverId, status, limit = 200 } = filter;
  return useQuery({
    queryKey: ["tasks", serverId ?? "", status ?? ""],
    queryFn: async () => {
      const q = new URLSearchParams({ limit: String(limit) });
      if (serverId) q.set("server_id", serverId);
      if (status) q.set("status", status);
      return ITEMS<Task>(await api.get(`/api/v1/tasks?${q}`));
    },
    refetchInterval: 10_000,
  });
}

export function useTask(id: string | undefined) {
  return useQuery({
    queryKey: ["task", id],
    queryFn: () => api.get<Task>(`/api/v1/tasks/${id}`),
    refetchInterval: (q) => {
      const s = q.state.data?.status;
      return s === "pending" || s === "dispatched" || s === "running" ? 2000 : false;
    },
    enabled: !!id,
  });
}

export function useCreateTask() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (p: { scopeServerId: string; op: string; params?: unknown }) =>
      api.post<Task>("/api/v1/tasks", {
        scope_server_id: p.scopeServerId,
        op: p.op,
        params: p.params ?? {},
        idempotency_key: uuidv4(),
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["tasks"] }),
  });
}

export function useCancelTask() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.post<{ status: string }>(`/api/v1/tasks/${id}/cancel`),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["tasks"] });
      void qc.invalidateQueries({ queryKey: ["task"] });
    },
  });
}

// ---- audit ---------------------------------------------------------------------

export interface AuditFilter {
  serverId?: string;
  action?: string;
  source?: string;
  limit?: number;
}

export function useAudit(filter: AuditFilter = {}) {
  const { serverId, action, source, limit = 200 } = filter;
  return useQuery({
    queryKey: ["audit", serverId ?? "", action ?? "", source ?? ""],
    queryFn: async () => {
      const q = new URLSearchParams({ limit: String(limit) });
      if (serverId) q.set("server_id", serverId);
      if (action) q.set("action", action);
      if (source) q.set("source", source);
      return ITEMS<AuditLog>(await api.get(`/api/v1/audit?${q}`));
    },
    refetchInterval: 20_000,
  });
}

// ---- docker ----------------------------------------------------------------------

export function useDockerInfo(serverId: string | undefined) {
  return useQuery({
    queryKey: ["docker", "info", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<DockerInfo>>(
        `/api/v1/servers/${serverId}/docker/info`,
      );
      return dockerResult(r);
    },
    refetchInterval: 30_000,
    enabled: !!serverId,
  });
}

export function useDockerContainers(serverId: string | undefined, all = true) {
  return useQuery({
    queryKey: ["docker", "containers", serverId, all],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<{ containers: DockerContainer[] }>>(
        `/api/v1/servers/${serverId}/docker/containers?all=${all}`,
      );
      const res = dockerResult(r);
      return res.containers ?? [];
    },
    refetchInterval: 30_000,
    enabled: !!serverId,
  });
}

export function useDockerInspect(serverId: string | undefined, target: string | undefined) {
  return useQuery({
    queryKey: ["docker", "inspect", serverId, target],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<{ containerId: string; inspect: DockerInspect }>>(
        `/api/v1/servers/${serverId}/docker/containers/${encodeURIComponent(target!)}`,
      );
      return dockerResult(r).inspect;
    },
    enabled: !!serverId && !!target,
  });
}

export function useDockerStats(serverId: string | undefined, target: string | undefined) {
  return useQuery({
    queryKey: ["docker", "stats", serverId, target],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<DockerStats>>(
        `/api/v1/servers/${serverId}/docker/containers/${encodeURIComponent(target!)}/stats`,
      );
      return dockerResult(r);
    },
    refetchInterval: 10_000,
    enabled: !!serverId && !!target,
  });
}

export type DockerAction = "start" | "stop" | "restart";

/** start/stop/restart with the 202-poll fallback. */
export function useDockerAction(serverId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (p: { action: DockerAction; target: string }): Promise<DockerActionResult> => {
      if (!serverId) throw new Error("no server");
      const r = await api.post<DockerOpResponse<DockerActionResult>>(
        `/api/v1/servers/${serverId}/docker/containers/${encodeURIComponent(p.target)}/${p.action}`,
      );
      if (r.status === "succeeded" && r.result) return r.result;
      if (r.status !== "succeeded" && (r.error || r.error_code)) {
        throw new ApiError(200, r.error || r.error_code || "task failed", r.error_code);
      }
      // 202 or non-settled: poll the task until it settles (bounded 60s).
      const taskId = r.task_id;
      for (let i = 0; i < 60; i++) {
        await new Promise((res) => setTimeout(res, 1000));
        const t = await api.get<Task>(`/api/v1/tasks/${taskId}`);
        if (t.status === "succeeded") {
          const res = (t.result ?? {}) as { result?: DockerActionResult };
          return (res.result ?? (t.result as DockerActionResult)) as DockerActionResult;
        }
        if (["failed", "expired", "cancelled"].includes(t.status)) {
          throw new ApiError(200, t.error_message || t.error_code || "task failed", t.error_code);
        }
      }
      throw new ApiError(200, "任务未在 60s 内完成，可在任务中心查看", "");
    },
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["docker", "containers", serverId] });
      void qc.invalidateQueries({ queryKey: ["docker", "inspect", serverId] });
      void qc.invalidateQueries({ queryKey: ["docker", "info", serverId] });
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    },
  });
}

// ---- docker M2.1.5 (images / networks / volumes / logs / mutations) -----------

export function useDockerImages(serverId: string | undefined, all = true) {
  return useQuery({
    queryKey: ["docker", "images", serverId, all],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<{ images: DockerImage[] }>>(
        `/api/v1/servers/${serverId}/docker/images?all=${all}`,
      );
      return dockerResult(r).images ?? [];
    },
    enabled: !!serverId,
  });
}

export function useDockerImageInspect(serverId: string | undefined, target: string | undefined) {
  return useQuery({
    queryKey: ["docker", "imageInspect", serverId, target],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<DockerImageInspect>>(
        `/api/v1/servers/${serverId}/docker/images/${encodeURIComponent(target!)}`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId && !!target,
  });
}

export function useDockerNetworks(serverId: string | undefined) {
  return useQuery({
    queryKey: ["docker", "networks", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<{ networks: DockerNetwork[] }>>(
        `/api/v1/servers/${serverId}/docker/networks`,
      );
      return dockerResult(r).networks ?? [];
    },
    enabled: !!serverId,
  });
}

export function useDockerNetworkInspect(serverId: string | undefined, target: string | undefined) {
  return useQuery({
    queryKey: ["docker", "networkInspect", serverId, target],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<DockerNetworkInspect>>(
        `/api/v1/servers/${serverId}/docker/networks/${encodeURIComponent(target!)}`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId && !!target,
  });
}

export function useDockerVolumes(serverId: string | undefined) {
  return useQuery({
    queryKey: ["docker", "volumes", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<{ volumes: DockerVolume[] }>>(
        `/api/v1/servers/${serverId}/docker/volumes`,
      );
      return dockerResult(r).volumes ?? [];
    },
    enabled: !!serverId,
  });
}

export function useDockerContainerLogs(serverId: string | undefined, target: string | undefined) {
  return useQuery({
    queryKey: ["docker", "logs", serverId, target],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<DockerContainerLogs>>(
        `/api/v1/servers/${serverId}/docker/containers/${encodeURIComponent(target!)}/logs?tail=500`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId && !!target,
    refetchInterval: 15_000,
  });
}

/**
 * Generic docker mutation POST with the 202-poll fallback — the same
 * discipline as useDockerAction, path-parameterised. invalidate: extra
 * query-key roots to bust after success (["docker", serverId] always).
 */
export function useDockerPost(serverId: string | undefined, invalidate: string[][] = []) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (p: { path: string; body?: unknown }): Promise<unknown> => {
      if (!serverId) throw new Error("no server");
      const r = await api.post<DockerOpResponse<unknown>>(
        `/api/v1/servers/${serverId}${p.path}`,
        p.body ?? {},
      );
      if (r.status === "succeeded" && r.result !== undefined) return r.result;
      if (r.status !== "succeeded" && (r.error || r.error_code)) {
        throw new ApiError(200, r.error || r.error_code || "task failed", r.error_code);
      }
      const taskId = r.task_id;
      for (let i = 0; i < 120; i++) {
        await new Promise((res) => setTimeout(res, 1000));
        const t = await api.get<Task>(`/api/v1/tasks/${taskId}`);
        if (t.status === "succeeded") {
          const res = (t.result ?? {}) as { result?: unknown };
          return res.result !== undefined ? res.result : t.result;
        }
        if (["failed", "expired", "cancelled"].includes(t.status)) {
          throw new ApiError(200, t.error_message || t.error_code || "task failed", t.error_code);
        }
      }
      throw new ApiError(200, "任务未在 120s 内完成，可在任务中心查看", "");
    },
    onSuccess: () => {
      if (serverId) {
        for (const k of [["docker", serverId], ...invalidate] as string[][]) {
          void qc.invalidateQueries({ queryKey: k });
        }
      }
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    },
  });
}

/** Unwrap a docker REST envelope; throws ApiError on failed task status. */
function dockerResult<T>(r: DockerOpResponse<T>): T {
  if (r.status === "succeeded" && r.result !== undefined) return r.result as T;
  if (r.status && r.status !== "succeeded" && (r.error || r.error_code)) {
    throw new ApiError(200, r.error || r.error_code || "task failed", r.error_code);
  }
  if (r.result !== undefined) return r.result as T;
  throw new ApiError(200, r.error || `任务状态 ${r.status}`, r.error_code);
}

// ---- enrollments (servers page: mint token) -------------------------------------

export function useMintEnrollment() {
  return useMutation({
    mutationFn: () =>
      api.post<Enrollment & { token: string }>("/api/v1/enrollments", { max_uses: 1 }),
  });
}

// ---- auth -------------------------------------------------------------------------

export function useMe() {
  return useQuery({
    queryKey: ["me"],
    queryFn: () => api.get<Me>("/api/v1/auth/me"),
    staleTime: 60_000,
  });
}

// ---- SSE ----------------------------------------------------------------------------

/** Subscribe to /api/v1/events once (call inside the authenticated shell).
 *  Bus events invalidate the matching query families; the header dot shows
 *  the live connection state. EventSource reconnects by itself; the manual
 *  retry covers the closed case. */
export function useEventStream() {
  const qc = useQueryClient();
  const setSse = useUi((s) => s.setSseConnected);
  const esRef = useRef<EventSource | null>(null);
  const retryRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    let disposed = false;

    function connect() {
      if (disposed) return;
      const es = new EventSource("/api/v1/events", { withCredentials: true });
      esRef.current = es;
      es.onopen = () => setSse(true);
      es.onmessage = (ev) => handle(ev.data);
      for (const topic of ["servers", "tasks", "audit"]) {
        es.addEventListener(topic, (ev: MessageEvent<string>) => handle(ev.data));
      }
      es.onerror = () => {
        setSse(false);
        es.close();
        if (!disposed && esRef.current === es) {
          retryRef.current = setTimeout(connect, 3000);
        }
      };
    }

    function handle(raw: string) {
      try {
        const ev = JSON.parse(raw) as BusEvent;
        if (ev.topic === "tasks") void qc.invalidateQueries({ queryKey: ["tasks"] });
        else if (ev.topic === "servers") void qc.invalidateQueries({ queryKey: ["servers"] });
        else if (ev.topic === "audit") void qc.invalidateQueries({ queryKey: ["audit"] });
        if (ev.type?.startsWith("task.state") && (ev as { task_id?: string }).task_id) {
          void qc.invalidateQueries({ queryKey: ["task"] });
        }
      } catch {
        // unparseable frame (comment ping etc.) — ignore
      }
    }

    connect();
    return () => {
      disposed = true;
      esRef.current?.close();
      if (retryRef.current) clearTimeout(retryRef.current);
    };
  }, [qc, setSse]);
}
// ---- compose (M2.2) -----------------------------------------------------------

/** Task-envelope runner for compose routes: 200-with-result returns the
 *  result; a failed envelope throws the typed business error; 202 (or a
 *  non-settled status) polls GET /tasks/:id until settled (bounded 90s —
 *  pull budgets run long, the owner waits in the UI either way). */
async function composeFetch<T>(
  serverId: string | undefined,
  method: "GET" | "POST",
  path: string,
  body?: unknown,
): Promise<T> {
  if (!serverId) throw new Error("no server");
  const r =
    method === "GET"
      ? await api.get<DockerOpResponse<T>>(path)
      : await api.post<DockerOpResponse<T>>(path, body ?? {});
  if (r.status === "succeeded" && r.result !== undefined) return r.result as T;
  if (r.status && r.status !== "succeeded" && (r.error || r.error_code)) {
    throw new ApiError(200, r.error || r.error_code || "task failed", r.error_code);
  }
  const taskId = r.task_id;
  if (!taskId) throw new ApiError(200, "任务未返回 task_id", "");
  for (let i = 0; i < 90; i++) {
    await new Promise((res) => setTimeout(res, 1000));
    const t = await api.get<Task>(`/api/v1/tasks/${taskId}`);
    if (t.status === "succeeded") {
      const res = (t.result ?? {}) as { result?: T };
      return (res.result ?? (t.result as T)) as T;
    }
    if (["failed", "expired", "cancelled"].includes(t.status)) {
      throw new ApiError(200, t.error_message || t.error_code || "task failed", t.error_code);
    }
  }
  throw new ApiError(200, "任务未在 90s 内完成，可在任务中心查看", "");
}

export function useComposeProjects(serverId: string | undefined) {
  return useQuery({
    queryKey: ["compose", "projects", serverId],
    queryFn: async (): Promise<ComposeProjectListResponse> => {
      const r = await api.get<ComposeProjectListResponse | DockerOpResponse<unknown>>(
        `/api/v1/servers/${serverId}/compose/projects`,
      );
      const env = r as { items?: ComposeProjectItem[]; accepted?: boolean };
      if (env.items) return r as ComposeProjectListResponse;
      // 202 pending discovery: give it 3s, then report pending.
      const taskId = (r as { task_id?: string }).task_id;
      if (taskId) {
        for (let i = 0; i < 3; i++) {
          await new Promise((res) => setTimeout(res, 1000));
          const t = await api.get<Task>(`/api/v1/tasks/${taskId}`);
          if (t.status === "succeeded") {
            const res = (t.result ?? {}) as { projects?: Array<Record<string, unknown>> };
            const projects = res.projects ?? [];
            return {
              items: projects.map((p) => ({
                name: String(p.name ?? ""),
                managed: false,
                working_dir: String(p.workingDir ?? ""),
                containers_total: Number(p.containersTotal ?? 0),
                containers_running: Number(p.containersRunning ?? 0),
              })),
              discovery: "ok",
            };
          }
          if (["failed", "expired", "cancelled"].includes(t.status)) break;
        }
      }
      return { items: [], discovery: "error", discovery_error: "discovery pending" };
    },
    refetchInterval: 15_000,
    enabled: !!serverId,
  });
}

export function useComposeStatus(serverId: string | undefined, project: string | undefined) {
  return useQuery({
    queryKey: ["compose", "status", serverId, project],
    queryFn: async () => {
      const res = await composeFetch<{ services?: ComposeServiceStatus[] }>(
        serverId,
        "GET",
        `/api/v1/servers/${serverId}/compose/projects/${encodeURIComponent(project!)}/status`,
      );
      return res.services ?? [];
    },
    enabled: !!serverId && !!project,
  });
}

export function useComposeFile(serverId: string | undefined, project: string | undefined) {
  return useQuery({
    queryKey: ["compose", "file", serverId, project],
    queryFn: () =>
      api.get<ComposeFile>(
        `/api/v1/servers/${serverId}/compose/projects/${encodeURIComponent(project!)}/file`,
      ),
    enabled: !!serverId && !!project,
  });
}

export function useComposeVersions(serverId: string | undefined, project: string | undefined) {
  return useQuery({
    queryKey: ["compose", "versions", serverId, project],
    queryFn: async () =>
      ITEMS<ComposeVersion>(
        await api.get(
          `/api/v1/servers/${serverId}/compose/projects/${encodeURIComponent(project!)}/versions`,
        ),
      ),
    enabled: !!serverId && !!project,
  });
}

export type ComposeAction = "up" | "down" | "restart" | "pull";

export function useComposeAction(serverId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (p: { action: ComposeAction; project: string; timeout?: number }) => {
      const res = await composeFetch<ComposeActionResult>(serverId, "POST",
        `/api/v1/servers/${serverId}/compose/projects/${encodeURIComponent(p.project)}/${p.action}`,
        p.timeout ? { timeout: p.timeout } : {});
      return res;
    },
    onSuccess: (_r, p) => {
      void qc.invalidateQueries({ queryKey: ["compose", "status", serverId, p.project] });
      void qc.invalidateQueries({ queryKey: ["compose", "projects", serverId] });
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    },
  });
}

export function useComposeLogs(serverId: string | undefined) {
  return useMutation({
    mutationFn: async (p: { project: string; tail?: number }) => {
      const q = p.tail ? `?tail=${p.tail}` : "";
      return composeFetch<ComposeLogsResult>(serverId, "GET",
        `/api/v1/servers/${serverId}/compose/projects/${encodeURIComponent(p.project)}/logs${q}`);
    },
  });
}

export function useComposeValidate(serverId: string | undefined) {
  return useMutation({
    mutationFn: (p: { project: string; content: string }) =>
      composeFetch<{ valid?: boolean; issues?: ComposeValidateIssue[] }>(serverId, "POST",
        `/api/v1/servers/${serverId}/compose/projects/${encodeURIComponent(p.project)}/file/validate`,
        { content: p.content }),
  });
}

export function useComposeSave(serverId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (p: { project: string; content: string; up?: boolean; note?: string }) => {
      const r = await api.put<ComposeWriteResponse>(
        `/api/v1/servers/${serverId}/compose/projects/${encodeURIComponent(p.project)}/file`,
        { content: p.content, up: p.up ?? false, note: p.note ?? "" },
      );
      if (r.version) return r;
      if (r.error) throw new ApiError(200, r.error, r.error_code);
      // 202 pending write: wait for the task, then let the refetches land.
      const taskId = r.task_id;
      if (!taskId) throw new ApiError(200, "保存未返回 task_id", "");
      for (let i = 0; i < 90; i++) {
        await new Promise((res) => setTimeout(res, 1000));
        const t = await api.get<Task>(`/api/v1/tasks/${taskId}`);
        if (t.status === "succeeded") break;
        if (["failed", "expired", "cancelled"].includes(t.status)) {
          throw new ApiError(200, t.error_message || t.error_code || "task failed", t.error_code);
        }
      }
      return r;
    },
    onSuccess: (_r, p) => {
      void qc.invalidateQueries({ queryKey: ["compose", "file", serverId, p.project] });
      void qc.invalidateQueries({ queryKey: ["compose", "versions", serverId, p.project] });
      void qc.invalidateQueries({ queryKey: ["compose", "projects", serverId] });
      void qc.invalidateQueries({ queryKey: ["compose", "status", serverId, p.project] });
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    },
  });
}

export function useComposeRollback(serverId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (p: { project: string; version: number }) =>
      api.post<ComposeWriteResponse>(
        `/api/v1/servers/${serverId}/compose/projects/${encodeURIComponent(p.project)}/rollback`,
        { version: p.version },
      ),
    onSuccess: (_r, p) => {
      void qc.invalidateQueries({ queryKey: ["compose", "file", serverId, p.project] });
      void qc.invalidateQueries({ queryKey: ["compose", "versions", serverId, p.project] });
      void qc.invalidateQueries({ queryKey: ["compose", "status", serverId, p.project] });
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    },
  });
}

export function useComposeRegister(serverId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (p: { name: string; working_dir: string; file_name?: string }) =>
      api.post<{ project: { name: string } }>(
        `/api/v1/servers/${serverId}/compose/projects`,
        p,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["compose", "projects", serverId] });
    },
  });
}

// ---- firewall (M2.3) ---------------------------------------------------------

export function useFirewallStatus(serverId: string | undefined) {
  return useQuery({
    queryKey: ["firewall", "status", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<FirewallStatus>>(
        `/api/v1/servers/${serverId}/firewall/status`,
      );
      return dockerResult(r);
    },
    refetchInterval: 30_000,
    enabled: !!serverId,
  });
}

export function useFirewallRules(serverId: string | undefined) {
  return useQuery({
    queryKey: ["firewall", "rules", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<FirewallRulesResult>>(
        `/api/v1/servers/${serverId}/firewall/rules`,
      );
      const res = dockerResult(r);
      return res;
    },
    refetchInterval: 30_000,
    enabled: !!serverId,
  });
}

/** 防火墙写侧 mutation（add/remove/apply/reset 共用；失效 firewall 查询树）。 */
export function useFirewallPost(serverId: string | undefined) {
  const post = useDockerPost(serverId, [["firewall", serverId ?? ""]]);
  return post;
}

// ---- cronjob (M2.3) ----------------------------------------------------------

export function useCronjobs(serverId: string | undefined) {
  return useQuery({
    queryKey: ["cronjob", "list", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<CronjobListResult>>(
        `/api/v1/servers/${serverId}/cronjobs`,
      );
      return dockerResult(r);
    },
    refetchInterval: 30_000,
    enabled: !!serverId,
  });
}

export function useCronjobLogs(serverId: string | undefined, jobId: string | undefined, tail = 200) {
  return useQuery({
    queryKey: ["cronjob", "logs", serverId, jobId, tail],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<CronjobLogsResult>>(
        `/api/v1/servers/${serverId}/cronjobs/${jobId}/logs?tail=${tail}`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId && !!jobId,
  });
}

/** 计划任务写侧 mutation（create/update/toggle/remove/run 共用，带 method）。 */
export function useCronjobPost(serverId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (p: { path: string; body?: unknown; method?: "POST" | "PUT" | "DELETE" }): Promise<unknown> => {
      if (!serverId) throw new Error("no server");
      const url = `/api/v1/servers/${serverId}${p.path}`;
      const method = p.method ?? "POST";
      const r =
        method === "DELETE"
          ? await api.del<DockerOpResponse<unknown>>(url)
          : method === "PUT"
            ? await api.put<DockerOpResponse<unknown>>(url, p.body ?? {})
            : await api.post<DockerOpResponse<unknown>>(url, p.body ?? {});
      if (r.status === "succeeded" && r.result !== undefined) return r.result;
      if (r.status !== "succeeded" && (r.error || r.error_code)) {
        throw new ApiError(200, r.error || r.error_code || "task failed", r.error_code);
      }
      const taskId = r.task_id;
      for (let i = 0; i < 120; i++) {
        await new Promise((res) => setTimeout(res, 1000));
        const t = await api.get<Task>(`/api/v1/tasks/${taskId}`);
        if (t.status === "succeeded") {
          const res = (t.result ?? {}) as { result?: unknown };
          return res.result !== undefined ? res.result : t.result;
        }
        if (["failed", "expired", "cancelled"].includes(t.status)) {
          throw new ApiError(200, t.error_message || t.error_code || "task failed", t.error_code);
        }
      }
      throw new ApiError(200, "任务未在 120s 内完成，可在任务中心查看", "");
    },
    onSuccess: () => {
      if (serverId) {
        // 键是 ["cronjob","list",sid] / ["cronjob","logs",...]——第二元不是
        // serverId，旧写法 ["cronjob", serverId] 前缀永远不中，建完任务
        // 列表纹丝不动（M2.3 起就死着，M2.10 pages-smoke 抓住）。
        void qc.invalidateQueries({ queryKey: ["cronjob"] });
      }
    },
  });
}

// ---- file manager (M2.3) -----------------------------------------------------

export function useFileList(serverId: string | undefined, path: string) {
  return useQuery({
    queryKey: ["files", serverId, path],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<FileListResult>>(
        `/api/v1/servers/${serverId}/files?path=${encodeURIComponent(path)}`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId,
  });
}

export function useFileRead(serverId: string | undefined, path: string | undefined) {
  return useQuery({
    queryKey: ["files", "content", serverId, path],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<FileReadResult>>(
        `/api/v1/servers/${serverId}/files/content?path=${encodeURIComponent(path ?? "")}`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId && !!path,
  });
}

/** 文件管理写侧 mutation（write/mkdir/remove/move/copy/chmod 共用，带 method）。
 *  path 相对 /files：空串 = 写文件（POST /files），"/move" = POST /files/move。
 *  M2.10 修复：曾经拼成 /servers/:id/move（少 /files 段）——写侧全体 404，
 *  REST 级 E2E 测不到这层，浏览器级才现形。 */
export function useFilePost(serverId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (p: { path: string; body?: unknown; method?: "POST" | "DELETE" }): Promise<unknown> => {
      if (!serverId) throw new Error("no server");
      const url = `/api/v1/servers/${serverId}/files${p.path}`;
      const r =
        p.method === "DELETE"
          ? await api.del<DockerOpResponse<unknown>>(url)
          : await api.post<DockerOpResponse<unknown>>(url, p.body ?? {});
      if (r.status === "succeeded" && r.result !== undefined) return r.result;
      if (r.status !== "succeeded" && (r.error || r.error_code)) {
        throw new ApiError(200, r.error || r.error_code || "task failed", r.error_code);
      }
      const taskId = r.task_id;
      for (let i = 0; i < 120; i++) {
        await new Promise((res) => setTimeout(res, 1000));
        const t = await api.get<Task>(`/api/v1/tasks/${taskId}`);
        if (t.status === "succeeded") {
          const res = (t.result ?? {}) as { result?: unknown };
          return res.result !== undefined ? res.result : t.result;
        }
        if (["failed", "expired", "cancelled"].includes(t.status)) {
          throw new ApiError(200, t.error_message || t.error_code || "task failed", t.error_code);
        }
      }
      throw new ApiError(200, "任务未在 120s 内完成，可在任务中心查看", "");
    },
    onSuccess: () => {
      if (serverId) {
        void qc.invalidateQueries({ queryKey: ["files", serverId] });
      }
    },
  });
}

// ---- process & unit manager (M2.3) -------------------------------------------

export function useProcessList(serverId: string | undefined) {
  return useQuery({
    queryKey: ["proc", serverId, "list"],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<{ processes: ProcessItem[]; total: string }>>(
        `/api/v1/servers/${serverId}/process`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId,
    refetchInterval: 5000,
  });
}

export function useProcessPorts(serverId: string | undefined) {
  return useQuery({
    queryKey: ["proc", serverId, "ports"],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<{ ports: PortItem[] }>>(
        `/api/v1/servers/${serverId}/process/ports`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId,
  });
}

export function useUnitList(serverId: string | undefined, all: boolean) {
  return useQuery({
    queryKey: ["proc", serverId, "units", all],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<{ units: UnitItem[] }>>(
        `/api/v1/servers/${serverId}/process/units?all=${all}`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId,
  });
}

export function useProcPost(serverId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (p: { url: string; body?: unknown }): Promise<unknown> => {
      if (!serverId) throw new Error("no server");
      const r = await api.post<DockerOpResponse<unknown>>(`/api/v1/servers/${serverId}${p.url}`, p.body ?? {});
      if (r.status === "succeeded" && r.result !== undefined) return r.result;
      if (r.status !== "succeeded" && (r.error || r.error_code)) {
        throw new ApiError(200, r.error || r.error_code || "task failed", r.error_code);
      }
      const taskId = r.task_id;
      for (let i = 0; i < 120; i++) {
        await new Promise((res) => setTimeout(res, 1000));
        const t = await api.get<Task>(`/api/v1/tasks/${taskId}`);
        if (t.status === "succeeded") {
          const res = (t.result ?? {}) as { result?: unknown };
          return res.result !== undefined ? res.result : t.result;
        }
        if (["failed", "expired", "cancelled"].includes(t.status)) {
          throw new ApiError(200, t.error_message || t.error_code || "task failed", t.error_code);
        }
      }
      throw new ApiError(200, "任务未在 120s 内完成，可在任务中心查看", "");
    },
    onSuccess: () => {
      if (serverId) {
        void qc.invalidateQueries({ queryKey: ["proc", serverId] });
      }
    },
  });
}

// ---- snapshots (M2.3) ----------------------------------------------------------

export function useSnapshots(serverId: string | undefined) {
  return useQuery({
    queryKey: ["snapshots", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<{ snapshots: SnapshotItem[] }>>(
        `/api/v1/servers/${serverId}/snapshots`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId,
  });
}

export function useSnapshotPost(serverId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (p: { url: string; body?: unknown }): Promise<unknown> => {
      if (!serverId) throw new Error("no server");
      const r = await api.post<DockerOpResponse<unknown>>(`/api/v1/servers/${serverId}${p.url}`, p.body ?? {});
      if (r.status === "succeeded" && r.result !== undefined) return r.result;
      if (r.status !== "succeeded" && (r.error || r.error_code)) {
        throw new ApiError(200, r.error || r.error_code || "task failed", r.error_code);
      }
      const taskId = r.task_id;
      for (let i = 0; i < 240; i++) {
        await new Promise((res) => setTimeout(res, 1000));
        const t = await api.get<Task>(`/api/v1/tasks/${taskId}`);
        if (t.status === "succeeded") {
          const res = (t.result ?? {}) as { result?: unknown };
          return res.result !== undefined ? res.result : t.result;
        }
        if (["failed", "expired", "cancelled"].includes(t.status)) {
          throw new ApiError(200, t.error_message || t.error_code || "task failed", t.error_code);
        }
      }
      throw new ApiError(200, "任务未在 240s 内完成，可在任务中心查看", "");
    },
    onSuccess: () => {
      if (serverId) {
        void qc.invalidateQueries({ queryKey: ["snapshots", serverId] });
      }
    },
  });
}

// ---- sysinfo (M2.3 host tools) -------------------------------------------------

export function useSysinfoOverview(serverId: string | undefined) {
  return useQuery({
    queryKey: ["sysinfo-overview", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<SysinfoOverview>>(
        `/api/v1/servers/${serverId}/sysinfo/overview`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId,
  });
}

export interface GpuItem {
  name: string;
  memTotal: string;
  memUsed: string;
  utilization: number;
  temperature: number;
}

export function useSysGpu(serverId: string | undefined) {
  return useQuery({
    queryKey: ["sysinfo-gpu", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<{ gpus: GpuItem[]; driverVersion: string }>>(
        `/api/v1/servers/${serverId}/sysinfo/gpu`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId,
  });
}

export function useSysinfoDisks(serverId: string | undefined, all = false) {
  return useQuery({
    queryKey: ["sysinfo-disks", serverId, all],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<{ disks: DiskItem[] }>>(
        `/api/v1/servers/${serverId}/sysinfo/disks${all ? "?all=true" : ""}`,
      );
      return dockerResult(r).disks ?? [];
    },
    enabled: !!serverId,
  });
}

export function useSysinfoNetwork(serverId: string | undefined) {
  return useQuery({
    queryKey: ["sysinfo-network", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<SysinfoNetwork>>(
        `/api/v1/servers/${serverId}/sysinfo/network`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId,
  });
}

export function useSysinfoJournal(serverId: string | undefined, params: { lines?: number; unit?: string; grep?: string }) {
  return useQuery({
    queryKey: ["sysinfo-journal", serverId, params],
    queryFn: async () => {
      const qs = new URLSearchParams();
      if (params.lines) qs.set("lines", String(params.lines));
      if (params.unit) qs.set("unit", params.unit);
      if (params.grep) qs.set("grep", params.grep);
      const r = await api.get<DockerOpResponse<SysinfoJournal>>(
        `/api/v1/servers/${serverId}/sysinfo/journal?${qs.toString()}`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId,
  });
}

export function useSysinfoClean(serverId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (targets: string[]): Promise<CleanResult[]> => {
      if (!serverId) throw new Error("no server");
      const r = await api.post<DockerOpResponse<{ results: CleanResult[] }>>(
        `/api/v1/servers/${serverId}/sysinfo/clean`,
        { targets },
      );
      if (r.status === "succeeded" && r.result !== undefined) return dockerResult(r).results ?? [];
      if (r.status !== "succeeded" && (r.error || r.error_code)) {
        throw new ApiError(200, r.error || r.error_code || "task failed", r.error_code);
      }
      const taskId = r.task_id;
      for (let i = 0; i < 240; i++) {
        await new Promise((res) => setTimeout(res, 1000));
        const t = await api.get<Task>(`/api/v1/tasks/${taskId}`);
        if (t.status === "succeeded") {
          const res = (t.result ?? {}) as { result?: { results?: CleanResult[] } };
          return res.result?.results ?? [];
        }
        if (["failed", "expired", "cancelled"].includes(t.status)) {
          throw new ApiError(200, t.error_message || t.error_code || "task failed", t.error_code);
        }
      }
      throw new ApiError(200, "任务未在 240s 内完成，可在任务中心查看", "");
    },
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["sysinfo-overview", serverId] });
    },
  });
}

// ---- databases (M2.3 batch 2) -------------------------------------------------

export function useDbList(serverId: string | undefined) {
  return useQuery({
    queryKey: ["db-list", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<{ instances: DbEngineInstance[] }>>(
        `/api/v1/servers/${serverId}/databases`,
      );
      return dockerResult(r).instances ?? [];
    },
    enabled: !!serverId,
  });
}

export function useDbDatabases(serverId: string | undefined, engine: string) {
  return useQuery({
    queryKey: ["db-databases", serverId, engine],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<{ databases: DbDatabaseInfo[] }>>(
        `/api/v1/servers/${serverId}/databases/list?engine=${engine}`,
      );
      return dockerResult(r).databases ?? [];
    },
    enabled: !!serverId && !!engine,
  });
}

export function useDbUsers(serverId: string | undefined, engine: string) {
  return useQuery({
    queryKey: ["db-users", serverId, engine],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<{ users: DbUserInfo[] }>>(
        `/api/v1/servers/${serverId}/databases/users?engine=${engine}`,
      );
      return dockerResult(r).users ?? [];
    },
    enabled: !!serverId && !!engine,
  });
}

export function useDbPost(serverId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (p: { url: string; body?: unknown }): Promise<unknown> => {
      if (!serverId) throw new Error("no server");
      const r = await api.post<DockerOpResponse<unknown>>(`/api/v1/servers/${serverId}${p.url}`, p.body ?? {});
      if (r.status === "succeeded" && r.result !== undefined) return r.result;
      if (r.status !== "succeeded" && (r.error || r.error_code)) {
        throw new ApiError(200, r.error || r.error_code || "task failed", r.error_code);
      }
      const taskId = r.task_id;
      for (let i = 0; i < 240; i++) {
        await new Promise((res) => setTimeout(res, 1000));
        const t = await api.get<Task>(`/api/v1/tasks/${taskId}`);
        if (t.status === "succeeded") {
          const res = (t.result ?? {}) as { result?: unknown };
          return res.result !== undefined ? res.result : t.result;
        }
        if (["failed", "expired", "cancelled"].includes(t.status)) {
          throw new ApiError(200, t.error_message || t.error_code || "task failed", t.error_code);
        }
      }
      throw new ApiError(200, "任务未在 240s 内完成，可在任务中心查看", "");
    },
    onSuccess: () => {
      if (serverId) {
        void qc.invalidateQueries({ queryKey: ["db-databases", serverId] });
        void qc.invalidateQueries({ queryKey: ["db-users", serverId] });
      }
    },
  });
}

// ---- security (M2.3 batch 3) -------------------------------------------------

export function useSshdConfig(serverId: string | undefined) {
  return useQuery({
    queryKey: ["sshd-config", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<SshdConfig>>(
        `/api/v1/servers/${serverId}/security/sshd`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId,
  });
}

export function useFail2banStatus(serverId: string | undefined) {
  return useQuery({
    queryKey: ["fail2ban-status", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<Fail2banStatus>>(
        `/api/v1/servers/${serverId}/security/fail2ban`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId,
  });
}

export function useSecPost(serverId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (p: { url: string; body?: unknown }): Promise<unknown> => {
      if (!serverId) throw new Error("no server");
      const r = await api.post<DockerOpResponse<unknown>>(`/api/v1/servers/${serverId}${p.url}`, p.body ?? {});
      if (r.status === "succeeded" && r.result !== undefined) return r.result;
      if (r.status !== "succeeded" && (r.error || r.error_code)) {
        throw new ApiError(200, r.error || r.error_code || "task failed", r.error_code);
      }
      const taskId = r.task_id;
      for (let i = 0; i < 240; i++) {
        await new Promise((res) => setTimeout(res, 1000));
        const t = await api.get<Task>(`/api/v1/tasks/${taskId}`);
        if (t.status === "succeeded") {
          const res = (t.result ?? {}) as { result?: unknown };
          return res.result !== undefined ? res.result : t.result;
        }
        if (["failed", "expired", "cancelled"].includes(t.status)) {
          throw new ApiError(200, t.error_message || t.error_code || "task failed", t.error_code);
        }
      }
      throw new ApiError(200, "任务未在 240s 内完成，可在任务中心查看", "");
    },
    onSuccess: () => {
      if (serverId) {
        void qc.invalidateQueries({ queryKey: ["sshd-config", serverId] });
        void qc.invalidateQueries({ queryKey: ["fail2ban-status", serverId] });
      }
    },
  });
}

// ---- nginx / sites (M2.3 batch 4) ---------------------------------------------

export function useNginxStatus(serverId: string | undefined) {
  return useQuery({
    queryKey: ["nginx-status", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<NginxStatus>>(
        `/api/v1/servers/${serverId}/nginx/status`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId,
  });
}

export function useNginxVhosts(serverId: string | undefined) {
  return useQuery({
    queryKey: ["nginx-vhosts", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<{ vhosts: NginxVhost[] }>>(
        `/api/v1/servers/${serverId}/nginx/vhosts`,
      );
      return dockerResult(r).vhosts ?? [];
    },
    enabled: !!serverId,
  });
}

export function useNginxPost(serverId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (p: { url: string; body?: unknown }): Promise<unknown> => {
      if (!serverId) throw new Error("no server");
      const r = await api.post<DockerOpResponse<unknown>>(`/api/v1/servers/${serverId}${p.url}`, p.body ?? {});
      if (r.status === "succeeded" && r.result !== undefined) return r.result;
      if (r.status !== "succeeded" && (r.error || r.error_code)) {
        throw new ApiError(200, r.error || r.error_code || "task failed", r.error_code);
      }
      const taskId = r.task_id;
      for (let i = 0; i < 240; i++) {
        await new Promise((res) => setTimeout(res, 1000));
        const t = await api.get<Task>(`/api/v1/tasks/${taskId}`);
        if (t.status === "succeeded") {
          const res = (t.result ?? {}) as { result?: unknown };
          return res.result !== undefined ? res.result : t.result;
        }
        if (["failed", "expired", "cancelled"].includes(t.status)) {
          throw new ApiError(200, t.error_message || t.error_code || "task failed", t.error_code);
        }
      }
      throw new ApiError(200, "任务未在 240s 内完成，可在任务中心查看", "");
    },
    onSuccess: () => {
      if (serverId) {
        void qc.invalidateQueries({ queryKey: ["nginx-status", serverId] });
        void qc.invalidateQueries({ queryKey: ["nginx-vhosts", serverId] });
      }
    },
  });
}

// ---- sites write surface (M2.3 batch 5) ---------------------------------------

export function useSiteRead(serverId: string | undefined, domain: string) {
  return useQuery({
    queryKey: ["site-read", serverId, domain],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<SiteReadResult>>(
        `/api/v1/servers/${serverId}/sites/read?domain=${encodeURIComponent(domain)}`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId && !!domain,
  });
}

// ---- network (M2.3 batch 9) ----------------------------------------------------

export function useNetRead(serverId: string | undefined) {
  return useQuery({
    queryKey: ["net-read", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<NetReadResult>>(`/api/v1/servers/${serverId}/net`);
      return dockerResult(r);
    },
    enabled: !!serverId,
  });
}

export function useNetApply(serverId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (force: boolean): Promise<unknown> => {
      if (!serverId) throw new Error("no server");
      const r = await api.post<DockerOpResponse<unknown>>(`/api/v1/servers/${serverId}/net/apply`, { force });
      if (r.status === "succeeded" && r.result !== undefined) return r.result;
      if (r.status !== "succeeded" && (r.error || r.error_code)) {
        throw new ApiError(200, r.error || r.error_code || "task failed", r.error_code);
      }
      const taskId = r.task_id;
      for (let i = 0; i < 240; i++) {
        await new Promise((res) => setTimeout(res, 1000));
        const t = await api.get<Task>(`/api/v1/tasks/${taskId}`);
        if (t.status === "succeeded") {
          const res = (t.result ?? {}) as { result?: unknown };
          return res.result !== undefined ? res.result : t.result;
        }
        if (["failed", "expired", "cancelled"].includes(t.status)) {
          throw new ApiError(200, t.error_message || t.error_code || "task failed", t.error_code);
        }
      }
      throw new ApiError(200, "任务未在 240s 内完成，可在任务中心查看", "");
    },
    onSuccess: () => {
      if (serverId) void qc.invalidateQueries({ queryKey: ["net-read", serverId] });
    },
  });
}

// ---- certs (M2.3 batch 10) -------------------------------------------------------

export function useCertList(serverId: string | undefined) {
  return useQuery({
    queryKey: ["cert-list", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<CertListResult>>(
        `/api/v1/servers/${serverId}/security/certs`,
      );
      return dockerResult(r);
    },
    enabled: !!serverId,
  });
}

// ---- host (M2.6 batch 2) --------------------------------------------------------

export function useHostInfo(serverId: string | undefined) {
  return useQuery({
    queryKey: ["host-info", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<HostInfo>>(`/api/v1/servers/${serverId}/host/info`);
      return dockerResult(r);
    },
    enabled: !!serverId,
  });
}

export function useAptSources(serverId: string | undefined) {
  return useQuery({
    queryKey: ["apt-sources", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<AptSources>>(`/api/v1/servers/${serverId}/host/apt`);
      return dockerResult(r);
    },
    enabled: !!serverId,
  });
}

export function useHostPost(serverId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (p: { url: string; body?: unknown }): Promise<unknown> => {
      if (!serverId) throw new Error("no server");
      const r = await api.post<DockerOpResponse<unknown>>(`/api/v1/servers/${serverId}${p.url}`, p.body ?? {});
      if (r.status === "succeeded" && r.result !== undefined) return r.result;
      if (r.status !== "succeeded" && (r.error || r.error_code)) {
        throw new ApiError(200, r.error || r.error_code || "task failed", r.error_code);
      }
      const taskId = r.task_id;
      for (let i = 0; i < 240; i++) {
        await new Promise((res) => setTimeout(res, 1000));
        const t = await api.get<Task>(`/api/v1/tasks/${taskId}`);
        if (t.status === "succeeded") {
          const res = (t.result ?? {}) as { result?: unknown };
          return res.result !== undefined ? res.result : t.result;
        }
        if (["failed", "expired", "cancelled"].includes(t.status)) {
          throw new ApiError(200, t.error_message || t.error_code || "task failed", t.error_code);
        }
      }
      throw new ApiError(200, "任务未在 240s 内完成，可在任务中心查看", "");
    },
    onSuccess: () => {
      if (serverId) {
        void qc.invalidateQueries({ queryKey: ["host-info", serverId] });
        void qc.invalidateQueries({ queryKey: ["apt-sources", serverId] });
      }
    },
  });
}

export function useDbHistory(serverId: string | undefined) {
  return useQuery({
    queryKey: ["db-history", serverId],
    queryFn: async () => {
      const r = await api.get<DockerOpResponse<{ items: DbHistoryItem[] }>>(
        `/api/v1/servers/${serverId}/databases/history?limit=50`,
      );
      return dockerResult(r).items ?? [];
    },
    enabled: !!serverId,
  });
}

// ---- notifications (M2.16 bell) ------------------------------------------------------

export interface NotificationRow {
  id: string;
  kind: string;
  title: string;
  body: string;
  task_id: string;
  read_at: string | null;
  ts: string;
}

export function useNotifications() {
  return useQuery({
    queryKey: ["notifications"],
    queryFn: async () => {
      const r = await api.get<{ items?: NotificationRow[]; unread?: number }>("/api/v1/notifications");
      return { items: r.items ?? [], unread: r.unread ?? 0 };
    },
    refetchInterval: 30000,
  });
}
