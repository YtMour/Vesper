import {
  useEffect,
  useRef,
  useState,
  type ButtonHTMLAttributes,
  type InputHTMLAttributes,
  type ReactNode,
  type TdHTMLAttributes,
  type ThHTMLAttributes,
} from "react";
import { AlertTriangle, CheckCircle2, Info, X, XCircle } from "lucide-react";
import { useUi } from "../stores/ui";

// Unified primitives over the Vesper Midnight tokens (AGENTS.md §3:
// shadcn-style components, no hard-coded colours). Hand-rolled — the
// frontend ships zero radix/echarts deps by design (productization §7).

// ---- Button ------------------------------------------------------------------

type ButtonVariant = "primary" | "ghost" | "danger" | "outline" | "subtle";

export function Button({
  className = "",
  variant = "primary",
  size = "md",
  ...rest
}: ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: ButtonVariant;
  size?: "sm" | "md";
}) {
  const base =
    "inline-flex items-center justify-center gap-2 rounded-[var(--radius-button)] text-sm font-medium transition-colors disabled:opacity-50 disabled:pointer-events-none focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60";
  const sizes = { sm: "px-2.5 py-1.5 text-xs", md: "px-3.5 py-2" };
  const variants: Record<ButtonVariant, string> = {
    primary: "bg-primary text-primary-foreground hover:bg-primary/85",
    ghost: "bg-transparent text-secondary-foreground hover:bg-muted",
    danger: "bg-destructive text-destructive-foreground hover:bg-destructive/85",
    outline: "border border-border bg-transparent text-foreground hover:bg-muted",
    subtle: "bg-elevated text-foreground hover:bg-hover-surface",
  };
  return <button className={`${base} ${sizes[size]} ${variants[variant]} ${className}`} {...rest} />;
}

// ---- Card ----------------------------------------------------------------------

export function Card({ className = "", children }: { className?: string; children: ReactNode }) {
  return (
    <div className={`rounded-[var(--radius-card)] border border-border bg-card text-card-foreground shadow-card ${className}`}>
      {children}
    </div>
  );
}

export function CardHeader({ title, action }: { title: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-3 border-b border-border px-5 py-3.5">
      <h2 className="text-sm font-semibold tracking-wide">{title}</h2>
      {action}
    </div>
  );
}

// ---- Input / Select ---------------------------------------------------------------

export function Input({ className = "", ...rest }: InputHTMLAttributes<HTMLInputElement>) {
  return (
    <input
      className={`w-full rounded-[var(--radius-button)] border border-input bg-background px-3 py-2 text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-ring/60 ${className}`}
      {...rest}
    />
  );
}

export function Select({
  className = "",
  children,
  ...rest
}: React.SelectHTMLAttributes<HTMLSelectElement>) {
  return (
    <select
      className={`rounded-[var(--radius-button)] border border-input bg-background px-3 py-2 text-sm text-foreground focus:outline-none focus:ring-2 focus:ring-ring/60 ${className}`}
      {...rest}
    >
      {children}
    </select>
  );
}

// ---- Table ---------------------------------------------------------------------------

/** Sticky last (action) column for wide tables inside overflow-x-auto
 *  (M2.10 ④). Usage: the row gets `group` (Tr already forwards className),
 *  the last Th gets STICKY_TH and the last Td gets STICKY_TD — the cell keeps
 *  an opaque background so scrolled content passes underneath, and follows
 *  the row hover. */
export const STICKY_TH = "sticky right-0 z-10 bg-card";
export const STICKY_TD = "sticky right-0 bg-card group-hover:bg-muted/60";

export function Table({ children }: { children: ReactNode }) {
  return (
    <div className="overflow-x-auto">
      <table className="w-full text-sm">{children}</table>
    </div>
  );
}

