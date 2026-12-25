// GraphQL over HTTP (portable). The request body is {query, variables, operationName}.
// Variables are JSON text that may contain {{templates}}: they are resolved first, then parsed.

import { parseExact, setInJson, stringifyExact } from '../passing.js';

/**
 * Resolves the GraphQL definition into the parts of a request. values are
 * variables a flow passes in, [{ path, value }]. Throws a plain message on bad variables.
 */
export function graphqlParts(gql, resolve, values = []) {
  const g = gql || {};
  const query = resolve(g.query || '');
  let text = resolve((g.variables || '').trim() || '{}');
  if (values.length > 0) text = setInJson(text, values);
  let variables;
  try {
    variables = parseExact(text);
  } catch {
    throw new Error('the GraphQL variables are not valid JSON after resolving templates');
  }
  if (variables === null || typeof variables !== 'object' || Array.isArray(variables)) {
    throw new Error('the GraphQL variables must be a JSON object');
  }
  const parts = { query, variables };
  const operationName = resolve(g.operationName || '');
  if (operationName) parts.operationName = operationName;
  return parts;
}

/** The query-string form used for GET: variables are sent as JSON text. */
export function graphqlQuery(parts) {
  const q = { query: parts.query, variables: stringifyExact(parts.variables) };
  if (parts.operationName) q.operationName = parts.operationName;
  return q;
}

/** Mutations are never sent with GET. The test is deliberately broad: any mention means POST. */
export function isMutation(query) {
  return /\bmutation\b/.test(query);
}
