import { useParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { api } from "../lib/api";
import type { Agent, MetricSample, Server } from "../lib/types";
import { Badge, Card, CardHeader, Mono, StatusDot, Table, Td, Th } from "../components/ui";

export function ServerDetailPage() {
  const { id } = useParams<{ id: string }>();

  const detail = useQuery({
    queryKey: ["server", id],
    queryFn: () => api.get<{ server: Server; agents: Agent[] }>(`/api/v1/servers/${id}`),
    refetchInterval: 10_000,
    enabled: !!id,
  });
  const metrics = useQuery({
    queryKey: ["metrics", id],
    queryFn: () => api.get<{ items: MetricSample[] }>(`/api/v1/servers/${id}/metrics/latest`),
    refetchInterval: 15_000,
    enabled: !!id,
  });

  const srv = detail.data?.server;
  const agent = detail.data?.agents[0];

  return (
    <div className="space-y-6">
      <div className="flex items-center gap-3">
        <h1 className="text-lg font-semibold">{srv?.name ?? "…"}</h1>
        {srv && (
          <span className="flex items-center gap-2 text-xs text-muted-foreground">
            <StatusDot status={srv.status} /> {srv.status}
          </span>
        )}
      </div>

      <div className="grid grid-cols-2 gap-4">
        <Card>
          <CardHeader title="系统信息" />
          <div className="space-y-2 p-5 text-sm">
            <Row k="OS" v={srv?.os_pretty || "—"} />
            <Row k="内核" v={srv?.kernel || "—"} />
            <Row k="架构" v={srv?.arch || "—"} />
            <Row k="CPU 核数" v={srv?.cpu_cores ? String(srv.cpu_cores) : "—"} />
            <Row k="内存" v={srv?.mem_total_mb ? `${Math.round(srv.mem_total_mb / 1024)} GB` : "—"} />
            <Row k="磁盘" v={srv?.disk_total_gb ? `${srv.disk_total_gb} GB` : "—"} />
          </div>
        </Card>
        <Card>
          <CardHeader title="Agent" />
          <div className="space-y-2 p-5 text-sm">
            {agent ? (
              <>
                <Row k="Agent ID" v={<Mono>{agent.id}</Mono>} />
                <Row k="版本" v={agent.agent_version} />
                <Row k="主机名" v={agent.hostname} />
                <Row
                  k="Helper"
                  v={
                    <Badge tone={agent.helper_healthy ? "success" : "muted"}>
                      {agent.helper_healthy ? "healthy" : "unknown"}
                    </Badge>
                  }
                />
                <Row k="Journal Seq" v={String(agent.journal_seq_last ?? 0)} />
                <Row
                  k="最后心跳"
                  v={agent.last_heartbeat_at ? new Date(agent.last_heartbeat_at).toLocaleString() : "—"}
                />
              </>
            ) : (
              <p className="text-muted-foreground">尚未 enroll</p>
            )}
          </div>
        </Card>
      </div>

      <Card>
        <CardHeader title="最新指标（近 1h 每指标最新值）" />
        <Table>
          <thead>
            <tr className="border-b border-border">
              <Th>指标</Th>
              <Th>值</Th>
              <Th>采样时间</Th>
            </tr>
          </thead>
          <tbody>
            {(metrics.data?.items ?? []).map((m, i) => (
              <tr key={i} className="border-b border-border/60 last:border-0">
                <Td><Mono>{m.metric}</Mono></Td>
                <Td>{m.value.toFixed(2)}</Td>
                <Td className="text-xs text-muted-foreground">
                  {new Date(m.ts).toLocaleTimeString()}
                </Td>
              </tr>
            ))}
            {metrics.data?.items.length === 0 && (
              <tr>
                <Td className="py-6 text-center text-muted-foreground">暂无指标</Td>
              </tr>
            )}
          </tbody>
        </Table>
      </Card>
    </div>
  );
}

function Row({ k, v }: { k: string; v: React.ReactNode }) {
  return (
    <div className="flex justify-between gap-4">
      <span className="text-muted-foreground">{k}</span>
      <span className="text-right">{v}</span>
    </div>
  );
}