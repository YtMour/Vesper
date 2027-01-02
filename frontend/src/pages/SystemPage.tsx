import { useState } from "react";
import { Pencil, RefreshCw, Trash2 } from "lucide-react";
import { errMessage } from "../lib/api";
import {
  useAptSources,
  useHostInfo,
  useHostPost,
  useLocalServer,
  useNetApply,
  useNetRead,
  useSysinfoClean,
  useSysinfoDisks,
  useSysinfoJournal,
  useSysinfoNetwork,
  useSysinfoOverview,
  useSysGpu,
} from "../lib/hooks";
import { api } from "../lib/api";
import type { NetIfaceSummary } from "../lib/types";
import type { DiskItem } from "../lib/types";
import { useUi } from "../stores/ui";
import {
  Badge,
  Button,
  Card,
  CardHeader,
  ConfirmDialog,
  ErrorState,
  Input,
  Mono,
  PageHeader,
  ProgressBar,
  Select,
  SkeletonBlock,
  EmptyState,
  StatCard,
  Table,
  Tabs,
  Td,
  Th,
  Tr,
} from "../components/ui";

// 系统（M2.3 host tools）：概览卡 + 磁盘 + 网络 + 日志 + 清理。
// 全部 root 特权走 task 管线；clean 带 "clean" 锁。

