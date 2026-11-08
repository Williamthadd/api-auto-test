import assert from 'node:assert/strict';
import test from 'node:test';
import { graphqlParts, graphqlQuery, isMutation } from '../protocols/graphql.js';

const id = (s) => s;
const withId = (s) => s.replace('{{id}}', '7');

test('graphqlParts resolves templates in the query and the variables, then parses them', () => {
  const parts = graphqlParts(
    { query: 'query Q($id: ID!) { item(id: $id) { name } } # {{id}}', variables: '{"id": "{{id}}", "n": 1}', operationName: 'Q' },
    withId,
  );
  assert.deepEqual(parts, {
    query: 'query Q($id: ID!) { item(id: $id) { name } } # 7',
    variables: { id: '7', n: 1 },
    operationName: 'Q',
  });
});

test('graphqlParts defaults to empty variables and omits an empty operation name', () => {
  assert.deepEqual(graphqlParts({ query: '{ hello }', variables: '', operationName: '' }, id), {
    query: '{ hello }',
    variables: {},
  });
  assert.deepEqual(graphqlParts(null, id), { query: '', variables: {} });
});

test('graphqlParts rejects variables that are not a JSON object', () => {
  assert.throws(() => graphqlParts({ query: '{ a }', variables: '{nope' }, id), /not valid JSON/);
  assert.throws(() => graphqlParts({ query: '{ a }', variables: '[1]' }, id), /must be a JSON object/);
  assert.throws(() => graphqlParts({ query: '{ a }', variables: 'null' }, id), /must be a JSON object/);
});

test('graphqlQuery sends variables as JSON text for GET', () => {
  assert.deepEqual(graphqlQuery({ query: '{ a }', variables: { x: 1 } }), { query: '{ a }', variables: '{"x":1}' });
  assert.deepEqual(graphqlQuery({ query: '{ a }', variables: {}, operationName: 'A' }), {
    query: '{ a }',
    variables: '{}',
    operationName: 'A',
  });
});

test('mutations are detected wherever the keyword appears', () => {
  assert.equal(isMutation('mutation M { a }'), true);
  assert.equal(isMutation('query Q { mutation }'), true);
  assert.equal(isMutation('query Q { items }'), false);
  assert.equal(isMutation('query Q { mutations }'), false);
});
