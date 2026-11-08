import { useState } from 'react';
import type { DatasetStrategy } from '../../api/types';
import { Button, Field, Select } from '../../components/ui';
import { DatasetsDialog } from '../datasets/DatasetsDialog';
import { useDatasets } from '../workspace/hooks';
import { STRATEGIES, type DatasetChoice } from './datasetChoice';

/**
 * Picks a dataset and a row strategy. Rows are available in templates as
 * {{$data.column}} and to scripts as ctx.data.
 */
export function DatasetPicker({
  workspaceId,
  value,
  onChange,
}: {
  workspaceId: number;
  value: DatasetChoice | null;
  onChange: (v: DatasetChoice | null) => void;
}) {
  const datasets = useDatasets(workspaceId);
  const [managing, setManaging] = useState(false);
  const selected = datasets.data?.find((d) => d.id === value?.datasetId);
  const strategy = STRATEGIES.find((s) => s.id === value?.strategy);

  return (
    <div className="flex flex-col gap-3">
      <div className="grid gap-3 sm:grid-cols-3">
        <Field label="Dataset">
          {(id) => (
            <Select
              id={id}
              value={value?.datasetId ?? ''}
              onChange={(e) => {
                onChange(
                  e.target.value
                    ? {
                        datasetId: Number(e.target.value),
                        strategy: value?.strategy ?? 'sequential',
                        onExhausted: value?.onExhausted ?? 'stop',
                      }
                    : null,
                );
              }}
            >
              <option value="">None</option>
              {datasets.data?.map((d) => (
                <option key={d.id} value={d.id}>
                  {d.name} ({d.rowCount} rows)
                </option>
              ))}
            </Select>
          )}
        </Field>
        {value && (
          <Field label="Row strategy" hint={strategy?.hint}>
            {(id) => (
              <Select
                id={id}
                value={value.strategy}
                onChange={(e) => {
                  onChange({ ...value, strategy: e.target.value as DatasetStrategy });
                }}
              >
                {STRATEGIES.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.label}
                  </option>
                ))}
              </Select>
            )}
          </Field>
        )}
        {value?.strategy === 'unique-once' && (
          <Field label="When rows run out" hint="Stop sends nothing more; wrap starts over.">
            {(id) => (
              <Select
                id={id}
                value={value.onExhausted}
                onChange={(e) => {
                  onChange({ ...value, onExhausted: e.target.value === 'wrap' ? 'wrap' : 'stop' });
                }}
              >
                <option value="stop">Stop</option>
                <option value="wrap">Wrap around</option>
              </Select>
            )}
          </Field>
        )}
      </div>
      {selected && (
        <p className="text-xs text-zinc-500">
          Columns: {selected.columns.map((c) => `{{$data.${c}}}`).join(', ')}. Values in
          credential-like columns (password, token, secret, …) are masked in output.
        </p>
      )}
      <div>
        <Button
          size="sm"
          onClick={() => {
            setManaging(true);
          }}
        >
          Manage datasets
        </Button>
      </div>
      {managing && (
        <DatasetsDialog
          workspaceId={workspaceId}
          onClose={() => {
            setManaging(false);
          }}
        />
      )}
    </div>
  );
}
