import { create } from "zustand";
import { api, setCsrfToken } from "../lib/api";
import type { Me } from "../lib/types";

// Auth store: session identity + permission set. UI state (sidebar,
// dialogs) stays in component state; Zustand holds cross-page data only.
interface AuthState {
  me: Me | null;
  loaded: boolean;
  load: () => Promise<void>;
  /** Returns true when the server answered otp_required (no session yet). */
  login: (name: string, password: string, otp?: string) => Promise<boolean>;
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
  login: async (name, password, otp) => {
    const res = await fetch("/api/v1/auth/login", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      credentials: "include",
      body: JSON.stringify({ name, password, ...(otp ? { otp } : {}) }),
    });
    if (!res.ok) {
      const data = (await res.json().catch(() => ({}))) as { error?: string };
      throw new Error(data.error ?? `login failed (${res.status})`);
    }
    const data = (await res.json()) as {
      otp_required?: boolean;
      csrf_token?: string;
      permissions?: string[];
      user?: { id: string; name: string; display_name: string };
    };
    if (data.otp_required || !data.user || !data.csrf_token) return true;
    const csrf = data.csrf_token;
    const user = data.user;
    setCsrfToken(csrf);
    set({
      me: {
        id: user.id,
        name: user.name,
        display_name: user.display_name,
        csrf_token: csrf,
        permissions: data.permissions ?? [],
      },
      loaded: true,
    });
    return false;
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