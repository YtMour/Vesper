import { useEffect, useRef, useState } from "react";
import { Terminal as TermIcon, Plus, X, ChevronDown, ChevronUp, ListChecks, Skull } from "lucide-react";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import { api } from "../../lib/api";
import { fmtAgo } from "../../lib/format";
import { useLocalServer } from "../../lib/hooks";
import { useTerminal, type TermSession } from "../../stores/terminal";
import { useUi } from "../../stores/ui";
import { StatusDot } from "../ui";

// TerminalDock (M2.11, PHASE2_TERMINAL_DESIGN T.9): bottom dock mounted at
// the App layer so route changes don't kill sessions. One pane per session;
// panes stay mounted and hide via CSS — the WS + xterm instance survive tab
// switches. Lifecycle: mount → POST lease → WS(?lease) → open frame → fit →
// type; close X → ws.close → central's user close path. Denied/closed render
// a banner; reconnect is a new session by design (DP-1).

// Vesper Midnight terminal palette — the design tokens' literal values
// (xterm wants literals; globals.css @theme is the source of truth).
const THEME = {
  background: "#1A1D29",
  foreground: "#F1F0F8",
  cursor: "#8B83D6",
  cursorAccent: "#11131B",
  selectionBackground: "#8B83D655",
  black: "#11131B",
  red: "#E16D78",
  green: "#4DBB91",
  yellow: "#D8A65E",
  blue: "#6FA8DE",
  magenta: "#AAA2E8",
  cyan: "#6FA8DE",
  white: "#F1F0F8",
  brightBlack: "#747C90",
  brightRed: "#E16D78",
  brightGreen: "#4DBB91",
  brightYellow: "#D8A65E",
  brightBlue: "#6FA8DE",
  brightMagenta: "#AAA2E8",
  brightCyan: "#6FA8DE",
  brightWhite: "#F1F0F8",
};

