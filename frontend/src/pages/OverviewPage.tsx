import { Link, useNavigate } from "react-router-dom";
import { useQueries } from "@tanstack/react-query";
import {
  Activity,
  Boxes,
  Cpu,
  HardDrive,
  Layers,
  ListChecks,
  MemoryStick,
  ScrollText,
  Server as ServerIcon,
  Settings,
  Network,
  Container,
  AlertTriangle,
  TerminalSquare,
  FolderOpen,
  Globe,
  Camera,
} from "lucide-react";
import { fmtAgo, fmtBytes, resultLabel, statusLabel } from "../lib/format";
import {
  pickMetric,
  useAudit,
  useDockerInfo,
  useMetricRange,
  useMetrics,
  useServers,
  useSysInfo,
  useTasks,
  useLocalServer,
  useProcessPorts,
} from "../lib/hooks";
import type { DockerInfo } from "../lib/types";
import { useAuth } from "../stores/auth";
import { useTerminal } from "../stores/terminal";
import { Meter, Sparkline } from "../components/charts";
import {
  Badge,
  Button,
  Card,
  CardHeader,
  EmptyState,
  KeyValue,
  Mono,
  PageHeader,
  StatCard,
  statusTone,
  StatusDot,
  Table,
  Td,
  Th,
  Tr,
  SkeletonBlock,
} from "../components/ui";

// Overview: the landing page — a resource strip (CPU / 内存 / 磁盘 / 网络),
// a 系统信息 card fed by sys.info, and 快捷访问.
// Multi-server chrome (状态分布环、Server Health 表) is gone — single panel,
// one host. Every number still comes from a real endpoint; missing samples
// render an explicit unavailable state (productization §5.1).

const QUICK_LINKS = [
  { to: "/docker", label: "Docker", icon: Boxes },
  { to: "/compose", label: "Compose", icon: Layers },
  { to: "/tasks", label: "任务", icon: ListChecks },
  { to: "/audit", label: "审计", icon: ScrollText },
  { to: "/servers", label: "服务器", icon: ServerIcon },
  { to: "/settings", label: "设置", icon: Settings },
];

