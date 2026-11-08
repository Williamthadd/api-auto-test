import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useRef, useState } from 'react';
import { deleteDataset, previewDataset, uploadDataset } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import { Alert, Button, ErrorAlert, Field, Input, Modal, Spinner } from '../../components/ui';
import { formatBytes, formatInt } from '../../lib/format';
import { useCanEdit, useDatasets } from '../workspace/hooks';

/** Default size limit of an upload (MAX_DATASET_BYTES on the server); the server enforces the real one. */
const SOFT_LIMIT = 5 << 20;

function cell(v: unknown): string {
  if (v === null || v === undefined) return '';
  if (typeof v === 'object') return JSON.stringify(v);
  return typeof v === 'string' ? v : JSON.stringify(v);
}

function Preview({ workspaceId, id }: { workspaceId: number; id: number }) {
  const q = useQuery({
    queryKey: qk.datasetPreview(workspaceId, id),
    queryFn: () => previewDataset(workspaceId, id, 20),
  });
  if (q.isPending) return <Spinner />;
  if (q.error) return <ErrorAlert error={q.error} />;
  return (
    <div className="flex flex-col gap-2">
      <p className="text-xs text-zinc-500">
        First {q.data.rows.length} of {formatInt(q.data.totalRows)} rows.
      </p>
      <div className="max-h-64 overflow-auto rounded-md border border-zinc-200 dark:border-zinc-800">
        <table className="w-full text-left text-[13px]" aria-label="Dataset preview">
          <thead className="sticky top-0 bg-zinc-100 text-xs dark:bg-zinc-900">
            <tr>
              {q.data.columns.map((c) => (
                <th key={c} className="px-2 py-1 font-medium">
                  {c}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {q.data.rows.map((r, i) => (
              <tr key={i} className="border-t border-zinc-200 dark:border-zinc-800">
                {q.data.columns.map((c) => (
                  <td key={c} className="px-2 py-1 font-mono">
                    {cell(r[c])}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

/** Upload, preview and delete the workspace's datasets (CSV or JSON array of objects). */
export function DatasetsDialog({
  workspaceId,
  onClose,
}: {
  workspaceId: number;
  onClose: () => void;
}) {
  const datasets = useDatasets(workspaceId);
  const canEdit = useCanEdit();
  const qc = useQueryClient();
  const fileInput = useRef<HTMLInputElement>(null);
  const [selected, setSelected] = useState<number | null>(null);
  const [name, setName] = useState('');
  const [file, setFile] = useState<File | null>(null);
  const invalidate = () => qc.invalidateQueries({ queryKey: qk.datasets(workspaceId) });

  const upload = useMutation({
    mutationFn: () => {
      if (!file) throw new Error('Choose a file first.');
      return uploadDataset(workspaceId, file, name.trim() || file.name.replace(/\.[^.]+$/, ''));
    },
    onSuccess: (d) => {
      void invalidate();
      setSelected(d.id);
      setFile(null);
      setName('');
      if (fileInput.current) fileInput.current.value = '';
    },
  });
  const remove = useMutation({
    mutationFn: (id: number) => deleteDataset(workspaceId, id),
    onSuccess: () => {
      void invalidate();
      setSelected(null);
    },
  });
  const current = datasets.data?.find((d) => d.id === selected);

  return (
    <Modal title="Datasets" onClose={onClose} wide>
      <div className="flex flex-col gap-5">
        <p className="text-sm text-zinc-600 dark:text-zinc-400">
          A dataset is a CSV file (first row = column names) or a JSON array of objects. Attach one
          to a run and read a row as <code>{'{{$data.column}}'}</code> in templates or{' '}
          <code>ctx.data</code> in scripts. Datasets are stored encrypted.
        </p>

        {canEdit && (
          <form
            className="flex flex-wrap items-end gap-3 rounded-lg border border-zinc-200 p-3 dark:border-zinc-800"
            onSubmit={(e) => {
              e.preventDefault();
              if (file) upload.mutate();
            }}
          >
            <Field label="File (.csv or .json)">
              {(id) => (
                <input
                  id={id}
                  ref={fileInput}
                  type="file"
                  accept=".csv,.json,text/csv,application/json"
                  className="text-sm"
                  onChange={(e) => {
                    setFile(e.target.files?.[0] ?? null);
                  }}
                />
              )}
            </Field>
            <Field label="Name" className="min-w-48 flex-1">
              {(id) => (
                <Input
                  id={id}
                  value={name}
                  placeholder={
                    file ? file.name.replace(/\.[^.]+$/, '') : 'defaults to the file name'
                  }
                  onChange={(e) => {
                    setName(e.target.value);
                  }}
                />
              )}
            </Field>
            <Button type="submit" variant="primary" disabled={!file || upload.isPending}>
              {upload.isPending ? 'Uploading…' : 'Upload'}
            </Button>
            {file && file.size > SOFT_LIMIT && (
              <Alert tone="warn" className="w-full">
                {file.name} is {formatBytes(file.size)}; uploads are limited (5 MiB by default).
              </Alert>
            )}
          </form>
        )}
        {upload.error && <ErrorAlert error={upload.error} />}
        {remove.error && <ErrorAlert error={remove.error} />}

        {datasets.isPending && <Spinner />}
        {datasets.error && <ErrorAlert error={datasets.error} />}
        {datasets.data?.length === 0 && <p className="text-sm text-zinc-500">No datasets yet.</p>}
        {datasets.data && datasets.data.length > 0 && (
          <table className="w-full text-sm" aria-label="Datasets">
            <thead className="text-left text-xs text-zinc-500">
              <tr>
                <th className="py-1 font-normal">Name</th>
                <th className="py-1 font-normal">Format</th>
                <th className="py-1 text-right font-normal">Rows</th>
                <th className="py-1 font-normal">Columns</th>
                <th className="py-1 text-right font-normal">Size</th>
                <th className="py-1" />
              </tr>
            </thead>
            <tbody>
              {datasets.data.map((d) => (
                <tr
                  key={d.id}
                  className={`border-t border-zinc-200 dark:border-zinc-800 ${selected === d.id ? 'bg-zinc-100 dark:bg-zinc-800/60' : ''}`}
                >
                  <td className="py-1.5 font-medium">{d.name}</td>
                  <td className="py-1.5 uppercase">{d.format}</td>
                  <td className="py-1.5 text-right tabular-nums">{formatInt(d.rowCount)}</td>
                  <td className="py-1.5 font-mono text-[12px]">{d.columns.join(', ')}</td>
                  <td className="py-1.5 text-right tabular-nums">{formatBytes(d.sizeBytes)}</td>
                  <td className="py-1.5 text-right whitespace-nowrap">
                    <Button
                      size="sm"
                      variant="ghost"
                      aria-label={`Preview ${d.name}`}
                      onClick={() => {
                        setSelected(selected === d.id ? null : d.id);
                      }}
                    >
                      {selected === d.id ? 'Hide' : 'Preview'}
                    </Button>
                    {canEdit && (
                      <Button
                        size="sm"
                        variant="ghost"
                        aria-label={`Delete ${d.name}`}
                        disabled={remove.isPending}
                        onClick={() => {
                          if (window.confirm(`Delete dataset “${d.name}”?`)) remove.mutate(d.id);
                        }}
                      >
                        Delete
                      </Button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        {current && <Preview key={current.id} workspaceId={workspaceId} id={current.id} />}
      </div>
    </Modal>
  );
}
