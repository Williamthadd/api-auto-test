import { formatInt } from '../lib/format';
import { Button, Input, Select } from './ui';

const PAGE_SIZES = [20, 50, 100] as const;

/** Below a list that is loaded a page at a time. */
export function Pagination({
  page,
  pageSize,
  total,
  onPage,
  onPageSize,
}: {
  page: number;
  pageSize: number;
  total: number;
  onPage: (page: number) => void;
  onPageSize: (size: number) => void;
}) {
  const pages = Math.max(1, Math.ceil(total / pageSize));
  const from = total === 0 ? 0 : (page - 1) * pageSize + 1;
  const to = Math.min(total, page * pageSize);
  const go = (n: number) => {
    onPage(Math.min(Math.max(1, n), pages));
  };
  return (
    <nav
      aria-label="Pagination"
      className="flex flex-wrap items-center justify-between gap-3 text-sm"
    >
      <p className="text-zinc-600 dark:text-zinc-400">
        {formatInt(from)}–{formatInt(to)} of {formatInt(total)}
      </p>
      <div className="flex flex-wrap items-center gap-2">
        <label className="flex items-center gap-2 text-zinc-600 dark:text-zinc-400">
          Per page
          <Select
            className="w-20"
            value={String(pageSize)}
            onChange={(e) => {
              onPageSize(Number(e.target.value));
            }}
          >
            {PAGE_SIZES.map((n) => (
              <option key={n} value={n}>
                {n}
              </option>
            ))}
          </Select>
        </label>
        <Button
          size="sm"
          aria-label="First page"
          disabled={page <= 1}
          onClick={() => {
            go(1);
          }}
        >
          «
        </Button>
        <Button
          size="sm"
          disabled={page <= 1}
          onClick={() => {
            go(page - 1);
          }}
        >
          ‹ Previous
        </Button>
        <label className="flex items-center gap-1.5 text-zinc-600 dark:text-zinc-400">
          Page
          {/* Uncontrolled and keyed by page: typing does not refetch; Enter or leaving does. */}
          <Input
            key={page}
            type="number"
            min={1}
            max={pages}
            defaultValue={page}
            className="w-20"
            onKeyDown={(e) => {
              if (e.key === 'Enter') go(Number(e.currentTarget.value) || 1);
            }}
            onBlur={(e) => {
              const n = Number(e.currentTarget.value) || 1;
              if (n !== page) go(n);
            }}
          />
          of {formatInt(pages)}
        </label>
        <Button
          size="sm"
          disabled={page >= pages}
          onClick={() => {
            go(page + 1);
          }}
        >
          Next ›
        </Button>
        <Button
          size="sm"
          aria-label="Last page"
          disabled={page >= pages}
          onClick={() => {
            go(pages);
          }}
        >
          »
        </Button>
      </div>
    </nav>
  );
}
