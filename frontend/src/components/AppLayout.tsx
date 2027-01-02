import {
  ChevronLeft,
  Container,
  Layers,
  LayoutDashboard,
  ListChecks,
  LogOut,
  Menu as MenuIcon,
  ScrollText,
  Server as ServerIcon,
  Settings,
  User as UserIcon,
  CalendarClock,
  Activity,
  Camera,
  FolderOpen,
  ShieldCheck,
  MonitorCog,
  Database,
  ShieldAlert,
  Globe,
  Search,
  TerminalSquare,
  UserCog,
  X } from "lucide-react";
import { NavLink, Outlet, useLocation, useNavigate } from "react-router-dom";
import { useAgents, useEventStream } from "../lib/hooks";
import { useAuth } from "../stores/auth";
import { useUi } from "../stores/ui";
import { Menu, StatusDot, ToastViewport } from "./ui";
import { TerminalDock } from "./terminal/TerminalDock";
import { CommandPalette } from "./CommandPalette";
import { NotificationBell } from "./NotificationBell";
import { useTerminal } from "../stores/terminal";

// AppLayout: collapsible sidebar + header + content outlet.
// Nav gates on permission codes; the Docker entry appears with docker:read.
// Icons: lucide, size 16, strokeWidth 1.75 (design doc §2.3).

// M2.14: grouped nav (mockup target) — 监控/主机/工具/系统 with section
// labels; the active item carries a violet left bar.
const NAV = [
  { group: "监控", to: "/", label: "总览", perm: "", icon: LayoutDashboard, end: true },
  { group: "监控", to: "/docker", label: "Docker", perm: "docker:read", icon: Container },
  { group: "监控", to: "/compose", label: "Compose", perm: "compose:read", icon: Layers },
  { group: "主机", to: "/firewall", label: "防火墙", perm: "firewall:read", icon: ShieldCheck },
  { group: "主机", to: "/cronjobs", label: "计划任务", perm: "cronjob:read", icon: CalendarClock },
  { group: "主机", to: "/files", label: "文件", perm: "file:read", icon: FolderOpen },
  { group: "主机", to: "/process", label: "进程", perm: "process:read", icon: Activity },
  { group: "主机", to: "/snapshots", label: "快照", perm: "snapshot:read", icon: Camera },
  { group: "工具", to: "/system", label: "系统", perm: "system:read", icon: MonitorCog },
  { group: "工具", to: "/databases", label: "数据库", perm: "database:read", icon: Database },
  { group: "工具", to: "/security", label: "安全", perm: "security:read", icon: ShieldAlert },
  { group: "工具", to: "/sites", label: "站点", perm: "site:read", icon: Globe },
  { group: "系统", to: "/tasks", label: "任务", perm: "tasks:read", icon: ListChecks },
  { group: "系统", to: "/users", label: "用户与角色", perm: "users:read", icon: UserCog },
  { group: "系统", to: "/audit", label: "审计日志", perm: "audit:read", icon: ScrollText },
  { group: "系统", to: "/settings", label: "设置", perm: "", icon: Settings },
];

