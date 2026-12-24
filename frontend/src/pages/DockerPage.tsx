import { useState } from "react";
import { Link, useParams } from "react-router-dom";
import { Activity, Boxes, RefreshCw } from "lucide-react";
import { fmtBytes, fmtEpoch, shortId } from "../lib/format";
import {
  useDockerContainers,
  useDockerInfo,
  useDockerInspect,
  useDockerStats,
  useServers,
} from "../lib/hooks";
import { useAuth } from "../stores/auth";
import { ContainerTable } from "../components/tables";
import {
  Badge,
  Button,
  Card,
  CardHeader,
  ErrorState,
  KeyValue,
  Mono,
  PageHeader,
  Select,
  Spinner,
  statusTone,
  StatusDot,
} from "../components/ui";

// Docker: daemon overview + container table for the selected server.
// Server selector makes it a multi-server product page; the API is
// per-server anyway (docker ops are scoped tasks).

export function DockerPage() {
  const servers = useServers();
  const list = servers.data ?? [];
  const [serverId, setServerId] = useState<string>("");
  const effective = serverId || list.find((s) => s.status === "online")?.id || list[0]?.id || "";

  return (
    <div className="space-y-6">
      <PageHeader
        title="Docker"
        description="Daemon 状态与容器管理 — 每个操作都是 scoped task，经 rootd 落到真实 Docker Daemon"
        actions={
          <Select value={effective} onChange={(e) => setServerId(e.target.value)} className="w-56">
            {list.length === 0 && <option value="">暂无服务器</option>}
            {list.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}（{s.status}）
              </option>
            ))}
          </Select>
        }
      />
      {effective ? (
        <DockerServerView serverId={effective} />
      ) : (
        <Card>
          <div className="p-5">
            <ErrorState error={new Error("暂无服务器")} />
          </div>
        </Card>
      )}
    </div>
  );
}

function DockerServerView({ serverId }: { serverId: string }) {
  const can = useAuth((s) => s.can);
  const info = useDockerInfo(serverId);
  const containers = useDockerContainers(serverId);
  const d = info.data;

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-4 md:grid-cols-4">
        <DaemonStat
          icon={<Activity size={15} />}
          label="Daemon"
          value={d ? (d.daemonUp ? "up" : "down") : info.isLoading ? "…" : "—"}
          tone={d?.daemonUp ? "success" : d ? "destructive" : undefined}
        />
        <DaemonStat icon={<Boxes size={15} />} label="Version" value={d?.version ?? "—"} />
        <DaemonStat
          icon={<Boxes size={15} />}
          label="Containers"
          value={d ? `${d.containersRunning} / ${d.containersTotal}` : "—"}
          hint="running / total"
        />
        <DaemonStat icon={<Boxes size={15} />} label="Images" value={d?.images ?? "—"} hint={`driver ${d?.driver ?? "—"}`} />
      </div>

      {info.isError && (
        <Card>
          <CardHeader title="Docker Daemon" />
          <ErrorState error={info.error} onRetry={() => void info.refetch()} />
        </Card>
      )}

      <ContainerTable
        serverId={serverId}
        containers={containers.data}
        isLoading={containers.isLoading}
        error={containers.error}
        onRetry={() => void containers.refetch()}
        canAdmin={can("docker:admin")}
      />
    </div>
  );
}

function DaemonStat({
  icon,
  label,
  value,
  hint,
  tone,
}: {
  icon: React.ReactNode;
  label: string;
  value: string;
  hint?: string;
  tone?: "success" | "destructive";
}) {
  return (
    <Card className="p-4">
      <div className="flex items-center gap-2 text-xs uppercase tracking-wider text-muted-foreground">
        {icon}
        {label}
      </div>
      <p
        className={`mt-2 text-xl font-semibold tabular-nums ${
          tone === "success" ? "text-success" : tone === "destructive" ? "text-destructive" : ""
        }`}
      >
        {value}
      </p>
      {hint && <p className="mt-0.5 text-xs text-muted-text">{hint}</p>}
    </Card>
  );
}

// ---- Container detail (own route) -------------------------------------------------