export function OverviewPage() {
  const navigate = useNavigate();
  const { local } = useLocalServer();
  const openTerm = useTerminal((s) => s.openSession);
  const ports = useProcessPorts(local?.id);
  const openTerminalSession = () => openTerm(local?.name);
  const can = useAuth((s) => s.can);
  const servers = useServers();
  const tasks = useTasks({ limit: 200 });
  const audit = useAudit({ limit: 6 });

  const list = servers.data ?? [];
  const online = list.filter((s) => s.status === "online");
  const taskList = tasks.data ?? [];
  const pending = taskList.filter((t) => ["pending", "dispatched", "running"].includes(t.status)).length;
  const failed = taskList.filter((t) => ["failed", "expired"].includes(t.status)).length;

  // Running containers: sum docker.info across online servers (docker:read).
  const canDocker = can("docker:read");
  const dockerInfoTargets = canDocker ? online.slice(0, 8) : [];
  const dockerQueries = useQueries({
    queries: dockerInfoTargets.map((s) => ({
      queryKey: ["docker", "info", s.id],
      queryFn: async () => {
        const r = await fetch(`/api/v1/servers/${s.id}/docker/info`, { credentials: "include" });
        if (!r.ok) throw new Error(`docker.info ${r.status}`);
        const body = (await r.json()) as { status: string; result?: DockerInfo };
        if (body.status !== "succeeded" || !body.result) throw new Error("docker.info failed");
        return body.result;
      },
      retry: 1,
      staleTime: 30_000,
    })),
  });
  const dockerLoaded = dockerQueries.length > 0 && dockerQueries.every((q) => q.data !== undefined);
  const runningContainers = dockerQueries.reduce((a, q) => a + Number(q.data?.containersRunning ?? 0), 0);

  const hostId = online[0]?.id;

  return (
    <div className="space-y-6">
      <PageHeader
        title="总览"
        description="本机实时状态 — 资源 · 系统 · 任务"
        actions={
          <div className="flex items-center gap-2">
            <Button variant="outline" size="sm" onClick={openTerminalSession}>
              <TerminalSquare size={13} /> 终端
            </Button>
            <Button variant="outline" size="sm" onClick={() => navigate("/files")}>
              <FolderOpen size={13} /> 文件
            </Button>
            <Button variant="outline" size="sm" onClick={() => navigate("/sites")}>
              <Globe size={13} /> 站点
            </Button>
            <Button variant="outline" size="sm" onClick={() => navigate("/snapshots")}>
              <Camera size={13} /> 快照
            </Button>
          </div>
        }
      />

      <div className="grid grid-cols-2 gap-4 md:grid-cols-4">
        <StatCard
          label="运行容器"
          value={
            !canDocker ? "—" : online.length === 0 ? "0" : dockerLoaded ? runningContainers : "…"
          }
          tone="success"
          icon={<Container size={18} />}
          hint={canDocker ? (dockerLoaded ? "本机 daemon" : "读取中") : undefined}
          to="/docker"
        />
        <StatCard
          label="待处理任务"
          value={tasks.data === undefined ? "…" : pending}
          tone={pending ? "warning" : "default"}
          icon={<ListChecks size={18} />}
          hint={tasks.data === undefined ? undefined : pending ? `${pending} 个在跑` : "全部已处理"}
          to="/tasks"
        />
        <StatCard
          label="失败任务"
          value={tasks.data === undefined ? "…" : failed}
          tone={failed ? "destructive" : "default"}
          icon={<AlertTriangle size={18} />}
          hint={failed ? "去任务中心看" : "零失败"}
          to="/tasks"
        />
        <StatCard
          label="监听端口"
          value={ports.data === undefined ? "…" : String((ports.data?.ports ?? []).length)}
          icon={<Network size={18} />}
          hint="tcp + udp · process.list"
          to="/process"
        />
      </div>

      <ResourceStrip serverId={hostId} />

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
        <SysInfoCard serverId={hostId} className="lg:col-span-2" />
        <Card>
          <CardHeader title="快捷访问" />
          <div className="grid grid-cols-2 gap-2.5 p-5 pt-4">
            {QUICK_LINKS.map(({ to, label, icon: Icon }) => (
              <Link
                key={to}
                to={to}
                className="flex items-center gap-2.5 rounded-md border border-border bg-elevated px-3 py-2.5 text-sm transition-colors hover:border-primary/40 hover:bg-hover-surface"
              >
                <Icon size={15} className="text-muted-foreground" />
                {label}
              </Link>
            ))}
          </div>
        </Card>
      </div>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader
            title="最近任务"
            action={
              <Link to="/tasks" className="text-xs text-primary hover:underline">
                全部 →
              </Link>
            }
          />
          <Table>
            <thead>
              <Tr className="border-b border-border">
                <Th>状态</Th>
                <Th>Op</Th>
                <Th>时间</Th>
              </Tr>
            </thead>
            <tbody>
              {taskList.slice(0, 6).map((t) => (
                <Tr key={t.id} className="hover:bg-muted/40">
                  <Td>
                    <span className="flex items-center gap-2">
                      <StatusDot status={t.status} />
                      <Badge tone={statusTone(t.status)}>{statusLabel(t.status)}</Badge>
                    </span>
                  </Td>
                  <Td>
                    <Link to={`/tasks/${t.id}`} className="hover:text-primary">
                      <Mono>{t.op}</Mono>
                    </Link>
                  </Td>
                  <Td className="text-xs text-muted-foreground">{fmtAgo(t.created_at)}</Td>
                </Tr>
              ))}
              {taskList.length === 0 && (
                <Tr>
                  <Td colSpan={3}>
                    <EmptyState title="暂无任务" />
                  </Td>
                </Tr>
              )}
            </tbody>
          </Table>
        </Card>

        <Card>
          <CardHeader
            title="最近审计"
            action={
              <Link to="/audit" className="text-xs text-primary hover:underline">
                全部 →
              </Link>
            }
          />
          <Table>
            <thead>
              <Tr className="border-b border-border">
                <Th>Actor</Th>
                <Th>Action</Th>
                <Th>结果</Th>
                <Th>时间</Th>
              </Tr>
            </thead>
            <tbody>
              {(audit.data ?? []).slice(0, 6).map((a) => (
                <Tr key={a.id} className="hover:bg-muted/40">
                  <Td>
                    <Mono>{a.actor_name || a.actor_type}</Mono>
                  </Td>
                  <Td>
                    <Mono>{a.action}</Mono>
                  </Td>
                  <Td>
                    <Badge tone={a.result === "success" ? "success" : "destructive"}>{resultLabel(a.result)}</Badge>
                  </Td>
                  <Td className="text-xs text-muted-foreground">{fmtAgo(a.ts)}</Td>
                </Tr>
              ))}
              {(audit.data ?? []).length === 0 && (
                <Tr>
                  <Td colSpan={4}>
                    <EmptyState title="暂无审计记录" />
                  </Td>
                </Tr>
              )}
            </tbody>
          </Table>
        </Card>
      </div>
    </div>
  );
}