const TITLES: Array<[RegExp, string]> = [
  [/^\/$/, "总览"],
  [/^\/servers\/[^/]+\/containers\//, "容器详情"],
  [/^\/servers\/[^/]+$/, "服务器详情"],
  [/^\/servers/, "服务器"],
  [/^\/docker/, "Docker"],
  [/^\/compose/, "Compose"],
  [/^\/firewall/, "防火墙"],
  [/^\/cronjobs/, "计划任务"],
  [/^\/files/, "文件"],
  [/^\/process/, "进程"],
  [/^\/snapshots/, "快照"],
  [/^\/system/, "系统"],
  [/^\/databases/, "数据库"],
  [/^\/security/, "安全"],
  [/^\/sites/, "站点"],
  [/^\/tasks\/[^/]+$/, "任务详情"],
  [/^\/tasks/, "任务"],
  [/^\/audit/, "审计日志"],
  [/^\/settings/, "设置"],
];

function pageTitle(pathname: string): string {
  for (const [re, t] of TITLES) if (re.test(pathname)) return t;
  return "Vesper";
}

export function AppLayout() {
  const me = useAuth((s) => s.me);
  const can = useAuth((s) => s.can);
  const logout = useAuth((s) => s.logout);
  const collapsed = useUi((s) => s.sidebarCollapsed);
  const toggle = useUi((s) => s.toggleSidebar);
  const mobileOpen = useUi((s) => s.mobileNavOpen);
  const setMobileOpen = useUi((s) => s.setMobileNavOpen);
  const sse = useUi((s) => s.sseConnected);
  const termOpen = useTerminal((s) => s.dockOpen);
  const toggleTerm = useTerminal((s) => s.toggleDock);
  const nav = useNavigate();
  const { pathname } = useLocation();

  useEventStream();
  const agents = useAgents();
  const agentList = agents.data ?? [];
  const connected = agentList.filter((a) => a.status === "connected").length;

  const sidebar = (
    <aside
      className={`flex h-full shrink-0 flex-col border-r border-sidebar-border bg-sidebar transition-[width] duration-200 ${
        collapsed ? "w-16" : "w-56"
      }`}
    >
      <div className={`flex items-center gap-2.5 px-4 py-5 ${collapsed ? "justify-center" : ""}`}>
        <span className="flex size-7 shrink-0 items-center justify-center rounded-md bg-primary text-sm font-bold text-primary-foreground">
          V
        </span>
        {!collapsed && (
          <span className="truncate text-sm font-semibold tracking-wide">
            Vesper
            <span className="ml-1.5 text-[10px] font-normal text-muted-text">维斯珀</span>
          </span>
        )}
      </div>
      <nav className="flex-1 space-y-0.5 overflow-y-auto px-2.5">
        {NAV.filter((n) => !n.perm || can(n.perm)).map((n, i) => {
          const newGroup = !collapsed && (i === 0 || NAV.filter((m) => !m.perm || can(m.perm))[i - 1]?.group !== n.group);
          return (
            <div key={n.to}>
              {newGroup && (
                <div className="px-3 pt-4 pb-1 text-[10px] font-medium uppercase tracking-[0.12em] text-muted-text">
                  {n.group}
                </div>
              )}
              <NavLink
                to={n.to}
                end={n.end}
                onClick={() => setMobileOpen(false)}
                title={collapsed ? n.label : undefined}
                className={({ isActive }) =>
                  `flex items-center gap-2.5 rounded-[var(--radius-button)] border-l-2 py-2 text-sm transition-colors ${
                    collapsed ? "justify-center px-0" : "px-3"
                  } ${
                    isActive
                      ? "border-primary bg-primary/10 font-medium text-foreground"
                      : "border-transparent text-sidebar-foreground hover:bg-muted hover:text-foreground"
                  }`
                }
              >
                {({ isActive }) => (
                  <>
                    <n.icon size={16} strokeWidth={1.75} aria-hidden className={`shrink-0 ${isActive ? "text-primary" : ""}`} />
                    {!collapsed && <span className="truncate">{n.label}</span>}
                  </>
                )}
              </NavLink>
            </div>
          );
        })}
      </nav>
      <div className="border-t border-sidebar-border p-2.5">
        <button
          onClick={toggle}
          className={`hidden w-full items-center gap-2.5 rounded-[var(--radius-button)] px-3 py-2 text-sm text-muted-foreground transition-colors hover:bg-muted hover:text-foreground lg:flex ${
            collapsed ? "justify-center px-0" : ""
          }`}
          aria-label={collapsed ? "展开侧栏" : "折叠侧栏"}
        >
          <ChevronLeft
            size={16}
            strokeWidth={1.75}
            className={`transition-transform ${collapsed ? "rotate-180" : ""}`}
          />
          {!collapsed && <span>折叠</span>}
        </button>
      </div>
    </aside>
  );

  return (
    <div className="flex h-full overflow-hidden">
      {/* desktop sidebar */}
      <div className="hidden lg:block">{sidebar}</div>

      {/* mobile overlay sidebar */}
      {mobileOpen && (
        <div className="fixed inset-0 z-40 lg:hidden">
          <div className="absolute inset-0 bg-background/70" onClick={() => setMobileOpen(false)} />
          <div className="absolute inset-y-0 left-0">{sidebar}</div>
        </div>
      )}

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-14 shrink-0 items-center gap-3 border-b border-border bg-card/60 px-4 backdrop-blur sm:px-6">
          <button
            className="rounded p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground lg:hidden"
            onClick={() => setMobileOpen(true)}
            aria-label="打开导航"
          >
            {mobileOpen ? <X size={18} /> : <MenuIcon size={18} />}
          </button>
          <h1 className="truncate text-sm font-semibold tracking-wide">{pageTitle(pathname)}</h1>

          <div className="ml-auto flex items-center gap-3">
            {/* agent connection pill — real data from /agents */}
            <span
              className="hidden items-center gap-2 rounded-full border border-border px-2.5 py-1 text-xs text-secondary-text sm:flex"
              title={agentList.length ? "Agent 连接状态" : "暂无 Agent"}
            >
              <StatusDot status={connected > 0 ? "connected" : agentList.length ? "disconnected" : "unknown"} />
              {agentList.length === 0
                ? "Agent —"
                : `Agent ${connected}/${agentList.length}`}
            </span>
            {/* SSE live dot */}
            <span
              className="flex items-center gap-1.5 text-xs text-muted-text"
              title={sse === null ? "事件流" : sse ? "事件流已连接" : "事件流重连中"}
            >
              <span
                className={`size-1.5 rounded-full ${
                  sse === null ? "bg-muted-text/50" : sse ? "bg-success" : "bg-warning"
                }`}
              />
              <span className="hidden md:inline">SSE</span>
            </span>

            <NotificationBell />
            <button
              onClick={() => window.dispatchEvent(new Event("vesper:palette"))}
              title="命令面板（Ctrl+K）"
              aria-label="命令面板"
              className="hidden items-center gap-2 rounded-[var(--radius-button)] border border-border px-2.5 py-1.5 text-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground sm:flex"
            >
              <Search size={13} />
              <span>跳转…</span>
              <kbd className="rounded border border-border px-1 py-0.5 text-[10px]">Ctrl K</kbd>
            </button>
            <button
              onClick={toggleTerm}
              title={termOpen ? "收起终端" : "终端（root · bash）"}
              aria-label="终端"
              className={`rounded p-1.5 transition-colors hover:bg-muted hover:text-foreground ${termOpen ? "text-primary" : "text-muted-foreground"}`}
            >
              <TerminalSquare size={16} strokeWidth={1.75} />
            </button>
            <Menu
              align="right"
              trigger={
                <button className="flex items-center gap-2 rounded-[var(--radius-button)] px-2 py-1.5 hover:bg-muted" aria-label="用户菜单">
                  <span className="flex size-7 items-center justify-center rounded-full bg-elevated text-xs font-semibold text-accent">
                    {(me?.display_name ?? "?").slice(0, 1).toUpperCase()}
                  </span>
                  <span className="hidden text-sm md:block">{me?.display_name}</span>
                </button>
              }
              items={[
                {
                  label: `${me?.display_name ?? ""} · ${me?.name ?? ""}`,
                  icon: <UserIcon size={14} />,
                  onClick: () => nav("/settings"),
                },
                {
                  label: "设置",
                  icon: <Settings size={14} />,
                  onClick: () => nav("/settings"),
                },
                {
                  label: "登出",
                  icon: <LogOut size={14} />,
                  danger: true,
                  onClick: async () => {
                    await logout();
                    nav("/login");
                  },
                },
              ]}
            />
          </div>
        </header>

        <main className="min-w-0 flex-1 overflow-y-auto">
          <div className="mx-auto max-w-[1400px] px-4 py-6 sm:px-6 lg:px-8">
            <Outlet />
          </div>
        </main>
        <TerminalDock />
      </div>
      <ToastViewport />
      <CommandPalette />
    </div>
  );
}