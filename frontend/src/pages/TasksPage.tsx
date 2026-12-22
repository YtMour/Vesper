import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../lib/api";
import type { Server, Task } from "../lib/types";
import { useAuth } from "../stores/auth";
import { Badge, Button, Card, CardHeader, Input, Mono, StatusDot, Table, Td, Th } from "../components/ui";

const STATUS_TONE: Record<string, "muted" | "success" | "warning" | "destructive" | "accent"> = {
  pending: "muted",
  dispatched: "accent",
  running: "warning",
  succeeded: "success",
  failed: "destructive",
  cancelled: "muted",
  rejected: "destructive",
  expired: "warning",
  unknown: "warning",
};

export function TasksPage() {
  const qc = useQueryClient();
  const can = useAuth((s) => s.can);
  const [op, setOp] = useState("sys.info");
  const [serverID, setServerID] = useState("");
  const [showCreate, setShowCreate] = useState(false);

  const tasks = useQuery({
    queryKey: ["tasks"],
    queryFn: () => api.get<{ items: Task[] }>("/api/v1/tasks?limit=100"),
    refetchInterval: 5_000,
  });
  const servers = useQuery({
    queryKey: ["servers"],
    queryFn: () => api.get<{ items: Server[] }>("/api/v1/servers"),
  });

  const create = useMutation({
    mutationFn: () =>
      api.post("/api/v1/tasks", {
        scope_server_id: serverID,
        op,
        params: {},
        idempotency_key: crypto.randomUUID(),
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["tasks"] });
      setShowCreate(false);
    },
  });

  const cancel = useMutation({
    mutationFn: (id: string) => api.post(`/api/v1/tasks/${id}/cancel`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["tasks"] }),
  });

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <h1 className="text-lg font-semibold">任务中心</h1>
        {can("tasks:create") && (
          <Button onClick={() => setShowCreate((v) => !v)}>派发任务</Button>
        )}
      </div>

      {showCreate && (
        <Card className="p-5">
          <div className="grid grid-cols-2 gap-3">
            <select
              className="w-full rounded-[var(--radius-button)] border border-input bg-background px-3 py-2 text-sm"
              value={serverID}
              onChange={(e) => setServerID(e.target.value)}
            >
              <option value="">选择服务器…</option>
              {(servers.data?.items ?? []).map((s) => (
                <option key={s.id} value={s.id}>{s.name}</option>
              ))}
            </select>
            <select
              className="w-full rounded-[var(--radius-button)] border border-input bg-background px-3 py-2 text-sm"
              value={op}
              onChange={(e) => setOp(e.target.value)}
            >
              <option value="sys.info">sys.info</option>
              <option value="sys.uptime">sys.uptime</option>
              <option value="sys.disk">sys.disk</option>
              <option value="canary.whoami">canary.whoami（root Helper）</option>
            </select>
          </div>
          <div className="mt-3 flex justify-end gap-2">
            <Button variant="ghost" onClick={() => setShowCreate(false)}>取消</Button>
            <Button onClick={() => create.mutate()} disabled={!serverID || create.isPending}>
              派发
            </Button>
          </div>
          {create.isError && (
            <p className="mt-2 text-xs text-destructive">{(create.error as Error).message}</p>
          )}
        </Card>
      )}

      <Card>
        <CardHeader title={`任务（${tasks.data?.items.length ?? 0}）`} />
        <Table>
          <thead>
            <tr className="border-b border-border">
              <Th>状态</Th>
              <Th>Op</Th>
              <Th>幂等键</Th>
              <Th>时间</Th>
              <Th></Th>
            </tr>
          </thead>
          <tbody>
            {(tasks.data?.items ?? []).map((t) => (
              <tr key={t.id} className="border-b border-border/60 last:border-0 hover:bg-muted/40">
                <Td>
                  <span className="flex items-center gap-2">
                    <StatusDot status={t.status} />
                    <Badge tone={STATUS_TONE[t.status] ?? "muted"}>{t.status}</Badge>
                  </span>
                </Td>
                <Td><Mono>{t.op}</Mono></Td>
                <Td><Mono>{t.idempotency_key.slice(0, 8)}…</Mono></Td>
                <Td className="text-xs text-muted-foreground">
                  {new Date(t.created_at).toLocaleString()}
                </Td>
                <Td className="text-right">
                  {can("tasks:cancel") &&
                    ["pending", "dispatched", "running"].includes(t.status) && (
                      <Button
                        variant="ghost"
                        className="px-2 py-1 text-xs text-destructive"
                        onClick={() => cancel.mutate(t.id)}
                      >
                        取消
                      </Button>
                    )}
                </Td>
              </tr>
            ))}
            {tasks.data?.items.length === 0 && (
              <tr>
                <Td className="py-8 text-center text-muted-foreground">暂无任务</Td>
              </tr>
            )}
          </tbody>
        </Table>
      </Card>
    </div>
  );
}