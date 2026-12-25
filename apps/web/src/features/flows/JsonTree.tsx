import { useState } from 'react';
import { pathOf, valuePreview, type PathKey } from './jsonPath';

const PAGE = 50;

/** A JSON document whose values can be clicked to choose their path. */
export function JsonTree({ value, onPick }: { value: unknown; onPick: (path: string) => void }) {
  return (
    <ul aria-label="Response body" className="font-mono text-[13px] leading-relaxed">
      <Entry name={null} value={value} keys={[]} onPick={onPick} />
    </ul>
  );
}

function Entry({
  name,
  value,
  keys,
  onPick,
}: {
  name: string | null;
  value: unknown;
  keys: PathKey[];
  onPick: (path: string) => void;
}) {
  const nested = typeof value === 'object' && value !== null;
  // Open far enough to reach the usual {data: [{id}]} without a click; of a list, only its first item.
  const last = keys.at(-1);
  const [open, setOpen] = useState(keys.length < 4 && !(typeof last === 'number' && last > 0));
  const [limit, setLimit] = useState(PAGE);
  const children: [PathKey, unknown][] = !nested
    ? []
    : Array.isArray(value)
      ? value.map((v, i): [PathKey, unknown] => [i, v])
      : Object.entries(value);
  const path = pathOf(keys);

  return (
    <li>
      <div className="flex min-w-0 items-center gap-1">
        {nested ? (
          <button
            type="button"
            aria-label={`${open ? 'Collapse' : 'Expand'} ${path ?? name ?? 'value'}`}
            aria-expanded={open}
            onClick={() => {
              setOpen(!open);
            }}
            className="w-4 shrink-0 text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-100"
          >
            {open ? '▾' : '▸'}
          </button>
        ) : (
          <span className="w-4 shrink-0" />
        )}
        <button
          type="button"
          disabled={path === null}
          aria-label={`Use ${path ?? name ?? 'value'}: ${valuePreview(value)}`}
          title={path === null ? 'This name cannot be used in a path' : `Use ${path}`}
          onClick={() => {
            if (path !== null) onPick(path);
          }}
          className="min-w-0 truncate rounded px-1 text-left hover:bg-indigo-100 focus-visible:ring-2 focus-visible:ring-indigo-500 focus-visible:outline-none disabled:opacity-40 dark:hover:bg-indigo-950"
        >
          {name !== null && <span className="text-sky-700 dark:text-sky-400">{name}: </span>}
          <span className={nested ? 'text-zinc-500' : ''}>{valuePreview(value)}</span>
        </button>
      </div>
      {nested && open && children.length > 0 && (
        <ul className="ml-2 border-l border-zinc-200 pl-2 dark:border-zinc-800">
          {children.slice(0, limit).map(([k, v]) => (
            <Entry key={k} name={String(k)} value={v} keys={[...keys, k]} onPick={onPick} />
          ))}
          {children.length > limit && (
            <li>
              <button
                type="button"
                className="ml-5 text-xs underline"
                onClick={() => {
                  setLimit(limit + PAGE);
                }}
              >
                Show more ({children.length - limit} left)
              </button>
            </li>
          )}
        </ul>
      )}
    </li>
  );
}
