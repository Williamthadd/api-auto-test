import type { GraphQLSpec, RequestSpec, WSSpec, WSStep } from '../../api/types';
import { Alert, Button, Field, Input, Select, Textarea } from '../../components/ui';

const emptyGraphQL: GraphQLSpec = { query: '', variables: '{}', operationName: '' };
const emptyWS: WSSpec = { subprotocols: [], sessionMode: 'steps', steps: [] };

/** The protocol-specific editor: GraphQL (query, variables, operation) or WebSocket (steps or hold). */
export function ProtocolEditor({
  tab,
  spec,
  onChange,
  readOnly,
}: {
  tab: 'graphql' | 'steps';
  spec: RequestSpec;
  onChange: (patch: Partial<RequestSpec>) => void;
  readOnly: boolean;
  knownVariables: ReadonlySet<string>;
}) {
  if (tab === 'graphql')
    return <GraphQLEditor spec={spec} onChange={onChange} readOnly={readOnly} />;
  return <WebSocketEditor spec={spec} onChange={onChange} readOnly={readOnly} />;
}

function GraphQLEditor({
  spec,
  onChange,
  readOnly,
}: {
  spec: RequestSpec;
  onChange: (patch: Partial<RequestSpec>) => void;
  readOnly: boolean;
}) {
  const gql = spec.graphql ?? emptyGraphQL;
  const set = (patch: Partial<GraphQLSpec>) => {
    onChange({ graphql: { ...gql, ...patch } });
  };
  return (
    <div className="flex max-w-4xl flex-col gap-4">
      <Field label="Query or mutation">
        {(id) => (
          <Textarea
            id={id}
            rows={10}
            value={gql.query}
            readOnly={readOnly}
            onChange={(e) => {
              set({ query: e.target.value });
            }}
          />
        )}
      </Field>
      <Field
        label="Variables (JSON object)"
        hint="{{templates}} are resolved before the JSON is parsed"
      >
        {(id) => (
          <Textarea
            id={id}
            rows={5}
            value={gql.variables}
            readOnly={readOnly}
            onChange={(e) => {
              set({ variables: e.target.value });
            }}
          />
        )}
      </Field>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="Operation name (optional)">
          {(id) => (
            <Input
              id={id}
              value={gql.operationName}
              readOnly={readOnly}
              onChange={(e) => {
                set({ operationName: e.target.value });
              }}
            />
          )}
        </Field>
        <Field label="Send queries as" hint="Mutations are always sent as POST">
          {(id) => (
            <Select
              id={id}
              value={spec.settings.graphqlMethod}
              disabled={readOnly}
              onChange={(e) => {
                onChange({ settings: { ...spec.settings, graphqlMethod: e.target.value } });
              }}
            >
              <option value="POST">POST (JSON body)</option>
              <option value="GET">GET (query string)</option>
            </Select>
          )}
        </Field>
      </div>
      <p className="text-xs text-zinc-500">
        Default checks: HTTP 2xx and no top-level <code>errors</code> field. Add checks on the
        Checks tab to replace them.
      </p>
    </div>
  );
}

const stepTypes: WSStep['type'][] = ['send', 'expect', 'wait', 'close'];

function newStep(type: string): WSStep {
  switch (type) {
    case 'send':
      return { type: 'send', payloadType: 'text', payload: '' };
    case 'expect':
      return { type: 'expect', match: { type: 'contains', value: '' }, timeoutMs: 5000 };
    case 'wait':
      return { type: 'wait', durationMs: 500 };
    default:
      return { type: 'close' };
  }
}

/** A JSON value when the text is valid JSON, otherwise the text itself. */
function jsonOrText(text: string): unknown {
  try {
    return JSON.parse(text) as unknown;
  } catch {
    return text;
  }
}

function StepFields({
  step,
  n,
  readOnly,
  setStep,
}: {
  step: WSStep;
  n: string;
  readOnly: boolean;
  setStep: (patch: Partial<WSStep>) => void;
}) {
  switch (step.type) {
    case 'send':
      return (
        <>
          <Select
            aria-label={`Step ${n} payload type`}
            className="w-28"
            value={step.payloadType ?? 'text'}
            disabled={readOnly}
            onChange={(e) => {
              setStep({ payloadType: e.target.value });
            }}
          >
            <option value="text">text</option>
            <option value="json">json</option>
            <option value="binary">binary (base64)</option>
          </Select>
          <Input
            aria-label={`Step ${n} payload`}
            className="min-w-48 flex-1 font-mono"
            value={step.payload ?? ''}
            readOnly={readOnly}
            onChange={(e) => {
              setStep({ payload: e.target.value });
            }}
          />
        </>
      );
    case 'expect': {
      const match = step.match ?? { type: 'contains', value: '' };
      return (
        <>
          <Select
            aria-label={`Step ${n} match`}
            className="w-40"
            value={match.type}
            disabled={readOnly}
            onChange={(e) => {
              setStep({
                match: {
                  type: e.target.value as 'contains' | 'regex' | 'jsonpath_equals',
                  value: '',
                },
              });
            }}
          >
            <option value="contains">contains</option>
            <option value="regex">regex</option>
            <option value="jsonpath_equals">JSONPath equals</option>
          </Select>
          {match.type === 'jsonpath_equals' ? (
            <>
              <Input
                aria-label={`Step ${n} JSONPath`}
                className="w-40 font-mono"
                value={match.path ?? ''}
                placeholder="$.id"
                readOnly={readOnly}
                onChange={(e) => {
                  setStep({ match: { ...match, path: e.target.value } });
                }}
              />
              <Input
                aria-label={`Step ${n} expected JSON`}
                className="w-40 font-mono"
                value={match.equals === undefined ? '' : JSON.stringify(match.equals)}
                readOnly={readOnly}
                onChange={(e) => {
                  setStep({ match: { ...match, equals: jsonOrText(e.target.value) } });
                }}
              />
            </>
          ) : (
            <Input
              aria-label={`Step ${n} text`}
              className="min-w-40 flex-1 font-mono"
              value={match.value ?? ''}
              readOnly={readOnly}
              onChange={(e) => {
                setStep({ match: { ...match, value: e.target.value } });
              }}
            />
          )}
          <Input
            aria-label={`Step ${n} timeout (ms)`}
            type="number"
            className="w-28"
            value={step.timeoutMs ?? 5000}
            readOnly={readOnly}
            onChange={(e) => {
              setStep({ timeoutMs: Number(e.target.value) });
            }}
          />
        </>
      );
    }
    case 'wait':
      return (
        <Input
          aria-label={`Step ${n} wait (ms)`}
          type="number"
          className="w-32"
          value={step.durationMs ?? 0}
          readOnly={readOnly}
          onChange={(e) => {
            setStep({ durationMs: Number(e.target.value) });
          }}
        />
      );
    default:
      return <span className="pt-1.5 text-sm text-zinc-500">Closes the connection.</span>;
  }
}

