import { useState } from "react";
import { useAudit, useServers } from "../lib/hooks";
import { AuditTable } from "../components/tables";
import { Input, PageHeader, Select } from "../components/ui";

// Audit logs: REST mutations + rootd trail share audit_logs. Server-side
// filters are server_id / action / source (the only ones the route
// implements); actor filtering is client-side over the fetched window and
// labelled as such (productization §5.6 — no fake server filters).

export function AuditPage() {
  const [action, setAction] = useState("");
  const [source, setSource] = useState("");
  const [actor, setActor] = useState("");
  const [result, setResult] = useState("");
  const [family, setFamily] = useState("");

  const servers = useServers();
  const audit = useAudit({
    action: action || undefined,
    source: source || undefined,
  });

  const allItems = audit.data ?? [];
  const families = (() => {
    const m = new Map<string, number>();
    for (const a of allItems) {
      const f = (a.action ?? "").split(".")[0] || "?";
      m.set(f, (m.get(f) ?? 0) + 1);
    }
    return [...m.entries()].sort((a, b) => b[1] - a[1]).slice(0, 12);
  })();
  const resultCounts = (() => {
    const m = new Map<string, number>();
    for (const a of allItems) m.set(a.result, (m.get(a.result) ?? 0) + 1);
    return m;
  })();

  const items = allItems.filter((a) => {
    if (actor && !(a.actor_name || a.actor_type).toLowerCase().includes(actor.toLowerCase())) return false;
    if (result && a.result !== result) return false;
    if (family && (a.action ?? "").split(".")[0] !== family) return false;
    return true;
  });

  return (
    <div className="space-y-5">
      <PageHeader
        title="审计日志"
        description="REST 变更 + rootd 特权审计共用一张表；敏感参数在写入侧已脱敏"
      />

      <div className="flex flex-wrap items-center gap-3">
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

      {/* M2.12 chips：result + action 族，客户端过滤已加载窗口 */}
      <div className="flex flex-wrap items-center gap-1.5">
        <button
          onClick={() => setResult("")}
          className={`rounded-full px-2.5 py-1 text-xs transition-colors ${!result ? "bg-primary/15 font-medium text-primary" : "text-muted-foreground hover:bg-muted"}`}
        >
          全部结果 {allItems.length}
        </button>
        {["success", "denied", "error"].map((r) => (
          <button
            key={r}
            onClick={() => setResult(result === r ? "" : r)}
            className={`rounded-full px-2.5 py-1 text-xs transition-colors ${result === r ? "bg-primary/15 font-medium text-primary" : "text-muted-foreground hover:bg-muted"}`}
          >
            {r} {resultCounts.get(r) ?? 0}
          </button>
        ))}
        <span className="mx-1 h-4 w-px bg-border" />
        <button
          onClick={() => setFamily("")}
          className={`rounded-full px-2.5 py-1 text-xs transition-colors ${!family ? "bg-primary/15 font-medium text-primary" : "text-muted-foreground hover:bg-muted"}`}
        >
          全部动作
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