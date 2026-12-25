import { useMutation, useQuery } from '@tanstack/react-query';
import { fetchRequest, fetchRunStep, sendRequest } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { DebugResponse, FlowFrom, FlowNode, RequestSummary } from '../../api/types';
import { Alert, Badge, Button, ErrorAlert, Modal, Spinner } from '../../components/ui';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { statusTone } from '../requests/methods';
import { useSelectedEnvironment } from '../workspace/hooks';
import { JsonTree } from './JsonTree';
import { cookieNames, jsonBody, mayChangeData } from './requests';

/** Shows a real response of a step, so that the value to pass on can be clicked instead of typed. */
export function ValuePicker({
  workspaceId: ws,
  node,
  request,
  from,
  runId,
  onPick,
  onClose,
}: {
  workspaceId: number;
  node: FlowNode;
  request: RequestSummary;
  from: Exclude<FlowFrom, 'status'>;
  /** The run being shown, or the last one: its response is used when it has this step. */
  runId: string | null;
  onPick: (path: string) => void;
  onClose: () => void;
}) {
  const { environmentId, environment } = useSelectedEnvironment(ws);
  const lastSend = useWorkspaceUI((s) => s.lastSend[node.requestId]);
  const setLastSend = useWorkspaceUI((s) => s.setLastSend);
  const step = useQuery({
    queryKey: qk.runStep(ws, runId ?? '', node.id),
    queryFn: () => fetchRunStep(ws, runId ?? '', node.id),
    enabled: runId !== null,
    // The box may have been added after that run: then there is simply no sample from it.
    retry: false,
  });
  const spec = useQuery({
    queryKey: qk.request(ws, node.requestId),
    queryFn: () => fetchRequest(ws, node.requestId),
  }).data;
  const send = useMutation({
    mutationFn: () => sendRequest(ws, node.requestId, { environmentId }),
    onSuccess: (r) => {
      setLastSend(node.requestId, r);
    },
  });

  const answered = (r: DebugResponse | null | undefined) => (r && r.status > 0 ? r : null);
  const sent = answered(send.data?.response);
  // A step with another name was made by the request this box used before.
  const fromRun = step.data?.name === request.name ? answered(step.data.response) : null;
  const earlier = answered(lastSend?.response);
  const sample = sent ?? fromRun ?? earlier;
  const origin = sent
    ? 'the response just received'
    : fromRun
      ? 'the last run'
      : 'your last Send of this request';

  const sendNow = () => {
    const where = environment ? ` with the environment “${environment.name}”` : '';
    if (
      mayChangeData(request, spec) &&
      !window.confirm(
        `Send ${request.method} “${request.name}”${where} now? It may change data on the server.`,
      )
    )
      return;
    send.mutate();
  };

  return (
    <Modal wide title={`Choose a value from “${request.name}”`} onClose={onClose}>
      <div className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center gap-3 text-sm">
          {sample ? (
            <p className="flex items-center gap-2">
              <Badge tone={statusTone(sample.status)}>{sample.status}</Badge>
              From {origin}. Click the value to pass on.
            </p>
          ) : (
            <p className="text-zinc-600 dark:text-zinc-400">
              {step.isLoading
                ? 'Looking for the last response…'
                : 'No response of this request yet. Send it once to see its values, or run the test up to this step.'}
            </p>
          )}
          <Button
            size="sm"
            className="ml-auto"
            disabled={send.isPending || step.isLoading}
            onClick={sendNow}
          >
            {send.isPending ? 'Sending…' : sample ? 'Send again' : 'Send now'}
          </Button>
        </div>
        {send.isPending && <Spinner label="Sending" />}
        {send.error && <ErrorAlert error={send.error} />}
        {send.data && !sent && (
          <Alert>
            {[send.data.error, send.data.response?.error].find(Boolean) ??
              'The request was sent but got no response.'}
          </Alert>
        )}
        {sample && <Values from={from} sample={sample} onPick={onPick} />}
      </div>
    </Modal>
  );
}

function Values({
  from,
  sample,
  onPick,
}: {
  from: Exclude<FlowFrom, 'status'>;
  sample: DebugResponse;
  onPick: (path: string) => void;
}) {
  if (from === 'body') {
    const body = jsonBody(sample);
    if (body) return <JsonTree value={body.value} onPick={onPick} />;
    return (
      <Alert tone="warn">
        {sample.bodyTruncated
          ? 'This response is too long to show completely. Close this window and type the path, for example $.data[0].id.'
          : 'This response is not JSON, so no value can be taken from its body. Use a response header or the status code instead.'}
      </Alert>
    );
  }
  const rows =
    from === 'cookie'
      ? cookieNames(sample).map((name) => ({ name, value: '' }))
      : Object.entries(sample.headers)
          .map(([name, values]) => ({ name, value: values.join(', ') }))
          .sort((a, b) => a.name.localeCompare(b.name));
  if (rows.length === 0)
    return (
      <p className="text-sm text-zinc-500">
        {from === 'cookie' ? 'This response sets no cookies.' : 'This response has no headers.'}
      </p>
    );
  return (
    <ul
      aria-label={from === 'cookie' ? 'Response cookies' : 'Response headers'}
      className="flex flex-col"
    >
      {rows.map((r) => (
        <li key={r.name}>
          <button
            type="button"
            onClick={() => {
              onPick(r.name);
            }}
            className="flex w-full gap-3 rounded px-2 py-1 text-left font-mono text-[13px] hover:bg-indigo-100 focus-visible:ring-2 focus-visible:ring-indigo-500 focus-visible:outline-none dark:hover:bg-indigo-950"
          >
            <span className="shrink-0 text-sky-700 dark:text-sky-400">{r.name}</span>
            <span className="truncate text-zinc-500">{r.value}</span>
          </button>
        </li>
      ))}
    </ul>
  );
}
