import { describe, expect, it } from 'vitest';
import type { Environment } from '../../api/types';
import { draftFromEnvironment, envDraftErrors, toEnvironmentInput } from './envDraft';
import { must } from '../../test/must';

const env: Environment = {
  id: 1,
  name: 'Local',
  createdAt: '',
  updatedAt: '',
  variables: [
    { key: 'baseUrl', value: 'http://127.0.0.1:8090', isSecret: false },
    { key: 'apiToken', isSecret: true, hasValue: true },
  ],
};

describe('environment drafts', () => {
  it('never receives a secret value, only that one is stored', () => {
    const d = draftFromEnvironment(env);
    expect(d.rows[1]).toEqual({ key: 'apiToken', isSecret: true, value: '', stored: true });
  });

  it('keeps an untouched stored secret by sending null', () => {
    const input = toEnvironmentInput(draftFromEnvironment(env));
    expect(input.variables).toEqual([
      { key: 'baseUrl', isSecret: false, value: 'http://127.0.0.1:8090' },
      { key: 'apiToken', isSecret: true, value: null },
    ]);
  });

  it('replaces a secret only when a new value was typed', () => {
    const d = draftFromEnvironment(env);
    d.rows[1] = { ...must(d.rows[1]), value: 'new-secret' };
    expect(toEnvironmentInput(d).variables[1]).toEqual({
      key: 'apiToken',
      isSecret: true,
      value: 'new-secret',
    });
  });

  it('drops empty scratch rows and trims names', () => {
    const input = toEnvironmentInput({
      name: ' Dev ',
      rows: [
        { key: ' a ', value: '1', isSecret: false, stored: false },
        { key: '', value: '', isSecret: false, stored: false },
      ],
    });
    expect(input).toEqual({ name: 'Dev', variables: [{ key: 'a', isSecret: false, value: '1' }] });
  });
});

describe('envDraftErrors', () => {
  const row = (key: string, value = 'v', isSecret = false, stored = false) => ({
    key,
    value,
    isSecret,
    stored,
  });

  it('accepts a valid draft', () => {
    expect(envDraftErrors({ name: 'Dev', rows: [row('a'), row('b-2', 'x', true)] })).toEqual([]);
  });

  it.each([
    ['empty name', { name: ' ', rows: [] }, 'Name is required.'],
    ['bad variable name', { name: 'x', rows: [row('1bad')] }, 'Row 1'],
    ['duplicate name', { name: 'x', rows: [row('a'), row('a')] }, 'duplicate name a'],
    [
      'new secret without a value',
      { name: 'x', rows: [row('s', '', true)] },
      'enter a value for the new secret',
    ],
  ])('flags %s', (_name, draft, want) => {
    expect(envDraftErrors(draft).join('\n')).toContain(want);
  });

  it('lets a stored secret stay empty', () => {
    expect(envDraftErrors({ name: 'x', rows: [row('s', '', true, true)] })).toEqual([]);
  });
});
