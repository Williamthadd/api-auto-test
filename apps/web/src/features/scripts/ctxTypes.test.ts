import { describe, expect, it } from 'vitest';
import { COMPLETIONS, CTX_DTS, SCRIPT_TEMPLATE } from './ctxTypes';

describe('script editor support', () => {
  it('declares every ctx member the engine provides', () => {
    // Mirrors the object built by k6/engine/scripting.js makeCtx.
    for (const name of [
      'vu',
      'iter',
      'sequence',
      'scenario',
      'env',
      'vars',
      'data',
      'setupData',
      'secret',
      'setVar',
      'check',
      'log',
      'helpers',
    ]) {
      expect(CTX_DTS).toContain(name);
      expect(COMPLETIONS['ctx.']?.some((c) => c.name === name)).toBe(true);
    }
  });

  it('completes every helper the engine provides', () => {
    for (const name of [
      'uuid',
      'randomInt',
      'randomString',
      'randomItem',
      'randomEmail',
      'now',
      'isoNow',
      'sleep',
      'base64Encode',
      'base64Decode',
      'sha256Hex',
      'hmacSha256Hex',
    ]) {
      expect(COMPLETIONS['ctx.helpers.']?.some((c) => c.name === name)).toBe(true);
    }
  });

  it('starts from a template with all three hooks', () => {
    expect(SCRIPT_TEMPLATE).toContain('export function setup(');
    expect(SCRIPT_TEMPLATE).toContain('export function beforeRequest(');
    expect(SCRIPT_TEMPLATE).toContain('export function afterResponse(');
  });
});
