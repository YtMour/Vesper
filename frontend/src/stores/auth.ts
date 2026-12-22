import { create } from "zustand";
import { api, setCsrfToken } from "../lib/api";
import type { Me } from "../lib/types";

// Auth store: session identity + permission set. UI state (sidebar,
// dialogs) stays in component state; Zustand holds cross-page data only.
interface AuthState {
  me: Me | null;
  loaded: boolean;
  load: () => Promise<void>;
  login: (name: string, password: string) => Promise<void>;
  logout: () => Promise<void>;
  can: (code: string) => boolean;
}

export const useAuth = create<AuthState>((set, get) => ({
  me: null,
  loaded: false,
  load: async () => {
    try {
      const me = await api.get<Me>("/api/v1/auth/me");
      setCsrfToken(me.csrf_token);
      set({ me, loaded: true });
    } catch {
      set({ me: null, loaded: true });
    }
  },
  login: async (name, password) => {
    const res = await fetch("/api/v1/auth/login", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      credentials: "include",
      body: JSON.stringify({ name, password }),
    });
    if (!res.ok) {
      const data = (await res.json().catch(() => ({}))) as { error?: string };
      throw new Error(data.error ?? `login failed (${res.status})`);
    }
    const data = (await res.json()) as { csrf_token: string; permissions: string[]; user: { id: string; name: string; display_name: string } };
    setCsrfToken(data.csrf_token);
    set({
      me: {
        id: data.user.id,
        name: data.user.name,
        display_name: data.user.display_name,
        csrf_token: data.csrf_token,
        permissions: data.permissions,
      },
      loaded: true,
    });
  },
  logout: async () => {
    await api.post("/api/v1/auth/logout").catch(() => undefined);
    setCsrfToken(undefined);
    set({ me: null });
  },
  can: (code: string) => {
    const me = get().me;
    return !!me && me.permissions.includes(code);
  },
}));