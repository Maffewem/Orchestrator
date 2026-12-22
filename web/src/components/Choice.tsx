import type { ReactNode } from "react";
import { Check } from "lucide-react";
import { cx } from "../lib";

/** A large tappable option with an explanation, for picking one of a few. */
export function Choice({ on, onPick, icon, title, sub, tag, children }: { on: boolean; onPick: () => void; icon?: ReactNode; title: ReactNode; sub?: ReactNode; tag?: ReactNode; children?: ReactNode }) {
  return (
    <button type="button" role="radio" aria-checked={on} onClick={onPick} className={cx("flex w-full items-start gap-3 rounded-xl border p-3.5 text-left transition-colors", on ? "border-primary bg-blue-50/50 ring-1 ring-primary" : "border-neutral-200 bg-white hover:bg-neutral-50")}>
      {icon && <span className="mt-0.5 shrink-0 text-neutral-600">{icon}</span>}
      <span className="min-w-0 flex-1">
        <span className="flex flex-wrap items-center gap-2 text-sm font-medium">{title}{tag}</span>
        {sub && <span className="mt-0.5 block text-xs text-neutral-500">{sub}</span>}
        {children}
      </span>
      {on && <Check className="mt-0.5 size-4 shrink-0 text-primary" />}
    </button>
  );
}

/** "Step 2 of 6" with a bar, and a way back to steps already done. */
export function StepBar({ names, at, onGo }: { names: string[]; at: number; onGo?: (i: number) => void }) {
  return (
    <div>
      <p className="mb-2 text-xs font-medium text-neutral-500" aria-live="polite">Step {at + 1} of {names.length}: {names[at]}</p>
      <ol className="flex gap-1.5">
        {names.map((n, i) => (
          <li key={n} className="flex-1">
            <button type="button" disabled={!onGo || i >= at} onClick={() => onGo?.(i)} aria-label={i < at ? `Back to ${n}` : n} aria-current={i === at ? "step" : undefined} title={n} className="block w-full py-1.5 disabled:cursor-default">
              <span className={cx("block h-1.5 rounded-full", i <= at ? "bg-primary" : "bg-neutral-200")} />
            </button>
          </li>
        ))}
      </ol>
    </div>
  );
}
