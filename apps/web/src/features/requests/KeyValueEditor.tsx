import type { KV } from '../../api/types';
import { Button } from '../../components/ui';
import { VariableInput } from './VariableInput';
import { emptyKV } from './requestSpec';

const cell =
  'w-full rounded border border-transparent bg-transparent px-2 py-1 font-mono text-[13px] hover:border-zinc-300 focus:border-indigo-500 focus:outline-none dark:hover:border-zinc-700';

/**
 * Editable key/value table (query params, headers, cookies, form fields). A
 * trailing blank row turns into a real row as soon as you type into it.
 */
export function KeyValueEditor({
  label,
  rows,
  onChange,
  readOnly = false,
  knownVariables,
  keyPlaceholder = 'Key',
  valuePlaceholder = 'Value',
}: {
  label: string;
  rows: KV[];
  onChange: (rows: KV[]) => void;
  readOnly?: boolean;
  knownVariables: ReadonlySet<string>;
  keyPlaceholder?: string;
  valuePlaceholder?: string;
}) {
  const display = readOnly ? rows : [...rows, emptyKV()];

  const update = (i: number, patch: Partial<KV>) => {
    if (i === rows.length) {
      onChange([...rows, { ...emptyKV(), ...patch }]);
      return;
    }
    onChange(rows.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  };

  return (
    <table className="w-full table-fixed border-collapse text-sm" aria-label={label}>
      <thead>
        <tr className="text-left text-xs text-zinc-500">
          <th className="w-8 py-1 font-normal">
            <span className="sr-only">Enabled</span>
          </th>
          <th className="w-2/5 py-1 font-normal">{keyPlaceholder}</th>
          <th className="py-1 font-normal">{valuePlaceholder}</th>
          <th className="w-10 py-1 font-normal">
            <span className="sr-only">Remove</span>
          </th>
        </tr>
      </thead>
      <tbody>
        {display.map((row, i) => {
          const phantom = i === rows.length;
          const n = String(i + 1);
          return (
            <tr key={i} className="border-t border-zinc-200 align-middle dark:border-zinc-800">
              <td className="py-1">
                {!phantom && (
                  <input
                    type="checkbox"
                    aria-label={`${label} row ${n} enabled`}
                    checked={row.enabled}
                    disabled={readOnly}
                    onChange={(e) => {
                      update(i, { enabled: e.target.checked });
                    }}
                    className="size-4"
                  />
                )}
              </td>
              <td className="py-1 pr-1">
                <input
                  aria-label={`${label} row ${n} ${keyPlaceholder.toLowerCase()}`}
                  value={row.key}
                  placeholder={phantom ? `Add ${keyPlaceholder.toLowerCase()}` : ''}
                  readOnly={readOnly}
                  onChange={(e) => {
                    update(i, { key: e.target.value });
                  }}
                  className={`${cell} ${row.enabled ? '' : 'text-zinc-400 line-through'}`}
                />
              </td>
              <td className="py-1 pr-1">
                <VariableInput
                  label={`${label} row ${n} ${valuePlaceholder.toLowerCase()}`}
                  value={row.value}
                  readOnly={readOnly}
                  knownVariables={knownVariables}
                  onChange={(value) => {
                    update(i, { value });
                  }}
                  className={cell}
                />
              </td>
              <td className="py-1 text-right">
                {!phantom && !readOnly && (
                  <Button
                    variant="ghost"
                    size="sm"
                    aria-label={`Remove ${label} row ${n}`}
                    onClick={() => {
                      onChange(rows.filter((_, j) => j !== i));
                    }}
                  >
                    ✕
                  </Button>
                )}
              </td>
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}
