import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { KeyRound, Plus, Search } from "lucide-react";
import { api, errMessage } from "../lib/api";
import {
  fmtAgo,
  fmtBytes,
  shortId,
  statusLabel,
} from "../lib/format";
import { pickMetric, useAgents, useMintEnrollment, useMetrics, useServers } from "../lib/hooks";
import type { Enrollment, Server } from "../lib/types";
import { useAuth } from "../stores/auth";
import { useUi } from "../stores/ui";
import { Meter } from "../components/charts";
import {
  Badge,
  Button,
  Card,
  CardHeader,
  EmptyState,
  Input,
  Mono,
  PageHeader,
  Select,
  statusTone,
  StatusDot,
  Table,
  Td,
  Th,
  Tr,
  Unavailable,
} from "../components/ui";

// Servers: list + search + status filter + real enrollment-token minting.
// Multi-server product design — nothing is hard-wired to one host.

export function ServersPage() {
  const qc = useQueryClient();
  const can = useAuth((s) => s.can);
  const [q, setQ] = useState("");
  const [statusFilter, setStatusFilter] = useState("");
  const [showAdd, setShowAdd] = useState(false);
  const [name, setName] = useState("");
  const [desc, setDesc] = useState("");
  const [token, setToken] = useState<(Enrollment & { token: string }) | null>(null);

  const servers = useServers();
  const agents = useAgents();

  const create = useCreateServer(qc);

  const mint = useMintEnrollment();
  const toast = useUi((s) => s.toast);

  const filtered = useMemo(() => {
    const list = servers.data ?? [];
    const needle = q.trim().toLowerCase();
    return list.filter((s) => {
      if (statusFilter && s.status !== statusFilter) return false;
      if (!needle) return true;
      return (
        (s.name ?? "").toLowerCase().includes(needle) ||
        (s.description ?? "").toLowerCase().includes(needle) ||
        (s.os_pretty ?? "").toLowerCase().includes(needle)
      );
    });
  }, [servers.data, q, statusFilter]);

  const agentOf = (serverId: string) => (agents.data ?? []).find((a) => a.server_id === serverId);

  return (
    <div className="space-y-6">
      <PageHeader
        title="服务器"
        description={`${servers.data?.length ?? 0} 台 · 按名称/系统搜索，按状态过滤`}
        actions={
          can("servers:update") && (
            <>
              <Button
                variant="ghost"
                onClick={() =>
                  mint.mutate(undefined, {
                    onSuccess: (t) => {
                      setToken(t);
                      toast("Enrollment Token 已生成", "success", "单次有效，15 分钟过期");
                    },
                    onError: (e) => toast("生成失败", "error", errMessage(e)),
                  })
                }
                disabled={mint.isPending}
              >
                <KeyRound size={14} />
                生成 Token
              </Button>
              <Button onClick={() => setShowAdd((v) => !v)}>
                <Plus size={14} />
                添加服务器
              </Button>
            </>
          )
        }
      />

      {token && (
        <Card className="border-accent/40 p-5">
          <div className="mb-2 flex items-center justify-between">
            <h3 className="text-sm font-semibold text-accent">Enrollment Token（一次性）</h3>
            <Button variant="ghost" size="sm" onClick={() => setToken(null)}>
              关闭
            </Button>
          </div>
          <p className="mb-3 text-xs text-muted-foreground">
            在目标机上执行：vesper-agent enroll -central HOST:PORT -token &lt;TOKEN&gt; -data-dir /var/lib/vesper
          </p>
          <Mono className="break-all">{token.token}</Mono>
        </Card>
      )}

      {showAdd && (
        <Card className="p-5">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Input placeholder="名称（唯一）" value={name} onChange={(e) => setName(e.target.value)} />
            <Input placeholder="描述" value={desc} onChange={(e) => setDesc(e.target.value)} />
          </div>
          <div className="mt-3 flex justify-end gap-2">
            <Button variant="ghost" onClick={() => setShowAdd(false)}>
              取消
            </Button>
            <Button onClick={() => create.mutate({ name, description: desc })} disabled={!name || create.isPending}>
              创建
            </Button>
          </div>
          {create.isError && <p className="mt-2 text-xs text-destructive">{errMessage(create.error)}</p>}
        </Card>
      )}

      <div className="flex flex-wrap items-center gap-3">
        <div className="relative">
          <Search size={14} className="absolute left-3 top-1/2 -translate-y-1/2 text-muted-text" />
          <Input
            placeholder="搜索名称 / 描述 / 系统…"
            value={q}
            onChange={(e) => setQ(e.target.value)}
            className="w-64 pl-8"
          />
        </div>
        <Select value={statusFilter} onChange={(e) => setStatusFilter(e.target.value)} className="w-36">
          <option value="">全部状态</option>
          <option value="online">online</option>
          <option value="offline">offline</option>
          <option value="degraded">degraded</option>
        </Select>
      </div>

      <Card>
        <CardHeader title={`列表（${filtered.length}）`} />
        <Table>
          <thead>
            <Tr className="border-b border-border">
              <Th>状态</Th>
              <Th>名称</Th>
              <Th>系统</Th>
              <Th>Agent</Th>
              <Th>最后心跳</Th>
              <Th>内存</Th>
              <Th className="text-right"> </Th>
            </Tr>
          </thead>
          <tbody>
            {filtered.map((s) => {
              const agent = agentOf(s.id);
              return <ServerRow key={s.id} s={s} agentStatus={agent?.status} agentVersion={agent?.agent_version} />;
            })}
            {filtered.length === 0 && !servers.isLoading && (
              <Tr>
                <Td colSpan={7}>
                  <EmptyState title="暂无服务器" hint="添加服务器并生成 Enrollment Token 接入 Agent" />
                </Td>
              </Tr>
            )}
          </tbody>
        </Table>
      </Card>
    </div>
  );
}

