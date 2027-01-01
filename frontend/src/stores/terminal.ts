import { create } from "zustand";

// Terminal dock UI state (M2.11, PHASE2_TERMINAL_DESIGN T.9). The session
// METADATA lives here; the xterm instances and WebSockets are component-held
// refs (same split as the store holding sidebar/toasts, not DOM). Reconnect
// is a new session by design (DP-1: 重连 = 新租约新会话).

export type TermStatus = "connecting" | "active" | "closed" | "denied";

export interface TermSession {
  key: string;
  title: string;
  status: TermStatus;
  detail: string; // deny reason / close reason / exit note
  createdAt: number;
  remoteId?: string; // central-side terminal session id (open frame)
}

interface TerminalState {
  dockOpen: boolean;
  collapsed: boolean;
  sessions: TermSession[];
  activeKey: string | null;
  seq: number;
  toggleDock: () => void;
  setDockOpen: (v: boolean) => void;
  toggleCollapsed: () => void;
  openSession: (title?: string) => string;
  closeSession: (key: string) => void;
  setActive: (key: string) => void;
  setStatus: (key: string, status: TermStatus, detail?: string) => void;
  setRemote: (key: string, remoteId: string) => void;
}

let seq = 0;

export const useTerminal = create<TerminalState>((set, get) => ({
  dockOpen: false,
  collapsed: false,
  sessions: [],
  activeKey: null,
  seq: 0,
  toggleDock: () => set((s) => ({ dockOpen: !s.dockOpen })),
  setDockOpen: (v) => set({ dockOpen: v }),
  toggleCollapsed: () => set((s) => ({ collapsed: !s.collapsed })),
  openSession: (title) => {
    const key = `t${++seq}-${Date.now()}`;
    const n = get().sessions.length + 1;
    set((s) => ({
      dockOpen: true,
      sessions: [
        ...s.sessions,
        { key, title: title || `会话 ${n}`, status: "connecting", detail: "", createdAt: Date.now() },
      ],
      activeKey: key,
    }));
    return key;
  },
  closeSession: (key) =>
    set((s) => {
      const sessions = s.sessions.filter((x) => x.key !== key);
      let activeKey = s.activeKey;
      if (activeKey === key) activeKey = sessions.length ? sessions[sessions.length - 1].key : null;
      return { sessions, activeKey };
    }),
  setActive: (key) => set({ activeKey: key }),
  setStatus: (key, status, detail) =>
    set((s) => ({
      sessions: s.sessions.map((x) => (x.key === key ? { ...x, status, detail: detail ?? x.detail } : x)),
    })),
  setRemote: (key, remoteId) =>
    set((s) => ({
      sessions: s.sessions.map((x) => (x.key === key ? { ...x, remoteId } : x)),
    })),
}));