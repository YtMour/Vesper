import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import {
  ChevronDown,
  ChevronRight,
  Play,
  RefreshCw,
  RotateCw,
  Square,
} from "lucide-react";
import { errMessage } from "../lib/api";
import { containerState, resultLabel, statusLabel } from "../lib/format";
import { fmtAgo, fmtBytes, fmtTimeShort, shortId, taskActive } from "../lib/format";
import {
  useCancelTask,
  useDockerAction,
  type DockerAction,
} from "../lib/hooks";
import type { AuditLog, DockerContainer, Server, Task } from "../lib/types";
import { useAuth } from "../stores/auth";
import { useUi } from "../stores/ui";
import {
  Badge,
  Button,
  Card,
  CardHeader,
  ConfirmDialog,
  EmptyState,
  ErrorState,
  LoadingRow,
  Menu,
  Mono,
  statusTone,
  StatusDot,
  Table,
  Td,
  Th,
  Tr,
} from "./ui";

// Shared tables used by the standalone pages and the server-detail tabs.
// Action buttons gate on permissions (docker:admin / tasks:cancel) AND the
// backend re-checks — the frontend gate is UX only (productization §5.4).

// ---- Docker container table ------------------------------------------------------

export function ContainerTable({
  serverId,
  containers,
  isLoading,
  error,
  onRetry,
  canAdmin,
}: {
  serverId: string;
  containers: DockerContainer[] | undefined;
  isLoading: boolean;
  error: unknown;
  onRetry: () => void;
  canAdmin: boolean;
}) {
  const toast = useUi((s) => s.toast);
  const action = useDockerAction(serverId);
  const [confirm, setConfirm] = useState<{ action: DockerAction; target: string } | null>(null);

  const runAction = () => {
    if (!confirm) return;
    const { action: act, target } = confirm;
    action.mutate(
      { action: act, target },
      {
        onSuccess: (r) => {
          toast(
            `${act} ${target} ${r.already ? "（已是目标状态）" : "成功"}`,
            "success",
            `state: ${r.state}`,
          );
          setConfirm(null);
        },
        onError: (e) => {
          toast(`${act} ${target} 失败`, "error", errMessage(e));
        },
      },
    );
  };

  if (error) {
    return (
      <Card>
        <CardHeader title="容器" />
        <ErrorState error={error} onRetry={onRetry} />
      </Card>
    );
  }

  return (
    <Card>
      <CardHeader
        title={`容器（${containers?.length ?? 0}）`}
        action={
          <Button variant="ghost" size="sm" onClick={onRetry} disabled={isLoading}>
            <RefreshCw size={13} className={isLoading ? "animate-spin" : ""} />
            刷新
          </Button>
        }
      />
      <Table>
        <thead>
          <Tr className="border-b border-border">
            <Th>状态</Th>
            <Th>名称</Th>
            <Th>镜像</Th>
            <Th>ID</Th>
            <Th>端口</Th>
            <Th>创建</Th>
            {canAdmin && <Th className="text-right">操作</Th>}
          </Tr>
        </thead>
        <tbody>
          {(containers ?? []).map((c) => {
            const name = c.names?.[0]?.replace(/^\//, "") ?? c.containerId.slice(0, 12);
            const ports = (c.ports ?? [])
              .filter((p) => p.PublicPort)
              .map((p) => `${p.IP ? `${p.IP}:` : ""}${p.PublicPort}→${p.PrivatePort}`)
              .join(", ");
            return (
              <Tr key={c.containerId} className="hover:bg-muted/40">
                <Td>
                  <span className="flex items-center gap-2">
                    <StatusDot status={c.state} />
                    <span className="text-xs text-secondary-text">{containerState(c.state)}</span>
                  </span>
                </Td>
                <Td>
                  <Link
                    to={`/servers/${serverId}/containers/${encodeURIComponent(name)}`}
                    className="font-medium text-foreground hover:text-primary"
                  >
                    {name}
                  </Link>
                </Td>
                <Td>
                  <Mono>{c.image}</Mono>
                </Td>
                <Td>
                  <Mono>{c.containerId.slice(0, 12)}</Mono>
                </Td>
                <Td className="text-xs text-muted-foreground">{ports || "—"}</Td>
                <Td className="text-xs text-muted-foreground">{fmtAgo(new Date(c.created * 1000).toISOString())}</Td>
                {canAdmin && (
                  <Td className="text-right">
                    <Menu
                      align="right"
                      trigger={
                        <Button variant="ghost" size="sm" aria-label={`操作 ${name}`}>
                          操作 <ChevronDown size={12} />
                        </Button>
                      }
                      items={[
                        {
                          label: "启动",
                          icon: <Play size={13} />,
                          onClick: () => setConfirm({ action: "start", target: name }),
                        },
                        {
                          label: "停止",
                          icon: <Square size={13} />,
                          onClick: () => setConfirm({ action: "stop", target: name }),
                        },
                        {
                          label: "重启",
                          icon: <RotateCw size={13} />,
                          onClick: () => setConfirm({ action: "restart", target: name }),
                        },
                      ]}
                    />
                  </Td>
                )}
              </Tr>
            );
          })}
          {isLoading && (containers ?? []).length === 0 && (
            <LoadingRow colSpan={canAdmin ? 7 : 6} label="读取容器列表…" />
          )}
          {(containers ?? []).length === 0 && !isLoading && (
            <Tr>
              <Td colSpan={canAdmin ? 7 : 6}>
                <EmptyState title="暂无容器" hint="该服务器上还没有 Docker 容器" />
              </Td>
            </Tr>
          )}
        </tbody>
      </Table>

      <ConfirmDialog
        open={!!confirm}
        onClose={() => setConfirm(null)}
        onConfirm={runAction}
        busy={action.isPending}
        tone={confirm?.action === "start" ? "primary" : "danger"}
        title={`${confirm?.action === "start" ? "启动" : confirm?.action === "stop" ? "停止" : "重启"}容器`}
        confirmLabel={confirm?.action === "start" ? "启动" : confirm?.action === "stop" ? "停止" : "重启"}
        description={
          <>
            对容器 <Mono className="text-secondary-foreground">{confirm?.target}</Mono> 执行{" "}
            <Mono className="text-secondary-foreground">{confirm?.action}</Mono>。
            {confirm?.action !== "start" && " 运行中的进程将收到终止信号。"}
            <span className="mt-2 block text-xs text-muted-text">
              执行链路：Web → Central → Agent → rootd → Docker Daemon，全程审计。
            </span>
          </>
        }
      />
    </Card>
  );
}

// ---- Task table ---------------------------------------------------------------------

export function TaskTable({
  tasks,
  servers,
  isLoading,
  error,
  onRetry,
  showServer = true,
}: {
  tasks: Task[] | undefined;
  servers?: Server[];
  isLoading: boolean;
  error: unknown;
  onRetry: () => void;
  showServer?: boolean;
}) {
  const can = useAuth((s) => s.can);
  const cancel = useCancelTask();
  const toast = useUi((s) => s.toast);
  const [cancelId, setCancelId] = useState<string | null>(null);

  const serverName = (id: string | null) =>
    id ? servers?.find((s) => s.id === id)?.name ?? shortId(id) : "系统";

  const doCancel = () => {
    if (!cancelId) return;
    cancel.mutate(cancelId, {
      onSuccess: () => {
        toast("任务已取消", "success");
        setCancelId(null);
      },
      onError: (e) => toast("取消失败", "error", errMessage(e)),
    });
  };

  if (error) {
    return (
      <Card>
        <CardHeader title="任务" />
        <ErrorState error={error} onRetry={onRetry} />
      </Card>
    );
  }

  return (
    <Card>
      <CardHeader title={`任务（${tasks?.length ?? 0}）`} />
      <Table>
        <thead>
          <Tr className="border-b border-border">
            <Th>状态</Th>
            <Th>操作</Th>
            {showServer && <Th>服务器</Th>}
            <Th>任务 ID</Th>
            <Th>创建</Th>
            <Th>开始</Th>
            <Th>结束</Th>
            <Th className="text-right"> </Th>
          </Tr>
        </thead>
        <tbody>
          {(tasks ?? []).map((t) => (
            <Tr key={t.id} className="hover:bg-muted/40">
              <Td>
                <span className="flex items-center gap-2">
                  <StatusDot status={t.status} />
                  <Badge tone={statusTone(t.status)}>{statusLabel(t.status)}</Badge>
                </span>
              </Td>
              <Td>
                <Mono>{t.op}</Mono>
                {t.risk && t.risk !== "read" && (
                  <Badge tone={t.risk === "destructive" ? "destructive" : "warning"} className="ml-2">
                    {t.risk === "destructive" ? "破坏性" : "写入"}
                  </Badge>
                )}
              </Td>
              {showServer && <Td className="text-xs text-secondary-text">{serverName(t.scope_server_id)}</Td>}
              <Td>
                <Link to={`/tasks/${t.id}`} className="text-xs text-primary hover:underline">
                  <Mono>{shortId(t.id)}</Mono>
                </Link>
              </Td>
              <Td className="text-xs text-muted-foreground" title={fmtTimeShort(t.created_at)}>{fmtAgo(t.created_at)}</Td>
              <Td className="text-xs text-muted-foreground" title={fmtTimeShort(t.started_at)}>{fmtAgo(t.started_at)}</Td>
              <Td className="text-xs text-muted-foreground" title={fmtTimeShort(t.finished_at)}>{fmtAgo(t.finished_at)}</Td>
              <Td className="text-right">
                {can("tasks:cancel") && taskActive(t.status) ? (
                  <Button
                    variant="ghost"
                    size="sm"
                    className="text-destructive"
                    onClick={() => setCancelId(t.id)}
                  >
                    取消
                  </Button>
                ) : (
                  <Link to={`/tasks/${t.id}`} className="text-xs text-primary hover:underline">
                    详情
                  </Link>
                )}
              </Td>
            </Tr>
          ))}
          {isLoading && (tasks ?? []).length === 0 && (
            <LoadingRow colSpan={showServer ? 8 : 7} label="读取任务列表…" />
          )}
          {(tasks ?? []).length === 0 && !isLoading && (
            <Tr>
              <Td colSpan={showServer ? 8 : 7}>
                <EmptyState title="暂无任务" hint="Docker 操作与派发的任务都会出现在这里" />
              </Td>
            </Tr>
          )}
        </tbody>
      </Table>

      <ConfirmDialog
        open={!!cancelId}
        onClose={() => setCancelId(null)}
        onConfirm={doCancel}
        busy={cancel.isPending}
        title="取消任务"
        confirmLabel="取消任务"
        description={
          <>
            取消任务 <Mono className="text-secondary-foreground">{cancelId && shortId(cancelId)}</Mono>？
            已进入执行阶段的任务可能无法回滚。
          </>
        }
      />
    </Card>
  );
}

// ---- Audit table ----------------------------------------------------------------------

export function AuditTable({
  items,
  servers,
  isLoading,
  error,
  onRetry,
}: {
  items: AuditLog[] | undefined;
  servers?: Server[];
  isLoading: boolean;
  error: unknown;
  onRetry: () => void;
}) {
  const [expanded, setExpanded] = useState<string | null>(null);
  const serverName = (id: string | null) =>
    id ? servers?.find((s) => s.id === id)?.name ?? shortId(id) : "—";

  if (error) {
    return (
      <Card>
        <CardHeader title="审计" />
        <ErrorState error={error} onRetry={onRetry} />
      </Card>
    );
  }

  return (
    <Card>
      <CardHeader title={`记录（${items?.length ?? 0}）`} />
      <Table>
        <thead>
          <Tr className="border-b border-border">
            <Th> </Th>
            <Th>时间</Th>
            <Th>操作者</Th>
            <Th>动作</Th>
            <Th>来源</Th>
            <Th>服务器</Th>
            <Th>结果</Th>
          </Tr>
        </thead>
        <tbody>
          {(items ?? []).map((a) => (
            <AuditRow
              key={a.id}
              a={a}
              serverName={serverName(a.server_id)}
              expanded={expanded === a.id}
              onToggle={() => setExpanded(expanded === a.id ? null : a.id)}
            />
          ))}
          {isLoading && (items ?? []).length === 0 && (
            <LoadingRow colSpan={7} label="读取审计日志…" />
          )}
          {(items ?? []).length === 0 && !isLoading && (
            <Tr>
              <Td colSpan={7}>
                <EmptyState title="暂无审计记录" />
              </Td>
            </Tr>
          )}
        </tbody>
      </Table>
    </Card>
  );
}

function AuditRow({
  a,
  serverName,
  expanded,
  onToggle,
}: {
  a: AuditLog;
  serverName: string;
  expanded: boolean;
  onToggle: () => void;
}) {
  return (
    <>
      <Tr className="cursor-pointer hover:bg-muted/40" onClick={onToggle}>
        <Td className="w-8 pr-0 text-muted-text">
          {expanded ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
        </Td>
        <Td className="whitespace-nowrap text-xs text-muted-foreground" title={fmtTimeShort(a.ts)}>{fmtAgo(a.ts)}</Td>
        <Td>
          <Mono>{a.actor_name || a.actor_type}</Mono>
        </Td>
        <Td>
          <Mono>{a.action}</Mono>
        </Td>
        <Td>
          <Badge tone={a.source === "rest" || a.source === "web" ? "accent" : "muted"}>{a.source}</Badge>
        </Td>
        <Td className="text-xs text-secondary-text">{serverName}</Td>
        <Td>
          <span className="flex items-center gap-2">
            <StatusDot status={a.result} />
            <Badge tone={a.result === "success" ? "success" : a.result === "denied" ? "warning" : "destructive"}>
              {resultLabel(a.result)}
            </Badge>
          </span>
        </Td>
      </Tr>
      {expanded && (
        <Tr className="bg-elevated/40">
          <Td colSpan={7} className="py-3">
            <dl className="grid grid-cols-1 gap-x-8 gap-y-1.5 text-xs sm:grid-cols-2 lg:grid-cols-3">
              <Detail k="记录 ID" v={a.id} mono />
              <Detail k="时间" v={fmtTimeShort(a.ts)} />
              <Detail k="Actor" v={`${a.actor_name || a.actor_type} · ${a.actor_ip}`} mono />
              <Detail k="Action" v={a.action} mono />
              <Detail k="Source" v={a.source} />
              <Detail k="服务器" v={serverName} />
              <Detail k="结果" v={a.result} />
              <Detail k="耗时" v={`${a.duration_ms}ms`} />
              <Detail k="Correlation" v={a.correlation_id || "—"} mono />
              {a.error && <Detail k="错误" v={a.error} mono />}
              {!!a.target && Object.keys(a.target as object).length > 0 && (
                <Detail k="Target" v={JSON.stringify(a.target)} mono />
              )}
              {!!a.params_redacted && Object.keys(a.params_redacted as object).length > 0 && (
                <Detail k="参数（脱敏）" v={JSON.stringify(a.params_redacted)} mono />
              )}
            </dl>
          </Td>
        </Tr>
      )}
    </>
  );
}

function Detail({ k, v, mono }: { k: string; v: string; mono?: boolean }) {
  return (
    <div className="flex gap-2">
      <dt className="w-24 shrink-0 text-muted-text">{k}</dt>
      <dd className={`min-w-0 break-all ${mono ? "font-mono" : ""}`}>{v}</dd>
    </div>
  );
}