// ---- resource strip ------------------------------------------------------------

function ResourceStrip({ serverId }: { serverId: string | undefined }) {
  const metrics = useMetrics(serverId);
  const sys = useSysInfo(serverId);
  const samples = metrics.data;
  const cpuPct = pickMetric(samples, "cpu.usage_pct");
  const load1 = pickMetric(samples, "load.load1");
  const memPct = pickMetric(samples, "mem.used_pct");
  const diskPct = pickMetric(samples, "disk.used_pct");
  const memUsed = pickMetric(samples, "mem.used_bytes");
  const memTotal = pickMetric(samples, "mem.total_bytes");
  const diskUsed = pickMetric(samples, "disk.used_bytes");
  const diskTotal = pickMetric(samples, "disk.total_bytes");
  const rxBps = pickMetric(samples, "net.rx_bps");
  const txBps = pickMetric(samples, "net.tx_bps");
  const cores = sys.data?.cpuCount;

  // 24h history per card (the range endpoint strides to <= 288 points).
  const cpuHist = useMetricRange(serverId, "cpu.usage_pct");
  const memHist = useMetricRange(serverId, "mem.used_pct");
  const diskHist = useMetricRange(serverId, "disk.used_pct");
  const rxHist = useMetricRange(serverId, "net.rx_bps");

  if (!serverId) {
    return (
      <Card>
        <CardHeader title="资源" />
        <div className="p-5">
          <EmptyState title="无在线服务器" hint="Agent 上线后展示 CPU / 内存 / 磁盘 / 网络" />
        </div>
      </Card>
    );
  }

  return (
    <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
      <Card>
        <CardHeader title="CPU" />
        <div className="p-5 pt-3">
          <Meter
            label={
              <span className="flex items-center gap-1.5">
                <Cpu size={13} /> 使用率
              </span>
            }
            pct={cpuPct}
            value={
              load1 !== null
                ? `load ${load1.toFixed(2)}${cores ? ` · ${cores} 核` : ""}`
                : cores
                  ? `${cores} 核`
                  : undefined
            }
          />
          <div className="mt-3">
            <Sparkline points={cpuHist.data ?? []} />
            <p className="mt-1 text-[10px] text-muted-text">24 小时</p>
          </div>
        </div>
      </Card>

      <Card>
        <CardHeader title="内存" />
        <div className="p-5 pt-3">
          <Meter
            label={
              <span className="flex items-center gap-1.5">
                <MemoryStick size={13} /> 使用率
              </span>
            }
            pct={memPct}
            value={
              memUsed !== null && memTotal !== null
                ? `${fmtBytes(memUsed)} / ${fmtBytes(memTotal)}`
                : undefined
            }
          />
          <div className="mt-3">
            <Sparkline points={memHist.data ?? []} />
            <p className="mt-1 text-[10px] text-muted-text">24 小时</p>
          </div>
        </div>
      </Card>

      <Card>
        <CardHeader title="磁盘 /" />
        <div className="p-5 pt-3">
          <Meter
            label={
              <span className="flex items-center gap-1.5">
                <HardDrive size={13} /> 使用率
              </span>
            }
            pct={diskPct}
            value={
              diskUsed !== null && diskTotal !== null
                ? `${fmtBytes(diskUsed)} / ${fmtBytes(diskTotal)}`
                : undefined
            }
          />
          <div className="mt-3">
            <Sparkline points={diskHist.data ?? []} />
            <p className="mt-1 text-[10px] text-muted-text">24 小时</p>
          </div>
        </div>
      </Card>

      <Card>
        <CardHeader title="网络" />
        <div className="p-5 pt-3">
          <div className="space-y-2.5">
            <div className="flex items-baseline justify-between">
              <span className="flex items-center gap-1.5 text-xs text-muted-foreground">
                <Activity size={13} /> ↓ 接收
              </span>
              <span className="text-sm font-medium tabular-nums text-secondary-foreground">
                {rxBps === null ? "—" : `${fmtBytes(rxBps)}/s`}
              </span>
            </div>
            <div className="flex items-baseline justify-between">
              <span className="text-xs text-muted-foreground">↑ 发送</span>
              <span className="text-sm font-medium tabular-nums text-secondary-foreground">
                {txBps === null ? "—" : `${fmtBytes(txBps)}/s`}
              </span>
            </div>
            <p className="text-[11px] text-muted-text">
              {rxBps === null
                ? "非回环接口合计；采样间隔即速率窗口。"
                : `采样窗口 = agent 采集间隔`}
            </p>
            <div className="mt-2">
              <Sparkline points={rxHist.data ?? []} height={36} />
              <p className="mt-1 text-[10px] text-muted-text">接收速率 · 24 小时</p>
            </div>
          </div>
        </div>
      </Card>
    </div>
  );
}

