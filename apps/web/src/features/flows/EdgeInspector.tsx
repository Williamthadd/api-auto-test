import { useQuery } from '@tanstack/react-query';
import { useId, useState } from 'react';
import { fetchRequest } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type {
  FlowEdge,
  FlowFrom,
  FlowGraph,
  FlowMapping,
  FlowNode,
  FlowTo,
  RequestSpec,
  RequestSummary,
} from '../../api/types';
import { Alert, Button, Input, Select } from '../../components/ui';
import { FROM_LABELS, MAX_MAPPINGS, TO_LABELS, mappingProblems } from './flowGraph';
import { destinationNames, takesBodyFields } from './requests';
import { ValuePicker } from './ValuePicker';

const newMapping: FlowMapping = { from: 'body', path: '', to: 'query', name: '' };

const PATH_PLACEHOLDER: Record<FlowFrom, string> = {
  body: '$.data[0].id',
  header: 'Location',
  cookie: 'session',
  status: '',
};
const NAME_PLACEHOLDER: Record<FlowTo, string> = {
  query: 'caseId',
  header: 'X-Case-Id',
  body: 'case.id',
  variable: 'caseId',
};

/** The last name in a path, as a suggestion for where the value goes: $.data[0].caseId → caseId. */
function lastName(path: string): string {
  return /([A-Za-z_][A-Za-z0-9_-]*)(?:\[\d+\]|'\])*$/.exec(path)?.[1] ?? '';
}

export interface StepRef {
  node: FlowNode;
  /** For example "2. Case detail". */
  title: string;
  request: RequestSummary | undefined;
}

/** Edits what a line passes from one step to the next. */
export function EdgeInspector({
  workspaceId: ws,
  graph,
  edge,
  source,
  target,
  runId,
  readOnly,
  onChange,
  onRemove,
}: {
  workspaceId: number;
  graph: FlowGraph;
  edge: FlowEdge;
  source: StepRef;
  target: StepRef;
  runId: string | null;
  readOnly: boolean;
  onChange: (mappings: FlowMapping[]) => void;
  onRemove: () => void;
}) {
  const [picking, setPicking] = useState<number | null>(null);
  const targetSpec = useQuery({
    queryKey: qk.request(ws, target.node.requestId),
    queryFn: () => fetchRequest(ws, target.node.requestId),
    enabled: target.request !== undefined,
  }).data;
  const problems = mappingProblems(graph, edge);
  const pickingFrom = picking === null ? undefined : edge.mappings[picking]?.from;

  const change = (i: number, patch: Partial<FlowMapping>) => {
    onChange(
      edge.mappings.map((m, j) => {
        if (j !== i) return m;
        const next = { ...m, ...patch };
        // Only the AI's own path has to be checked, not one the person chose.
        if (next.path !== m.path || next.from !== m.from) delete next.unverified;
        return next;
      }),
    );
  };

  return (
    <section aria-label="Line settings" className="flex flex-col gap-4 p-4 text-sm">
      <header className="flex flex-col gap-1">
        <h3 className="font-semibold">Pass values</h3>
        <p className="text-zinc-600 dark:text-zinc-400">
          From <strong>{source.title}</strong> to <strong>{target.title}</strong>
        </p>
      </header>

      {edge.mappings.length === 0 && (
        <p className="text-zinc-600 dark:text-zinc-400">
          This line only sets the order: the second request runs after the first. Add a value to use
          something from the first response in the second request.
        </p>
      )}

      <ol aria-label="Values" className="flex flex-col gap-3">
        {edge.mappings.map((m, i) => (
          <MappingRow
            key={i}
            position={i + 1}
            mapping={m}
            problem={problems[i] ?? null}
            targetSpec={targetSpec}
            readOnly={readOnly}
            canPick={source.request !== undefined}
            onPick={() => {
              setPicking(i);
            }}
            onChange={(patch) => {
              change(i, patch);
            }}
            onRemove={() => {
              onChange(edge.mappings.filter((_, j) => j !== i));
            }}
          />
        ))}
      </ol>

      {!readOnly && (
        <div className="flex flex-wrap justify-between gap-2">
          <Button
            size="sm"
            disabled={edge.mappings.length >= MAX_MAPPINGS}
            onClick={() => {
              onChange([...edge.mappings, newMapping]);
            }}
          >
            + Add value
          </Button>
          <Button size="sm" variant="ghost" onClick={onRemove}>
            Remove line
          </Button>
        </div>
      )}

      {picking !== null &&
        pickingFrom !== undefined &&
        pickingFrom !== 'status' &&
        source.request && (
          <ValuePicker
            workspaceId={ws}
            node={source.node}
            request={source.request}
            from={pickingFrom}
            runId={runId}
            onPick={(path) => {
              const m = edge.mappings[picking] ?? newMapping;
              const suggest = m.name.trim() === '' && m.to !== 'header';
              change(picking, { path, name: suggest ? lastName(path) : m.name });
              setPicking(null);
            }}
            onClose={() => {
              setPicking(null);
            }}
          />
        )}
    </section>
  );
}

function MappingRow({
  position,
  mapping: m,
  problem,
  targetSpec,
  readOnly,
  canPick,
  onPick,
  onChange,
  onRemove,
}: {
  position: number;
  mapping: FlowMapping;
  problem: string | null;
  targetSpec: RequestSpec | undefined;
  readOnly: boolean;
  canPick: boolean;
  onPick: () => void;
  onChange: (patch: Partial<FlowMapping>) => void;
  onRemove: () => void;
}) {
  const listId = useId();
  const n = `Value ${String(position)}`;
  const names = targetSpec ? destinationNames(targetSpec)[m.to] : [];
  const noBody = m.to === 'body' && targetSpec !== undefined && !takesBodyFields(targetSpec);
  return (
    <li className="flex flex-col gap-2 rounded-lg border border-zinc-200 p-3 dark:border-zinc-800">
      <div className="flex items-center gap-2">
        <span className="w-9 shrink-0 text-xs font-medium text-zinc-500">Take</span>
        <Select
          aria-label={`${n}: take from`}
          className="min-w-0 flex-1"
          disabled={readOnly}
          value={m.from}
          onChange={(e) => {
            onChange({ from: e.target.value as FlowFrom, path: '' });
          }}
        >
          {Object.entries(FROM_LABELS).map(([id, label]) => (
            <option key={id} value={id}>
              {label}
            </option>
          ))}
        </Select>
        {!readOnly && (
          <Button
            size="sm"
            variant="ghost"
            aria-label={`Remove value ${String(position)}`}
            onClick={onRemove}
          >
            ✕
          </Button>
        )}
      </div>
      {m.from !== 'status' && (
        <div className="flex items-center gap-2 pl-11">
          <Input
            aria-label={`${n}: ${m.from === 'body' ? 'path in the response' : `${m.from} name`}`}
            className="min-w-0 flex-1 font-mono text-[13px]"
            spellCheck={false}
            readOnly={readOnly}
            placeholder={PATH_PLACEHOLDER[m.from]}
            value={m.path}
            onChange={(e) => {
              onChange({ path: e.target.value });
            }}
          />
          {!readOnly && canPick && (
            <Button size="sm" variant={m.path === '' ? 'primary' : 'secondary'} onClick={onPick}>
              Choose…
            </Button>
          )}
        </div>
      )}
      <div className="flex items-center gap-2">
        <span className="w-9 shrink-0 text-xs font-medium text-zinc-500">Set</span>
        <Select
          aria-label={`${n}: set`}
          className="min-w-0 flex-1"
          disabled={readOnly}
          value={m.to}
          onChange={(e) => {
            onChange({ to: e.target.value as FlowTo });
          }}
        >
          {Object.entries(TO_LABELS).map(([id, label]) => (
            <option key={id} value={id}>
              {label}
            </option>
          ))}
        </Select>
        <span className="w-7 shrink-0" />
      </div>
      <div className="pl-11">
        <Input
          aria-label={`${n}: name to set`}
          className="w-full font-mono text-[13px]"
          list={listId}
          spellCheck={false}
          readOnly={readOnly}
          placeholder={NAME_PLACEHOLDER[m.to]}
          value={m.name}
          onChange={(e) => {
            onChange({ name: e.target.value });
          }}
        />
        <datalist id={listId}>
          {names.map((name) => (
            <option key={name} value={name} />
          ))}
        </datalist>
      </div>
      {m.to === 'variable' && m.name.trim() !== '' && (
        <p className="pl-11 text-xs text-zinc-500">
          Use it as <code>{`{{${m.name.trim()}}}`}</code> in this request or a later one, for
          example in the URL.
        </p>
      )}
      {noBody && (
        <Alert tone="warn">
          This request has no JSON or form body, so a body field cannot be set.
        </Alert>
      )}
      {m.unverified === true && (
        <Alert tone="warn" className="flex flex-col items-start gap-2">
          <p>
            Not checked yet: an AI chose this path without seeing a response. Run the test once,
            then compare it with the response or choose the value yourself.
          </p>
          {!readOnly && (
            <Button
              size="sm"
              onClick={() => {
                onChange({ unverified: false });
              }}
            >
              It is right
            </Button>
          )}
        </Alert>
      )}
      {problem !== null && (
        <p className="pl-11 text-xs text-amber-700 dark:text-amber-400">{problem}</p>
      )}
    </li>
  );
}
