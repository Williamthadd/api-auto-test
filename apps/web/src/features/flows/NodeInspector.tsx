import { useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { Link } from 'react-router';
import { fetchRequest } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { FlowEdge, FlowNode, FlowOnFailure } from '../../api/types';
import { Alert, Button, Checkbox, Field, Input, Select } from '../../components/ui';
import { clamp } from '../../lib/layout';
import { composeUrl } from '../../lib/url';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { methodClass } from '../requests/methods';
import { isDirty, specOf } from '../requests/requestSpec';
import type { StepRef } from './EdgeInspector';
import { MAX_DELAY_MS, MAX_RETRIES, edgeLabel } from './flowGraph';

/** Settings of one box: how its request runs, and which steps come before it. */
export function NodeInspector({
  workspaceId: ws,
  step,
  incoming,
  candidates,
  readOnly,
  onChange,
  onConnectFrom,
  onSelectEdge,
  onChangeRequest,
  onRemove,
}: {
  workspaceId: number;
  step: StepRef;
  /** Lines into this box with the title of the step they start at. */
  incoming: readonly { edge: FlowEdge; from: string }[];
  /** Steps that a new line into this box can start at. */
  candidates: readonly { id: string; title: string }[];
  readOnly: boolean;
  onChange: (patch: Partial<FlowNode>) => void;
  onConnectFrom: (sourceId: string) => void;
  onSelectEdge: (edgeId: string) => void;
  onChangeRequest: () => void;
  onRemove: () => void;
}) {
  const { node, request } = step;
  const stored = useQuery({
    queryKey: qk.request(ws, node.requestId),
    queryFn: () => fetchRequest(ws, node.requestId),
    enabled: request !== undefined,
  }).data;
  const draft = useWorkspaceUI((s) => s.drafts[node.requestId]);
  const unsaved = stored !== undefined && isDirty(draft, specOf(stored));

  return (
    <section aria-label="Step settings" className="flex flex-col gap-4 p-4 text-sm">
      <header className="flex flex-col gap-1">
        <h3 className="font-semibold break-words">{step.title}</h3>
        {request ? (
          <>
            {stored && (
              <p className="font-mono text-xs break-all text-zinc-600 dark:text-zinc-400">
                <span className={`font-bold ${methodClass(request.method)}`}>{request.method}</span>{' '}
                {composeUrl(stored.url, stored.queryParams)}
              </p>
            )}
            <p className="flex flex-wrap gap-x-3">
              <Link
                to={`/w/${String(ws)}/r/${String(node.requestId)}`}
                className="underline underline-offset-2"
              >
                Open request
              </Link>
              {!readOnly && (
                <button
                  type="button"
                  className="underline underline-offset-2"
                  onClick={onChangeRequest}
                >
                  Use another request
                </button>
              )}
            </p>
          </>
        ) : (
          <Alert tone="warn">
            <p>This request was deleted, so the test cannot run.</p>
            {!readOnly && (
              <Button size="sm" className="mt-2" onClick={onChangeRequest}>
                Use another request
              </Button>
            )}
          </Alert>
        )}
      </header>
      {unsaved && (
        <Alert tone="warn">
          This request has unsaved changes. A run uses the saved version, so save them first.
        </Alert>
      )}

      <Checkbox
        label="Include this step in runs"
        checked={!node.disabled}
        disabled={readOnly}
        onChange={(e) => {
          onChange({ disabled: !e.target.checked });
        }}
      />

      <fieldset className="flex flex-col gap-2" disabled={readOnly}>
        <legend className="mb-1 text-xs font-medium text-zinc-600 dark:text-zinc-400">
          Runs after
        </legend>
        {incoming.length === 0 && (
          <p className="text-zinc-500">
            No line leads here, so it runs by its place on the canvas.
          </p>
        )}
        <ul className="flex flex-col gap-1">
          {incoming.map(({ edge, from }) => (
            <li key={edge.id} className="flex items-center justify-between gap-2">
              <span className="min-w-0 truncate">{from}</span>
              <button
                type="button"
                aria-label={`Values from ${from}`}
                className="shrink-0 text-xs underline underline-offset-2"
                onClick={() => {
                  onSelectEdge(edge.id);
                }}
              >
                {edge.mappings.length === 0 ? 'Pass a value…' : `Passes ${edgeLabel(edge) || '…'}`}
              </button>
            </li>
          ))}
        </ul>
        {!readOnly && candidates.length > 0 && (
          <Select
            aria-label="Add a line from"
            value=""
            onChange={(e) => {
              if (e.target.value !== '') onConnectFrom(e.target.value);
            }}
          >
            <option value="">Add a line from…</option>
            {candidates.map((c) => (
              <option key={c.id} value={c.id}>
                {c.title}
              </option>
            ))}
          </Select>
        )}
      </fieldset>

      <Field label="If this step fails">
        {(id) => (
          <Select
            id={id}
            disabled={readOnly}
            value={node.onFailure}
            onChange={(e) => {
              onChange({ onFailure: e.target.value as FlowOnFailure });
            }}
          >
            <option value="stop">Stop: skip the steps after it</option>
            <option value="continue">Go on with the next step</option>
          </Select>
        )}
      </Field>

      <div className="grid grid-cols-3 gap-2">
        <NumberField
          label="Wait before (ms)"
          value={node.delayMs}
          min={0}
          max={MAX_DELAY_MS}
          readOnly={readOnly}
          onChange={(delayMs) => {
            onChange({ delayMs });
          }}
        />
        <NumberField
          label="Retries"
          value={node.retries}
          min={0}
          max={MAX_RETRIES}
          readOnly={readOnly}
          onChange={(retries) => {
            onChange({ retries });
          }}
        />
        <NumberField
          label="Between (ms)"
          value={node.retryDelayMs}
          min={1}
          max={MAX_DELAY_MS}
          readOnly={readOnly || node.retries === 0}
          onChange={(retryDelayMs) => {
            onChange({ retryDelayMs });
          }}
        />
      </div>

      {!readOnly && (
        <Button variant="ghost" className="self-start" onClick={onRemove}>
          Remove step
        </Button>
      )}
    </section>
  );
}

/** A whole number within limits. What is typed applies as soon as it fits; leaving corrects it. */
function NumberField({
  label,
  value,
  min,
  max,
  readOnly,
  onChange,
}: {
  label: string;
  value: number;
  min: number;
  max: number;
  readOnly: boolean;
  onChange: (n: number) => void;
}) {
  const [typed, setTyped] = useState<string | null>(null);
  return (
    <Field label={label}>
      {(id) => (
        <Input
          id={id}
          type="number"
          min={min}
          max={max}
          disabled={readOnly}
          value={typed ?? String(value)}
          onChange={(e) => {
            setTyped(e.target.value);
            const n = Number(e.target.value);
            if (e.target.value !== '' && Number.isInteger(n) && n >= min && n <= max) onChange(n);
          }}
          onBlur={() => {
            if (typed === null) return;
            const n = Math.round(Number(typed));
            onChange(clamp(Number.isFinite(n) ? n : min, min, max));
            setTyped(null);
          }}
        />
      )}
    </Field>
  );
}
