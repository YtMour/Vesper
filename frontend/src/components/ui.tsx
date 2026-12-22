import type { ReactNode, ButtonHTMLAttributes, InputHTMLAttributes, TdHTMLAttributes, ThHTMLAttributes } from "react";

// Minimal shadcn-style primitives over the Vesper Midnight tokens
// (AGENTS.md: shadcn/ui components, no hard-coded colours).

export function Button({
  className = "",
  variant = "primary",
  ...rest
}: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: "primary" | "ghost" | "danger" }) {
  const base =
    "inline-flex items-center justify-center gap-2 rounded-[var(--radius-button)] px-3.5 py-2 text-sm font-medium transition-colors disabled:opacity-50 disabled:pointer-events-none";
  const variants = {
    primary: "bg-primary text-primary-foreground hover:bg-primary/85",
    ghost: "bg-transparent text-secondary-foreground hover:bg-muted",
    danger: "bg-destructive text-destructive-foreground hover:bg-destructive/85",
  };
  return <button className={`${base} ${variants[variant]} ${className}`} {...rest} />;
}

export function Card({ className = "", children }: { className?: string; children: ReactNode }) {
  return (
    <div className={`rounded-[var(--radius-card)] border border-border bg-card text-card-foreground ${className}`}>
      {children}
    </div>
  );
}

export function CardHeader({ title, action }: { title: string; action?: ReactNode }) {
  return (
    <div className="flex items-center justify-between border-b border-border px-5 py-3.5">
      <h2 className="text-sm font-semibold tracking-wide">{title}</h2>
      {action}
    </div>
  );
}

export function Input({ className = "", ...rest }: InputHTMLAttributes<HTMLInputElement>) {
  return (
    <input
      className={`w-full rounded-[var(--radius-button)] border border-input bg-background px-3 py-2 text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-ring/60 ${className}`}
      {...rest}
    />
  );
}

export function Table({ children }: { children: ReactNode }) {
  return (
    <div className="overflow-x-auto">
      <table className="w-full text-sm">{children}</table>
    </div>
  );
}

export function Th({ className = "", children, ...rest }: ThHTMLAttributes<HTMLTableCellElement>) {
  return (
    <th className={`px-4 py-2.5 text-left text-xs font-semibold uppercase tracking-wider text-muted-foreground ${className}`} {...rest}>
      {children}
    </th>
  );
}

export function Td({ className = "", children, ...rest }: TdHTMLAttributes<HTMLTableCellElement>) {
  return (
    <td className={`px-4 py-2.5 align-middle ${className}`} {...rest}>
      {children}
    </td>
  );
}

export function Badge({
  children,
  tone = "muted",
}: {
  children: ReactNode;
  tone?: "muted" | "success" | "warning" | "destructive" | "accent";
}) {
  const tones = {
    muted: "bg-muted text-muted-foreground",
    success: "bg-success/15 text-success",
    warning: "bg-warning/15 text-warning",
    destructive: "bg-destructive/15 text-destructive",
    accent: "bg-accent/15 text-accent",
  };
  return (
    <span className={`inline-flex items-center rounded-full px-2 py-0.5 text-xs font-medium ${tones[tone]}`}>
      {children}
    </span>
  );
}

// StatusDot: semantic status dot. failed/failure are destructive red (they
// used to share the grey offline branch); success/healthy join the green
// branch so audit/agent rows can reuse this mapping directly.
export function StatusDot({ status }: { status: string }) {
  const color =
    status === "online" ||
    status === "connected" ||
    status === "succeeded" ||
    status === "success" ||
    status === "healthy"
      ? "bg-success"
      : status === "failed" || status === "failure"
        ? "bg-destructive"
        : status === "offline" || status === "disconnected"
          ? "bg-muted-foreground"
          : status === "degraded" || status === "running" || status === "dispatched"
            ? "bg-warning"
            : "bg-accent";
  return <span className={`inline-block size-2 rounded-full ${color}`} />;
}

export function Mono({ children }: { children: ReactNode }) {
  return <code className="font-mono text-xs text-muted-foreground">{children}</code>;
}