function b64ToU8(b64: string): Uint8Array {
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

function u8ToB64(u8: Uint8Array): string {
  let s = "";
  for (let i = 0; i < u8.length; i++) s += String.fromCharCode(u8[i]);
  return btoa(s);
}

interface ServerFrame {
  type: "open" | "stdout" | "stderr" | "exit" | "closed" | "denied";
  session_id?: string;
  data?: string;
  cols?: number;
  rows?: number;
  code?: number;
  reason?: string;
}

export function TerminalDock() {
  const dockOpen = useTerminal((s) => s.dockOpen);
  const collapsed = useTerminal((s) => s.collapsed);
  const sessions = useTerminal((s) => s.sessions);
  const activeKey = useTerminal((s) => s.activeKey);
  const toggleDock = useTerminal((s) => s.toggleDock);
  const openSession = useTerminal((s) => s.openSession);
  const closeSession = useTerminal((s) => s.closeSession);
  const setActive = useTerminal((s) => s.setActive);
  const toggleCollapsed = useTerminal((s) => s.toggleCollapsed);
  const { local } = useLocalServer();

  if (!dockOpen) return null;

  return (
    <div
      className="flex shrink-0 flex-col border-t border-border bg-card"
      style={{ height: collapsed ? 37 : 340 }}
    >
      <div className="flex shrink-0 items-center gap-1 border-b border-border px-2 py-1">
        <TermIcon size={13} className="mx-1 shrink-0 text-muted-foreground" />
        <div className="flex min-w-0 flex-1 items-center gap-0.5 overflow-x-auto">
          {sessions.map((s) => (
            <button
              key={s.key}
              onClick={() => setActive(s.key)}
              className={`flex items-center gap-1.5 rounded-t px-2.5 py-1 text-xs whitespace-nowrap ${
                activeKey === s.key ? "bg-muted text-foreground" : "text-muted-foreground hover:text-foreground"
              }`}
            >
              <StatusDot
                status={
                  s.status === "active"
                    ? "running"
                    : s.status === "closed"
                      ? "stopped"
                      : s.status === "denied"
                        ? "denied"
                        : "pending"
                }
              />
              {s.title}
              <span
                role="button"
                tabIndex={0}
                aria-label={`关闭 ${s.title}`}
                onClick={(e) => {
                  e.stopPropagation();
                  closeSession(s.key);
                }}
                onKeyDown={(e) => {
                  if (e.key === "Enter") {
                    e.stopPropagation();
                    closeSession(s.key);
                  }
                }}
                className="ml-0.5 rounded p-0.5 text-muted-foreground hover:text-foreground"
              >
                <X size={11} />
              </span>
            </button>
          ))}
        </div>
        <SessionsButton serverId={local?.id} />
        <button
          onClick={() => openSession(local?.name)}
          disabled={!local}
          title={local ? "新终端会话（root · /bin/bash）" : "等本机服务器解析"}
          className="rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-40"
        >
          <Plus size={14} />
        </button>
        <button
          onClick={toggleCollapsed}
          title={collapsed ? "展开" : "收起"}
          className="rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground"
        >
          {collapsed ? <ChevronUp size={14} /> : <ChevronDown size={14} />}
        </button>
        <button
          onClick={toggleDock}
          title="收起终端 dock"
          className="rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground"
        >
          <X size={14} />
        </button>
      </div>

      {!collapsed && (
        <div className="relative min-h-0 flex-1">
          {sessions.length === 0 && (
            <div className="flex h-full items-center justify-center gap-2 text-sm text-muted-foreground">
              <TermIcon size={15} />
              没有会话——点 + 开一个（root · /bin/bash）
            </div>
          )}
          {sessions.map((s) => (
            <div key={s.key} className={activeKey === s.key ? "absolute inset-0" : "hidden"}>
              <TerminalPane session={s} serverId={local?.id} />
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function TerminalPane(props: { session: TermSession; serverId: string | undefined }) {
  const { session, serverId } = props;
  const hostRef = useRef<HTMLDivElement>(null);
  const setStatus = useTerminal((s) => s.setStatus);
  const setRemote = useTerminal((s) => s.setRemote);
  const toast = useUi((st) => st.toast);

  useEffect(() => {
    const host = hostRef.current;
    if (!host || !serverId) return;

    let disposed = false;
    let ws: WebSocket | null = null;

    const term = new Terminal({
      cursorBlink: true,
      fontSize: 13,
      fontFamily: '"JetBrains Mono", ui-monospace, monospace',
      theme: THEME,
      scrollback: 4096,
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(host);
    try {
      fit.fit();
    } catch {
      /* host not sized yet — the open frame re-fits */
    }

    const sendFrame = (obj: Record<string, unknown>) => {
      if (ws && ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify(obj));
    };
    const sendResize = () => {
      const d = fit.proposeDimensions();
      if (d && d.cols > 0 && d.rows > 0) sendFrame({ type: "resize", cols: d.cols, rows: d.rows });
    };

    const dataDisp = term.onData((data) => {
      sendFrame({ type: "input", data: u8ToB64(new TextEncoder().encode(data)) });
    });

    const connect = async () => {
      try {
        const lease = await api.post<{ lease_id: string; token: string }>(
          `/api/v1/servers/${serverId}/terminal/leases`,
          {},
        );
        if (disposed) return;
        const proto = location.protocol === "https:" ? "wss" : "ws";
        const url = `${proto}://${location.host}/api/v1/servers/${serverId}/terminal?lease=${encodeURIComponent(lease.token)}`;
        const socket = new WebSocket(url);
        ws = socket;

        socket.onmessage = (ev) => {
          let f: ServerFrame;
          try {
            f = JSON.parse(String(ev.data));
          } catch {
            return;
          }
          switch (f.type) {
            case "open":
              setStatus(session.key, "active");
              if (f.session_id) setRemote(session.key, f.session_id);
              try {
                fit.fit();
              } catch {
                /* hidden pane */
              }
              sendResize();
              term.focus();
              break;
            case "stdout":
            case "stderr":
              if (f.data) term.write(b64ToU8(f.data));
              break;
            case "exit":
              term.write(`\r\n\x1b[90m[进程退出 code ${f.code ?? 0}]\x1b[0m\r\n`);
              setStatus(session.key, "closed", `exit ${f.code ?? 0}`);
              break;
            case "closed":
              setStatus(session.key, "closed", f.reason ?? "");
              break;
            case "denied":
              setStatus(session.key, "denied", f.reason ?? "");
              term.write(`\x1b[31m[会话被拒：${f.reason ?? "?"}]\x1b[0m\r\n`);
              toast(`终端会话被拒：${f.reason ?? ""}`, "error");
              break;
          }
        };
        socket.onclose = () => {
          if (!disposed) setStatus(session.key, "closed", "连接关闭");
        };
      } catch (e) {
        setStatus(session.key, "denied", e instanceof Error ? e.message : String(e));
      }
    };
    void connect();

    const ro = new ResizeObserver(() => {
      if (disposed) return;
      try {
        if (fit.proposeDimensions()) {
          fit.fit();
          sendResize();
        }
      } catch {
        /* hidden */
      }
    });
    ro.observe(host);

    return () => {
      disposed = true;
      dataDisp.dispose();
      ro.disconnect();
      try {
        if (ws && ws.readyState <= WebSocket.OPEN) ws.close();
      } catch {
        /* already gone */
      }
      term.dispose();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [session.key, serverId]);

  return (
    <div className="flex h-full flex-col">
      {session.status === "denied" && (
        <div className="flex items-center gap-2 border-b border-destructive/30 bg-destructive/10 px-3 py-1.5 text-xs text-destructive">
          被拒：{session.detail || "?"} —— 关掉重开一个（新租约新会话）
        </div>
      )}
      {session.status === "closed" && (
        <div className="flex items-center gap-2 border-b border-border bg-muted/40 px-3 py-1.5 text-xs text-muted-foreground">
          已关闭{session.detail ? `：${session.detail}` : ""} —— 输出留在下面，+ 开新的
        </div>
      )}
      <div ref={hostRef} className="min-h-0 flex-1 px-1 pt-1" />
    </div>
  );
}
// ---- 会话管理弹层（T.9 的 P4 欠账：API 在 P2 就位，UI 这轮补） -------------------

interface SessionRow {
  id: string;
  user_id: string;
  status: string;
  cols: number;
  rows: number;
  bytes_up: number;
  bytes_down: number;
  opened_at: string;
  close_reason?: string;
}

function SessionsButton(props: { serverId: string | undefined }) {
  const [open, setOpen] = useState(false);
  const [rows, setRows] = useState<SessionRow[] | null>(null);
  const [err, setErr] = useState("");
  const sessions = useTerminal((s) => s.sessions);
  const closeSession = useTerminal((s) => s.closeSession);
  const toast = useUi((s) => s.toast);

  const load = () => {
    if (!props.serverId) return;
    api
      .get<{ items?: SessionRow[] }>(`/api/v1/servers/${props.serverId}/terminal/sessions`)
      .then((r) => {
        setRows(r.items ?? []);
        setErr("");
      })
      .catch((e) => setErr(e instanceof Error ? e.message : String(e)));
  };

  useEffect(() => {
    if (!open) return;
    load();
    const t = setInterval(load, 8000);
    return () => clearInterval(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, props.serverId]);

  const kill = async (id: string) => {
    if (!props.serverId) return;
    try {
      await api.del<{ status?: string }>(`/api/v1/servers/${props.serverId}/terminal/sessions/${id}`);
      toast("会话已终止", "success");
      // a dock pane matching this remote id closes too
      for (const s of sessions) {
        if (s.remoteId === id) closeSession(s.key);
      }
      load();
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), "error");
    }
  };

  const live = (rows ?? []).filter((r) => r.status === "pending" || r.status === "active").length;

  return (
    <div className="relative">
      <button
        onClick={() => setOpen((v) => !v)}
        title="会话管理（服务端记录 + kill）"
        className={`relative rounded p-1 hover:bg-muted hover:text-foreground ${open ? "bg-muted text-foreground" : "text-muted-foreground"}`}
      >
        <ListChecks size={14} />
        {live > 0 && (
          <span className="absolute -top-1 -right-1 flex size-3.5 items-center justify-center rounded-full bg-primary text-[9px] font-semibold text-primary-foreground">
            {live}
          </span>
        )}
      </button>
      {open && (
        <div className="absolute top-full right-0 z-50 mt-1.5 w-96 rounded-[var(--radius-button)] border border-border bg-popover py-1 shadow-xl">
          <div className="flex items-center justify-between border-b border-border px-3 py-2 text-xs text-muted-foreground">
            <span>服务端会话记录（8s 刷新）</span>
            <button onClick={load} className="hover:text-foreground">刷新</button>
          </div>
          <div className="max-h-72 overflow-y-auto">
            {err && <p className="px-3 py-2 text-xs text-destructive">{err}</p>}
            {!err && rows !== null && rows.length === 0 && (
              <p className="px-3 py-3 text-center text-xs text-muted-foreground">还没有会话记录</p>
            )}
            {(rows ?? []).map((r) => {
              const mine = sessions.some((s) => s.remoteId === r.id);
              const isLive = r.status === "pending" || r.status === "active";
              return (
                <div key={r.id} className="flex items-center gap-2 border-b border-border/50 px-3 py-2 text-xs last:border-0">
                  <span className="w-16 shrink-0">
                    <span className={`inline-flex items-center gap-1 ${isLive ? "text-success" : r.status === "denied" ? "text-destructive" : "text-muted-foreground"}`}>
                      <span className={`inline-block size-1.5 rounded-full ${isLive ? "bg-success" : r.status === "denied" ? "bg-destructive" : "bg-muted-foreground"}`} />
                      {r.status}
                    </span>
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate font-mono text-[10px] text-muted-foreground">{r.id.slice(0, 13)}…</span>
                    <span className="block text-[10px] text-muted-foreground">
                      {r.cols}×{r.rows} · ↑{r.bytes_up} ↓{r.bytes_down} · {fmtAgo(r.opened_at)}
                      {mine && <span className="ml-1 text-primary">本窗</span>}
                    </span>
                  </span>
                  {isLive && (
                    <button
                      onClick={() => void kill(r.id)}
                      title="终止会话（SIGHUP → 10s → SIGKILL）"
                      className="rounded p-1 text-muted-foreground hover:bg-muted hover:text-destructive"
                    >
                      <Skull size={13} />
                    </button>
                  )}
                </div>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
}