function fmtBytes(size: string): string {
  const n = Number(size);
  if (!Number.isFinite(n) || n === 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  let v = n;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}

function fmtUptime(sec: string): string {
  const s = Number(sec);
  if (!Number.isFinite(s) || s <= 0) return "—";
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (d > 0) return `${d} 天 ${h} 小时`;
  if (h > 0) return `${h} 小时 ${m} 分`;
  return `${m} 分`;
}

const CLEAN_TARGETS = [
  { id: "journal", label: "journal 真空（≤200M）" },
  { id: "docker", label: "docker prune（停止容器/悬空镜像）" },
  { id: "apt", label: "apt 缓存清理" },
];

export function SystemPage() {
  const { local } = useLocalServer();
  const sid = local?.id;
  const toast = useUi((s) => s.toast);
  const [tab, setTab] = useState("overview");
  const [showAllDisks, setShowAllDisks] = useState(false);
  const [journalUnit, setJournalUnit] = useState("");
  const [journalGrep, setJournalGrep] = useState("");
  const [cleaning, setCleaning] = useState(false);
  const [cleanTargets, setCleanTargets] = useState<string[]>(["journal"]);

  const overview = useSysinfoOverview(sid);
  const disks = useSysinfoDisks(sid, showAllDisks);
  const network = useSysinfoNetwork(sid);
  const journal = useSysinfoJournal(sid, { lines: 500, unit: journalUnit || undefined, grep: journalGrep || undefined });
  const clean = useSysinfoClean(sid);
  const net = useNetRead(sid);
  const netApply = useNetApply(sid);
  const [applyingNet, setApplyingNet] = useState(false);
  const hostInfo = useHostInfo(sid);
  const apt = useAptSources(sid);
  const hostPost = useHostPost(sid);
  const [hostnameInput, setHostnameInput] = useState("");
  const [tzInput, setTzInput] = useState("");
  const [aptEditing, setAptEditing] = useState<string | null>(null);
  const [aptContent, setAptContent] = useState("");

  const doClean = async () => {
    try {
      const results = await clean.mutateAsync(cleanTargets);
      setCleaning(false);
      const ok = results.filter((r) => r.ok).length;
      toast(`清理完成：${ok}/${results.length} 个目标成功`);
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  return (
    <div className="space-y-4">
      <PageHeader
        title="系统"
        description="主机概览、磁盘、网络、日志与清理"
        actions={
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              void overview.refetch();
              void disks.refetch();
              void network.refetch();
              void journal.refetch();
            }}
          >
            <RefreshCw className="size-3.5" /> 刷新
          </Button>
        }
      />

      <Tabs
        tabs={[
          { id: "overview", label: "概览" },
          { id: "disks", label: "磁盘" },
          { id: "network", label: "网络" },
          { id: "journal", label: "日志" },
          { id: "clean", label: "清理" },
          { id: "net", label: "netplan" },
          { id: "host", label: "主机" },
        ]}
        value={tab}
        onChange={setTab}
      />

      {tab === "overview" && (
        <div className="space-y-4">
          {overview.isError && <ErrorState error={overview.error} onRetry={() => void overview.refetch()} />}
          {overview.isLoading && <SkeletonBlock rows={6} />}
          {overview.data && (
            <>
              <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
                <StatCard label="主机名" value={overview.data.hostname} hint={`${overview.data.osName || "Linux"} ${overview.data.osVersion || ""}`} />
                <StatCard label="内核" value={overview.data.kernel} hint={overview.data.arch} />
                <StatCard label="运行时间" value={fmtUptime(overview.data.uptimeSeconds)} hint={`启动于 ${overview.data.bootTime || "—"}`} />
                <StatCard
                  label="负载"
                  value={Number(overview.data.load1 ?? 0).toFixed(2)}
                  hint={`5m ${Number(overview.data.load5 ?? 0).toFixed(2)} · 15m ${Number(overview.data.load15 ?? 0).toFixed(2)}`}
                  tone={Number(overview.data.load1 ?? 0) > Number(overview.data.cpuCores || 4) ? "warning" : "default"}
                />
                <StatCard
                  label="内存"
                  value={fmtBytes(overview.data.memUsed)}
                  hint={`共 ${fmtBytes(overview.data.memTotal)}`}
                />
                <StatCard label="交换" value={fmtBytes(overview.data.swapUsed)} hint={`共 ${fmtBytes(overview.data.swapTotal)}`} />
                <StatCard
                  label="根磁盘"
                  value={fmtBytes(overview.data.diskUsed)}
                  hint={`共 ${fmtBytes(overview.data.diskTotal)} · 余 ${fmtBytes(overview.data.diskFree)}`}
                />
                <StatCard label="CPU" value={`${overview.data.cpuCores} 核`} hint={overview.data.cpuModel} />
              </div>
              <Card>
                <CardHeader title="内存使用" />
                <div className="px-4 pb-4">
                  <ProgressBar
                    pct={
                      Number(overview.data.memTotal) > 0
                        ? Math.round((Number(overview.data.memUsed) / Number(overview.data.memTotal)) * 100)
                        : null
                    }
                  />
                </div>
              </Card>
              <GpuCard serverId={sid} />
            </>
          )}
        </div>
      )}

      {tab === "disks" && (
        <Card>
          <CardHeader
            title="文件系统"
            action={
              <Button variant="outline" size="sm" onClick={() => setShowAllDisks((v) => !v)}>
                {showAllDisks ? "只看真实文件系统" : "显示全部"}
              </Button>
            }
          />
          {disks.isLoading && <SkeletonBlock rows={4} />}
          {disks.isError && <div className="p-4"><ErrorState error={disks.error} onRetry={() => void disks.refetch()} /></div>}
          {disks.data && (
            <Table>
              <thead>
                <tr>
                  <Th>设备</Th>
                  <Th>挂载点</Th>
                  <Th>类型</Th>
                  <Th className="text-right">已用</Th>
                  <Th className="text-right">可用</Th>
                  <Th className="text-right">使用率</Th>
                </tr>
              </thead>
              <tbody>
                {disks.data.map((d: DiskItem) => (
                  <Tr key={d.mount}>
                    <Td><Mono>{d.filesystem}</Mono></Td>
                    <Td><Mono>{d.mount}</Mono></Td>
                    <Td>{d.type}</Td>
                    <Td className="text-right tabular-nums">{fmtBytes(d.used)}</Td>
                    <Td className="text-right tabular-nums">{fmtBytes(d.avail)}</Td>
                    <Td className="text-right">
                      <Badge tone={parseInt(d.usePercent) >= 90 ? "destructive" : parseInt(d.usePercent) >= 75 ? "warning" : "muted"}>
                        {d.usePercent}
                      </Badge>
                    </Td>
                  </Tr>
                ))}
              </tbody>
            </Table>
          )}
        </Card>
      )}

      {tab === "network" && (
        <div className="space-y-4">
          {network.isError && <ErrorState error={network.error} onRetry={() => void network.refetch()} />}
          {network.isLoading && <SkeletonBlock rows={5} />}
          {network.data && (
            <>
              <Card>
                <CardHeader title={`默认路由：${network.data.defaultDev || "—"} via ${network.data.defaultVia || "—"}`} />
                <div className="px-4 pb-4 text-sm text-muted-foreground">
                  DNS：{network.data.nameservers.length ? network.data.nameservers.map((ns) => <Mono key={ns}>{ns}</Mono>).join("、") : "—"}
                </div>
              </Card>
              {network.data.interfaces.map((itf) => (
                <Card key={itf.name}>
                  <CardHeader
                    title={
                      <span className="flex items-center gap-2">
                        <Mono>{itf.name}</Mono>
                        <Badge tone={itf.state === "up" ? "success" : "muted"}>{itf.state}</Badge>
                        <span className="text-xs text-muted-foreground">MTU {itf.mtu}</span>
                      </span>
                    }
                  />
                  <div className="space-y-1 px-4 pb-4 text-sm">
                    {itf.mac && <div className="text-muted-foreground">MAC <Mono>{itf.mac}</Mono></div>}
                    {itf.addrs4.map((a) => (
                      <div key={a}><Mono>{a}</Mono></div>
                    ))}
                    {itf.addrs6.map((a) => (
                      <div key={a} className="text-muted-foreground"><Mono>{a}</Mono></div>
                    ))}
                  </div>
                </Card>
              ))}
            </>
          )}
        </div>
      )}

      {tab === "journal" && (
        <Card>
          <CardHeader
            title="journal 日志"
            action={
              <div className="flex items-center gap-2">
                <Input
                  placeholder="unit（如 vesper-agent.service）"
                  className="h-8 w-56"
                  value={journalUnit}
                  onChange={(e) => setJournalUnit(e.target.value)}
                />
                <Input
                  placeholder="过滤子串"
                  className="h-8 w-40"
                  value={journalGrep}
                  onChange={(e) => setJournalGrep(e.target.value)}
                />
                <Button variant="outline" size="sm" onClick={() => void journal.refetch()}>
                  <RefreshCw className="size-3.5" />
                </Button>
              </div>
            }
          />
          {journal.isLoading && <SkeletonBlock rows={8} />}
          {journal.isError && <div className="p-4"><ErrorState error={journal.error} onRetry={() => void journal.refetch()} /></div>}
          {journal.data && (
            <pre className="max-h-[60vh] overflow-auto bg-muted/40 p-3 text-xs leading-5">
              {journal.data.content || "（无输出）"}
            </pre>
          )}
        </Card>
      )}

      {tab === "clean" && (
        <Card>
          <CardHeader
            title="清理"
            action={
              <Button size="sm" onClick={() => setCleaning(true)} disabled={clean.isPending}>
                <Trash2 className="size-3.5" /> 清理选中目标
              </Button>
            }
          />
          <div className="space-y-2 px-4 pb-4">
            {CLEAN_TARGETS.map((t) => (
              <label key={t.id} className="flex items-center gap-2 text-sm">
                <input
                  type="checkbox"
                  checked={cleanTargets.includes(t.id)}
                  onChange={(e) =>
                    setCleanTargets((prev) =>
                      e.target.checked ? [...prev, t.id] : prev.filter((x) => x !== t.id),
                    )
                  }
                />
                {t.label}
              </label>
            ))}
            {clean.data && clean.data.length > 0 && (
              <div className="space-y-2 pt-2">
                {clean.data.map((r) => (
                  <div key={r.target} className="rounded border border-border p-2 text-xs">
                    <div className="mb-1 flex items-center gap-2">
                      <Mono>{r.target}</Mono>
                      <Badge tone={r.ok ? "success" : "destructive"}>{r.ok ? "成功" : "失败"}</Badge>
                    </div>
                    {r.output && <pre className="max-h-32 overflow-auto text-muted-foreground">{r.output}</pre>}
                  </div>
                ))}
              </div>
            )}
          </div>
        </Card>
      )}

      {tab === "net" && (
        <div className="space-y-4">
          <Card>
            <CardHeader
              title="netplan"
              action={
                <span className="flex gap-2">
                  <Button variant="outline" size="sm" onClick={() => void net.refetch()}>
                    <RefreshCw className="size-3.5" />
                  </Button>
                  <Button size="sm" onClick={() => setApplyingNet(true)} disabled={netApply.isPending}>
                    apply
                  </Button>
                </span>
              }
            />
            {net.isLoading && <SkeletonBlock rows={3} />}
            {net.isError && <div className="p-4"><ErrorState error={net.error} onRetry={() => void net.refetch()} /></div>}
            {net.data && net.data.files.length === 0 && (
              <EmptyState title="/etc/netplan 里没有 yaml" hint="下方编辑框写入后会生成 50-vesper.yaml" />
            )}
            {net.data && net.data.files.length > 0 && (
              <div className="space-y-3 px-4 pb-4">
                {net.data.files.map((f) => (
                  <div key={f.path}>
                    <Mono className="text-xs text-muted-foreground">{f.path}</Mono>
                    <pre className="mt-1 max-h-48 overflow-auto bg-muted/40 p-2 text-xs leading-5">{f.content}</pre>
                  </div>
                ))}
              </div>
            )}
          </Card>
          {net.data && net.data.interfaces.length > 0 && (
            <Card>
              <CardHeader title="接口摘要" />
              <NetEditForm sid={sid} ifaces={net.data.interfaces} />
              <Table>
                <thead>
                  <tr>
                    <Th>接口</Th>
                    <Th>段</Th>
                    <Th>地址</Th>
                    <Th>网关</Th>
                    <Th>DHCP</Th>
                    <Th>MTU</Th>
                  </tr>
                </thead>
                <tbody>
                  {net.data.interfaces.map((itf: NetIfaceSummary) => (
                    <Tr key={itf.section + "/" + itf.name}>
                      <Td><Mono>{itf.name}</Mono>{itf.matchMac && <div className="text-xs text-muted-foreground"><Mono>{itf.matchMac}</Mono></div>}</Td>
                      <Td>{itf.section}</Td>
                      <Td>
                        {itf.addresses.length ? itf.addresses.map((a) => <div key={a}><Mono>{a}</Mono></div>) : "—"}
                        {itf.nameservers.length > 0 && (
                          <div className="text-xs text-muted-foreground">DNS: {itf.nameservers.join(", ")}</div>
                        )}
                      </Td>
                      <Td>{itf.gateway4 || itf.gateway6 || "—"}</Td>
                      <Td>{itf.dhcp4 ? "v4" : ""}{itf.dhcp6 ? " v6" : ""}{!itf.dhcp4 && !itf.dhcp6 ? "—" : ""}</Td>
                      <Td className="tabular-nums">{itf.mtu || "—"}</Td>
                    </Tr>
                  ))}
                </tbody>
              </Table>
            </Card>
          )}
        </div>
      )}

      {tab === "host" && (
        <div className="space-y-4">
          <Card>
            <CardHeader title="主机信息" />
            {hostInfo.isLoading && <SkeletonBlock rows={4} />}
            {hostInfo.isError && <div className="p-4"><ErrorState error={hostInfo.error} onRetry={() => void hostInfo.refetch()} /></div>}
            {hostInfo.data && (
              <div className="grid grid-cols-2 gap-3 p-4 text-sm lg:grid-cols-4">
                <div><div className="text-muted-foreground text-xs">主机名</div><Mono>{hostInfo.data.hostname}</Mono></div>
                <div><div className="text-muted-foreground text-xs">时区</div><Mono>{hostInfo.data.timezone}</Mono></div>
                <div><div className="text-muted-foreground text-xs">虚拟化</div><Mono>{hostInfo.data.virtualization || "—"}</Mono></div>
                <div><div className="text-muted-foreground text-xs">时钟同步</div><Mono>{hostInfo.data.clockSync ? "yes" : "no"}</Mono></div>
                <div className="col-span-2"><div className="text-muted-foreground text-xs">Machine ID</div><Mono className="text-xs">{hostInfo.data.machineId}</Mono></div>
                <div className="col-span-2"><div className="text-muted-foreground text-xs">Boot ID</div><Mono className="text-xs">{hostInfo.data.bootId}</Mono></div>
              </div>
            )}
            <div className="flex gap-2 border-t border-border p-4">
              <Input placeholder="新主机名" value={hostnameInput} onChange={(e) => setHostnameInput(e.target.value)} />
              <Input placeholder="时区（如 Asia/Shanghai）" value={tzInput} onChange={(e) => setTzInput(e.target.value)} />
              <Button size="sm" disabled={(!hostnameInput && !tzInput) || hostPost.isPending} onClick={async () => {
                try {
                  await hostPost.mutateAsync({ url: "/host/set", body: { hostname: hostnameInput, timezone: tzInput } });
                  toast("主机设置已更新");
                  setHostnameInput("");
                  setTzInput("");
                } catch (e) {
                  toast(errMessage(e), "error");
                }
              }}>应用</Button>
            </div>
          </Card>
          <Card>
            <CardHeader title="apt 源" />
            {apt.isLoading && <SkeletonBlock rows={4} />}
            {apt.isError && <div className="p-4"><ErrorState error={apt.error} onRetry={() => void apt.refetch()} /></div>}
            {apt.data && apt.data.files.map((f) => (
              <div key={f.name} className="border-t border-border p-4">
                <div className="mb-1 flex items-center justify-between">
                  <Mono className="text-xs">{f.name}</Mono>
                  <Button variant="ghost" size="sm" onClick={() => { setAptEditing(f.name); setAptContent(f.content); }}>
                    <Pencil className="size-3.5" />
                  </Button>
                </div>
                <pre className="max-h-40 overflow-auto bg-muted/40 p-2 text-xs leading-5">{f.content}</pre>
              </div>
            ))}
            {apt.data && apt.data.sourcesList && (
              <div className="border-t border-border p-4">
                <div className="mb-1 flex items-center justify-between">
                  <Mono className="text-xs">sources.list</Mono>
                  <Button variant="ghost" size="sm" onClick={() => { setAptEditing(""); setAptContent(apt.data?.sourcesList ?? ""); }}>
                    <Pencil className="size-3.5" />
                  </Button>
                </div>
                <pre className="max-h-40 overflow-auto bg-muted/40 p-2 text-xs leading-5">{apt.data.sourcesList}</pre>
              </div>
            )}
          </Card>
          {aptEditing !== null && (
            <Card>
              <CardHeader title={aptEditing ? `编辑 ${aptEditing}` : "编辑 sources.list"} />
              <div className="space-y-2 p-4">
                <textarea className="h-48 w-full rounded border border-border bg-muted/30 p-2 font-mono text-xs" value={aptContent} onChange={(e) => setAptContent(e.target.value)} />
                <div className="flex justify-end gap-2">
                  <Button variant="outline" size="sm" onClick={() => setAptEditing(null)}>取消</Button>
                  <Button size="sm" disabled={hostPost.isPending} onClick={async () => {
                    try {
                      await hostPost.mutateAsync({ url: "/host/apt", body: { name: aptEditing, content: aptContent } });
                      toast("apt 源已写入");
                      setAptEditing(null);
                    } catch (e) {
                      toast(errMessage(e), "error");
                    }
                  }}>写入</Button>
                </div>
              </div>
            </Card>
          )}
        </div>
      )}

      <ConfirmDialog
        open={applyingNet}
        title="应用 netplan"
        description="netplan apply 会瞬断网络。配置坏了 = 主机失联直到控制台救援——确认配置没问题再按。"
        confirmLabel="apply"
        tone="danger"
        busy={netApply.isPending}
        onConfirm={() => void netApply.mutateAsync(true).then(() => { setApplyingNet(false); toast("netplan 已 apply"); }).catch((e) => { toast(errMessage(e), "error"); })}
        onClose={() => setApplyingNet(false)}
      />

      <ConfirmDialog
        open={cleaning}
        title="执行清理"
        description={`将运行：${cleanTargets.map((t) => CLEAN_TARGETS.find((x) => x.id === t)?.label ?? t).join("、")}`}
        confirmLabel="清理"
        busy={clean.isPending}
        onConfirm={() => void doClean()}
        onClose={() => setCleaning(false)}
      />
    </div>
  );
}
function NetEditForm(props: { sid: string | undefined; ifaces: NetIfaceSummary[] }) {
  const [name, setName] = useState("");
  const [addresses, setAddresses] = useState("");
  const [nameservers, setNameservers] = useState("");
  const [gateway4, setGateway4] = useState("");
  const [mtu, setMtu] = useState("");
  const [matchMac, setMatchMac] = useState("");
  const [diff, setDiff] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const toast = useUi((s) => s.toast);
  const netApply = useNetApply(props.sid);
  const netRead = useNetRead(props.sid);

  const iface = props.ifaces.find((i) => i.name === name);
  const buildBody = () => ({
    file: "50-vesper.yaml",
    interface: {
      name,
      addresses: addresses.split(",").map((s) => s.trim()).filter(Boolean),
      nameservers: nameservers.split(",").map((s) => s.trim()).filter(Boolean),
      gateway4,
      dhcp4: false,
      dhcp6: false,
      mtu,
      match_mac: matchMac,
    },
  });

  const doDiff = async () => {
    try {
      const r = await api.post<{ result?: { result?: { rendered?: string } } }>(
        `/api/v1/servers/${props.sid}/net/diff`,
        buildBody(),
      );
      const inner = (r.result?.result ?? r.result) as { rendered?: string } | undefined;
      setDiff(inner?.rendered ?? "");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doSet = async () => {
    setBusy(true);
    try {
      await api.post(`/api/v1/servers/${props.sid}/net/set`, buildBody());
      toast("netplan 文件已写入 50-vesper.yaml");
      void netRead.refetch();
    } catch (e) {
      toast(errMessage(e), "error");
    } finally {
      setBusy(false);
    }
  };

  const doApply = async () => {
    setBusy(true);
    try {
      await netApply.mutateAsync(true);
      toast("netplan 已 apply");
    } catch (e) {
      toast(errMessage(e), "error");
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="space-y-3 border-t border-border p-4">
      <div className="text-sm font-medium">编辑 netplan（写入 50-vesper.yaml）</div>
      <div className="grid grid-cols-2 gap-2 text-xs">
        <select className="rounded border border-border bg-background px-2 py-1" value={name} onChange={(e) => { setName(e.target.value); const it = props.ifaces.find((i) => i.name === e.target.value); if (it) { setAddresses(it.addresses.join(", ")); setNameservers(it.nameservers.join(", ")); setGateway4(it.gateway4); setMtu(it.mtu); setMatchMac(it.matchMac); } }}>
          <option value="">选接口…</option>
          {props.ifaces.map((i) => <option key={i.name} value={i.name}>{i.name}</option>)}
        </select>
        <Input placeholder="MAC match（可选）" value={matchMac} onChange={(e) => setMatchMac(e.target.value)} />
        <Input placeholder="地址（逗号分隔 cidr）" value={addresses} onChange={(e) => setAddresses(e.target.value)} />
        <Input placeholder="DNS（逗号分隔）" value={nameservers} onChange={(e) => setNameservers(e.target.value)} />
        <Input placeholder="gateway4" value={gateway4} onChange={(e) => setGateway4(e.target.value)} />
        <Input placeholder="MTU（可选）" value={mtu} onChange={(e) => setMtu(e.target.value)} />
      </div>
      <div className="flex gap-2">
        <Button variant="outline" size="sm" disabled={!name || busy} onClick={() => void doDiff()}>diff</Button>
        <Button variant="outline" size="sm" disabled={!name || busy} onClick={() => void doSet()}>写入</Button>
        <Button size="sm" disabled={!name || busy} onClick={() => void doApply()}>apply</Button>
      </div>
      {diff !== null && (
        <pre className="max-h-48 overflow-auto bg-muted/40 p-2 text-xs leading-5">{diff}</pre>
      )}
    </div>
  );
}

// ---- GPU card (M2.14, 1Panel gpu 吸纳) -----------------------------------------------

function GpuCard(props: { serverId: string | undefined }) {
  const gpu = useSysGpu(props.serverId);
  const gpus = gpu.data?.gpus ?? [];
  return (
    <Card>
      <CardHeader
        title="GPU"
        action={
          gpu.data?.driverVersion ? (
            <span className="text-xs text-muted-foreground">
              驱动 <Mono>{gpu.data.driverVersion}</Mono>
            </span>
          ) : undefined
        }
      />
      {gpu.isLoading ? (
        <SkeletonBlock rows={2} />
      ) : gpus.length === 0 ? (
        <div className="px-4 pb-4 text-sm text-muted-foreground">
          未检测到 NVIDIA GPU——nvidia-smi 不在或没有驱动，都算没有。
        </div>
      ) : (
        <table className="w-full text-sm">
          <thead className="text-muted-foreground border-b text-left text-xs">
            <tr>
              <th className="px-4 py-2">型号</th>
              <th className="px-4 py-2 text-right">显存</th>
              <th className="px-4 py-2 text-right">利用率</th>
              <th className="px-4 py-2 text-right">温度</th>
            </tr>
          </thead>
          <tbody>
            {gpus.map((g, i) => (
              <tr key={i} className="border-b last:border-0">
                <td className="px-4 py-2"><Mono className="text-xs">{g.name}</Mono></td>
                <td className="px-4 py-2 text-right tabular-nums">
                  {fmtBytes(g.memUsed)} / {fmtBytes(g.memTotal)}
                </td>
                <td className="px-4 py-2 text-right tabular-nums">{g.utilization.toFixed(0)}%</td>
                <td className="px-4 py-2 text-right tabular-nums">{g.temperature}°C</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </Card>
  );
}