// ---- system info -----------------------------------------------------------------

function fmtUptime(sec: string | undefined): string {
  const n = Number(sec);
  if (!Number.isFinite(n) || n <= 0) return "—";
  const d = Math.floor(n / 86400);
  const h = Math.floor((n % 86400) / 3600);
  const m = Math.floor((n % 3600) / 60);
  return d > 0 ? `${d} 天 ${h} 小时` : h > 0 ? `${h} 小时 ${m} 分` : `${m} 分`;
}

function SysInfoCard({ serverId, className }: { serverId: string | undefined; className?: string }) {
  const sys = useSysInfo(serverId);
  const d = sys.data;

  return (
    <Card className={className}>
      <CardHeader title="系统信息" />
      <div className="p-5 pt-4">
        {!serverId ? (
          <EmptyState title="无在线服务器" />
        ) : sys.isLoading ? (
          <SkeletonBlock rows={4} className="p-0" />
        ) : sys.error ? (
          <EmptyState title="sys.info 不可用" hint={String((sys.error as Error).message ?? sys.error)} />
        ) : d ? (
          <div className="grid grid-cols-1 gap-x-8 sm:grid-cols-2">
            <KeyValue k="主机名" v={<Mono>{d.hostname}</Mono>} />
            <KeyValue k="系统" v={d.osInfo || "—"} />
            <KeyValue k="内核" v={<Mono>{d.kernelVersion || "—"}</Mono>} />
            <KeyValue k="Agent 版本" v={<Mono>{d.agentVersion || "dev"}</Mono>} />
            <KeyValue k="运行时长" v={fmtUptime(d.uptimeSeconds)} />
            <KeyValue k="CPU" v={d.cpuCount ? `${d.cpuCount} 核` : "—"} />
            <KeyValue
              k="内存"
              v={d.memTotalBytes && Number(d.memTotalBytes) > 0 ? fmtBytes(Number(d.memTotalBytes)) : "—"}
            />
            <KeyValue
              k="启动时间"
              v={
                Number(d.bootTime) > 0
                  ? new Date(Number(d.bootTime) * 1000).toLocaleString("zh-CN", { hour12: false })
                  : "—"
              }
            />
          </div>
        ) : (
          <EmptyState title="sys.info 不可用" />
        )}
      </div>
    </Card>
  );
}