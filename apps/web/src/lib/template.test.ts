import { describe, expect, it } from 'vitest';
import { templateVariables, tokenizeTemplate } from './template';

describe('tokenizeTemplate', () => {
  const known = new Set(['baseUrl', 'token']);

  it('splits text and placeholders and classifies them', () => {
    expect(tokenizeTemplate('{{baseUrl}}/users/{{id}}?x={{$uuid}}', known)).toEqual([
      { kind: 'var', text: '{{baseUrl}}', name: 'baseUrl', status: 'known' },
      { kind: 'text', text: '/users/' },
      { kind: 'var', text: '{{id}}', name: 'id', status: 'unknown' },
      { kind: 'text', text: '?x=' },
      { kind: 'var', text: '{{$uuid}}', name: '$uuid', status: 'builtin' },
    ]);
  });

  it('trims spaces inside braces and leaves plain text alone', () => {
    expect(tokenizeTemplate('{{ token }}', known)).toEqual([
      { kind: 'var', text: '{{ token }}', name: 'token', status: 'known' },
    ]);
    expect(tokenizeTemplate('https://example.com', known)).toEqual([
      { kind: 'text', text: 'https://example.com' },
    ]);
    expect(tokenizeTemplate('', known)).toEqual([]);
  });

  it('keeps unterminated braces as text', () => {
    expect(tokenizeTemplate('a {{b', known)).toEqual([{ kind: 'text', text: 'a {{b' }]);
  });
});

describe('templateVariables', () => {
  it('lists plain variables and skips built-ins', () => {
    expect(templateVariables('{{a}}/{{ b }}/{{$randomInt(1,5)}}')).toEqual(['a', 'b']);
  });
});
