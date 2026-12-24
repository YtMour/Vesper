import { create } from "zustand";

// UI store: sidebar collapse + toast queue. Cross-page UI state only;
// page-local state stays in component state (AGENTS.md §3).

interface Toast {
  id: number;
  title: string;
  description?: string;
  tone: "success" | "error" | "info";
}

interface UiState {
  sidebarCollapsed: boolean;
  toggleSidebar: () => void;
  mobileNavOpen: boolean;
  setMobileNavOpen: (open: boolean) => void;
  toasts: Toast[];
  toast: (title: string, tone?: Toast["tone"], description?: string) => void;
  dismissToast: (id: number) => void;
  sseConnected: boolean | null; // null = not yet known
  setSseConnected: (v: boolean | null) => void;
}

let toastSeq = 0;

export const useUi = create<UiState>((set, get) => ({
  sidebarCollapsed: localStorage.getItem("vesper.sidebar") === "1",
  toggleSidebar: () => {
    const next = !get().sidebarCollapsed;
    localStorage.setItem("vesper.sidebar", next ? "1" : "0");
    set({ sidebarCollapsed: next });
  },
  mobileNavOpen: false,
  setMobileNavOpen: (open) => set({ mobileNavOpen: open }),
  toasts: [],
  toast: (title, tone = "info", description) => {
    const id = ++toastSeq;
    set((s) => ({ toasts: [...s.toasts, { id, title, tone, description }] }));
    setTimeout(() => get().dismissToast(id), 5000);
  },
  dismissToast: (id) => set((s) => ({ toasts: s.toasts.filter((t) => t.id !== id) })),
  sseConnected: null,
  setSseConnected: (v) => set({ sseConnected: v }),
}));