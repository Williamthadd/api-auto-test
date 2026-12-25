import { useMemo, useState } from 'react';
import type { TreeIndex } from '../../lib/tree';
import { Button, Checkbox, Input, Modal } from '../../components/ui';
import { methodClass } from '../requests/methods';
import { canBeStep, listRequests } from './requests';

/** Chooses requests for new boxes, or (with `single`) the request of an existing box. */
export function RequestPicker({
  index,
  single = false,
  onPick,
  onClose,
}: {
  index: TreeIndex;
  single?: boolean;
  onPick: (requestIds: number[], chain: boolean) => void;
  onClose: () => void;
}) {
  const [search, setSearch] = useState('');
  const [picked, setPicked] = useState<readonly number[]>([]);
  const [chain, setChain] = useState(true);
  const all = useMemo(() => listRequests(index), [index]);
  const words = search.toLowerCase().split(/\s+/).filter(Boolean);
  const shown = all.filter(({ request, folder }) => {
    const text = `${request.method} ${request.name} ${folder}`.toLowerCase();
    return words.every((w) => text.includes(w));
  });

  const choose = (id: number) => {
    if (single) onPick([id], false);
    else setPicked(picked.includes(id) ? picked.filter((p) => p !== id) : [...picked, id]);
  };

  return (
    <Modal
      title={single ? 'Choose another request' : 'Add requests'}
      onClose={onClose}
      footer={
        single ? undefined : (
          <>
            {picked.length > 1 && (
              <Checkbox
                className="mr-auto"
                label="Connect them in the order I chose them"
                checked={chain}
                onChange={(e) => {
                  setChain(e.target.checked);
                }}
              />
            )}
            <Button onClick={onClose}>Cancel</Button>
            <Button
              variant="primary"
              disabled={picked.length === 0}
              onClick={() => {
                onPick([...picked], chain);
              }}
            >
              {picked.length > 1 ? `Add ${String(picked.length)} requests` : 'Add request'}
            </Button>
          </>
        )
      }
    >
      <div className="flex flex-col gap-3">
        <Input
          aria-label="Search requests"
          placeholder="Search by name, method or folder"
          value={search}
          onChange={(e) => {
            setSearch(e.target.value);
          }}
        />
        {shown.length === 0 ? (
          <p className="py-4 text-center text-sm text-zinc-500">
            {all.length === 0 ? 'This workspace has no requests yet.' : 'No request matches.'}
          </p>
        ) : (
          <ul aria-label="Requests" className="flex flex-col">
            {shown.map(({ request: r, folder }) => {
              const place = picked.indexOf(r.id);
              return (
                <li key={r.id}>
                  <button
                    type="button"
                    disabled={!canBeStep(r)}
                    aria-pressed={single ? undefined : place >= 0}
                    title={canBeStep(r) ? undefined : 'WebSocket requests cannot be steps yet'}
                    onClick={() => {
                      choose(r.id);
                    }}
                    className={`flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm focus-visible:ring-2 focus-visible:ring-indigo-500 focus-visible:outline-none disabled:cursor-not-allowed disabled:opacity-40 ${place >= 0 ? 'bg-indigo-100 dark:bg-indigo-950' : 'hover:bg-zinc-100 dark:hover:bg-zinc-800'}`}
                  >
                    {!single && (
                      <span
                        aria-hidden="true"
                        className={`flex size-5 shrink-0 items-center justify-center rounded border text-[11px] font-semibold ${place >= 0 ? 'border-indigo-600 bg-indigo-600 text-white' : 'border-zinc-300 dark:border-zinc-600'}`}
                      >
                        {place >= 0 ? place + 1 : ''}
                      </span>
                    )}
                    <span
                      className={`w-12 shrink-0 text-[11px] font-bold ${methodClass(r.method)}`}
                    >
                      {r.protocol === 'rest' ? r.method : r.protocol === 'graphql' ? 'GQL' : 'WS'}
                    </span>
                    <span className="min-w-0 flex-1 truncate">{r.name}</span>
                    <span className="max-w-40 truncate text-xs text-zinc-500">{folder}</span>
                  </button>
                </li>
              );
            })}
          </ul>
        )}
      </div>
    </Modal>
  );
}
