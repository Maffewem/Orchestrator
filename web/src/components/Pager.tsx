import { useEffect, useState } from "react";
import { ChevronLeft, ChevronRight } from "lucide-react";

const SIZES = [10, 25, 50, 100];

function stored(key: string, fallback: number): number {
  try {
    const n = Number(localStorage.getItem(`pager:${key}`));
    return SIZES.includes(n) ? n : fallback;
  } catch {
    return fallback;
  }
}

export type Paged<T> = {
  items: T[];
  total: number;
  page: number;
  pages: number;
  size: number;
  setPage: (p: number) => void;
  setSize: (n: number) => void;
};

/** Splits a list into pages. The page size is remembered per `key`; the page resets when the list shrinks past it. */
export function usePaged<T>(list: T[], key: string, defaultSize = 25): Paged<T> {
  const [size, setSizeState] = useState(() => stored(key, defaultSize));
  const [page, setPage] = useState(0);
  const pages = Math.max(1, Math.ceil(list.length / size));
  useEffect(() => {
    if (page > pages - 1) setPage(pages - 1);
  }, [page, pages]);
  const setSize = (n: number) => {
    setSizeState(n);
    setPage(0);
    try {
      localStorage.setItem(`pager:${key}`, String(n));
    } catch {
      /* storage unavailable: the choice just isn't remembered */
    }
  };
  const p = Math.min(page, pages - 1);
  return { items: list.slice(p * size, (p + 1) * size), total: list.length, page: p, pages, size, setPage, setSize };
}

/** Previous/next controls and a page-size picker. Renders nothing while everything fits on one smallest page. */
export function Pager<T>({ paged, noun = "items" }: { paged: Paged<T>; noun?: string }) {
  const { total, page, pages, size, setPage, setSize } = paged;
  if (total <= SIZES[0]) return null;
  const from = page * size + 1;
  const to = Math.min(total, (page + 1) * size);
  const btn = "inline-flex size-11 items-center justify-center rounded-md border border-neutral-200 bg-white text-neutral-700 hover:bg-neutral-50 disabled:opacity-40 disabled:hover:bg-white sm:size-9 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/60";
  return (
    <nav aria-label={`${noun} pages`} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-t border-neutral-100 px-4 py-3 text-sm text-neutral-600 sm:px-5">
      <span>
        {from}–{to} of {total}
      </span>
      <div className="flex items-center gap-2">
        <label className="flex items-center gap-1.5">
          <span className="hidden sm:inline">Per page</span>
          <select aria-label="Per page" className="h-11 rounded-md border border-neutral-200 bg-white px-2 sm:h-9" value={size} onChange={(e) => setSize(Number(e.target.value))}>
            {SIZES.map((n) => (
              <option key={n} value={n}>
                {n}
              </option>
            ))}
          </select>
        </label>
        <button type="button" className={btn} disabled={page === 0} onClick={() => setPage(page - 1)} aria-label="Previous page">
          <ChevronLeft className="size-4" />
        </button>
        <span className="min-w-14 text-center tabular-nums">
          {page + 1} / {pages}
        </span>
        <button type="button" className={btn} disabled={page >= pages - 1} onClick={() => setPage(page + 1)} aria-label="Next page">
          <ChevronRight className="size-4" />
        </button>
      </div>
    </nav>
  );
}
