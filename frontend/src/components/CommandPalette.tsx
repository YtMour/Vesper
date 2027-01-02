import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import {
  Terminal as TermIcon,
  LayoutDashboard,
  Container,
  Layers,
  ShieldCheck,
  CalendarClock,
  FolderOpen,
  Activity,
  Camera,
  MonitorCog,
  Database,
  ShieldAlert,
  Globe,
  ListChecks,
  ScrollText,
  Settings,
  CornerDownLeft,
  Search,
} from "lucide-react";
import { useTerminal } from "../stores/terminal";
import { useLocalServer } from "../lib/hooks";

// CommandPalette (M2.12, Ctrl+K): global jump + quick actions. Navigation
// entries carry their icon; actions run against the stores. Substring match
// on label + keywords — no fuzzy library (zero-dep house rule).

interface PaletteItem {
  id: string;
  label: string;
  keywords: string;
  icon: React.ReactNode;
  hint?: string;
  run: () => void;
}

export function CommandPalette() {
  const [open, setOpen] = useState(false);
  const navigate = useNavigate();
  const { local } = useLocalServer();
  const openSession = useTerminal((s) => s.openSession);
  const toggleDock = useTerminal((s) => s.toggleDock);
  const setDockOpen = useTerminal((s) => s.setDockOpen);
  const toggleCollapsed = useTerminal((s) => s.toggleCollapsed);

  // Ctrl+K / Cmd+K anywhere
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setOpen((v) => !v);
      }
      if (e.key === "Escape") setOpen(false);
    };
    // capture phase: xterm's helper textarea eats bubble-phase keys once a
    // terminal pane has focus — the palette must open from anywhere.
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, []);

  // header trigger button dispatches this (the palette owns the open state)
  useEffect(() => {
    const onToggle = () => setOpen((v) => !v);
    window.addEventListener("vesper:palette", onToggle);
    return () => window.removeEventListener("vesper:palette", onToggle);
  }, []);

  const go = (to: string) => () => {
    navigate(to);
    setOpen(false);
  };

  const items: PaletteItem[] = useMemo(
    () => [
      // actions first — they're the reason the palette exists
      {
        id: "term-new",
        label: "新建终端会话",
        keywords: "terminal session bash root 终端 会话",
        icon: <TermIcon size={14} />,
        hint: local?.name,
        run: () => {
          openSession(local?.name);
          setOpen(false);
        },
      },
      {
        id: "term-dock",
        label: "展开 / 收起终端 dock",
        keywords: "terminal dock toggle 终端 面板",
        icon: <TermIcon size={14} />,
        run: () => {
          toggleDock();
          setOpen(false);
        },
      },
      {
        id: "term-collapse",
        label: "折叠终端 dock",
        keywords: "terminal collapse 折叠",
        icon: <TermIcon size={14} />,
        run: () => {
          setDockOpen(true);
          toggleCollapsed();
          setOpen(false);
        },
      },
      // navigation
      { id: "nav-overview", label: "总览", keywords: "overview home 总览 首页", icon: <LayoutDashboard size={14} />, run: go("/") },
      { id: "nav-docker", label: "Docker", keywords: "docker container 容器", icon: <Container size={14} />, run: go("/docker") },
      { id: "nav-compose", label: "Compose", keywords: "compose yaml 项目", icon: <Layers size={14} />, run: go("/compose") },
      { id: "nav-firewall", label: "防火墙", keywords: "firewall nftables ufw 防火墙 规则", icon: <ShieldCheck size={14} />, run: go("/firewall") },
      { id: "nav-cronjobs", label: "计划任务", keywords: "cron crontab 计划 任务", icon: <CalendarClock size={14} />, run: go("/cronjobs") },
      { id: "nav-files", label: "文件", keywords: "files 文件 目录 manager", icon: <FolderOpen size={14} />, run: go("/files") },
      { id: "nav-process", label: "进程", keywords: "process unit 进程 单元 systemd", icon: <Activity size={14} />, run: go("/process") },
      { id: "nav-snapshots", label: "快照", keywords: "snapshot backup 快照 备份", icon: <Camera size={14} />, run: go("/snapshots") },
      { id: "nav-system", label: "系统", keywords: "system disk network journal 系统 磁盘 网络", icon: <MonitorCog size={14} />, run: go("/system") },
      { id: "nav-databases", label: "数据库", keywords: "database mysql postgres redis 数据库", icon: <Database size={14} />, run: go("/databases") },
      { id: "nav-security", label: "安全", keywords: "security sshd fail2ban cert 安全 证书", icon: <ShieldAlert size={14} />, run: go("/security") },
      { id: "nav-sites", label: "站点", keywords: "site nginx vhost 站点 网站", icon: <Globe size={14} />, run: go("/sites") },
      { id: "nav-tasks", label: "任务", keywords: "task 任务 列表", icon: <ListChecks size={14} />, run: go("/tasks") },
      { id: "nav-audit", label: "审计日志", keywords: "audit 审计 日志", icon: <ScrollText size={14} />, run: go("/audit") },
      { id: "nav-settings", label: "设置", keywords: "settings 设置 偏好", icon: <Settings size={14} />, run: go("/settings") },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [local?.name],
  );

  const [query, setQuery] = useState("");
  const [cursor, setCursor] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return items;
    return items.filter((it) => it.label.toLowerCase().includes(q) || it.keywords.toLowerCase().includes(q));
  }, [items, query]);

  useEffect(() => setCursor(0), [query, open]);
  useEffect(() => {
    if (open) {
      setQuery("");
      setTimeout(() => inputRef.current?.focus(), 0);
    }
  }, [open]);

  if (!open) return null;

  const runAt = (i: number) => {
    const it = filtered[i];
    if (it) it.run();
  };

  return (
    <div className="fixed inset-0 z-[70] flex items-start justify-center p-4 pt-[12vh]" role="dialog" aria-modal="true" aria-label="命令面板">
      <div className="absolute inset-0 bg-background/70 backdrop-blur-[2px]" onClick={() => setOpen(false)} />
      <div className="vesper-rise relative w-full max-w-lg rounded-[var(--radius-card)] border border-border bg-popover shadow-2xl">
        <div className="flex items-center gap-2 border-b border-border px-3.5 py-2.5">
          <Search size={14} className="shrink-0 text-muted-foreground" />
          <input
            ref={inputRef}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "ArrowDown") {
                e.preventDefault();
                setCursor((c) => Math.min(c + 1, filtered.length - 1));
              } else if (e.key === "ArrowUp") {
                e.preventDefault();
                setCursor((c) => Math.max(c - 1, 0));
              } else if (e.key === "Enter") {
                e.preventDefault();
                runAt(cursor);
              }
            }}
            placeholder="跳转页面或动作…"
            className="w-full bg-transparent text-sm outline-none placeholder:text-muted-foreground"
          />
          <kbd className="rounded border border-border px-1.5 py-0.5 text-[10px] text-muted-foreground">esc</kbd>
        </div>
        <div ref={listRef} className="max-h-80 overflow-y-auto py-1">
          {filtered.length === 0 && (
            <p className="px-3.5 py-3 text-center text-xs text-muted-foreground">没有匹配项</p>
          )}
          {filtered.map((it, i) => (
            <button
              key={it.id}
              onClick={() => runAt(i)}
              onMouseEnter={() => setCursor(i)}
              className={`flex w-full items-center gap-2.5 px-3.5 py-2 text-left text-sm ${
                i === cursor ? "bg-muted/70" : ""
              }`}
            >
              <span className="text-muted-foreground">{it.icon}</span>
              <span className="flex-1 truncate">{it.label}</span>
              {it.hint && <span className="text-[10px] text-muted-foreground">{it.hint}</span>}
              {i === cursor && <CornerDownLeft size={12} className="text-muted-foreground" />}
            </button>
          ))}
        </div>
        <div className="flex items-center gap-3 border-t border-border px-3.5 py-1.5 text-[10px] text-muted-foreground">
          <span>↑↓ 选择</span>
          <span>Enter 执行</span>
          <span className="ml-auto">Ctrl+K 开关</span>
        </div>
      </div>
    </div>
  );
}