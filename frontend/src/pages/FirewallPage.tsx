import { useMemo, useState } from "react";
import { Plus, RefreshCw, ShieldCheck, ShieldOff, Trash2, TriangleAlert } from "lucide-react";
import { errMessage } from "../lib/api";
import {
  useFirewallPost,
  useFirewallRules,
  useFirewallStatus,
  useLocalServer,
} from "../lib/hooks";
import type { FirewallRule } from "../lib/types";
import { useUi } from "../stores/ui";
import {
  Badge,
  Button,
  Card,
  CardHeader,
  ConfirmDialog,
  Dialog,
  EmptyState,
  ErrorState,
  Input,
  KeyValue,
  Mono,
  PageHeader,
  Select,
  SkeletonBlock,
  StatusDot,
} from "../components/ui";

// 防火墙（M2.3）：Vesper 自己的 nftables 表 "inet vesper_fw"。声明式——
// 规则存在 rootd，整表一次渲染一次加载；SSH 和面板端口锁开，任何规则
// 挡不住它们。单面板形态：管本机，同 Docker 页。

function fmtPorts(list: number[]): string {
  return list.length ? list.join(", ") : "—";
}

function ruleSummary(r: FirewallRule): string {
  const port = r.port || "全端口";
  const src = r.source || "任意来源";
  return `${src} → ${r.proto.toUpperCase()} ${port}`;
}