function ServerRow({
  s,
  agentStatus,
  agentVersion,
}: {
  s: Server;
  agentStatus?: string;
  agentVersion?: string;
}) {
  const metrics = useMetrics(s.status === "online" ? s.id : undefined);
  const memPct = pickMetric(metrics.data, "mem.used_pct");
  const memUsed = pickMetric(metrics.data, "mem.used_bytes");
  const memTotal = pickMetric(metrics.data, "mem.total_bytes");

  return (
    <Tr className="hover:bg-muted/40">
      <Td>
        <span className="flex items-center gap-2">
          <StatusDot status={s.status} />
          <Badge tone={statusTone(s.status)}>{statusLabel(s.status)}</Badge>
        </span>
      </Td>
      <Td>
        <Link to={`/servers/${s.id}`} className="font-medium text-foreground hover:text-primary">
          {s.name}
        </Link>
        {s.description && <span className="ml-2 text-xs text-muted-foreground">{s.description}</span>}
        <div className="mt-0.5">
          <Mono>{shortId(s.id)}</Mono>
        </div>
      </Td>
      <Td className="text-xs text-muted-foreground">
        {s.os_pretty || "—"} {s.arch && <Mono>· {s.arch}</Mono>}
      </Td>
      <Td>
        {agentStatus ? (
          <span className="flex items-center gap-2">
            <StatusDot status={agentStatus} />
            <span className="text-xs text-secondary-text">
              {agentStatus}
              {agentVersion && <Mono className="ml-1.5">v{agentVersion}</Mono>}
            </span>
          </span>
        ) : (
          <Unavailable label="Agent" />
        )}
      </Td>
      <Td className="text-xs text-muted-foreground">{fmtAgo(s.last_seen_at)}</Td>
      <Td className="w-40">
        {s.status === "online" ? (
          <Meter
            label=""
            pct={memPct}
            value={memUsed !== null && memTotal !== null ? `${fmtBytes(memUsed)} / ${fmtBytes(memTotal)}` : undefined}
          />
        ) : (
          <span className="text-xs text-muted-text">—</span>
        )}
      </Td>
      <Td className="text-right">
        <Link to={`/servers/${s.id}`} className="text-xs text-primary hover:underline">
          详情 →
        </Link>
      </Td>
    </Tr>
  );
}

function useCreateServer(qc: ReturnType<typeof useQueryClient>) {
  return useMutation({
    mutationFn: (p: { name: string; description: string }) =>
      api.post<Server>("/api/v1/servers", { name: p.name, description: p.description }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["servers"] });
    },
  });
}