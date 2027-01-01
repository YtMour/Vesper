import { useState } from "react";
import { Link, useParams } from "react-router-dom";
import { Play, RefreshCw } from "lucide-react";
import { errMessage } from "../lib/api";
import {
  fmtAgo,
  fmtTime,
  shortId,
  statusLabel,
  taskActive,
} from "../lib/format";
import { useCancelTask, useCreateTask, useLocalServer, useServers, useTask, useTasks } from "../lib/hooks";
import { useAuth } from "../stores/auth";
import { useUi } from "../stores/ui";
import { TaskTable } from "../components/tables";
import {
  Badge,
  Button,
  Card,
  CardHeader,
  ConfirmDialog,
  ErrorState,
  KeyValue,
  Mono,
  PageHeader,
  Select,
  statusTone,
  StatusDot,
  Tabs,
} from "../components/ui";

// Tasks: list with status/server filters + detail page. Live updates come
// from the SSE bus (useEventStream invalidates ["tasks"]/["task"]); the
// 10s refetchInterval is the fallback, not the mechanism.

export function TasksPage() {
  const can = useAuth((s) => s.can);
  const servers = useServers();
  const { local } = useLocalServer();
  const [status, setStatus] = useState("");
  const [showCreate, setShowCreate] = useState(false);
  const [op, setOp] = useState("sys.info");
  // 单面板：派发目标就是本机，没有服务器选择器。
  const createServerId = local?.id ?? "";

  const tasks = useTasks({ status: status || undefined });
  const create = useCreateTask();
  const toast = useUi((s) => s.toast);

  // op 族过滤（M2.12）：客户端、作用于已加载窗口——跟审计页的 actor 过滤同一条诚实标注
  const [family, setFamily] = useState("");
  const allTasks = tasks.data ?? [];
  const families = (() => {
    const m = new Map<string, number>();
    for (const t of allTasks) {
      const f = (t.op ?? "").split(".")[0] || "?";
      m.set(f, (m.get(f) ?? 0) + 1);
    }
    return [...m.entries()].sort((a, b) => b[1] - a[1]);
  })();
  const shownTasks = family ? allTasks.filter((t) => (t.op ?? "").split(".")[0] === family) : allTasks;
  const failedCount = allTasks.filter((t) => ["failed", "expired"].includes(t.status)).length;

  return (
    <div className="space-y-5">
      <PageHeader
        title="任务"
        description="任务中心 — 一切对机器的操作都是 typed task（SSE 实时刷新）"
        actions={
          <>
            <Select value={status} onChange={(e) => setStatus(e.target.value)} className="w-36">
              <option value="">全部状态</option>
              {["pending", "dispatched", "running", "succeeded", "failed", "cancelled", "expired"].map((s) => (
                <option key={s} value={s}>
                  {s}
                </option>
              ))}
            </Select>
            {can("tasks:create") && (
              <Button onClick={() => setShowCreate((v) => !v)}>
                <Play size={14} />
                派发任务
              </Button>
            )}
          </>
        }
      />

      {showCreate && (
        <Card className="p-5">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Select value={op} onChange={(e) => setOp(e.target.value)}>
              <option value="sys.info">sys.info</option>
              <option value="sys.uptime">sys.uptime</option>
              <option value="sys.disk">sys.disk</option>
              <option value="canary.whoami">canary.whoami（root Helper）</option>
            </Select>
          </div>
          <div className="mt-3 flex justify-end gap-2">
            <Button variant="ghost" onClick={() => setShowCreate(false)}>
              取消
            </Button>
            <Button
              onClick={() =>
                create.mutate(
                  { scopeServerId: createServerId, op },
                  {
                    onSuccess: () => {
                      setShowCreate(false);
                      toast("任务已创建", "success", op);
                    },
                    onError: (e) => toast("创建失败", "error", errMessage(e)),
                  },
                )
              }
              disabled={!createServerId || create.isPending}
            >
              派发
            </Button>
          </div>
          {create.isError && <p className="mt-2 text-xs text-destructive">{errMessage(create.error)}</p>}
        </Card>
      )}

      <div className="flex flex-wrap items-center gap-1.5">
        <button
          onClick={() => setFamily("")}
          className={`rounded-full px-2.5 py-1 text-xs transition-colors ${!family ? "bg-primary/15 font-medium text-primary" : "text-muted-foreground hover:bg-muted"}`}
        >
          全部 {allTasks.length}
        </button>
        {families.map(([f, n]) => (
          <button
            key={f}
            onClick={() => setFamily(family === f ? "" : f)}
            className={`rounded-full px-2.5 py-1 text-xs transition-colors ${family === f ? "bg-primary/15 font-medium text-primary" : "text-muted-foreground hover:bg-muted"}`}
          >
            {f} {n}
          </button>
        ))}
        {failedCount > 0 && (
          <span className="ml-auto inline-flex items-center gap-1.5 rounded-full bg-destructive/10 px-2.5 py-1 text-xs text-destructive">
            失败/过期 {failedCount}
          </span>
        )}
      </div>

      <TaskTable
        tasks={shownTasks}
        servers={servers.data}
        isLoading={tasks.isLoading}
        error={tasks.error}
        onRetry={() => void tasks.refetch()}
      />
    </div>
  );
}

