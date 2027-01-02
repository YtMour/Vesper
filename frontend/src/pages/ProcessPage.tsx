import { useState } from "react";
import { Activity, Lock, Play, Power, RefreshCw, RotateCw, Skull, Terminal } from "lucide-react";
import { errMessage } from "../lib/api";
import { useProcPost, useProcessList, useProcessPorts, useUnitList, useLocalServer } from "../lib/hooks";
import type { ProcessItem, UnitItem } from "../lib/types";
import { fmtPct } from "../lib/format";
import { useUi } from "../stores/ui";
import {
  Badge,
  Button,
  Card,
  Menu,
  CardHeader,
  ConfirmDialog,
  EmptyState,
  ErrorState,
  Input,
  Mono,
  PageHeader,
  SkeletonRows,
  STICKY_TD,
  STICKY_TH,
} from "../components/ui";

// 进程 & 单元（M2.3）：list/ports/info/kill + 单元六动作。锁出守卫——
// vesper-rootd/agent/central、sshd、PID 1 拒绝 kill 和 unit stop/disable，
// 除非带 force。
//
// M2.10：进程/单元两张表都上批量勾选（批量 TERM / 批量 restart，带确认），
// 加载换 SkeletonRows，空状态进 EmptyState，操作列 sticky。

function fmtMem(bytes: string): string {
  // 内核线程的 memRss 是 -1/NaN（process.list 不报内核线程内存）——
  // NaN 落进 TB 分支就是 "NaN TB"（M2.15 审计抓的）。
  const n0 = Number(bytes);
  if (!Number.isFinite(n0) || n0 <= 0) return "—";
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
  const [selProcs, setSelProcs] = useState<Set<string>>(new Set());
  const [selUnits, setSelUnits] = useState<Set<string>>(new Set());
  const [batchKilling, setBatchKilling] = useState(false);
  const [batchRestarting, setBatchRestarting] = useState(false);

  const procList = procs.data?.processes ?? [];
  const unitList = (units.data?.units ?? []).filter((u) => !unitFilter || u.name.includes(unitFilter));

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

  // 批量（M2.10 ①）：TERM 逐个发、restart 逐开来——锁出守卫在引擎侧，
  // 拦下的进失败计数不拦其余。
  const batchKill = async () => {
    const pids = [...selProcs];
    let ok = 0;
    for (const pid of pids) {
      try {
        await post.mutateAsync({ url: "/process/kill", body: { pid, signal: "TERM", force: false } });
        ok++;
      } catch {
        // keep going
      }
    }
    toast(`已发 TERM 到 ${ok}/${pids.length} 个进程`);
    setSelProcs(new Set());
    void procs.refetch();
  };

  const batchRestartUnits = async () => {
    const names = [...selUnits];
    let ok = 0;
    for (const name of names) {
      try {
        await post.mutateAsync({ url: "/process/units/action", body: { name, action: "restart", force: false } });
        ok++;
      } catch {
        // keep going
      }
    }
    toast(`已重启 ${ok}/${names.length} 个单元`);
    setSelUnits(new Set());
    void units.refetch();
  };

  const guardUnit = (u: UnitItem) => GUARD_UNITS.includes(u.name);

  const toggleProc = (pid: string) => {
    setSelProcs((prev) => {
      const next = new Set(prev);
      if (next.has(pid)) next.delete(pid);
      else next.add(pid);
      return next;
    });
  };
  const toggleUnit = (name: string) => {
    setSelUnits((prev) => {
      const next = new Set(prev);
      if (next.has(name)) next.delete(name);
      else next.add(name);
      return next;
    });
  };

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
            <Button variant="outline" size="sm" onClick={() => { void procs.refetch(); void units.refetch(); }}>
              <RefreshCw className="size-3.5" />
            </Button>
          </div>
        }
      />

      {tab === "process" ? (
        procs.error ? (
          <ErrorState error={procs.error} onRetry={() => void procs.refetch()} />
        ) : (
          <div className="grid gap-4 xl:grid-cols-[1fr_360px]">
            <Card>
              <CardHeader title={`进程 ${procs.data?.total ?? 0}`} />
              {selProcs.size > 0 && (
                <div className="flex items-center gap-2 border-b border-border bg-muted/30 px-4 py-2 text-sm">
                  <span className="text-muted-foreground">已选 {selProcs.size} 个进程</span>
                  <Button variant="outline" size="sm" disabled={post.isPending} onClick={() => setBatchKilling(true)}>
                    <Skull className="size-3.5" /> 杀进程（TERM）
                  </Button>
                  <Button variant="ghost" size="sm" onClick={() => setSelProcs(new Set())}>取消</Button>
                </div>
              )}
              <div className="max-h-[600px] overflow-auto">
                <table className="w-full min-w-[640px] text-sm">
                  <thead className="text-muted-foreground border-b text-left text-xs sticky top-0 bg-card z-10">
                    <tr>
                      <th className="w-8 px-2 py-2">
                        <input
                          type="checkbox"
                          className="accent-primary"
                          aria-label="全选"
                          checked={procList.length > 0 && procList.every((p) => selProcs.has(p.pid))}
                          onChange={(e) => {
                            if (e.target.checked) setSelProcs(new Set(procList.map((p) => p.pid)));
                            else setSelProcs(new Set());
                          }}
                        />
                      </th>
                      <th className="px-4 py-2">PID</th>
                      <th className="px-4 py-2">名称</th>
                      <th className="whitespace-nowrap px-4 py-2">用户</th>
                      <th className="px-4 py-2">CPU</th>
                      <th className="px-4 py-2">内存</th>
                      <th className="px-4 py-2">命令</th>
                      <th className={`${STICKY_TH} px-4 py-2`} />
                    </tr>
                  </thead>
                  <tbody>
                    {procs.isLoading ? (
                      <SkeletonRows cols={8} rows={8} />
                    ) : (
                      procList.map((p, i) => (
                        // pid 会重（process.list 报过 171 行 155 个唯一 pid——
                        // 内核线程重复行），key 带上 index 防碰撞
                        <tr key={`${p.pid}:${i}`} className={`group border-b last:border-0 hover:bg-muted/40 ${selProcs.has(p.pid) ? "bg-primary/5" : ""}`}>
                          <td className="w-8 px-2 py-2">
                            <input
                              type="checkbox"
                              className="accent-primary"
                              aria-label={`选择 ${p.name}`}
                              checked={selProcs.has(p.pid)}
                              onChange={() => toggleProc(p.pid)}
                            />
                          </td>
                          <td className="px-4 py-1.5"><Mono>{p.pid}</Mono></td>
                          <td className="px-4 py-1.5 font-medium">{p.name}</td>
                          <td className="text-muted-foreground px-4 py-1.5 text-xs">{p.user}</td>
                          <td className="text-muted-foreground px-4 py-1.5 text-xs tabular-nums">{fmtPct(p.cpuPercent ?? 0)}</td>
                          <td className="text-muted-foreground px-4 py-1.5 text-xs">{fmtMem(p.memRss)}</td>
                          <td className="text-muted-foreground max-w-[320px] truncate px-4 py-1.5 text-xs">
                            {p.cmd}
                          </td>
                          <td className={`${STICKY_TD} px-4 py-1.5 text-right`}>
                            <Menu
                              align="right"
                              trigger={<span className="cursor-pointer px-1 text-muted-foreground hover:text-foreground">⋯</span>}
                              items={[
                                { label: "杀进程", icon: <Skull className="size-3.5 text-destructive" />, danger: true, onClick: () => { setKilling(p); setForceKill(false); } },
                              ]}
                            />
                          </td>
                        </tr>
                      ))
                    )}
                  </tbody>
                </table>
                {!procs.isLoading && procList.length === 0 && (
                  <EmptyState title="没有进程数据" hint="process.list 一个都没报上来——agent 还活着吗" />
                )}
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
                    {ports.isLoading ? (
                      <SkeletonRows cols={4} rows={5} />
                    ) : (
                      (ports.data?.ports ?? []).map((pt, i) => (
                        <tr key={i} className="border-b last:border-0 hover:bg-muted/40">
                          <td className="px-4 py-1.5"><Mono>{pt.port}</Mono></td>
                          <td className="text-muted-foreground px-4 py-1.5 text-xs">{pt.proto}</td>
                          <td className="text-muted-foreground px-4 py-1.5 text-xs">{pt.address}</td>
                          <td className="px-4 py-1.5 text-xs">
                            {pt.process}
                            {pt.pid !== "0" && <Mono className="ml-1 text-muted-foreground">({pt.pid})</Mono>}
                          </td>
                        </tr>
                      ))
                    )}
                  </tbody>
                </table>
                {!ports.isLoading && (ports.data?.ports ?? []).length === 0 && (
                  <EmptyState title="没有监听端口" hint="ss -lnt 一个都没报上来" />
                )}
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
          {selUnits.size > 0 && (
            <div className="flex items-center gap-2 border-b border-border bg-muted/30 px-4 py-2 text-sm">
              <span className="text-muted-foreground">已选 {selUnits.size} 个单元</span>
              <Button variant="outline" size="sm" disabled={post.isPending} onClick={() => setBatchRestarting(true)}>
                <RotateCw className="size-3.5" /> 重启
              </Button>
              <Button variant="ghost" size="sm" onClick={() => setSelUnits(new Set())}>取消</Button>
            </div>
          )}
          {units.isLoading ? (
            <div className="p-4"><SkeletonRows cols={4} rows={6} /></div>
          ) : (
            <div className="max-h-[600px] overflow-auto">
              <table className="w-full min-w-[560px] text-sm">
                <thead className="text-muted-foreground border-b text-left text-xs sticky top-0 bg-card z-10">
                  <tr>
                    <th className="w-8 px-2 py-2">
                      <input
                        type="checkbox"
                        className="accent-primary"
                        aria-label="全选"
                        checked={unitList.length > 0 && unitList.every((u) => selUnits.has(u.name))}
                        onChange={(e) => {
                          if (e.target.checked) setSelUnits(new Set(unitList.map((u) => u.name)));
                          else setSelUnits(new Set());
                        }}
                      />
                    </th>
                    <th className="px-4 py-2">单元</th>
                    <th className="px-4 py-2">状态</th>
                    <th className="px-4 py-2">描述</th>
                    <th className={`${STICKY_TH} px-4 py-2`} />
                  </tr>
                </thead>
                <tbody>
                  {unitList.map((u) => (
                    <tr key={u.name} className={`group border-b last:border-0 hover:bg-muted/40 ${selUnits.has(u.name) ? "bg-primary/5" : ""}`}>
                      <td className="w-8 px-2 py-2">
                        <input
                          type="checkbox"
                          className="accent-primary"
                          aria-label={`选择 ${u.name}`}
                          checked={selUnits.has(u.name)}
                          onChange={() => toggleUnit(u.name)}
                        />
                      </td>
                      <td className="px-4 py-1.5">
                        <span className="inline-flex items-center gap-1.5">
                          <Mono>{u.name}</Mono>
                          {guardUnit(u) && (
                            <span title="面板自身单元——stop/disable 需要 force">
                              <Lock className="size-3 text-warning" />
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
                      <td className={`${STICKY_TD} px-4 py-1.5 text-right`}>
                        <Menu
                          align="right"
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
              {unitList.length === 0 && (
                <EmptyState
                  title={unitFilter ? `没有匹配「${unitFilter}」的单元` : "没有单元"}
                  hint={unitFilter ? "换个过滤词" : "unit.list 空——systemd 没报东西"}
                />
              )}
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
        open={batchKilling}
        title={`杀 ${selProcs.size} 个进程`}
        description="逐个发 SIGTERM（不带 force）——锁出守卫拦下的（vesper-rootd / agent / central / sshd / PID 1）会计入失败。要 SIGKILL 就逐个来勾 force。"
        confirmLabel="全部发送"
        tone="danger"
        busy={post.isPending}
        onClose={() => setBatchKilling(false)}
        onConfirm={async () => {
          await batchKill();
          setBatchKilling(false);
        }}
      />

      <ConfirmDialog
        open={batchRestarting}
        title={`重启 ${selUnits.size} 个单元`}
        description="逐个 systemctl restart（不带 force）——面板自身单元和锁出守卫拦下的计入失败。有依赖关系的单元一个一个来更稳。"
        confirmLabel="全部重启"
        tone="danger"
        busy={post.isPending}
        onClose={() => setBatchRestarting(false)}
        onConfirm={async () => {
          await batchRestartUnits();
          setBatchRestarting(false);
        }}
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