/** Connection settings, then either an ordered list of steps or a hold (a message every N ms). */
function WebSocketEditor({
  spec,
  onChange,
  readOnly,
}: {
  spec: RequestSpec;
  onChange: (patch: Partial<RequestSpec>) => void;
  readOnly: boolean;
}) {
  const ws = spec.ws ?? emptyWS;
  const set = (patch: Partial<WSSpec>) => {
    onChange({ ws: { ...ws, ...patch } });
  };
  const setStep = (i: number, patch: Partial<WSStep>) => {
    set({ steps: ws.steps.map((s, j) => (j === i ? { ...s, ...patch } : s)) });
  };
  const hold = ws.hold ?? { seconds: 10, everyMs: 1000, payloadType: 'text', payload: 'tick' };

  return (
    <div className="flex max-w-4xl flex-col gap-4">
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="Subprotocols (comma separated)">
          {(id) => (
            <Input
              id={id}
              value={ws.subprotocols.join(', ')}
              readOnly={readOnly}
              onChange={(e) => {
                set({
                  subprotocols: e.target.value
                    .split(',')
                    .map((s) => s.trim())
                    .filter((s) => s !== ''),
                });
              }}
            />
          )}
        </Field>
        <Field label="Session">
          {(id) => (
            <Select
              id={id}
              value={ws.sessionMode}
              disabled={readOnly}
              onChange={(e) => {
                set({ sessionMode: e.target.value === 'hold' ? 'hold' : 'steps' });
              }}
            >
              <option value="steps">Steps, once per iteration</option>
              <option value="hold">Hold: send a message every N ms</option>
            </Select>
          )}
        </Field>
      </div>

      {ws.sessionMode === 'hold' ? (
        <div className="grid gap-4 sm:grid-cols-3">
          <Field label="Hold for (s)">
            {(id) => (
              <Input
                id={id}
                type="number"
                min={1}
                value={hold.seconds}
                readOnly={readOnly}
                onChange={(e) => {
                  set({ hold: { ...hold, seconds: Number(e.target.value) } });
                }}
              />
            )}
          </Field>
          <Field label="Every (ms)">
            {(id) => (
              <Input
                id={id}
                type="number"
                min={10}
                value={hold.everyMs}
                readOnly={readOnly}
                onChange={(e) => {
                  set({ hold: { ...hold, everyMs: Number(e.target.value) } });
                }}
              />
            )}
          </Field>
          <Field label="Message (text)">
            {(id) => (
              <Input
                id={id}
                value={hold.payload}
                readOnly={readOnly}
                onChange={(e) => {
                  set({ hold: { ...hold, payload: e.target.value } });
                }}
              />
            )}
          </Field>
        </div>
      ) : (
        <>
          <ol aria-label="Steps" className="flex flex-col gap-2">
            {ws.steps.map((s, i) => {
              const n = String(i + 1);
              return (
                <li
                  key={i}
                  className="flex flex-wrap items-start gap-2 rounded-md border border-zinc-200 p-2 dark:border-zinc-800"
                >
                  <span className="w-6 pt-1.5 text-xs text-zinc-500">{n}</span>
                  <Select
                    aria-label={`Step ${n} type`}
                    className="w-32"
                    value={s.type}
                    disabled={readOnly}
                    onChange={(e) => {
                      set({
                        steps: ws.steps.map((x, j) => (j === i ? newStep(e.target.value) : x)),
                      });
                    }}
                  >
                    {stepTypes.map((t) => (
                      <option key={t} value={t}>
                        {t}
                      </option>
                    ))}
                  </Select>
                  <StepFields
                    step={s}
                    n={n}
                    readOnly={readOnly}
                    setStep={(patch) => {
                      setStep(i, patch);
                    }}
                  />
                  {!readOnly && (
                    <Button
                      variant="ghost"
                      size="sm"
                      aria-label={`Remove step ${n}`}
                      onClick={() => {
                        set({ steps: ws.steps.filter((_, j) => j !== i) });
                      }}
                    >
                      ✕
                    </Button>
                  )}
                </li>
              );
            })}
          </ol>
          {!readOnly && (
            <div>
              <Button
                size="sm"
                onClick={() => {
                  set({ steps: [...ws.steps, newStep('send')] });
                }}
              >
                Add step
              </Button>
            </div>
          )}
          {ws.steps.length === 0 && (
            <Alert tone="info">
              Add at least one step. A single close step tests that the connection opens.
            </Alert>
          )}
        </>
      )}
    </div>
  );
}
