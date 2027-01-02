import { useId, type ReactNode } from "react";

// Minimal SVG charts over the Vesper Midnight tokens. No chart library:
// the productization brief forbids new deps for decoration, and the only
// honest charts today are a status distribution donut and usage meters.

const TONES: Record<string, string> = {
  success: "var(--color-success)",
  warning: "var(--color-warning)",
  destructive: "var(--color-destructive)",
  muted: "var(--color-muted-foreground)",
  primary: "var(--color-primary)",
  accent: "var(--color-accent)",
  info: "var(--color-info)",
};

export interface Segment {
  label: string;
  value: number;
  tone: keyof typeof TONES | string;
}

/** Donut chart: server status distribution and friends. Pure SVG. */
export function Donut({
  segments,
  size = 148,
  thickness = 14,
  center,
}: {
  segments: Segment[];
  size?: number;
  thickness?: number;
  center?: ReactNode;
}) {
  const total = segments.reduce((a, s) => a + s.value, 0);
  const r = (size - thickness) / 2;
  const cx = size / 2;
  const cy = size / 2;
  const circ = 2 * Math.PI * r;
  let offset = 0;

  return (
    <div className="flex items-center gap-5">
      <div className="relative" style={{ width: size, height: size }}>
        <svg width={size} height={size} role="img" aria-label="donut chart">
          <circle
            cx={cx}
            cy={cy}
            r={r}
            fill="none"
            stroke="var(--color-muted)"
            strokeWidth={thickness}
            opacity={total === 0 ? 1 : 0.35}
          />
          {total > 0 &&
            segments
              .filter((s) => s.value > 0)
              .map((s, i) => {
                const frac = s.value / total;
                const dash = `${frac * circ} ${circ}`;
                const el = (
                  <circle
                    key={i}
                    cx={cx}
                    cy={cy}
                    r={r}
                    fill="none"
                    stroke={TONES[s.tone] ?? TONES.muted}
                    strokeWidth={thickness}
                    strokeDasharray={dash}
                    strokeDashoffset={-offset * circ + circ / 4}
                    strokeLinecap="butt"
                  />
                );
                offset += frac;
                return el;
              })}
        </svg>
        {center && (
          <div className="absolute inset-0 flex flex-col items-center justify-center">{center}</div>
        )}
      </div>
      <ul className="space-y-2">
        {segments.map((s, i) => (
          <li key={i} className="flex items-center gap-2.5 text-sm">
            <span
              className="size-2.5 shrink-0 rounded-sm"
              style={{ background: TONES[s.tone] ?? TONES.muted }}
            />
            <span className="text-secondary-text">{s.label}</span>
            <span className="ml-auto pl-4 font-medium tabular-nums">{s.value}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

/** Horizontal usage meter: label + value + track. */
export function Meter({
  label,
  value,
  pct,
  display,
}: {
  label: ReactNode;
  value?: ReactNode;
  pct?: number | null;
  display?: string;
}) {
  const v = pct === null || pct === undefined || !Number.isFinite(pct) ? null : Math.min(100, Math.max(0, pct));
  const barTone =
    v === null ? "bg-muted" : v >= 85 ? "bg-destructive" : v >= 65 ? "bg-warning" : "bg-success";
  return (
    <div>
      <div className="mb-1.5 flex items-baseline justify-between gap-3">
        <span className="text-xs text-muted-foreground">{label}</span>
        <span className="text-sm font-medium tabular-nums text-secondary-foreground">
          {display ?? (v === null ? "—" : `${v.toFixed(1)}%`)}
        </span>
      </div>
      <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted">
        {v !== null && <div className={`h-full rounded-full ${barTone}`} style={{ width: `${v}%` }} />}
      </div>
      {value !== undefined && <div className="mt-1 text-[11px] text-muted-text">{value}</div>}
    </div>
  );
}
// ---- Sparkline (home resource strip) ------------------------------------------
// Pure SVG, no chart library: values normalised into a 100×30 viewBox,
// preserveAspectRatio="none" so it stretches to the card width. Area fill
// at 12% opacity under a 1.5px stroke; currentColor inherits the card tone.

export function Sparkline({
  points,
  height = 44,
  className = "",
}: {
  points: { ts: number; value: number }[];
  height?: number;
  className?: string;
}) {
  if (points.length < 2) {
    return (
      <div
        className={`flex items-center justify-center rounded-md bg-muted/40 text-[11px] text-muted-text ${className}`}
        style={{ height }}
      >
        采样积累中…
      </div>
    );
  }
  let min = Infinity;
  let max = -Infinity;
  for (const p of points) {
    if (p.value < min) min = p.value;
    if (p.value > max) max = p.value;
  }
  const span = max - min || 1;
  const n = points.length;
  const xy = points.map((p, i) => {
    const x = (i / (n - 1)) * 100;
    const y = 28 - ((p.value - min) / span) * 26; // 2px padding top/bottom
    return `${x.toFixed(2)},${y.toFixed(2)}`;
  });
  const line = xy.join(" ");
  const area = `0,30 ${line} 100,30`;
  // M2.14: gradient area under the line (mockup target) — unique id per
  // instance so multiple sparklines don't share one def.
  const gid = useId().replace(/[^a-zA-Z0-9]/g, "");
  return (
    <svg
      viewBox="0 0 100 30"
      preserveAspectRatio="none"
      className={`w-full text-primary ${className}`}
      style={{ height }}
      aria-hidden
    >
      <defs>
        <linearGradient id={`sp${gid}`} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="currentColor" stopOpacity={0.22} />
          <stop offset="100%" stopColor="currentColor" stopOpacity={0.02} />
        </linearGradient>
      </defs>
      <polygon points={area} fill={`url(#sp${gid})`} />
      <polyline points={line} fill="none" stroke="currentColor" strokeWidth={1.4} vectorEffect="non-scaling-stroke" />
    </svg>
  );
}
