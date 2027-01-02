import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { Send } from "lucide-react";
import { api, errMessage } from "../lib/api";
import { useAgents } from "../lib/hooks";
import { fmtTime } from "../lib/format";
import { useAuth } from "../stores/auth";
import { useUi } from "../stores/ui";
import {
  Badge,
  Button,
  Card,
  CardHeader,
  Input,
  KeyValue,
  Mono,
  PageHeader,
} from "../components/ui";

// Settings: what the backend actually supports today — current user,
// permissions, session, connection info. No user-management REST routes
// exist yet, so there is no user CRUD here (roadmap item, not a fake form).

const APP_VERSION = typeof __VESPER_VERSION__ !== "undefined" ? __VESPER_VERSION__ : "dev";

export function SettingsPage() {
  const me = useAuth((s) => s.me);
  const sse = useUi((s) => s.sseConnected);
  const agents = useAgents();

  return (
    <div className="space-y-5">
      <PageHeader title="设置" description="当前用户、会话与连接信息（用户管理 REST 路由上线后在此扩展）" />

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader title="当前用户" />
          <div className="px-5 py-3">
            <KeyValue
              k="显示名"
              v={
                <span className="flex items-center gap-2">
                  <span className="flex size-6 items-center justify-center rounded-full bg-elevated text-xs font-semibold text-accent">
                    {(me?.display_name ?? "?").slice(0, 1).toUpperCase()}
                  </span>
                  {me?.display_name}
                </span>
              }
            />
            <KeyValue k="用户名" v={<Mono>{me?.name}</Mono>} />
            <KeyValue k="用户 ID" v={<Mono>{me?.id}</Mono>} />
            <KeyValue k="权限数" v={String(me?.permissions.length ?? 0)} />
          </div>
        </Card>

        <Card>
          <CardHeader title="连接" />
          <div className="px-5 py-3">
            <KeyValue k="Central REST" v={<Mono>{window.location.origin}/api/v1</Mono>} />
            <KeyValue
              k="事件流 (SSE)"
              v={
                <span className="flex items-center gap-2">
                  <span className={`size-1.5 rounded-full ${sse ? "bg-success" : "bg-warning"}`} />
                  {sse === null ? "未知" : sse ? "已连接" : "重连中"}
                </span>
              }
            />
            <KeyValue k="会话" v="服务端 session cookie（HttpOnly · SameSite=Lax · 24h）" />
            <KeyValue k="CSRF 令牌" v={<Mono>X-Vesper-CSRF（双提交）</Mono>} />
            <KeyValue k="命令面板" v={<span><kbd className="rounded border border-border px-1.5 py-0.5 text-[10px]">Ctrl+K</kbd> <span className="text-muted-foreground">全局跳转与动作</span></span>} />
          </div>
        </Card>

        <Card className="lg:col-span-2">
          <CardHeader title="权限" />
          <div className="flex flex-wrap gap-2 px-5 py-4">
            {(me?.permissions ?? []).map((p) => (
              <Badge key={p} tone="accent">
                <Mono className="text-inherit">{p}</Mono>
              </Badge>
            ))}
            {(me?.permissions ?? []).length === 0 && <p className="text-sm text-muted-foreground">无权限记录</p>}
          </div>
        </Card>

        <Card>
          <CardHeader title="系统" />
          <div className="px-5 py-3">
            <KeyValue k="前端版本" v={<Mono>{APP_VERSION}</Mono>} />
            <KeyValue
              k="Agent 版本"
              v={
                agents.data?.length
                  ? <Mono>{[...new Set(agents.data.map((a) => a.agent_version))].map((v) => `v${v}`).join(", ")}</Mono>
                  : "—"
              }
            />
            <KeyValue k="Agent 数量" v={String(agents.data?.length ?? 0)} />
            <KeyValue
              k="最后心跳"
              v={fmtTime(
                agents.data?.reduce<string | null>((acc, a) => {
                  if (!a.last_heartbeat_at) return acc;
                  return !acc || a.last_heartbeat_at > acc ? a.last_heartbeat_at : acc;
                }, null) ?? null,
              )}
            />
          </div>
        </Card>

        <AlertCard />

        <Card>
          <CardHeader title="路线图（未实现，不伪造）" />
          <ul className="space-y-2 px-5 py-4 text-sm text-secondary-text">
            <li>· 用户 / 角色管理 REST（当前仅 SQL 直插）</li>
            <li>· 通知中心（SSE 事件已有，通知持久化未做）</li>
            <li>· 指标 rollup（24h 窗口曲线已有，5m/1h 分层未做）</li>
            <li>· 终端会话 resume / 接管（DP-1：重连 = 新会话）</li>
          </ul>
          <div className="border-t border-border px-5 py-3 text-xs text-muted-foreground">
            已落地划掉：终端（M2.11 独立会话模型 + xterm dock + 会话管理）、容器日志（M2.2）、24h 指标曲线（M2.x）。
          </div>
        </Card>
      </div>

      <p className="text-xs text-muted-text">
        用户管理列入后续路线图；设置页只展示真实后端支持的字段。参见{" "}
        <Link to="/servers" className="text-primary hover:underline">
          服务器
        </Link>{" "}
        页的 Enrollment 入口。
      </p>
    </div>
  );
}
// ---- 告警 webhook（M2.14, 1Panel alert 吸纳） -----------------------------------

interface SettingRow {
  key: string;
  value: unknown;
}

function AlertCard() {
  const [url, setUrl] = useState("");
  const [result, setResult] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const settings = useQuery({
    queryKey: ["settings"],
    queryFn: async () => {
      const r = await api.get<{ items?: SettingRow[] }>("/api/v1/settings");
      return r.items ?? [];
    },
  });

  useEffect(() => {
    const row = (settings.data ?? []).find((i) => i.key === "alert.webhook_url");
    if (row && typeof row.value === "string") setUrl(row.value);
  }, [settings.data]);

  const save = async () => {
    setBusy(true);
    try {
      await api.put("/api/v1/settings/alert.webhook_url", { value: url });
      setResult("已保存");
    } catch (e) {
      setResult(errMessage(e));
    } finally {
      setBusy(false);
    }
  };

  const test = async () => {
    setBusy(true);
    setResult(null);
    try {
      const r = await api.post<{ ok: boolean; status?: number; body?: string; error?: string }>(
        "/api/v1/settings/alert/test",
        {},
      );
      setResult(
        r.ok
          ? `推送成功（HTTP ${r.status}）${r.body ? ` · ${r.body.slice(0, 80)}` : ""}`
          : `失败：${r.error ?? r.body ?? "?"}`,
      );
    } catch (e) {
      setResult(errMessage(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card>
      <CardHeader title="告警（webhook）" />
      <div className="space-y-3 px-5 py-4">
        <Input
          placeholder="https://hooks.example.com/vesper"
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          className="font-mono text-xs"
        />
        <div className="flex items-center gap-2">
          <Button variant="outline" size="sm" disabled={busy || !url} onClick={() => void save()}>
            保存
          </Button>
          <Button variant="outline" size="sm" disabled={busy || !url} onClick={() => void test()}>
            <Send size={13} /> 测试推送
          </Button>
          {result && <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">{result}</span>}
        </div>
        <p className="text-xs text-muted-text">
          中心侧直接 POST（不经 agent）——payload 是 source/level/title/body/host/ts 的 JSON。
          1Panel alert 的首块：渠道先做 webhook，bark/邮件/飞书进路线。
        </p>
      </div>
    </Card>
  );
}
