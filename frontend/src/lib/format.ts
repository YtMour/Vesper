// Display formatting helpers. Pure functions, no API access.

export function fmtTime(iso: string | null | undefined): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "—";
  return d.toLocaleString("zh-CN", { hour12: false });
}

export function fmtTimeShort(iso: string | null | undefined): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "—";
  return d.toLocaleString("zh-CN", {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
}

/** Unix epoch seconds (docker created/started fields are epoch strings). */
export function fmtEpoch(sec: string | number | undefined): string {
  if (sec === undefined || sec === null || sec === "") return "—";
  const n = typeof sec === "string" ? Number(sec) : sec;
  if (!Number.isFinite(n) || n <= 0) return "—";
  return new Date(n * 1000).toLocaleString("zh-CN", { hour12: false });
}

export function fmtMs(ms: number): string {
  if (!Number.isFinite(ms)) return "—";
  if (ms < 1000) return `${Math.round(ms)}ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`;
  return `${Math.floor(ms / 60_000)}m ${Math.round((ms % 60_000) / 1000)}s`;
}

export function fmtBytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  let v = n;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v >= 100 || i === 0 ? Math.round(v) : v.toFixed(1)} ${units[i]}`;
}

export function fmtPct(n: number | undefined | null): string {
  if (n === undefined || n === null || !Number.isFinite(n)) return "—";
  return `${n.toFixed(1)}%`;
}

export function shortId(id: string): string {
  if (!id) return "—";
  return id.length > 12 ? `${id.slice(0, 8)}…${id.slice(-4)}` : id;
}

/** Relative time ("3 分钟前"); null when unknown. */
export function fmtAgo(iso: string | null | undefined): string {
  if (!iso) return "—";
  const t = new Date(iso).getTime();
  if (Number.isNaN(t)) return "—";
  const diff = Date.now() - t;
  if (diff < 0) return fmtTimeShort(iso);
  const s = Math.floor(diff / 1000);
  if (s < 60) return `${s}s 前`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m 前`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h}h 前`;
  return `${Math.floor(h / 24)}d 前`;
}

export function taskActive(status: string): boolean {
  return ["pending", "dispatched", "running"].includes(status);
}

/** Status vocabulary in Chinese (backend keeps wire strings; display maps).
 *  Task/agent/server status + container state share the task map for
 *  online/offline — a container never emits those words, no collision. */
const STATUS_LABELS: Record<string, string> = {
  succeeded: "成功",
  failed: "失败",
  running: "运行中",
  pending: "待处理",
  dispatched: "已派发",
  expired: "已过期",
  cancelled: "已取消",
  rejected: "已拒绝",
  accepted: "已受理",
  online: "在线",
  offline: "离线",
  degraded: "降级",
  unknown: "未知",
};

const CONTAINER_STATES: Record<string, string> = {
  running: "运行中",
  exited: "已退出",
  stopped: "已停止",
  created: "已创建",
  paused: "已暂停",
  restarting: "重启中",
  removing: "移除中",
  dead: "已终止",
};

/** Display label for a task/agent/server status; unknown words pass through. */
export function statusLabel(s: string | null | undefined): string {
  if (!s) return "—";
  return STATUS_LABELS[s] ?? s;
}

/** Display label for a docker container state. */
export function containerState(s: string | null | undefined): string {
  if (!s) return "—";
  return CONTAINER_STATES[s] ?? s;
}

/** 审计结果：success / failure / denied → 中文. */
export function resultLabel(s: string | null | undefined): string {
  if (s === "success") return "成功";
  if (s === "denied") return "拒绝";
  if (s === "failure" || s === "failed" || s === "error") return "失败";
  return s || "—";
}
