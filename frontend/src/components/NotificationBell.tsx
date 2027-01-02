import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { Bell, CheckCheck } from "lucide-react";
import { api } from "../lib/api";
import { fmtAgo } from "../lib/format";
import { useNotifications, type NotificationRow } from "../lib/hooks";
import { useQueryClient } from "@tanstack/react-query";

// NotificationBell (M2.16): the engine writes a row when a task settles
// failed/cancelled or sweeps expired; this is the read side. 30s poll —
// the SSE bus already pushes task.state for the pages that listen.

export function NotificationBell() {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { data } = useNotifications();
  const items = data?.items ?? [];
  const unread = data?.unread ?? 0;

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    window.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      window.removeEventListener("keydown", onKey);
    };
  }, [open]);

  const markRead = async (n: NotificationRow) => {
    if (n.read_at) return;
    await api.post(`/api/v1/notifications/${n.id}/read`, {});
    void qc.invalidateQueries({ queryKey: ["notifications"] });
    if (n.task_id) {
      setOpen(false);
      navigate("/tasks");
    }
  };

  const markAll = async () => {
    await api.post("/api/v1/notifications/read-all", {});
    void qc.invalidateQueries({ queryKey: ["notifications"] });
  };

  return (
    <div className="relative" ref={ref}>
      <button
        onClick={() => setOpen((v) => !v)}
        title="通知"
        aria-label="通知"
        className="relative rounded-[var(--radius-button)] p-1.5 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
      >
        <Bell size={16} />
        {unread > 0 && (
          <span className="absolute -top-1 -right-1 flex min-w-4 items-center justify-center rounded-full bg-destructive px-1 text-[9px] font-semibold text-white">
            {unread > 99 ? "99+" : unread}
          </span>
        )}
      </button>
      {open && (
        <div className="absolute top-full right-0 z-50 mt-1.5 w-96 rounded-[var(--radius-card)] border border-border bg-popover py-1 shadow-2xl">
          <div className="flex items-center justify-between border-b border-border px-3.5 py-2">
            <span className="text-xs font-medium">通知 {unread > 0 && <span className="text-muted-foreground">· {unread} 未读</span>}</span>
            {unread > 0 && (
              <button onClick={() => void markAll()} className="flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground">
                <CheckCheck size={13} /> 全部已读
              </button>
            )}
          </div>
          <div className="max-h-80 overflow-y-auto">
            {items.length === 0 && (
              <p className="px-3.5 py-4 text-center text-xs text-muted-foreground">没有通知——任务失败或过期会出现在这里</p>
            )}
            {items.map((n) => (
              <button
                key={n.id}
                onClick={() => void markRead(n)}
                className={`flex w-full items-start gap-2.5 border-b border-border/50 px-3.5 py-2.5 text-left last:border-0 hover:bg-muted/50 ${n.read_at ? "" : "bg-primary/5"}`}
              >
                <span className={`mt-1 size-1.5 shrink-0 rounded-full ${n.read_at ? "bg-transparent" : n.kind.includes("failed") || n.kind.includes("expired") ? "bg-destructive" : "bg-warning"}`} />
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-xs font-medium">{n.title}</span>
                  <span className="block truncate text-[11px] text-muted-foreground">{n.body}</span>
                  <span className="block text-[10px] text-muted-text">{fmtAgo(n.ts)}</span>
                </span>
              </button>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}
