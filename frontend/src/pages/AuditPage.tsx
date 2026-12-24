import { useState } from "react";
import { useAudit, useServers } from "../lib/hooks";
import { AuditTable } from "../components/tables";
import { Input, PageHeader, Select } from "../components/ui";

// Audit logs: REST mutations + rootd trail share audit_logs. Server-side
// filters are server_id / action / source (the only ones the route
// implements); actor filtering is client-side over the fetched window and
// labelled as such (productization §5.6 — no fake server filters).

export function AuditPage() {
  const [serverId, setServerId] = useState("");
  const [action, setAction] = useState("");
  const [source, setSource] = useState("");
  const [actor, setActor] = useState("");

  const servers = useServers();
  const audit = useAudit({
    serverId: serverId || undefined,
    action: action || undefined,
    source: source || undefined,
  });

  const items = (audit.data ?? []).filter((a) => {
    if (actor && !(a.actor_name || a.actor_type).toLowerCase().includes(actor.toLowerCase())) return false;
    return true;
  });

  return (
    <div className="space-y-5">
      <PageHeader
        title="审计日志"
        description="REST 变更 + rootd 特权审计共用一张表；敏感参数在写入侧已脱敏"
      />

      <div className="flex flex-wrap items-center gap-3">
        <Select value={serverId} onChange={(e) => setServerId(e.target.value)} className="w-44">
          <option value="">全部服务器</option>
          {(servers.data ?? []).map((s) => (
            <option key={s.id} value={s.id}>
              {s.name}
            </option>
          ))}
        </Select>
        <Input
          placeholder="按 action 过滤（服务端）…"
          value={action}
          onChange={(e) => setAction(e.target.value)}
          className="w-64"
        />
        <Select value={source} onChange={(e) => setSource(e.target.value)} className="w-40">
          <option value="">全部来源</option>
          <option value="rest">rest</option>
          <option value="web">web</option>
          <option value="agent">agent</option>
          <option value="agent_rootd">agent_rootd</option>
          <option value="api">api</option>
          <option value="cron">cron</option>
        </Select>
        <Input
          placeholder="按 actor 过滤（本页）…"
          value={actor}
          onChange={(e) => setActor(e.target.value)}
          className="w-48"
        />
      </div>

      <AuditTable
        items={items}
        servers={servers.data}
        isLoading={audit.isLoading}
        error={audit.error}
        onRetry={() => void audit.refetch()}
      />

      <p className="text-xs text-muted-text">
        action / source / server 过滤由后端执行；actor 过滤作用于当前已加载的记录（后端未提供 actor
        查询参数——如实标注，不伪装）。
      </p>
    </div>
  );
}