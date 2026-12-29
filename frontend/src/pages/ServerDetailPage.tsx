import { useState } from "react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { ArrowLeft } from "lucide-react";
import { errMessage } from "../lib/api";
import {
  fmtAgo,
  fmtBytes,
  fmtEpoch,
  fmtTime,
  shortId,
  statusLabel,
} from "../lib/format";
import { pickMetric, useAudit, useDockerContainers, useMetrics, useServer, useServers, useTasks } from "../lib/hooks";
import type { Agent, Server } from "../lib/types";
import { useAuth } from "../stores/auth";
import { Meter } from "../components/charts";
import { AuditTable, ContainerTable, TaskTable } from "../components/tables";
import {
  Badge,
  Card,
  CardHeader,
  EmptyState,
  ErrorState,
  KeyValue,
  Mono,
  statusTone,
  StatusDot,
  Table,
  Tabs,
  Td,
  Th,
  Tr,
  Unavailable,
} from "../components/ui";

// Server detail: five tabs, all fed by real endpoints. Tasks/Audit tabs are
// server-scoped through the existing query params (no client-side scope
// widening — productization §5.3).

const TAB_IDS = ["overview", "docker", "tasks", "audit", "system"] as const;

export function ServerDetailPage() {
  const { id } = useParams<{ id: string }>();
  const [params, setParams] = useSearchParams();
  const tab = TAB_IDS.includes(params.get("tab" as never) as never)
    ? (params.get("tab") as (typeof TAB_IDS)[number])
    : "overview";

  const detail = useServer(id);
  const srv = detail.data?.server;
  const agents = detail.data?.agents ?? [];

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center gap-3">
        <Link
          to="/servers"
          className="rounded p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground"
          aria-label="返回服务器列表"
        >
          <ArrowLeft size={16} />
        </Link>
        <h1 className="text-lg font-semibold">{srv?.name ?? "…"}</h1>
        {srv && (
          <span className="flex items-center gap-2 text-xs text-muted-foreground">
            <StatusDot status={srv.status} /> {statusLabel(srv.status)}
          </span>
        )}
        <Mono className="ml-auto">{id && shortId(id)}</Mono>
      </div>

      <Tabs
        tabs={[
          { id: "overview", label: "概览" },
          { id: "docker", label: "Docker" },
          { id: "tasks", label: "任务" },
          { id: "audit", label: "审计" },
          { id: "system", label: "系统" },
        ]}
        value={tab}
        onChange={(t) => setParams(t === "overview" ? {} : { tab: t })}
      />

      {detail.isError && (
        <Card>
          <ErrorState error={detail.error} onRetry={() => void detail.refetch()} />
        </Card>
      )}

      {srv && (
        <>
          {tab === "overview" && <OverviewTab srv={srv} agents={agents} serverId={id!} />}
          {tab === "docker" && <DockerTab serverId={id!} />}
          {tab === "tasks" && <TasksTab serverId={id!} />}
          {tab === "audit" && <AuditTab serverId={id!} />}
          {tab === "system" && <SystemTab srv={srv} agents={agents} serverId={id!} />}
        </>
      )}
    </div>
  );
}

function OverviewTab({ srv, agents, serverId }: { srv: Server; agents: Agent[]; serverId: string }) {
  const metrics = useMetrics(serverId);
  const memPct = pickMetric(metrics.data, "mem.used_pct");
  const diskPct = pickMetric(metrics.data, "disk.used_pct");
  const load1 = pickMetric(metrics.data, "load.load1");
  const memUsed = pickMetric(metrics.data, "mem.used_bytes");
  const memTotal = pickMetric(metrics.data, "mem.total_bytes");
  const diskUsed = pickMetric(metrics.data, "disk.used_bytes");
  const diskTotal = pickMetric(metrics.data, "disk.total_bytes");

  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
      <Card>
        <CardHeader title="系统信息" />
        <div className="px-5 py-3">
          <KeyValue k="系统" v={srv.os_pretty || "—"} />
          <KeyValue k="内核" v={<Mono>{srv.kernel || "—"}</Mono>} />
          <KeyValue k="架构" v={srv.arch || "—"} />
          <KeyValue k="CPU 核数" v={srv.cpu_cores ? String(srv.cpu_cores) : "—"} />
          <KeyValue k="内存" v={srv.mem_total_mb ? `${Math.round(srv.mem_total_mb / 1024)} GB` : "—"} />
          <KeyValue k="磁盘" v={srv.disk_total_gb ? `${srv.disk_total_gb} GB` : "—"} />
          <KeyValue k="时区" v={srv.timezone || "—"} />
          <KeyValue k="创建" v={fmtTime(srv.created_at)} />
        </div>
      </Card>

      <Card>
        <CardHeader title="Agent" />
        <div className="px-5 py-3">
          {agents.length > 0 ? (
            agents.map((a) => (
              <div key={a.id}>
                <KeyValue
                  k="状态"
                  v={
                    <span className="flex items-center gap-2">
                      <StatusDot status={a.status} />
                      <Badge tone={statusTone(a.status)}>{statusLabel(a.status)}</Badge>
                    </span>
                  }
                />
                <KeyValue k="Agent ID" v={<Mono>{a.id}</Mono>} />
                <KeyValue k="版本" v={`v${a.agent_version}`} />
                <KeyValue k="协议版本" v={String(a.protocol_version)} />
                <KeyValue k="启动时间" v={fmtTime(a.started_at)} />
                <KeyValue k="最后心跳" v={`${fmtTime(a.last_heartbeat_at)}（${fmtAgo(a.last_heartbeat_at)}）`} />
                <KeyValue k="日志序号" v={String(a.journal_seq_last)} />
              </div>
            ))
          ) : (
            <EmptyState title="尚未 enroll" hint="生成 Enrollment Token 后在目标机执行 enroll" />
          )}
        </div>
      </Card>

      <Card className="lg:col-span-2">
        <CardHeader title="资源使用（最新采样）" />
        <div className="grid grid-cols-1 gap-5 p-5 sm:grid-cols-3">
          <Meter
            label="内存"
            pct={memPct}
            value={memUsed !== null && memTotal !== null ? `${fmtBytes(memUsed)} / ${fmtBytes(memTotal)}` : undefined}
          />
          <Meter
            label="磁盘 /"
            pct={diskPct}
            value={diskUsed !== null && diskTotal !== null ? `${fmtBytes(diskUsed)} / ${fmtBytes(diskTotal)}` : undefined}
          />
          <Meter
            label="负载 Load 1m"
            pct={load1 === null ? undefined : Math.min(100, (load1 / 4) * 100)}
            display={load1 === null ? "—" : load1.toFixed(2)}
          />
        </div>
      </Card>
    </div>
  );
}