export function FirewallPage() {
  const { local } = useLocalServer();
  const sid = local?.id;
  const status = useFirewallStatus(sid);
  const rules = useFirewallRules(sid);
  const post = useFirewallPost(sid);
  const toast = useUi((s) => s.toast);

  const [showAdd, setShowAdd] = useState(false);
  const [removing, setRemoving] = useState<FirewallRule | null>(null);
  const [confirmReset, setConfirmReset] = useState(false);

  const list = useMemo(() => rules.data?.rules ?? [], [rules.data]);
  const pending = rules.data?.pendingChanges ?? false;
  const busy = post.isPending;

  const doAdd = async (body: Record<string, string>) => {
    try {
      await post.mutateAsync({ path: "/firewall/rules", body });
      setShowAdd(false);
      toast("规则已添加，点「应用」生效");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doRemove = async () => {
    if (!removing) return;
    try {
      await post.mutateAsync({ path: `/firewall/rules/${removing.id}` });
      setRemoving(null);
      toast("规则已删除，点「应用」生效");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doApply = async () => {
    try {
      await post.mutateAsync({ path: "/firewall/apply" });
      toast("规则表已加载");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doReset = async () => {
    try {
      await post.mutateAsync({ path: "/firewall/reset" });
      setConfirmReset(false);
      toast("规则表已删除（规则保留，可重新应用）");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  if (status.isLoading || rules.isLoading) {
    return (
      <div className="space-y-4">
        <PageHeader title="防火墙" description="nftables 表 inet vesper_fw" />
        <div className="grid gap-4 md:grid-cols-2">
          <Card><CardHeader title="状态" /><SkeletonBlock rows={3} /></Card>
          <Card><CardHeader title="锁定端口" /><SkeletonBlock rows={3} /></Card>
        </div>
        <Card><CardHeader title="规则" /><SkeletonBlock rows={5} /></Card>
      </div>
    );
  }
  if (status.error || rules.error) {
    return (
      <ErrorState
        error={status.error ?? rules.error}
        onRetry={() => {
          void status.refetch();
          void rules.refetch();
        }}
      />
    );
  }

  const st = status.data;
  const conflict = st?.ufwActive || st?.firewalldActive;

  return (
    <div className="space-y-4">
      <PageHeader
        title="防火墙"
        description={`nftables 表 inet vesper_fw · ${st?.tableExists ? "已加载" : "未加载"}${pending ? " · 有未应用变更" : ""}`}
        actions={
          <div className="flex items-center gap-2">
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                void status.refetch();
                void rules.refetch();
              }}
            >
              <RefreshCw className="size-3.5" />
              刷新
            </Button>
            <Button
              variant="outline"
              size="sm"
              disabled={busy || !st?.tableExists}
              onClick={() => setConfirmReset(true)}
            >
              <ShieldOff className="size-3.5" />
              卸载规则表
            </Button>
            <Button size="sm" disabled={busy || !pending} onClick={doApply}>
              <ShieldCheck className="size-3.5" />
              应用{pending ? "（有变更）" : ""}
            </Button>
          </div>
        }
      />

      {conflict && (
        <Card>
          <div className="flex items-start gap-3 p-4">
            <TriangleAlert className="mt-0.5 size-4 shrink-0 text-warning" />
            <div className="text-sm">
              <p className="font-medium">检测到并存的防火墙后端</p>
              <p className="text-muted-foreground mt-1">
                {st?.ufwActive && "ufw 处于 active；"}
                {st?.firewalldActive && "firewalld 处于 active；"}
                两者与 Vesper 的表各自独立求值——任何一边 drop 都会挡住流量。建议只保留一个后端。
              </p>
            </div>
          </div>
        </Card>
      )}

      <div className="grid gap-4 md:grid-cols-2">
        <Card>
          <CardHeader title="状态" />
          <div className="space-y-1 p-4">
            <KeyValue
              k="规则表"
              v={
                <span className="inline-flex items-center gap-1.5">
                  <StatusDot status={st?.tableExists ? "success" : "muted"} />
                  {st?.tableExists ? "已加载" : "未加载"}
                </span>
              }
            />
            <KeyValue k="规则数" v={<Mono>{String(st?.ruleCount ?? 0)}</Mono>} />
            <KeyValue
              k="未应用变更"
              v={pending ? <Badge tone="warning">有</Badge> : <Badge tone="muted">无</Badge>}
            />
          </div>
        </Card>
        <Card>
          <CardHeader title="锁定端口" />
          <div className="space-y-1 p-4">
            <KeyValue k="SSH" v={<Mono>{fmtPorts(st?.sshPorts ?? [])}</Mono>} />
            <KeyValue k="面板" v={<Mono>{fmtPorts(st?.panelPorts ?? [])}</Mono>} />
            <p className="text-muted-foreground text-xs">
              锁定端口始终放行，规则删不掉也挡不住——防止把自己锁在门外的保底。
            </p>
          </div>
        </Card>
      </div>

      <Card>
        <CardHeader
          title="规则"
          action={
            <Button variant="outline" size="sm" onClick={() => setShowAdd(true)}>
              <Plus className="size-3.5" />
              添加规则
            </Button>
          }
        />
        {list.length === 0 ? (
          <EmptyState
            title="暂无规则"
            hint="链默认 policy drop：回环、已建立连接、ICMP、DHCP 客户端与锁定端口之外，未放行的都进不来"
          />
        ) : (
          <div className="overflow-x-auto">
          <table className="w-full min-w-[560px] text-sm">
            <thead className="text-muted-foreground border-b text-left text-xs">
              <tr>
                <th className="px-4 py-2">ID</th>
                <th className="px-4 py-2">动作</th>
                <th className="px-4 py-2">规则</th>
                <th className="px-4 py-2">备注</th>
                <th className="px-4 py-2" />
              </tr>
            </thead>
            <tbody>
              {list.map((r) => (
                <tr key={r.id} className="border-b last:border-0">
                  <td className="px-4 py-2">
                    <Mono>#{r.id}</Mono>
                  </td>
                  <td className="px-4 py-2">
                    <Badge tone={r.action === "allow" ? "success" : "destructive"}>
                      {r.action === "allow" ? "放行" : "拒绝"}
                    </Badge>
                  </td>
                  <td className="px-4 py-2">
                    <Mono>{ruleSummary(r)}</Mono>
                  </td>
                  <td className="text-muted-foreground max-w-48 truncate px-4 py-2">
                    {r.comment || "—"}
                  </td>
                  <td className="px-4 py-2 text-right">
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={busy}
                      onClick={() => setRemoving(r)}
                      aria-label={`删除规则 ${r.id}`}
                    >
                      <Trash2 className="size-3.5" />
                    </Button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          </div>
        )}
      </Card>

      {showAdd && <AddRuleDialog busy={busy} onClose={() => setShowAdd(false)} onSubmit={doAdd} />}

      <ConfirmDialog
        open={!!removing}
        title={`删除规则 #${removing?.id ?? ""}`}
        description={
          removing
            ? `${ruleSummary(removing)}${removing.comment ? ` · ${removing.comment}` : ""} —— 删除后需点「应用」生效。`
            : ""
        }
        confirmLabel="删除"
        tone="danger"
        busy={busy}
        onClose={() => setRemoving(null)}
        onConfirm={doRemove}
      />

      <ConfirmDialog
        open={confirmReset}
        title="卸载规则表"
        description="删除 inet vesper_fw——链消失，过滤全部停止（规则保留在状态文件，可随时重新应用）。这是被规则锁在外面时的逃生门。"
        confirmLabel="卸载"
        tone="danger"
        busy={busy}
        onClose={() => setConfirmReset(false)}
        onConfirm={doReset}
      />
    </div>
  );
}

function AddRuleDialog(props: {
  busy: boolean;
  onClose: () => void;
  onSubmit: (body: Record<string, string>) => void;
}) {
  const [action, setAction] = useState("allow");
  const [proto, setProto] = useState("tcp");
  const [port, setPort] = useState("");
  const [source, setSource] = useState("");
  const [comment, setComment] = useState("");

  const submit = () => {
    props.onSubmit({ action, proto, port: port.trim(), source: source.trim(), comment });
  };

  return (
    <Dialog
      open
      onClose={props.onClose}
      title="添加规则"
      onSubmit={props.busy ? undefined : submit}
      footer={
        <>
          <Button variant="ghost" onClick={props.onClose} disabled={props.busy}>取消</Button>
          <Button disabled={props.busy} onClick={submit}>添加</Button>
        </>
      }
    >
      <div className="space-y-3">
        <div className="grid grid-cols-2 gap-3">
          <div>
            <label className="text-muted-foreground mb-1 block text-xs">动作</label>
            <Select value={action} onChange={(e) => setAction(e.target.value)}>
              <option value="allow">放行 allow</option>
              <option value="deny">拒绝 deny</option>
            </Select>
          </div>
          <div>
            <label className="text-muted-foreground mb-1 block text-xs">协议</label>
            <Select value={proto} onChange={(e) => setProto(e.target.value)}>
              <option value="tcp">tcp</option>
              <option value="udp">udp</option>
              <option value="both">both</option>
            </Select>
          </div>
        </div>
        <div>
          <label className="text-muted-foreground mb-1 block text-xs">
            端口（留空 = 全端口，支持 8000-8100 范围）
          </label>
          <Input value={port} onChange={(e) => setPort(e.target.value)} placeholder="443" />
        </div>
        <div>
          <label className="text-muted-foreground mb-1 block text-xs">
            来源（留空 = 任意，支持 IP 或 CIDR）
          </label>
          <Input
            value={source}
            onChange={(e) => setSource(e.target.value)}
            placeholder="203.0.113.0/24"
          />
        </div>
        <div>
          <label className="text-muted-foreground mb-1 block text-xs">
            备注（≤80 字，不写入 nft）
          </label>
          <Input
            value={comment}
            onChange={(e) => setComment(e.target.value)}
            placeholder="例如：内网 SSH 跳板"
          />
        </div>
        {action === "deny" && port !== "" && source === "" && (
          <p className="text-muted-foreground flex items-start gap-1.5 text-xs">
            <TriangleAlert className="mt-0.5 size-3.5 shrink-0 text-warning" />
            无来源限定的 deny 若覆盖 SSH / 面板端口会被拒绝——需要给出来源。
          </p>
        )}
        <p className="text-muted-text text-xs">添加完点右上角「应用」才写进 nft——规则先落在状态文件。</p>
      </div>
    </Dialog>
  );
}