export function TaskDetailPage() {
  const { id } = useParams<{ id: string }>();
  const can = useAuth((s) => s.can);
  const task = useTask(id);
  const servers = useServers();
  const cancel = useCancelTask();
  const toast = useUi((s) => s.toast);
  const [confirm, setConfirm] = useState(false);

  const t = task.data;
  const serverName = t?.scope_server_id
    ? servers.data?.find((s) => s.id === t.scope_server_id)?.name ?? shortId(t.scope_server_id)
    : "系统（unscoped）";

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center gap-3">
        <Link
          to="/tasks"
          className="rounded p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground"
          aria-label="返回任务列表"
        >
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75">
            <path d="M19 12H5M12 19l-7-7 7-7" />
          </svg>
        </Link>
        <h1 className="text-lg font-semibold">
          <Mono>{t ? shortId(t.id) : "…"}</Mono>
        </h1>
        {t && (
          <span className="flex items-center gap-2">
            <StatusDot status={t.status} />
            <Badge tone={statusTone(t.status)}>{statusLabel(t.status)}</Badge>
          </span>
        )}
        <div className="ml-auto flex items-center gap-2">
          <Button variant="ghost" size="sm" onClick={() => void task.refetch()} disabled={task.isFetching}>
            <RefreshCw size={13} className={task.isFetching ? "animate-spin" : ""} />
          </Button>
          {can("tasks:cancel") && t && taskActive(t.status) && (
            <Button variant="danger" size="sm" onClick={() => setConfirm(true)}>
              取消任务
            </Button>
          )}
        </div>
      </div>

      {task.isError && (
        <Card>
          <ErrorState error={task.error} onRetry={() => void task.refetch()} />
        </Card>
      )}

      {t && (
        <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
          <Card>
            <CardHeader title="任务信息" />
            <div className="px-5 py-3">
              <KeyValue k="任务 ID" v={<Mono>{t.id}</Mono>} />
              <KeyValue k="Op" v={<Mono>{t.op}</Mono>} />
              <KeyValue k="类型" v={t.type} />
              <KeyValue k="服务器" v={serverName} />
              <KeyValue k="风险" v={<Badge tone={t.risk === "destructive" ? "destructive" : t.risk === "write" ? "warning" : "muted"}>{t.risk === "destructive" ? "破坏性" : t.risk === "write" ? "写入" : "只读"}</Badge>} />
              <KeyValue k="执行者" v={t.run_as} />
              <KeyValue k="创建者" v={t.created_by} />
              <KeyValue k="关联 ID" v={<Mono>{t.correlation_id || "—"}</Mono>} />
              <KeyValue k="幂等键" v={<Mono>{t.idempotency_key}</Mono>} />
            </div>
          </Card>

          <Card>
            <CardHeader title="时间线" />
            <div className="px-5 py-3">
              <TimelineStep label="创建" at={t.created_at} done />
              <TimelineStep label="派发" at={t.dispatched_at} done={!!t.dispatched_at} />
              <TimelineStep label="开始执行" at={t.started_at} done={!!t.started_at} />
              <TimelineStep
                label={["failed", "expired"].includes(t.status) ? "失败" : t.status === "cancelled" ? "取消" : "完成"}
                at={t.finished_at}
                done={!!t.finished_at}
                tone={["failed", "expired"].includes(t.status) ? "destructive" : t.status === "cancelled" ? "muted" : "success"}
              />
              {t.timeout > 0 && (
                <p className="mt-3 text-xs text-muted-text">超时预算 {t.timeout}s{t.deadline ? ` · deadline ${fmtTime(t.deadline)}` : ""}</p>
              )}
            </div>
          </Card>

          {(t.error_code || t.error_message) && (
            <Card className="lg:col-span-2 border-destructive/30">
              <CardHeader title="错误" />
              <div className="px-5 py-3">
                <KeyValue k="错误码" v={<Mono className="text-destructive">{t.error_code}</Mono>} />
                <KeyValue k="消息" v={<Mono className="break-all text-secondary-foreground">{t.error_message}</Mono>} />
              </div>
            </Card>
          )}

          <Card className="lg:col-span-2">
            <CardHeader title="执行结果" />
            <pre className="max-h-96 overflow-auto px-5 py-4 font-mono text-xs leading-relaxed text-secondary-foreground">
              {t.result ? JSON.stringify(t.result, null, 2) : "（无结果 / 尚未执行）"}
            </pre>
          </Card>

          <Card className="lg:col-span-2">
            <CardHeader title="参数（脱敏存储）" />
            <pre className="max-h-64 overflow-auto px-5 py-4 font-mono text-xs leading-relaxed text-secondary-foreground">
              {t.params ? JSON.stringify(t.params, null, 2) : "（无参数）"}
            </pre>
          </Card>
        </div>
      )}

      <ConfirmDialog
        open={confirm}
        onClose={() => setConfirm(false)}
        onConfirm={() =>
          cancel.mutate(t!.id, {
            onSuccess: () => {
              toast("任务已取消", "success");
              setConfirm(false);
            },
            onError: (e) => toast("取消失败", "error", errMessage(e)),
          })
        }
        busy={cancel.isPending}
        title="取消任务"
        confirmLabel="取消任务"
        description={
          <>
            取消任务 <Mono className="text-secondary-foreground">{t && shortId(t.id)}</Mono>？已进入执行阶段的任务可能无法回滚。
          </>
        }
      />
    </div>
  );
}

function TimelineStep({
  label,
  at,
  done,
  tone,
}: {
  label: string;
  at: string | null;
  done: boolean;
  tone?: "success" | "destructive" | "muted";
}) {
  const dot = done
    ? tone === "destructive"
      ? "bg-destructive"
      : tone === "muted"
        ? "bg-muted-foreground"
        : "bg-success"
    : "bg-border";
  return (
    <div className="flex gap-3 py-1.5">
      <div className="flex flex-col items-center">
        <span className={`mt-1.5 size-2 rounded-full ${dot}`} />
        <span className="w-px flex-1 bg-border/60" />
      </div>
      <div className="pb-3">
        <p className="text-sm">{label}</p>
        <p className="text-xs text-muted-foreground">{at ? fmtTime(at) : "—"}</p>
      </div>
    </div>
  );
}