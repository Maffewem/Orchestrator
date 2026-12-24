import { createContext, useContext, useEffect, useId, useRef, useState, type ButtonHTMLAttributes, type InputHTMLAttributes, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { copyText } from "../clipboard";
import { Link, NavLink } from "react-router";
import { AlertTriangle, Check, ChevronDown, CircleDashed, Eye, EyeOff, Loader2, Minus, RefreshCw, X } from "lucide-react";
import type { DeploymentStatus, Health, StepStatus } from "../api";
import { cx } from "../lib";

type Variant = "primary" | "secondary" | "danger" | "ghost";

export function Button({
  variant = "secondary",
  size = "md",
  icon,
  loading,
  className,
  children,
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: Variant;
  size?: "sm" | "md";
  icon?: ReactNode;
  loading?: boolean;
}) {
  return (
    <button
      {...props}
      disabled={props.disabled || loading}
      className={cx(
        "inline-flex items-center justify-center gap-2 rounded-lg font-medium whitespace-nowrap transition-colors disabled:cursor-not-allowed disabled:opacity-50",
        size === "md" ? "h-11 px-3.5 text-sm sm:h-9" : "h-11 min-w-11 px-3 text-sm sm:h-7 sm:min-w-0 sm:px-2.5 sm:text-xs",
        variant === "primary" && "bg-primary text-white hover:bg-primary-hover",
        variant === "secondary" && "border border-neutral-300 bg-white text-neutral-800 hover:bg-neutral-100",
        variant === "danger" && "border border-red-200 bg-white text-bad hover:bg-red-50",
        variant === "ghost" && "text-neutral-600 hover:bg-neutral-100 hover:text-neutral-900",
        className,
      )}
    >
      {loading ? <Loader2 className="size-4 animate-spin" /> : icon}
      {children}
    </button>
  );
}

export function Card({ className, children }: { className?: string; children: ReactNode }) {
  return <div className={cx("rounded-xl border border-neutral-200 bg-white", className)}>{children}</div>;
}

/** A card that starts collapsed on phones (tap the header to open) and is always open from `sm` up, so long pages stay short. */
export function FoldCard({ title, subtitle, defaultOpen = false, className, children }: { title: ReactNode; subtitle?: ReactNode; defaultOpen?: boolean; className?: string; children: ReactNode }) {
  const [open, setOpen] = useState(defaultOpen);
  return (
    <Card className={className}>
      <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="flex min-h-11 w-full items-center justify-between gap-3 px-5 py-3 text-left sm:hidden">
        <span className="text-sm font-semibold">{title}</span>
        <ChevronDown className={cx("size-4 shrink-0 text-neutral-500 transition-transform", open && "rotate-180")} />
      </button>
      <div className="hidden sm:block">
        <CardHeader title={title} subtitle={subtitle} />
      </div>
      <div className={cx(open ? "border-t border-neutral-200 sm:border-t-0" : "hidden sm:block")}>
        {open && subtitle && <p className="px-5 pt-3 text-xs text-neutral-500 sm:hidden">{subtitle}</p>}
        {children}
      </div>
    </Card>
  );
}

export function CardHeader({ title, action, subtitle }: { title: ReactNode; subtitle?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-3 border-b border-neutral-200 px-5 py-3.5">
      <div className="min-w-0 max-w-full">
        <h3 className="text-sm font-semibold">{title}</h3>
        {subtitle && <p className="mt-0.5 text-xs text-neutral-500">{subtitle}</p>}
      </div>
      {action}
    </div>
  );
}

export function PageHeader({
  title,
  description,
  actions,
  back,
}: {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  back?: { to: string; label: string };
}) {
  return (
    <div className="mb-6">
      {back && (
        <Link to={back.to} className="mb-3 inline-flex items-center gap-1.5 text-sm text-neutral-500 hover:text-neutral-900">
          ← {back.label}
        </Link>
      )}
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0">
          <h1 className="text-2xl font-semibold tracking-tight">{title}</h1>
          {description && <p className="mt-1 text-sm text-neutral-500">{description}</p>}
        </div>
        {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
      </div>
    </div>
  );
}

/** Cloudflare-style segmented tab bar. */
export function Tabs({ items }: { items: { to: string; label: string; end?: boolean }[] }) {
  return (
    <nav className="inline-flex max-w-full gap-1 overflow-x-auto rounded-xl border border-neutral-200 bg-neutral-100 p-1">
      {items.map((t) => (
        <NavLink
          key={t.to}
          to={t.to}
          end={t.end}
          className={({ isActive }) =>
            cx(
              "rounded-lg px-3.5 py-2.5 text-sm whitespace-nowrap transition-colors sm:py-1.5",
              isActive
                ? "border border-neutral-200 bg-white font-medium text-neutral-900 shadow-sm"
                : "border border-transparent text-neutral-600 hover:text-neutral-900",
            )
          }
        >
          {t.label}
        </NavLink>
      ))}
    </nav>
  );
}

export function Badge({ tone = "neutral", children }: { tone?: "neutral" | "ok" | "warn" | "bad" | "info"; children: ReactNode }) {
  return (
    <span
      className={cx(
        "inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-medium",
        tone === "neutral" && "bg-neutral-100 text-neutral-700",
        tone === "ok" && "bg-green-50 text-ok",
        tone === "warn" && "bg-amber-50 text-warn",
        tone === "bad" && "bg-red-50 text-bad",
        tone === "info" && "bg-blue-50 text-primary",
      )}
    >
      {children}
    </span>
  );
}

export function StatusDot({ status }: { status: "online" | "offline" | Health | string }) {
  const color =
    status === "online" || status === "ok" || status === "running"
      ? "bg-ok"
      : status === "warning" || status === "restarting" || status === "paused"
        ? "bg-warn"
        : status === "offline" || status === "critical" || status === "dead"
          ? "bg-bad"
          : "bg-neutral-400";
  return <span className={cx("inline-block size-2 shrink-0 rounded-full", color)} />;
}

/** Round status icon used for deployments and steps, like Cloudflare's build badges. */
export function StatusIcon({ status, size = "md" }: { status: DeploymentStatus | StepStatus; size?: "sm" | "md" | "lg" }) {
  const dim = size === "lg" ? "size-7" : size === "md" ? "size-5" : "size-4";
  const inner = size === "lg" ? "size-4" : "size-3";
  switch (status) {
    case "succeeded":
      return (
        <span className={cx(dim, "inline-flex shrink-0 items-center justify-center rounded-full bg-ok text-white")}>
          <Check className={inner} strokeWidth={3} />
        </span>
      );
    case "failed":
      return (
        <span className={cx(dim, "inline-flex shrink-0 items-center justify-center rounded-full bg-bad text-white")}>
          <X className={inner} strokeWidth={3} />
        </span>
      );
    case "running":
      return <Loader2 className={cx(dim, "shrink-0 animate-spin text-primary")} />;
    case "skipped":
      return (
        <span className={cx(dim, "inline-flex shrink-0 items-center justify-center rounded-full bg-neutral-200 text-neutral-500")}>
          <Minus className={inner} strokeWidth={3} />
        </span>
      );
    default:
      return <CircleDashed className={cx(dim, "shrink-0 text-neutral-400")} />;
  }
}

export function deploymentLabel(s: DeploymentStatus) {
  return { queued: "Queued", running: "In progress", succeeded: "Success", failed: "Failed" }[s];
}

export function HealthBadge({ health, status }: { health: Health; status: string }) {
  if (status === "offline") return <Badge tone="bad">Offline</Badge>;
  if (health === "critical") return <Badge tone="bad">Critical</Badge>;
  if (health === "warning") return <Badge tone="warn">Warning</Badge>;
  return <Badge tone="ok">Healthy</Badge>;
}

export function Meter({ value, label }: { value: number; label?: string }) {
  const tone = value >= 90 ? "bg-bad" : value >= 75 ? "bg-warn" : "bg-primary";
  return (
    <div className="min-w-0">
      {label && (
        <div className="mb-1 flex justify-between text-xs text-neutral-500">
          <span>{label}</span>
          <span className="tabular-nums">{value.toFixed(0)}%</span>
        </div>
      )}
      <div className="h-1.5 overflow-hidden rounded-full bg-neutral-200">
        <div className={cx("h-full rounded-full transition-all", tone)} style={{ width: `${Math.min(100, value)}%` }} />
      </div>
    </div>
  );
}

export function Empty({ icon, title, children }: { icon?: ReactNode; title: string; children?: ReactNode }) {
  return (
    <div className="flex flex-col items-center justify-center px-6 py-14 text-center">
      {icon && <div className="mb-3 text-neutral-400">{icon}</div>}
      <p className="font-medium">{title}</p>
      {children && <div className="mt-1 max-w-md text-sm text-neutral-500">{children}</div>}
    </div>
  );
}

export function ErrorNote({ children }: { children: ReactNode }) {
  return (
    <div className="flex items-start gap-2 rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-bad">
      <AlertTriangle className="mt-0.5 size-4 shrink-0" />
      <div>{children}</div>
    </div>
  );
}

/** An amber note for something that works but needs attention. */
export function WarnNote({ children }: { children: ReactNode }) {
  return (
    <div className="flex items-start gap-2 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-sm text-amber-900">
      <AlertTriangle className="mt-0.5 size-4 shrink-0" />
      <div>{children}</div>
    </div>
  );
}

/** Placeholder block shown while data loads, so the page does not jump when it arrives. */
export function Skeleton({ className }: { className?: string }) {
  return <div aria-hidden className={cx("animate-pulse rounded-md bg-neutral-200/70 motion-reduce:animate-none", className)} />;
}

/** An icon-only refresh button that spins while it fetches, like the one on Cloudflare's metrics page. */
export function RefreshButton({ onClick, busy, label = "Refresh" }: { onClick: () => void; busy: boolean; label?: string }) {
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={busy}
      aria-label={label}
      title={label}
      className="inline-flex size-11 sm:size-9 items-center justify-center rounded-lg border border-neutral-300 bg-white text-neutral-600 hover:bg-neutral-50 focus-visible:outline-2 focus-visible:outline-primary disabled:opacity-70"
    >
      <RefreshCw className={cx("size-4", busy && "animate-spin motion-reduce:animate-none")} />
    </button>
  );
}

export function Loading() {
  return (
    <div role="status" aria-live="polite" className="space-y-4 py-2">
      <span className="sr-only">Loading</span>
      <Skeleton className="h-8 w-48" />
      <div className="rounded-xl border border-neutral-200 bg-white">
        {[0, 1, 2, 3].map((i) => (
          <div key={i} className="flex items-center gap-3 border-b border-neutral-100 px-5 py-4 last:border-0">
            <Skeleton className="size-8 rounded-full" />
            <div className="flex-1 space-y-2">
              <Skeleton className="h-3.5 w-1/3" />
              <Skeleton className="h-3 w-1/2" />
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

/** Makes a clickable table row reachable and operable from the keyboard (Enter or Space). */
export function rowProps(onActivate: () => void) {
  return {
    tabIndex: 0,
    onClick: onActivate,
    onKeyDown: (e: ReactKeyboardEvent) => {
      if (e.target !== e.currentTarget) return;
      if (e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        onActivate();
      }
    },
  };
}

/**
 * Rendered at the end of the page, not where it is used: inside a form, every plain button in the
 * dialog would submit that form. React still passes submit events to the parent, so they stop here.
 */
export function Modal({ title, onClose, children, wide }: { title: string; onClose: () => void; children: ReactNode; wide?: boolean }) {
  const panel = useRef<HTMLDivElement>(null);
  const titleId = useId();
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    const focusable = () =>
      Array.from(panel.current?.querySelectorAll<HTMLElement>('a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])') ?? []);
    // Move focus into the dialog unless something inside already took it (an autofocus field).
    if (!panel.current?.contains(document.activeElement)) (focusable()[1] ?? focusable()[0] ?? panel.current)?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") return closeRef.current();
      if (e.key !== "Tab") return;
      const items = focusable();
      if (!items.length) return;
      const first = items[0];
      const last = items[items.length - 1];
      if (e.shiftKey && document.activeElement === first) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault();
        first.focus();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
      previous?.focus?.();
    };
  }, []);
  return createPortal(
    <div onSubmit={(e) => e.stopPropagation()} className="fixed inset-0 z-50 flex items-start justify-center overflow-y-auto overscroll-contain bg-black/30 p-0 sm:p-10" onMouseDown={onClose}>
      <div
        ref={panel}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        className={cx("mt-auto w-full min-w-0 rounded-t-xl bg-white pb-[env(safe-area-inset-bottom)] shadow-xl outline-none sm:mt-0 sm:rounded-xl sm:pb-0", wide ? "max-w-3xl" : "max-w-lg")}
        onMouseDown={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between border-b border-neutral-200 px-5 py-3.5">
          <h2 id={titleId} className="min-w-0 break-words font-semibold">{title}</h2>
          <button type="button" onClick={onClose} className="-mr-2 shrink-0 rounded-md p-2.5 text-neutral-500 hover:bg-neutral-100 sm:-mr-1 sm:p-1" aria-label="Close">
            <X className="size-4" />
          </button>
        </div>
        <div className="p-5">{children}</div>
      </div>
    </div>,
    document.body,
  );
}

/** `as="div"` for fields holding buttons: inside a <label>, a click ending on the label (e.g. after resizing a textarea) would press the first button. */
export function Field({ label, hint, children, as = "label" }: { label: string; hint?: ReactNode; children: ReactNode; as?: "label" | "div" }) {
  const Tag = as;
  return (
    <Tag className="block">
      <span className="mb-1.5 block text-sm font-medium">{label}</span>
      {children}
      {hint && <span className="mt-1 block text-xs text-neutral-500">{hint}</span>}
    </Tag>
  );
}

export const inputClass =
  "block field-width rounded-lg border border-neutral-300 bg-white px-3 py-2 text-sm placeholder:text-neutral-400 focus:border-primary focus:ring-2 focus:ring-primary/20 focus:outline-none";

/** A secret input that is hidden by default, with an eye button to reveal what was typed. */
export function SecretInput({ className = inputClass, ...props }: Omit<InputHTMLAttributes<HTMLInputElement>, "type">) {
  const [shown, setShown] = useState(false);
  return (
    <div className="relative min-w-0 w-full flex-1">
      <input {...props} type={shown ? "text" : "password"} className={cx(className, "pr-10")} spellCheck={false} autoCapitalize="off" />
      <button
        type="button"
        onClick={() => setShown((v) => !v)}
        aria-label={shown ? "Hide value" : "Show value"}
        aria-pressed={shown}
        title={shown ? "Hide" : "Show"}
        className="absolute inset-y-0 right-0 flex w-10 items-center justify-center rounded-r-lg text-neutral-500 hover:text-neutral-800 focus-visible:outline-2 focus-visible:outline-primary"
      >
        {shown ? <EyeOff className="size-4" aria-hidden /> : <Eye className="size-4" aria-hidden />}
      </button>
    </div>
  );
}

export function CopyButton({ text, label = "Copy" }: { text: string; label?: string }) {
  const [done, setDone] = useState(false);
  return (
    <Button
      size="sm"
      onClick={async () => {
        if (await copyText(text)) {
          setDone(true);
          setTimeout(() => setDone(false), 1500);
        }
      }}
      icon={done ? <Check className="size-3.5" /> : undefined}
    >
      {done ? "Copied" : label}
    </Button>
  );
}

export function CodeBlock({ code }: { code: string }) {
  return (
    <div className="relative">
      <pre className="code-surface rounded-lg p-4 pr-20 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap">{code}</pre>
      <div className="absolute top-2 right-2">
        <CopyButton text={code} />
      </div>
    </div>
  );
}

/** Timestamps (ms) of the samples behind the charts below it, so every LineChart can label its X axis. Series shorter than the list are aligned to its end. */
export const ChartTimes = createContext<number[] | null>(null);

const hhmm = (d: Date) => d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
function timeLabel(t: number, spanMs: number): string {
  const d = new Date(t);
  if (spanMs <= 36 * 3600e3) return hhmm(d);
  const day = d.toLocaleDateString(undefined, { day: "numeric", month: "short" });
  return spanMs <= 4 * 86400e3 ? `${day} ${hhmm(d)}` : day;
}

/** Small dependency-free line chart for metric history, with Y-axis values scaled to `max` and time labels along the X axis. */
export function LineChart({
  series,
  height = 120,
  max = 100,
  unit = "%",
  format,
  fill = true,
  times,
}: {
  series: { label: string; color: string; values: number[]; /** Shown in the legend instead of the formatted last value (for scaled series). */ shown?: string }[];
  height?: number;
  max?: number;
  unit?: string;
  /** Formats the latest value in the legend and the Y-axis labels; the default is the number plus the unit. */
  format?: (v: number) => string;
  /** Shade the area under each line; switch off when several lines overlap. */
  fill?: boolean;
  /** Sample times in ms; defaults to the surrounding ChartTimes. */
  times?: number[];
}) {
  const ctx = useContext(ChartTimes);
  const allTimes = times ?? ctx;
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(600);
  useEffect(() => {
    const el = box.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => setWidth(el.clientWidth));
    ro.observe(el);
    setWidth(el.clientWidth);
    return () => ro.disconnect();
  }, []);
  const w = 600;
  const n = Math.max(2, ...series.map((s) => s.values.length));
  const x = (i: number) => (i / (n - 1)) * w;
  const y = (v: number) => height - (Math.min(v, max) / max) * (height - 4) - 2;
  const small = height < 100;
  // Gridlines sit on the labelled values: the top is the scale maximum.
  const fracs = small ? [1, 0] : [1, 0.75, 0.5, 0.25, 0];
  const tick = (v: number) => (format ? format(v) : `${+v.toFixed(unit === "%" ? 0 : 1)}${unit}`);
  const shownTimes = allTimes && allTimes.length >= n ? allTimes.slice(allTimes.length - n) : null;
  const xCount = width < 360 ? 2 : width < 520 ? 3 : 5;
  const xLabels = shownTimes
    ? Array.from({ length: xCount }, (_, i) => shownTimes[Math.round((i / (xCount - 1)) * (shownTimes.length - 1))]).map((t) => timeLabel(t, shownTimes[shownTimes.length - 1] - shownTimes[0]))
    : null;
  return (
    <div>
      <div className="flex gap-1.5">
        <div className={cx("relative shrink-0 text-right text-[10px] leading-none text-neutral-500 tabular-nums", small ? "h-16" : "h-28")} style={{ minWidth: "3.25rem" }} aria-hidden>
          {fracs.map((f) => (
            <span key={f} className="absolute right-0 -translate-y-1/2 whitespace-nowrap" style={{ top: `${(y(f * max) / height) * 100}%` }}>
              {tick(f * max)}
            </span>
          ))}
        </div>
        <div className="min-w-0 flex-1" ref={box}>
          <svg viewBox={`0 0 ${w} ${height}`} preserveAspectRatio="none" className={cx("w-full overflow-visible", small ? "h-16" : "h-28")} role="img">
            {fracs.filter((f) => f > 0).map((f) => (
              <line key={f} x1={0} x2={w} y1={y(f * max)} y2={y(f * max)} stroke="#e5e5e5" strokeDasharray="4 4" vectorEffect="non-scaling-stroke" />
            ))}
            <line x1={0} x2={w} y1={y(0)} y2={y(0)} stroke="#d4d4d4" vectorEffect="non-scaling-stroke" />
            {series.map((s) => {
              if (s.values.length < 2) return null;
              const offset = n - s.values.length;
              const pts = s.values.map((v, i) => `${x(i + offset)},${y(v)}`).join(" ");
              return (
                <g key={s.label}>
                  {fill && <polygon points={`${x(offset)},${y(0)} ${pts} ${x(n - 1)},${y(0)}`} fill={s.color} opacity={0.08} />}
                  <polyline points={pts} fill="none" stroke={s.color} strokeWidth={2} vectorEffect="non-scaling-stroke" strokeLinejoin="round" />
                </g>
              );
            })}
          </svg>
          {xLabels && (
            <div className="mt-1 flex justify-between text-[10px] leading-none text-neutral-500 tabular-nums" aria-hidden>
              {xLabels.map((l, i) => (
                <span key={i}>{l}</span>
              ))}
            </div>
          )}
        </div>
      </div>
      <div className="mt-2 flex flex-wrap gap-4 text-xs text-neutral-600">
        {series.map((s) => (
          <span key={s.label} className="inline-flex items-center gap-1.5">
            <span className="size-2 rounded-full" style={{ background: s.color }} />
            {s.label}
            <span className="font-medium text-neutral-900 tabular-nums">
              {s.shown ?? (s.values.length ? (format ? format(s.values[s.values.length - 1]) : `${s.values[s.values.length - 1].toFixed(unit === "%" ? 0 : 2)}${unit}`) : "—")}
            </span>
          </span>
        ))}
      </div>
    </div>
  );
}

/** Rows become stacked cards below the `sm` breakpoint: each cell shows its column heading as a label (see `.stack-table` in index.css). */
export function Table({ head, children, compact }: { head: ReactNode[]; children: ReactNode; compact?: boolean }) {
  const ref = useRef<HTMLTableElement>(null);
  useEffect(() => {
    ref.current?.querySelectorAll("tbody tr").forEach((tr) => {
      Array.from(tr.children).forEach((td, i) => {
        const h = head[i];
        (td as HTMLElement).dataset.label = typeof h === "string" ? h : "";
      });
    });
  });
  return (
    <div className="overflow-x-auto">
      <table ref={ref} className={cx("stack-table w-full text-left text-sm", compact && "[&_td]:!py-1.5")}>
        <thead>
          <tr className="border-b border-neutral-200 text-xs text-neutral-500">
            {head.map((h, i) => (
              <th key={i} className="px-3 py-2.5 sm:px-5 font-medium whitespace-nowrap">
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="divide-y divide-neutral-100">{children}</tbody>
      </table>
    </div>
  );
}

export function Td({ children, className }: { children?: ReactNode; className?: string }) {
  return <td className={cx("px-3 py-3 align-middle sm:px-5", className)}>{children}</td>;
}

/** Cloudflare-style on/off switch. */
export function Toggle({ checked, onChange, label }: { checked: boolean; onChange: (v: boolean) => void; label: string }) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      onClick={() => onChange(!checked)}
      className={cx("relative h-6 w-11 shrink-0 rounded-full transition-colors before:absolute before:-inset-x-1 before:-inset-y-2.5 before:content-[''] sm:before:hidden", checked ? "bg-primary" : "bg-neutral-300")}
    >
      <span className={cx("absolute top-0.5 size-5 rounded-full bg-white shadow transition-all", checked ? "left-[22px]" : "left-0.5")} />
    </button>
  );
}

/** Glob list: type a path and press Enter or comma; click a chip to remove it. */
export function ChipInput({ value, onChange, placeholder }: { value: string[]; onChange: (v: string[]) => void; placeholder?: string }) {
  const [text, setText] = useState("");
  const add = () => {
    const t = text.trim();
    if (t && !value.includes(t)) onChange([...value, t]);
    setText("");
  };
  return (
    <div className={cx(inputClass, "flex flex-wrap items-center gap-1.5 !py-1.5")}>
      {value.map((v) => (
        <button
          type="button"
          key={v}
          title="Remove"
          onClick={() => onChange(value.filter((x) => x !== v))}
          className="flex items-center gap-1.5 rounded bg-neutral-100 px-2 py-0.5 font-mono text-xs hover:bg-neutral-200"
        >
          {v}
          <span aria-hidden>×</span>
        </button>
      ))}
      <input
        className="min-w-24 flex-1 bg-transparent py-0.5 text-sm outline-none"
        placeholder={value.length ? "" : placeholder}
        value={text}
        onChange={(e) => setText(e.target.value)}
        onBlur={add}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === ",") {
            e.preventDefault();
            add();
          } else if (e.key === "Backspace" && !text && value.length) {
            onChange(value.slice(0, -1));
          }
        }}
      />
    </div>
  );
}

/**
 * Overflow menu whose panel is rendered in a portal with fixed positioning, so
 * it is never clipped by a scrolling table or panel. It flips above the
 * trigger near the bottom edge, and closes on outside click, Escape, scroll,
 * resize, or choosing an item.
 */
export function PopMenu({ trigger, triggerClassName, title, width = 176, align = "right", panelClassName, children }: {
  trigger: ReactNode;
  triggerClassName?: string;
  title?: string;
  width?: number;
  align?: "left" | "right";
  panelClassName?: string;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const [pos, setPos] = useState<{ left: number; top?: number; bottom?: number; maxH: number } | null>(null);
  const btn = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);

  const place = () => {
    const r = btn.current?.getBoundingClientRect();
    if (!r) return;
    const vw = window.innerWidth, vh = window.innerHeight, gap = 4, pad = 8;
    const w = Math.min(width, vw - pad * 2);
    const left = Math.max(pad, Math.min(align === "right" ? r.right - w : r.left, vw - w - pad));
    const h = panel.current?.offsetHeight ?? 0;
    const below = vh - r.bottom - gap - pad;
    const above = r.top - gap - pad;
    if (h > below && above > below) setPos({ left, bottom: vh - r.top + gap, maxH: above });
    else setPos({ left, top: r.bottom + gap, maxH: below });
  };

  useEffect(() => {
    if (!open) return;
    place();
    const close = (e: Event) => { if (e.target instanceof Node && panel.current?.contains(e.target)) return; setOpen(false); };
    const down = (e: MouseEvent) => { const t = e.target as Node; if (!panel.current?.contains(t) && !btn.current?.contains(t)) setOpen(false); };
    const key = (e: globalThis.KeyboardEvent) => { if (e.key === "Escape") { setOpen(false); btn.current?.focus(); } };
    document.addEventListener("mousedown", down);
    document.addEventListener("keydown", key);
    window.addEventListener("scroll", close, true);
    window.addEventListener("resize", close);
    return () => {
      document.removeEventListener("mousedown", down);
      document.removeEventListener("keydown", key);
      window.removeEventListener("scroll", close, true);
      window.removeEventListener("resize", close);
    };
  }, [open]);

  // Re-measure once the panel has rendered so the flip uses its real height.
  useEffect(() => { if (open) place(); }, [open, children]);

  return (
    <>
      <button ref={btn} type="button" title={title} aria-label={title} aria-haspopup="menu" aria-expanded={open} className={triggerClassName} onClick={() => setOpen((o) => !o)}>
        {trigger}
      </button>
      {open && createPortal(
        <div
          ref={panel}
          role="menu"
          style={{ position: "fixed", left: pos?.left ?? 0, top: pos?.top, bottom: pos?.bottom, width, maxWidth: "calc(100vw - 16px)", maxHeight: pos?.maxH, visibility: pos ? "visible" : "hidden" }}
          className={cx("z-[100] overflow-y-auto rounded-lg border border-neutral-200 bg-white p-1 text-sm shadow-lg", panelClassName)}
          onClick={() => setOpen(false)}
        >
          {children}
        </div>,
        document.body,
      )}
    </>
  );
}