function DockerTab({ serverId }: { serverId: string }) {
  const can = useAuth((s) => s.can);
  const containers = useDockerContainers(serverId);
  return (
    <ContainerTable
      serverId={serverId}
      containers={containers.data}
      isLoading={containers.isLoading}
      error={containers.error}
      onRetry={() => void containers.refetch()}
      canAdmin={can("docker:admin")}
    />
  );
}

function TasksTab({ serverId }: { serverId: string }) {
  const tasks = useTasks({ serverId });
  return (
    <TaskTable
      tasks={tasks.data}
      isLoading={tasks.isLoading}
      error={tasks.error}
      onRetry={() => void tasks.refetch()}
      showServer={false}
    />
  );
}

function AuditTab({ serverId }: { serverId: string }) {
  const servers = useServers().data;
  const audit = useAudit({ serverId });
  return (
    <AuditTable
      items={audit.data}
      servers={servers}
      isLoading={audit.isLoading}
      error={audit.error}
      onRetry={() => void audit.refetch()}
    />
  );
}

function SystemTab({ srv, agents, serverId }: { srv: Server; agents: Agent[]; serverId: string }) {
  const metrics = useMetrics(serverId);
  const agent = agents[0];
  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
      <Card>
        <CardHeader title="服务器记录" />
        <div className="px-5 py-3">
          <KeyValue k="ID" v={<Mono>{srv.id}</Mono>} />
          <KeyValue k="状态" v={<Badge tone={statusTone(srv.status)}>{statusLabel(srv.status)}</Badge>} />
          <KeyValue k="描述" v={srv.description || "—"} />
          <KeyValue k="最后在线" v={fmtTime(srv.last_seen_at)} />
          <KeyValue k="创建者" v={srv.created_by} />
          <KeyValue k="创建时间" v={fmtTime(srv.created_at)} />
          <KeyValue k="更新时间" v={fmtTime(srv.updated_at)} />
        </div>
      </Card>
      <Card>
        <CardHeader title="Agent 运行时" />
        <div className="px-5 py-3">
          {agent ? (
            <>
              <KeyValue k="Agent ID" v={<Mono>{agent.id}</Mono>} />
              <KeyValue k="证书 ID" v={agent.current_cert_id ? <Mono>{shortId(agent.current_cert_id)}</Mono> : "—"} />
              <KeyValue k="注册" v={agent.enrollment_id ? <Mono>{shortId(agent.enrollment_id)}</Mono> : "—"} />
              <KeyValue k="能力" v={fmtCapabilities(agent.capabilities)} />
              <KeyValue k="系统启动（容器 created）" v={srv.created_at ? fmtEpoch(String(new Date(srv.created_at).getTime() / 1000)) : "—"} />
            </>
          ) : (
            <Unavailable label="Agent" />
          )}
          <p className="mt-3 text-xs text-muted-text">
            系统服务管理 API 尚未提供（M2.x 路线图）——此处如实展示已有数据，不伪造控制按钮。
          </p>
        </div>
      </Card>
      <Card className="lg:col-span-2">
        <CardHeader title="最新指标采样（近 1h 每指标最新值）" />
        {metrics.isLoading ? (
          <p className="p-5 text-sm text-muted-foreground">读取中…</p>
        ) : (metrics.data ?? []).length === 0 ? (
          <EmptyState title="暂无指标" hint="Agent 上线并上报后出现" />
        ) : (
          <Table>
            <thead>
              <Tr className="border-b border-border">
                <Th>指标</Th>
                <Th>标签</Th>
                <Th>值</Th>
                <Th>采样时间</Th>
              </Tr>
            </thead>
            <tbody>
              {(metrics.data ?? []).map((m, i) => (
                <Tr key={i}>
                  <Td>
                    <Mono>{m.metric}</Mono>
                  </Td>
                  <Td className="text-xs text-muted-foreground">{m.labels || "—"}</Td>
                  <Td className="tabular-nums">{m.value.toFixed(2)}</Td>
                  <Td className="text-xs text-muted-foreground">{fmtTime(new Date(m.ts).toISOString())}</Td>
                </Tr>
              ))}
            </tbody>
          </Table>
        )}
      </Card>
    </div>
  );
}

function fmtCapabilities(caps: unknown): string {
  if (!caps) return "—";
  try {
    const arr = JSON.parse(typeof caps === "string" ? caps : JSON.stringify(caps)) as string[];
    return Array.isArray(arr) && arr.length ? arr.join(", ") : "—";
  } catch {
    return String(caps);
  }
}

