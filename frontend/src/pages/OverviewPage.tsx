import { Link } from "react-router-dom";
import { useQueries } from "@tanstack/react-query";
import { Cpu, HardDrive, MemoryStick } from "lucide-react";
import { fmtAgo, fmtBytes } from "../lib/format";
import {
  pickMetric,
  useAgents,
  useAudit,
  useDockerInfo,
  useMetrics,
  useServers,
  useTasks,
} from "../lib/hooks";
import type { DockerInfo } from "../lib/types";
import { useAuth } from "../stores/auth";
import { Donut, Meter } from "../components/charts";
import {
  Badge,
  Card,
  CardHeader,
  EmptyState,
  Mono,
  PageHeader,
  StatCard,
  statusTone,
  StatusDot,
  Table,
  Td,
  Th,
  Tr,
  Unavailable,
} from "../components/ui";

// Overview: the landing page. Every number comes from a real endpoint;
// metrics without a backend sample render an explicit unavailable state
// (productization §5.1 — no random fill, no fake charts).

export function OverviewPage() {
  const can = useAuth((s) => s.can);
  const servers = useServers();
  const agents = useAgents();
  const tasks = useTasks({ limit: 200 });
  const audit = useAudit({ limit: 6 });

  const list = servers.data ?? [];
  const online = list.filter((s) => s.status === "online");
  const agentList = agents.data ?? [];
  const taskList = tasks.data ?? [];
  const pending = taskList.filter((t) => ["pending", "dispatched", "running"].includes(t.status)).length;
  const failed = taskList.filter((t) => ["failed", "expired"].includes(t.status)).length;

  // Running containers: sum docker.info across online servers (docker:read).
  // useQueries keeps the hook count legal for a dynamic server list.
  const canDocker = can("docker:read");
  const dockerInfoTargets = canDocker ? online.slice(0, 8) : [];
  const dockerQueries = useQueries({
    queries: dockerInfoTargets.map((s) => ({
      queryKey: ["docker", "info", s.id],
      queryFn: async () => {
        const r = await fetch(`/api/v1/servers/${s.id}/docker/info`, { credentials: "include" });
        if (!r.ok) throw new Error(`docker.info ${r.status}`);
        const body = (await r.json()) as { status: string; result?: DockerInfo };
        if (body.status !== "succeeded" || !body.result) throw new Error("docker.info failed");
        return body.result;
      },
      retry: 1,
      staleTime: 30_000,
    })),
  });
  const dockerLoaded = dockerQueries.length > 0 && dockerQueries.every((q) => q.data !== undefined);
  const runningContainers = dockerQueries.reduce((a, q) => a + Number(q.data?.containersRunning ?? 0), 0);

  return (
    <div className="space-y-6">
      <PageHeader
        title="总览"
        description="Vesper 控制平面实时状态 — 数据来自 Central REST 与 Agent 指标"
      />

      <div className="grid grid-cols-2 gap-4 md:grid-cols-3 xl:grid-cols-6">
        <StatCard label="Total Servers" value={servers.data === undefined ? "…" : list.length} />
        <StatCard label="Online" value={online.length || "—"} tone="success" to="/servers" />
        <StatCard
          label="Offline"
          value={list.length - online.length || "—"}
          tone={list.length > online.length ? "warning" : undefined}
          to="/servers"
        />
        <StatCard
          label="Running Containers"
          value={
            !canDocker ? "—" : dockerTargetsNone(online) ? "0" : dockerLoaded ? runningContainers : "…"
          }
          tone="accent"
          hint={canDocker ? (dockerLoaded ? `来自 ${online.length} 台在线服务器` : "读取中") : undefined}
          to="/docker"
        />
        <StatCard
          label="Pending Tasks"
          value={tasks.data === undefined ? "…" : pending}
          tone={pending ? "warning" : undefined}
          to="/tasks"
        />
        <StatCard
          label="Failed Tasks"
          value={tasks.data === undefined ? "…" : failed}
          tone={failed ? "destructive" : undefined}
          to="/tasks"
        />
      </div>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
        <Card>
          <CardHeader title="Server 状态分布" />
          <div className="p-5">
            <Donut
              segments={[
                { label: "Online", value: online.length, tone: "success" },
                { label: "Offline", value: list.filter((s) => s.status === "offline").length, tone: "muted" },
                { label: "Degraded", value: list.filter((s) => s.status === "degraded").length, tone: "warning" },
              ]}
              center={
                <>
                  <span className="text-2xl font-semibold tabular-nums">{list.length}</span>
                  <span className="text-[10px] uppercase tracking-wider text-muted-text">servers</span>
                </>
              }
            />
          </div>
        </Card>

        <Card className="lg:col-span-2">
          <CardHeader
            title="资源使用"
            action={
              online.length > 0 ? (
                <span className="text-xs text-muted-text">
                  首台在线服务器 ·{" "}
                  <Link to={`/servers/${online[0].id}`} className="text-primary hover:underline">
                    {online[0].name}
                  </Link>
                </span>
              ) : undefined
            }
          />
          <div className="p-5">
            {online.length === 0 ? (
              <EmptyState title="无在线服务器" hint="Agent 上线后展示负载 / 内存 / 磁盘" />
            ) : (
              <ResourceMeters serverId={online[0].id} />
            )}
          </div>
        </Card>
      </div>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader
            title="最近任务"
            action={
              <Link to="/tasks" className="text-xs text-primary hover:underline">
                全部 →
              </Link>
            }
          />
          <Table>
            <thead>
              <Tr className="border-b border-border">
                <Th>状态</Th>
                <Th>Op</Th>
                <Th>时间</Th>
              </Tr>
            </thead>
            <tbody>
              {taskList.slice(0, 6).map((t) => (
                <Tr key={t.id} className="hover:bg-muted/40">
                  <Td>
                    <span className="flex items-center gap-2">
                      <StatusDot status={t.status} />
                      <Badge tone={statusTone(t.status)}>{t.status}</Badge>
                    </span>
                  </Td>
                  <Td>
                    <Link to={`/tasks/${t.id}`} className="hover:text-primary">
                      <Mono>{t.op}</Mono>
                    </Link>
                  </Td>
                  <Td className="text-xs text-muted-foreground">{fmtAgo(t.created_at)}</Td>
                </Tr>
              ))}
              {taskList.length === 0 && (
                <Tr>
                  <Td colSpan={3}>
                    <EmptyState title="暂无任务" />
                  </Td>
                </Tr>
              )}
            </tbody>
          </Table>
        </Card>

        <Card>
          <CardHeader
            title="最近审计"
            action={
              <Link to="/audit" className="text-xs text-primary hover:underline">
                全部 →
              </Link>
            }
          />
          <Table>
            <thead>
              <Tr className="border-b border-border">
                <Th>Actor</Th>
                <Th>Action</Th>
                <Th>结果</Th>
                <Th>时间</Th>
              </Tr>
            </thead>
            <tbody>
              {(audit.data ?? []).slice(0, 6).map((a) => (
                <Tr key={a.id} className="hover:bg-muted/40">
                  <Td>
                    <Mono>{a.actor_name || a.actor_type}</Mono>
                  </Td>
                  <Td>
                    <Mono>{a.action}</Mono>
                  </Td>
                  <Td>
                    <Badge tone={a.result === "success" ? "success" : "destructive"}>{a.result}</Badge>
                  </Td>
                  <Td className="text-xs text-muted-foreground">{fmtAgo(a.ts)}</Td>
                </Tr>
              ))}
              {(audit.data ?? []).length === 0 && (
                <Tr>
                  <Td colSpan={4}>
                    <EmptyState title="暂无审计记录" />
                  </Td>
                </Tr>
              )}
            </tbody>
          </Table>
        </Card>
      </div>

      <Card>
        <CardHeader title="Server Health" />
        <Table>
          <thead>
            <Tr className="border-b border-border">
              <Th>服务器</Th>
              <Th>状态</Th>
              <Th>Agent</Th>
              <Th>最后心跳</Th>
              <Th>系统</Th>
            </Tr>
          </thead>
          <tbody>
            {list.map((s) => {
              const agent = agentList.find((a) => a.server_id === s.id);
              return (
                <Tr key={s.id} className="hover:bg-muted/40">
                  <Td>
                    <Link to={`/servers/${s.id}`} className="font-medium hover:text-primary">
                      {s.name}
                    </Link>
                  </Td>
                  <Td>
                    <span className="flex items-center gap-2">
                      <StatusDot status={s.status} />
                      <Badge tone={statusTone(s.status)}>{s.status}</Badge>
                    </span>
                  </Td>
                  <Td>
                    {agent ? (
                      <span className="flex items-center gap-2">
                        <StatusDot status={agent.status} />
                        <span className="text-xs text-secondary-text">{agent.status}</span>
                      </span>
                    ) : (
                      <Unavailable label="Agent" />
                    )}
                  </Td>
                  <Td className="text-xs text-muted-foreground">{fmtAgo(agent?.last_heartbeat_at)}</Td>
                  <Td className="text-xs text-muted-foreground">
                    {s.os_pretty || "—"} {s.kernel && <Mono>· {s.kernel}</Mono>}
                  </Td>
                </Tr>
              );
            })}
            {list.length === 0 && (
              <Tr>
                <Td colSpan={5}>
                  <EmptyState title="暂无服务器" hint="在服务器页面添加第一台" />
                </Td>
              </Tr>
            )}
          </tbody>
        </Table>
      </Card>
    </div>
  );
}

