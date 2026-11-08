import type { GraphQLSpec, RequestSpec } from '../../api/types';
import { Alert, Field, Input, Select, Textarea } from '../../components/ui';

const emptyGraphQL: GraphQLSpec = { query: '', variables: '{}', operationName: '' };

/** The protocol-specific editor: GraphQL (query, variables, operation) or WebSocket steps (later). */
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
  return <Alert tone="info">The WebSocket step builder arrives in phase 7.</Alert>;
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
