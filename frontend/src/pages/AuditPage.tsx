import { useQuery } from "@tanstack/react-query";
import { api } from "../lib/api";
import type { AuditLog } from "../lib/types";
import { Badge, Button, Card, CardHeader, Input, Mono, StatusDot, Table, Td, Th } from "../components/ui";
import { useState } from "react";

export function AuditPage() {
  const [action, setAction] = useState("");
  const [source, setSource] = useState("");

  const audit = useQuery({
    queryKey: ["audit", action, source],
    queryFn: () => {
      const q = new URLSearchParams({ limit: "200" });
      if (action) q.set("action", action);
      if (source) q.set("source", source);
      return api.get<{ items: AuditLog[] }>(`/api/v1/audit?${q}`);
    },
    refetchInterval: 15_000,
  });

  return (
    <div className="space-y-6">
      <h1 className="text-lg font-semibold">审计</h1>
      <div className="flex gap-3">
        <Input
          placeholder="按 action 过滤…"
          value={action}
          onChange={(e) => setAction(e.target.value)}
          className="max-w-56"
        />
        <Input
          placeholder="按 source 过滤（rootd_jsonl / rest）"
          value={source}
          onChange={(e) => setSource(e.target.value)}
          className="max-w-64"
        />
      </div>
      <Card>
        <CardHeader title={`记录（${audit.data?.items.length ?? 0}）`} />
        <Table>
          <thead>
            <tr className="border-b border-border">
              <Th>时间</Th>
              <Th>Actor</Th>
              <Th>Action</Th>
              <Th>Source</Th>
              <Th>结果</Th>
              <Th>耗时</Th>
            </tr>
          </thead>
          <tbody>
            {(audit.data?.items ?? []).map((a) => (
              <tr key={a.id} className="border-b border-border/60 last:border-0 hover:bg-muted/40">
                <Td className="text-xs text-muted-foreground">
                  {new Date(a.ts).toLocaleString()}
                </Td>
                <Td>
                  <Mono>{a.actor_name || a.actor_type}</Mono>
                </Td>
                <Td><Mono>{a.action}</Mono></Td>
                <Td><Badge tone={a.source === "rest" ? "accent" : "muted"}>{a.source}</Badge></Td>
                <Td>
                  <span className="flex items-center gap-2">
                    <StatusDot status={a.result} />
                    <Badge tone={a.result === "success" ? "success" : "destructive"}>
                      {a.result}
                    </Badge>
                  </span>
                  {a.error && <span className="ml-2 text-xs text-destructive">{a.error}</span>}
                </Td>
                <Td className="text-xs text-muted-foreground">{a.duration_ms}ms</Td>
              </tr>
            ))}
            {audit.data?.items.length === 0 && (
              <tr>
                <Td className="py-8 text-center text-muted-foreground">暂无记录</Td>
              </tr>
            )}
          </tbody>
        </Table>
      </Card>
    </div>
  );
}