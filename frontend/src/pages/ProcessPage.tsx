import { useState } from "react";
import { Activity, Lock, Play, Power, RefreshCw, RotateCw, Skull, Terminal } from "lucide-react";
import { errMessage } from "../lib/api";
import { useProcPost, useProcessList, useProcessPorts, useUnitList, useLocalServer } from "../lib/hooks";
import type { ProcessItem, UnitItem } from "../lib/types";
import { useUi } from "../stores/ui";
import {
  Badge,
  Button,
  Card,
  Menu,
  CardHeader,
  ConfirmDialog,
  ErrorState,
  Input,
  Mono,
  PageHeader,
  Spinner,
} from "../components/ui";

// 进程 & 单元（M2.3）：list/ports/info/kill + 单元六动作。锁出守卫——
// vesper-rootd/agent/central、sshd、PID 1 拒绝 kill 和 unit stop/disable，
// 除非带 force。

function fmtMem(bytes: string): string {
  const n = Number(bytes);
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} MB`;
  if (n < 1024 * 1024 * 1024) return `${(n / 1024 / 1024).toFixed(1)} GB`;
  return `${(n / 1024 / 1024 / 1024).toFixed(1)} TB`;
}

const GUARD_UNITS = ["vesper-rootd.service", "vesper-agent.service", "vesper-central.service"];

export function ProcessPage() {
  const { local } = useLocalServer();
  const sid = local?.id;
  const [tab, setTab] = useState<"process" | "unit">("process");
  const procs = useProcessList(sid);
  const ports = useProcessPorts(sid);
  const units = useUnitList(sid, false);
  const post = useProcPost(sid);
  const toast = useUi((s) => s.toast);

  const [killing, setKilling] = useState<ProcessItem | null>(null);
  const [forceKill, setForceKill] = useState(false);
  const [unitActioning, setUnitActioning] = useState<UnitItem | null>(null);
  const [forceUnit, setForceUnit] = useState(false);
  const [unitFilter, setUnitFilter] = useState("");

  const doKill = async () => {
    if (!killing) return;
    try {
      await post.mutateAsync({
        url: "/process/kill",
        body: { pid: killing.pid, signal: forceKill ? "KILL" : "TERM", force: forceKill },
      });
      setKilling(null);
      toast(`已发送信号到 PID ${killing.pid}`);
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doUnit = async (u: UnitItem, action: string, force: boolean) => {
    try {
      await post.mutateAsync({ url: "/process/units/action", body: { name: u.name, action, force } });
      setUnitActioning(null);
      toast(`${u.name} → ${action}`);
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const guardUnit = (u: UnitItem) => GUARD_UNITS.includes(u.name);

  return (
    <div className="space-y-4">
      <PageHeader
        title="进程"
        description={`${procs.data?.total ?? 0} 个进程 · ${ports.data?.ports.length ?? 0} 个监听端口`}
        actions={
          <div className="flex items-center gap-2">
            <div className="bg-muted/40 flex rounded-lg p-0.5">
              <button
                className={`rounded-md px-3 py-1 text-xs ${tab === "process" ? "bg-background shadow-sm" : "text-muted-foreground"}`}
                onClick={() => setTab("process")}
              >
                <span className="inline-flex items-center gap-1"><Activity className="size-3" />进程</span>
              </button>
              <button
                className={`rounded-md px-3 py-1 text-xs ${tab === "unit" ? "bg-background shadow-sm" : "text-muted-foreground"}`}
                onClick={() => setTab("unit")}
              >
                <span className="inline-flex items-center gap-1"><Terminal className="size-3" />服务单元</span>
              </button>
            </div>
            <Button variant="outline" size="sm" onClick={() => void procs.refetch()}>
              <RefreshCw className="size-3.5" />
            </Button>
          </div>
        }
      />

      {tab === "process" ? (
        procs.error ? (
          <ErrorState error={procs.error} onRetry={() => void procs.refetch()} />
        ) : procs.isLoading ? (
          <div className="flex h-64 items-center justify-center"><Spinner /></div>
        ) : (
          <div className="grid gap-4 xl:grid-cols-[1fr_360px]">
            <Card>
              <CardHeader title={`进程 ${procs.data?.total ?? 0}`} />
              <div className="max-h-[600px] overflow-auto">
                <table className="w-full text-sm">
                  <thead className="text-muted-foreground border-b text-left text-xs sticky top-0 bg-card">
                    <tr>
                      <th className="px-4 py-2">PID</th>
                      <th className="px-4 py-2">名称</th>
                      <th className="px-4 py-2">用户</th>
                      <th className="px-4 py-2">内存</th>
                      <th className="px-4 py-2">命令</th>
                      <th className="px-4 py-2" />
                    </tr>
                  </thead>
                  <tbody>
                    {(procs.data?.processes ?? []).map((p) => (
                      <tr key={p.pid} className="border-b last:border-0 hover:bg-muted/40">
                        <td className="px-4 py-1.5"><Mono>{p.pid}</Mono></td>
                        <td className="px-4 py-1.5 font-medium">{p.name}</td>
                        <td className="text-muted-foreground px-4 py-1.5 text-xs">{p.user}</td>
                        <td className="text-muted-foreground px-4 py-1.5 text-xs">{fmtMem(p.memRss)}</td>
                        <td className="text-muted-foreground max-w-[320px] truncate px-4 py-1.5 text-xs">
                          {p.cmd}
                        </td>
                        <td className="px-4 py-1.5 text-right">
                          <Menu
                            trigger={<span className="cursor-pointer px-1 text-muted-foreground hover:text-foreground">⋯</span>}
                            items={[
                              { label: "杀进程", icon: <Skull className="size-3.5 text-red-400" />, danger: true, onClick: () => { setKilling(p); setForceKill(false); } },
                            ]}
                          />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </Card>
            <Card>
              <CardHeader title="监听端口" />
              <div className="max-h-[600px] overflow-auto">
                <table className="w-full text-sm">
                  <thead className="text-muted-foreground border-b text-left text-xs sticky top-0 bg-card">
                    <tr>
                      <th className="px-4 py-2">端口</th>
                      <th className="px-4 py-2">协议</th>
                      <th className="px-4 py-2">地址</th>
                      <th className="px-4 py-2">进程</th>
                    </tr>
                  </thead>
                  <tbody>
                    {(ports.data?.ports ?? []).map((pt, i) => (
                      <tr key={i} className="border-b last:border-0 hover:bg-muted/40">
                        <td className="px-4 py-1.5"><Mono>{pt.port}</Mono></td>
                        <td className="text-muted-foreground px-4 py-1.5 text-xs">{pt.proto}</td>
                        <td className="text-muted-foreground px-4 py-1.5 text-xs">{pt.address}</td>
                        <td className="px-4 py-1.5 text-xs">
                          {pt.process}
                          {pt.pid !== "0" && <Mono className="ml-1 text-muted-foreground">({pt.pid})</Mono>}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </Card>
          </div>
        )
      ) : (
        <Card>
          <CardHeader
            title="服务单元"
            action={
              <div className="flex items-center gap-2">
                <Input
                  placeholder="过滤…"
                  value={unitFilter}
                  onChange={(e) => setUnitFilter(e.target.value)}
                  className="h-7 w-40 text-xs"
                />
                <Button variant="outline" size="sm" onClick={() => void units.refetch()}>
                  <RefreshCw className="size-3.5" />
                </Button>
              </div>
            }
          />
          {units.isLoading ? (
            <div className="flex h-64 items-center justify-center"><Spinner /></div>
          ) : (
            <div className="max-h-[600px] overflow-auto">
              <table className="w-full text-sm">
                <thead className="text-muted-foreground border-b text-left text-xs sticky top-0 bg-card">
                  <tr>
                    <th className="px-4 py-2">单元</th>
                    <th className="px-4 py-2">状态</th>
                    <th className="px-4 py-2">描述</th>
                    <th className="px-4 py-2" />
                  </tr>
                </thead>
                <tbody>
                  {(units.data?.units ?? [])
                    .filter((u) => !unitFilter || u.name.includes(unitFilter))
                    .map((u) => (
                      <tr key={u.name} className="border-b last:border-0 hover:bg-muted/40">
                        <td className="px-4 py-1.5">
                          <span className="inline-flex items-center gap-1.5">
                            <Mono>{u.name}</Mono>
                            {guardUnit(u) && (
  <span title="面板自身单元——stop/disable 需要 force">
    <Lock className="size-3 text-amber-400" />
  </span>
)}
                          </span>
                        </td>
                        <td className="px-4 py-1.5">
                          <Badge tone={u.active === "active" ? "success" : u.active === "failed" ? "destructive" : "muted"}>
                            {u.active}
                          </Badge>
                        </td>
                        <td className="text-muted-foreground max-w-[400px] truncate px-4 py-1.5 text-xs">{u.description}</td>
                        <td className="px-4 py-1.5 text-right">
                          <Menu
                            trigger={<span className="cursor-pointer px-1 text-muted-foreground hover:text-foreground">⋯</span>}
                            items={[
                              { label: "重启", icon: <RotateCw className="size-3.5" />, onClick: () => void doUnit(u, "restart", false) },
                              { label: "更多操作", icon: <Power className="size-3.5" />, onClick: () => { setUnitActioning(u); setForceUnit(false); } },
                            ]}
                          />
                        </td>
                      </tr>
                    ))}
                </tbody>
              </table>
            </div>
          )}
        </Card>
      )}

      <ConfirmDialog
        open={!!killing}
        title={`杀进程 PID ${killing?.pid ?? ""}（${killing?.name ?? ""}）`}
        description={
          <span>
            默认发 SIGTERM；勾 force 发 SIGKILL 并跳过锁出守卫（vesper-rootd / vesper-agent / vesper-central / sshd）。
            {killing && <Mono> {killing.cmd.slice(0, 80)}</Mono>}
          </span>
        }
        confirmLabel="发送信号"
        tone="danger"
        busy={post.isPending}
        onClose={() => setKilling(null)}
        onConfirm={() => void doKill()}
        extra={
          <label className="text-muted-foreground flex items-center gap-2 text-xs">
            <input type="checkbox" checked={forceKill} onChange={(e) => setForceKill(e.target.checked)} />
            force（SIGKILL + 跳过守卫）
          </label>
        }
      />

      <ConfirmDialog
        open={!!unitActioning}
        title={`操作 ${unitActioning?.name ?? ""}`}
        description={
          <span>
            选一个动作。stop/disable 面板自身单元（vesper-rootd / vesper-agent / vesper-central）需要 force。
            {unitActioning && <Mono> {unitActioning.description}</Mono>}
          </span>
        }
        confirmLabel="执行"
        busy={post.isPending}
        onClose={() => setUnitActioning(null)}
        onConfirm={() => unitActioning && void doUnit(unitActioning, "stop", forceUnit)}
        extra={
          <div className="flex flex-col gap-2">
            <label className="text-muted-foreground flex items-center gap-2 text-xs">
              <input type="checkbox" checked={forceUnit} onChange={(e) => setForceUnit(e.target.checked)} />
              force（跳过锁出守卫）
            </label>
            <div className="flex gap-1">
              <Button size="sm" variant="outline" onClick={() => unitActioning && void doUnit(unitActioning, "stop", forceUnit)}>
                <Power className="size-3.5" /> stop
              </Button>
              <Button size="sm" variant="outline" onClick={() => unitActioning && void doUnit(unitActioning, "start", false)}>
                <Play className="size-3.5" /> start
              </Button>
              <Button size="sm" variant="outline" onClick={() => unitActioning && void doUnit(unitActioning, "reload", false)}>
                <RefreshCw className="size-3.5" /> reload
              </Button>
            </div>
          </div>
        }
      />
    </div>
  );
}