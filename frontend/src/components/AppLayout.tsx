import { ListChecks, LogOut, ScrollText, Server } from "lucide-react";
import { NavLink, Outlet, useNavigate } from "react-router-dom";
import { useAuth } from "../stores/auth";
import { Button } from "./ui";

// AppLayout: sidebar nav + content outlet. Sidebar entries gate on the
// permission codes (viewer sees the same pages, read-only actions hide).
// Icons: lucide, size 16, strokeWidth 1.75 everywhere (design doc §2.3).
const NAV = [
  { to: "/servers", label: "服务器", perm: "servers:read", icon: Server },
  { to: "/tasks", label: "任务中心", perm: "tasks:read", icon: ListChecks },
  { to: "/audit", label: "审计", perm: "audit:read", icon: ScrollText },
];

export function AppLayout() {
  const me = useAuth((s) => s.me);
  const can = useAuth((s) => s.can);
  const logout = useAuth((s) => s.logout);
  const nav = useNavigate();

  return (
    <div className="flex h-full">
      <aside className="flex w-56 shrink-0 flex-col border-r border-sidebar-border bg-sidebar">
        <div className="flex items-center gap-2.5 px-5 py-5">
          <span className="flex size-7 items-center justify-center rounded-md bg-primary text-sm font-bold text-primary-foreground">
            V
          </span>
          <span className="text-sm font-semibold tracking-wide">Vesper</span>
        </div>
        <nav className="flex-1 space-y-0.5 px-3">
          {NAV.filter((n) => can(n.perm)).map((n) => (
            <NavLink
              key={n.to}
              to={n.to}
              className={({ isActive }) =>
                `flex items-center gap-2.5 rounded-[var(--radius-button)] px-3 py-2 text-sm transition-colors ${
                  isActive
                    ? "bg-primary/15 text-primary"
                    : "text-sidebar-foreground hover:bg-muted hover:text-foreground"
                }`
              }
            >
              <n.icon size={16} strokeWidth={1.75} aria-hidden />
              {n.label}
            </NavLink>
          ))}
        </nav>
        <div className="border-t border-sidebar-border px-5 py-4">
          <div className="mb-2 truncate text-sm font-medium">{me?.display_name}</div>
          <Button
            variant="ghost"
            className="w-full justify-start px-2"
            onClick={async () => {
              await logout();
              nav("/login");
            }}
          >
            <LogOut size={16} strokeWidth={1.75} aria-hidden />
            登出
          </Button>
        </div>
      </aside>
      <main className="flex-1 overflow-y-auto">
        <div className="mx-auto max-w-6xl px-8 py-8">
          <Outlet />
        </div>
      </main>
    </div>
  );
}