function dockerTargetsNone(online: { status: string }[]): boolean {
  return online.length === 0;
}

function ResourceMeters({ serverId }: { serverId: string }) {
  const metrics = useMetrics(serverId);
  const samples = metrics.data;
  const memPct = pickMetric(samples, "mem.used_pct");
  const diskPct = pickMetric(samples, "disk.used_pct");
  const load1 = pickMetric(samples, "load.load1");
  const memUsed = pickMetric(samples, "mem.used_bytes");
  const memTotal = pickMetric(samples, "mem.total_bytes");
  const diskUsed = pickMetric(samples, "disk.used_bytes");
  const diskTotal = pickMetric(samples, "disk.total_bytes");

  if (metrics.isLoading) {
    return <p className="py-6 text-center text-sm text-muted-foreground">读取指标…</p>;
  }
  if (memPct === null && diskPct === null && load1 === null) {
    return (
      <EmptyState
        title="指标暂无数据"
        hint="Agent 每 15s 上报一次；采样到达后此处显示真实使用率"
      />
    );
  }

  return (
    <div className="grid grid-cols-1 gap-5 sm:grid-cols-3">
      <Meter
        label={
          <span className="flex items-center gap-1.5">
            <MemoryStick size={13} /> 内存
          </span>
        }
        pct={memPct}
        value={memUsed !== null && memTotal !== null ? `${fmtBytes(memUsed)} / ${fmtBytes(memTotal)}` : undefined}
      />
      <Meter
        label={
          <span className="flex items-center gap-1.5">
            <HardDrive size={13} /> 磁盘 /
          </span>
        }
        pct={diskPct}
        value={diskUsed !== null && diskTotal !== null ? `${fmtBytes(diskUsed)} / ${fmtBytes(diskTotal)}` : undefined}
      />
      <Meter
        label={
          <span className="flex items-center gap-1.5">
            <Cpu size={13} /> 负载 Load 1m
          </span>
        }
        pct={load1 === null ? undefined : Math.min(100, (load1 / 4) * 100)}
        display={load1 === null ? "—" : load1.toFixed(2)}
        value="1 分钟平均负载（后端无 CPU% 采样指标，如实展示）"
      />
    </div>
  );
}