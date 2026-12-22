import { useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../lib/api";
import type { Enrollment, Server } from "../lib/types";
import { useAuth } from "../stores/auth";
import { Badge, Button, Card, CardHeader, Input, Mono, StatusDot, Table, Td, Th } from "../components/ui";

export function ServersPage() {
  const qc = useQueryClient();
  const can = useAuth((s) => s.can);
  const [showAdd, setShowAdd] = useState(false);
  const [name, setName] = useState("");
  const [desc, setDesc] = useState("");
  const [token, setToken] = useState<Enrollment | null>(null);
  const [tokenPlain, setTokenPlain] = useState("");

  const servers = useQuery({
    queryKey: ["servers"],
    queryFn: () => api.get<{ items: Server[] }>("/api/v1/servers"),
    refetchInterval: 10_000,
  });

  const create = useMutation({
    mutationFn: () => api.post<Server>("/api/v1/servers", { name, description: desc }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["servers"] });
      setShowAdd(false);
      setName("");
      setDesc("");
    },
  });

  const mintToken = useMutation({
    mutationFn: () => api.post<Enrollment & { token: string }>("/api/v1/enrollments", { max_uses: 1 }),
    onSuccess: (data) => {
      setTokenPlain(data.token);
      setToken(data);
    },
  });

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <h1 className="text-lg font-semibold">服务器</h1>
        {can("servers:update") && (
          <div className="flex gap-2">
            <Button
              variant="ghost"
              onClick={() => mintToken.mutate()}
              disabled={mintToken.isPending}
            >
              生成 Enrollment Token
            </Button>
            <Button onClick={() => setShowAdd((v) => !v)}>添加服务器</Button>
          </div>
        )}
      </div>

      {token && (
        <Card className="border-accent/40 p-5">
          <div className="mb-2 flex items-center justify-between">
            <h3 className="text-sm font-semibold text-accent">Enrollment Token（一次性）</h3>
            <Button variant="ghost" className="px-2 py-1 text-xs" onClick={() => setToken(null)}>
              关闭
            </Button>
          </div>
          <p className="mb-3 text-xs text-muted-foreground">
            在目标机上执行：vesper-agent enroll --central HOST:PORT --token &lt;TOKEN&gt;
          </p>
          <Mono>{tokenPlain}</Mono>
        </Card>
      )}

      {showAdd && (
        <Card className="p-5">
          <div className="grid grid-cols-2 gap-3">
            <Input placeholder="名称（唯一）" value={name} onChange={(e) => setName(e.target.value)} />
            <Input placeholder="描述" value={desc} onChange={(e) => setDesc(e.target.value)} />
          </div>
          <div className="mt-3 flex justify-end gap-2">
            <Button variant="ghost" onClick={() => setShowAdd(false)}>取消</Button>
            <Button onClick={() => create.mutate()} disabled={!name || create.isPending}>
              创建
            </Button>
          </div>
          {create.isError && (
            <p className="mt-2 text-xs text-destructive">{(create.error as Error).message}</p>
          )}
        </Card>
      )}

      <Card>
        <CardHeader title={`列表（${servers.data?.items.length ?? 0}）`} />
        <Table>
          <thead>
            <tr className="border-b border-border">
              <Th>状态</Th>
              <Th>名称</Th>
              <Th>系统</Th>
              <Th>最后在线</Th>
              <Th></Th>
            </tr>
          </thead>
          <tbody>
            {(servers.data?.items ?? []).map((s) => (
              <tr key={s.id} className="border-b border-border/60 last:border-0 hover:bg-muted/40">
                <Td>
                  <span className="flex items-center gap-2">
                    <StatusDot status={s.status} />
                    <span className="text-xs">{s.status}</span>
                  </span>
                </Td>
                <Td>
                  <Link to={`/servers/${s.id}`} className="font-medium text-foreground hover:text-primary">
                    {s.name}
                  </Link>
                  {s.description && (
                    <span className="ml-2 text-xs text-muted-foreground">{s.description}</span>
                  )}
                </Td>
                <Td className="text-xs text-muted-foreground">
                  {s.os_pretty || "—"} {s.arch && <Mono>· {s.arch}</Mono>}
                </Td>
                <Td className="text-xs text-muted-foreground">
                  {s.last_seen_at ? new Date(s.last_seen_at).toLocaleString() : "—"}
                </Td>
                <Td className="text-right">
                  <Link to={`/servers/${s.id}`} className="text-xs text-primary hover:underline">
                    详情 →
                  </Link>
                </Td>
              </tr>
            ))}
            {servers.data?.items.length === 0 && (
              <tr>
                <Td className="py-8 text-center text-muted-foreground" >暂无服务器</Td>
              </tr>
            )}
          </tbody>
        </Table>
      </Card>
    </div>
  );
}