export function Th({ className = "", children, ...rest }: ThHTMLAttributes<HTMLTableCellElement>) {
  return (
    <th
      className={`whitespace-nowrap px-4 py-2.5 text-left text-xs font-semibold uppercase tracking-wider text-muted-foreground ${className}`}
      {...rest}
    >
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

export function Tr({
  className = "",
  children,
  ...rest
}: React.HTMLAttributes<HTMLTableRowElement>) {
  return (
    <tr className={`border-b border-border/60 last:border-0 ${className}`} {...rest}>
      {children}
    </tr>
  );
}

// ---- Badge / StatusDot / Mono -----------------------------------------------------------

export function Badge({
  children,
  tone = "muted",
  className = "",
}: {
  children: ReactNode;
  tone?: "muted" | "success" | "warning" | "destructive" | "accent" | "info";
  className?: string;
}) {
  const tones = {
    muted: "bg-muted text-muted-foreground",
    success: "bg-success/15 text-success",
    warning: "bg-warning/15 text-warning",
    destructive: "bg-destructive/15 text-destructive",
    accent: "bg-accent/15 text-accent",
    info: "bg-info/15 text-info",
  };
  return (
    <span
      className={`inline-flex items-center rounded-full px-2 py-0.5 text-xs font-medium ${tones[tone]} ${className}`}
    >
      {children}
    </span>
  );
}

/** Semantic status dot. Green: online/connected/succeeded/success/healthy/running.
 *  Red: failed/failure/stopped(exited). Grey: offline/disconnected/cancelled.
 *  Amber: degraded/dispatched/pending-ish. Violet: everything else known. */
export function StatusDot({ status }: { status: string }) {
  const s = status.toLowerCase();
  let color = "bg-accent";
  if (["online", "connected", "succeeded", "success", "healthy", "running"].includes(s))
    color = "bg-success";
  else if (["failed", "failure", "stopped", "exited", "error", "denied"].includes(s))
    color = s === "denied" || s === "error" ? "bg-destructive" : "bg-muted-foreground";
  else if (["offline", "disconnected", "cancelled", "revoked"].includes(s)) color = "bg-muted-foreground";
  else if (["degraded", "dispatched", "pending", "expired", "restarting", "paused"].includes(s))
    color = "bg-warning";
  return <span className={`inline-block size-2 shrink-0 rounded-full ${color}`} />;
}

export function statusTone(
  status: string,
): "muted" | "success" | "warning" | "destructive" | "accent" | "info" {
  const s = status.toLowerCase();
  if (["online", "connected", "succeeded", "success", "healthy", "running"].includes(s)) return "success";
  if (["failed", "failure", "error", "denied", "revoked"].includes(s)) return "destructive";
  if (["offline", "disconnected", "cancelled"].includes(s)) return "muted";
  if (["degraded", "dispatched", "pending", "expired", "restarting", "paused"].includes(s))
    return "warning";
  return "accent";
}

export function Mono({ children, className = "" }: { children: ReactNode; className?: string }) {
  return (
    <code className={`font-mono text-xs text-muted-foreground ${className}`}>{children}</code>
  );
}

// ---- States ----------------------------------------------------------------------------

export function Spinner({ className = "size-4" }: { className?: string }) {
  return (
    <span
      className={`inline-block animate-spin rounded-full border-2 border-border border-t-primary ${className}`}
      aria-label="loading"
    />
  );
}

// Skeleton loading (M2.10 ⑤): tables and cards shimmer their shape instead of
// spinning a dot — the page keeps its layout while data is in flight.
const SKEL_WIDTHS = ["w-16", "w-24", "w-32", "w-20", "w-40", "w-12"];

export function Skeleton({ className = "" }: { className?: string }) {
  return <div className={`animate-pulse rounded bg-muted/70 ${className}`} />;
}

/** Table-body skeleton: drop inside a <tbody> where SkeletonRows belong. */
export function SkeletonRows({ cols, rows = 5 }: { cols: number; rows?: number }) {
  return (
    <>
      {Array.from({ length: rows }, (_, r) => (
        <Tr key={r} aria-hidden>
          {Array.from({ length: cols }, (_, c) => (
            <Td key={c}>
              <Skeleton
                className={`h-3.5 ${SKEL_WIDTHS[(c * 2 + r) % SKEL_WIDTHS.length]} ${(r + c) % 3 === 0 ? "opacity-80" : "opacity-40"}`}
              />
            </Td>
          ))}
        </Tr>
      ))}
    </>
  );
}

/** Card-area skeleton (replaces the bare <Spinner/> in card bodies). */
export function SkeletonBlock({ rows = 3, className = "" }: { rows?: number; className?: string }) {
  return (
    <div className={`space-y-2.5 p-4 ${className}`} role="status" aria-label="读取中">
      {Array.from({ length: rows }, (_, i) => (
        <Skeleton
          key={i}
          className={`h-3.5 opacity-50 ${i % 3 === 2 ? "w-1/3" : i % 3 === 1 ? "w-2/3" : "w-1/2"}`}
        />
      ))}
    </div>
  );
}

export function EmptyState({ title, hint }: { title: string; hint?: string }) {
  return (
    <div className="flex flex-col items-center justify-center gap-1.5 px-6 py-12 text-center">
      <p className="text-sm text-secondary-text">{title}</p>
      {hint && <p className="text-xs text-muted-text">{hint}</p>}
    </div>
  );
}

export function LoadingRow({ colSpan, label, bars = 4 }: { colSpan: number; label?: string; bars?: number }) {
  const widths = ["w-1/2", "w-2/3", "w-1/3", "w-3/5", "w-2/5"];
  return (
    <tr>
      <td colSpan={colSpan}>
        <div className="space-y-2.5 px-4 py-3.5" role="status" aria-label={label ?? "读取中"}>
          {Array.from({ length: bars }, (_, i) => (
            <Skeleton key={i} className={`h-3.5 opacity-50 ${widths[i % widths.length]}`} />
          ))}
          {label && <p className="pt-0.5 text-xs text-muted-text">{label}</p>}
        </div>
      </td>
    </tr>
  );
}

export function ErrorState({
  error,
  onRetry,
  compact,
}: {
  error: unknown;
  onRetry?: () => void;
  compact?: boolean;
}) {
  const msg = error instanceof Error ? error.message : String(error);
  return (
    <div className={`flex items-center justify-center gap-3 ${compact ? "py-6" : "py-12"}`}>
      <XCircle size={16} className="text-destructive" aria-hidden />
      <p className="text-sm text-secondary-text">{msg}</p>
      {onRetry && (
        <Button variant="outline" size="sm" onClick={onRetry}>
          重试
        </Button>
      )}
    </div>
  );
}

export function Unavailable({ label }: { label: string }) {
  return (
    <span className="inline-flex items-center gap-1.5 text-xs text-muted-text">
      <span className="inline-block size-1.5 rounded-full bg-muted-text/60" />
      {label} 无数据
    </span>
  );
}

// ---- PageHeader / StatCard -----------------------------------------------------------------

export function PageHeader({
  title,
  description,
  actions,
}: {
  title: string;
  description?: string;
  actions?: ReactNode;
}) {
  return (
    <div className="mb-6 flex flex-wrap items-start justify-between gap-3">
      <div>
        <h1 className="text-lg font-semibold tracking-wide">{title}</h1>
        {description && <p className="mt-1 text-xs text-muted-foreground">{description}</p>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  );
}

export function StatCard({
  label,
  value,
  tone,
  hint,
  to,
  onClick,
  icon,
}: {
  label: string;
  value: ReactNode;
  tone?: "default" | "success" | "warning" | "destructive" | "accent";
  hint?: ReactNode;
  to?: string;
  onClick?: () => void;
  icon?: ReactNode;
}) {
  const tones = {
    default: "text-foreground",
    success: "text-success",
    warning: "text-warning",
    destructive: "text-destructive",
    accent: "text-accent",
  };
  // M2.14: tinted icon chip (mockup target) — the card leads with a glyph,
  // not a bare number.
  const chipTones = {
    default: "bg-primary/12 text-primary",
    success: "bg-success/12 text-success",
    warning: "bg-warning/12 text-warning",
    destructive: "bg-destructive/12 text-destructive",
    accent: "bg-accent/12 text-accent",
  };
  const interactive = !!to || !!onClick;
  const text = (
    <>
      <p className="text-xs font-medium uppercase tracking-wider text-muted-foreground">{label}</p>
      <p className={`mt-1.5 text-[28px] leading-9 font-semibold tabular-nums ${tones[tone ?? "default"]}`}>{value}</p>
      {hint && <div className="mt-0.5 text-xs text-muted-text">{hint}</div>}
    </>
  );
  const inner = icon ? (
    <div className="flex items-start gap-3.5">
      <span className={`flex size-10 shrink-0 items-center justify-center rounded-lg ${chipTones[tone ?? "default"]}`}>{icon}</span>
      <div className="min-w-0">{text}</div>
    </div>
  ) : (
    text
  );
  if (to) {
    return (
      <a
        href={to}
        onClick={(e) => {
          if (onClick || !e.defaultPrevented) {
            // client-side nav for <a href> inside the SPA shell
            e.preventDefault();
            onClick ? onClick() : window.location.assign(to);
          }
        }}
        className="block rounded-[var(--radius-card)] border border-border bg-card p-4 shadow-card transition-colors hover:border-primary/40 hover:bg-hover-surface/40"
      >
        {inner}
      </a>
    );
  }
  return (
    <div
      onClick={onClick}
      className={`rounded-[var(--radius-card)] border border-border bg-card p-4 shadow-card ${interactive ? "cursor-pointer transition-colors hover:border-primary/40 hover:bg-hover-surface/40" : ""}`}
    >
      {inner}
    </div>
  );
}

// ---- ProgressBar ---------------------------------------------------------------------------

export function ProgressBar({
  pct,
  tone,
  className = "",
}: {
  pct: number | null | undefined;
  tone?: "auto" | "primary" | "success" | "warning" | "destructive";
  className?: string;
}) {
  const v = pct === null || pct === undefined || !Number.isFinite(pct) ? null : Math.min(100, Math.max(0, pct));
  const auto = v === null ? "bg-muted" : v >= 85 ? "bg-destructive" : v >= 65 ? "bg-warning" : "bg-success";
  const fixed: Record<"primary" | "success" | "warning" | "destructive", string> = {
    primary: "bg-primary",
    success: "bg-success",
    warning: "bg-warning",
    destructive: "bg-destructive",
  };
  const t = tone === undefined || tone === "auto" ? auto : fixed[tone];
  return (
    <div className={`h-1.5 w-full overflow-hidden rounded-full bg-muted ${className}`}>
      {v !== null && <div className={`h-full rounded-full ${t}`} style={{ width: `${v}%` }} />}
    </div>
  );
}

// ---- Tabs ------------------------------------------------------------------------------------

export interface TabDef {
  id: string;
  label: string;
  badge?: number;
}

export function Tabs({
  tabs,
  value,
  onChange,
}: {
  tabs: TabDef[];
  value: string;
  onChange: (id: string) => void;
}) {
  return (
    <div className="flex gap-1 overflow-x-auto border-b border-border" role="tablist">
      {tabs.map((t) => (
        <button
          key={t.id}
          role="tab"
          aria-selected={value === t.id}
          onClick={() => onChange(t.id)}
          className={`relative whitespace-nowrap px-3.5 py-2.5 text-sm transition-colors ${
            value === t.id
              ? "font-medium text-primary"
              : "text-muted-foreground hover:text-foreground"
          }`}
        >
          {t.label}
          {t.badge !== undefined && t.badge > 0 && (
            <span className="ml-1.5 rounded-full bg-muted px-1.5 py-0.5 text-[10px] tabular-nums">
              {t.badge}
            </span>
          )}
          {value === t.id && (
            <span className="absolute inset-x-2 -bottom-px h-0.5 rounded-full bg-primary" />
          )}
        </button>
      ))}
    </div>
  );
}

// ---- Dialog / ConfirmDialog ---------------------------------------------------------------------

// Dialog stack (M2.10 ⑩): overlapping dialogs (a confirm on top of a form)
// must not both react to Esc/Enter — only the topmost one does.
const dialogStack: number[] = [];
let dialogSeq = 0;

export function Dialog({
  open,
  onClose,
  title,
  children,
  footer,
  width = "max-w-md",
  onSubmit,
}: {
  open: boolean;
  onClose: () => void;
  title: ReactNode;
  children: ReactNode;
  footer?: ReactNode;
  width?: string;
  /** Enter inside the dialog fires this (the footer's primary action) */
  onSubmit?: () => void;
}) {
  const panelRef = useRef<HTMLDivElement>(null);
  const [dialogId] = useState(() => ++dialogSeq);
  useEffect(() => {
    if (!open) return;
    dialogStack.push(dialogId);
    return () => {
      const i = dialogStack.indexOf(dialogId);
      if (i >= 0) dialogStack.splice(i, 1);
    };
  }, [open, dialogId]);
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (dialogStack[dialogStack.length - 1] !== dialogId) return; // only the top dialog
      if (e.key === "Escape") {
        onClose();
        return;
      }
      // Enter submits when the focus is not inside a textarea (multi-line
      // input keeps its newlines) and an onSubmit was provided.
      if (e.key === "Enter" && onSubmit && panelRef.current?.contains(document.activeElement)) {
        const tag = (document.activeElement as HTMLElement | null)?.tagName;
        if (tag !== "TEXTAREA" && !e.shiftKey) {
          e.preventDefault();
          onSubmit();
        }
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, onClose, onSubmit, dialogId]);

  // autofocus the first input when the dialog opens
  useEffect(() => {
    if (!open || !panelRef.current) return;
    const first = panelRef.current.querySelector<HTMLInputElement | HTMLTextAreaElement>(
      "input:not([type=hidden]), textarea",
    );
    if (first && !first.value) first.focus();
  }, [open]);

  if (!open) return null;
  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-4"
      role="dialog"
      aria-modal="true"
    >
      <div className="absolute inset-0 bg-background/70 backdrop-blur-[2px]" onClick={onClose} />
      <div ref={panelRef} className={`vesper-rise relative w-full ${width} rounded-[var(--radius-card)] border border-border bg-popover shadow-2xl`}>
        <div className="flex items-center justify-between border-b border-border px-5 py-3.5">
          <h3 className="text-sm font-semibold">{title}</h3>
          <button
            onClick={onClose}
            className="rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground"
            aria-label="关闭"
          >
            <X size={14} />
          </button>
        </div>
        <div className="px-5 py-4">{children}</div>
        {footer && <div className="flex justify-end gap-2 border-t border-border px-5 py-3.5">{footer}</div>}
      </div>
    </div>
  );
}

export function ConfirmDialog({
  open,
  onClose,
  onConfirm,
  title,
  description,
  confirmLabel,
  tone = "danger",
  busy,
  extra,
}: {
  open: boolean;
  onClose: () => void;
  onConfirm: () => void;
  title: string;
  description: ReactNode;
  confirmLabel: string;
  tone?: "danger" | "primary";
  busy?: boolean;
  /** optional controls rendered under the description (force checkboxes, action pickers) */
  extra?: ReactNode;
}) {
  return (
    <Dialog
      open={open}
      onClose={busy ? () => undefined : onClose}
      onSubmit={busy ? undefined : onConfirm}
      title={title}
      footer={
        <>
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            取消
          </Button>
          <Button variant={tone === "danger" ? "danger" : "primary"} onClick={onConfirm} disabled={busy}>
            {busy && <Spinner className="size-3.5" />}
            {busy ? "执行中…" : confirmLabel}
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <div className="text-sm text-secondary-text">{description}</div>
        {extra}
      </div>
    </Dialog>
  );
}

// ---- Chip (filter pill) --------------------------------------------------------------------------

export function Chip({
  active,
  onClick,
  children,
  title,
}: {
  active?: boolean;
  onClick: () => void;
  children: ReactNode;
  title?: string;
}) {
  return (
    <button
      onClick={onClick}
      title={title}
      className={`rounded-full px-2.5 py-1 text-xs transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60 ${
        active ? "bg-primary/15 font-medium text-primary" : "text-muted-foreground hover:bg-muted"
      }`}
    >
      {children}
    </button>
  );
}

// ---- Menu (dropdown) ----------------------------------------------------------------------------

export interface MenuItem {
  label: string;
  icon?: ReactNode;
  danger?: boolean;
  onClick: () => void;
}

export function Menu({ trigger, items, align = "right" }: { trigger: ReactNode; items: MenuItem[]; align?: "left" | "right" }) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  return (
    <div className="relative" ref={ref}>
      <div
        role="button"
        tabIndex={0}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            setOpen((v) => !v);
          }
        }}
      >
        {trigger}
      </div>
      {open && (
        <div
          className={`absolute z-40 mt-1.5 min-w-44 rounded-[var(--radius-button)] border border-border bg-popover py-1 shadow-xl ${
            align === "right" ? "right-0" : "left-0"
          }`}
        >
          {items.map((it, i) => (
            <button
              key={i}
              onClick={() => {
                setOpen(false);
                it.onClick();
              }}
              className={`flex w-full items-center gap-2.5 px-3.5 py-2 text-left text-sm transition-colors hover:bg-muted ${
                it.danger ? "text-destructive" : "text-secondary-foreground"
              }`}
            >
              {it.icon}
              {it.label}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

// ---- Toast -----------------------------------------------------------------------------------------

const TOAST_ICON = {
  success: <CheckCircle2 size={15} className="text-success" />,
  error: <XCircle size={15} className="text-destructive" />,
  info: <Info size={15} className="text-info" />,
};

export function ToastViewport() {
  const toasts = useUi((s) => s.toasts);
  const dismiss = useUi((s) => s.dismissToast);
  if (toasts.length === 0) return null;
  // M2.10 ③: one viewport, bottom-right everywhere; mobile keeps it on-screen
  // (w-80 capped by the viewport) and only the latest 5 stay visible.
  return (
    <div className="pointer-events-none fixed right-4 bottom-4 z-[60] flex w-80 max-w-[calc(100vw-2rem)] flex-col gap-2">
      {toasts.slice(-5).map((t) => (
        <div
          key={t.id}
          className="vesper-rise pointer-events-auto flex items-start gap-2.5 rounded-[var(--radius-button)] border border-border bg-popover px-3.5 py-3 shadow-xl"
        >
          <span className="mt-0.5">{TOAST_ICON[t.tone]}</span>
          <div className="min-w-0 flex-1">
            <p className="text-sm font-medium">{t.title}</p>
            {t.description && <p className="mt-0.5 break-words text-xs text-muted-foreground">{t.description}</p>}
          </div>
          <button
            onClick={() => dismiss(t.id)}
            className="rounded p-0.5 text-muted-foreground hover:text-foreground"
            aria-label="关闭通知"
          >
            <X size={13} />
          </button>
        </div>
      ))}
    </div>
  );
}

// ---- Misc ------------------------------------------------------------------------------------------

export function KeyValue({ k, v }: { k: string; v: ReactNode }) {
  return (
    <div className="flex items-start justify-between gap-4 py-1.5 text-sm">
      <span className="shrink-0 text-muted-foreground">{k}</span>
      <span className="min-w-0 break-words text-right text-secondary-foreground">{v}</span>
    </div>
  );
}

export function WarnBox({ children }: { children: ReactNode }) {
  return (
    <div className="flex items-start gap-2 rounded-[var(--radius-button)] border border-warning/30 bg-warning/10 px-3 py-2.5 text-xs text-warning">
      <AlertTriangle size={14} className="mt-0.5 shrink-0" aria-hidden />
      <div>{children}</div>
    </div>
  );
}