export function ContainerDetailPage() {
  const { id, target } = useParams<{ id: string; target: string }>();
  const can = useAuth((s) => s.can);
  const servers = useServers();
  const server = servers.data?.find((s) => s.id === id);
  const inspect = useDockerInspectSafe(id, target);
  const stats = useDockerStatsSafe(id, target);

  const d = inspect.data;

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center gap-3">
        <Link
          to={`/servers/${id}`}
          className="rounded p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground"
          aria-label="返回"
        >
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75">
            <path d="M19 12H5M12 19l-7-7 7-7" />
          </svg>
        </Link>
        <h1 className="text-lg font-semibold">{target}</h1>
        {d && (
          <span className="flex items-center gap-2">
            <StatusDot status={d.state} />
            <Badge tone={statusTone(d.state)}>{d.state}</Badge>
          </span>
        )}
        <span className="ml-auto flex items-center gap-2 text-xs text-muted-text">
          {server && <Link to={`/servers/${id}`} className="hover:text-primary">{server.name}</Link>}
          <span>·</span>
          <Mono>{shortId(id ?? "")}</Mono>
        </span>
      </div>

      {inspect.isError && (
        <Card>
          <ErrorState error={inspect.error} onRetry={() => void inspect.refetch()} />
        </Card>
      )}
      {inspect.isLoading && (
        <Card>
          <div className="flex items-center gap-3 p-5 text-sm text-muted-foreground">
            <Spinner /> 读取 inspect…
          </div>
        </Card>
      )}

      {d && (
        <>
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
            <Card className="lg:col-span-2">
              <CardHeader title="基本信息" />
              <div className="grid grid-cols-1 px-5 py-3 sm:grid-cols-2">
                <KeyValue k="容器 ID" v={<Mono>{d.id}</Mono>} />
                <KeyValue k="镜像" v={<Mono>{d.image}</Mono>} />
                <KeyValue k="Image ID" v={<Mono>{d.imageId?.slice(0, 19) ?? "—"}</Mono>} />
                <KeyValue k="Platform" v={d.platform || "—"} />
                <KeyValue k="Created" v={fmtEpoch(d.created)} />
                <KeyValue k="Started" v={d.startedAt && d.startedAt !== "0" ? fmtEpoch(d.startedAt) : "—"} />
                <KeyValue k="Finished" v={d.finishedAt && d.finishedAt !== "0" ? fmtEpoch(d.finishedAt) : "—"} />
                <KeyValue k="Exit Code" v={d.exitCode ?? "0"} />
                <KeyValue k="Restart Policy" v={d.restartPolicy || "—"} />
                <KeyValue k="Working Dir" v={<Mono>{d.workingDir || "—"}</Mono>} />
                <KeyValue k="Ports" v={d.ports?.length ? d.ports.join(", ") : "—"} />
              </div>
            </Card>

            <Card>
              <CardHeader
                title="实时统计"
                action={
                  <Button variant="ghost" size="sm" onClick={() => void stats.refetch()} disabled={stats.isFetching}>
                    <RefreshCw size={13} className={stats.isFetching ? "animate-spin" : ""} />
                  </Button>
                }
              />
              <div className="px-5 py-3">
                {stats.data ? (
                  <>
                    <KeyValue k="CPU" v={`${(stats.data.cpuPct ?? 0).toFixed(2)}%`} />
                    <KeyValue
                      k="内存"
                      v={`${fmtBytes(Number(stats.data.memUsageBytes ?? 0))}${
                        Number(stats.data.memLimitBytes ?? 0) > 0
                          ? ` / ${fmtBytes(Number(stats.data.memLimitBytes))}`
                          : ""
                      }`}
                    />
                    <KeyValue k="内存 %" v={`${(stats.data.memPct ?? 0).toFixed(2)}%`} />
                    <KeyValue k="PIDs" v={stats.data.pids ?? "0"} />
                  </>
                ) : stats.isLoading ? (
                  <p className="py-3 text-sm text-muted-foreground">读取中…</p>
                ) : (
                  <ErrorState error={stats.error} onRetry={() => void stats.refetch()} compact />
                )}
                <p className="mt-3 text-xs text-muted-text">
                  stats 为一次性采样（每 10s 刷新），非历史曲线。已停止的容器无 CPU/内存
                  采样，显示为 0。
                </p>
              </div>
            </Card>
          </div>

          <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
            <Card>
              <CardHeader title={`Mounts（${d.mounts?.length ?? 0}）`} />
              {(d.mounts ?? []).length === 0 ? (
                <p className="px-5 py-4 text-sm text-muted-foreground">无挂载</p>
              ) : (
                <div className="px-5 py-2">
                  {(d.mounts ?? []).map((m, i) => (
                    <div key={i} className="border-b border-border/60 py-2.5 text-sm last:border-0">
                      <div className="flex items-center gap-2">
                        <Badge tone="muted">{m.type}</Badge>
                        <Mono className="text-secondary-foreground">{m.destination}</Mono>
                        {m.mode && <span className="text-xs text-muted-text">{m.mode}</span>}
                      </div>
                      {m.source && <Mono className="mt-1 block break-all">{m.source}</Mono>}
                      {m.name && <Mono className="mt-0.5 block break-all text-muted-text">vol {m.name}</Mono>}
                    </div>
                  ))}
                </div>
              )}
            </Card>

            <Card>
              <CardHeader title={`Networks（${d.networks?.length ?? 0}）`} />
              {(d.networks ?? []).length === 0 ? (
                <p className="px-5 py-4 text-sm text-muted-foreground">无网络</p>
              ) : (
                <div className="px-5 py-2">
                  {(d.networks ?? []).map((n) => (
                    <div key={n.name} className="border-b border-border/60 py-2.5 text-sm last:border-0">
                      <div className="flex items-center gap-2">
                        <Badge tone="accent">{n.name}</Badge>
                        {n.ipAddress && <Mono className="text-secondary-foreground">{n.ipAddress}</Mono>}
                      </div>
                      {n.networkId && <Mono className="mt-1 block break-all text-muted-text">{n.networkId.slice(0, 12)}</Mono>}
                    </div>
                  ))}
                </div>
              )}
            </Card>
          </div>

          <p className="text-xs text-muted-text">
            Inspect DTO 为 M2.1 白名单 15 键（Config.Env / Labels / Cmd / Args / Entrypoint 不在其中——
            敏感信息在 rootd 侧被裁剪，UI 如实展示 DTO 字段）。
            {can("docker:admin") ? " 管理操作在列表页菜单中。" : " 只读权限（docker:read），无管理操作。"}
          </p>
        </>
      )}
    </div>
  );
}

function useDockerInspectSafe(id: string | undefined, target: string | undefined) {
  return useDockerInspect(id, target ? decodeURIComponent(target) : undefined);
}
function useDockerStatsSafe(id: string | undefined, target: string | undefined) {
  return useDockerStats(id, target ? decodeURIComponent(target) : undefined);
}