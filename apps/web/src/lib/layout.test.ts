import { describe, expect, it } from 'vitest';
import { clamp, RESPONSE_MIN, responseMax } from './layout';

describe('layout helpers', () => {
  it('clamps to the bounds', () => {
    expect(clamp(50, 200, 560)).toBe(200);
    expect(clamp(300, 200, 560)).toBe(300);
    expect(clamp(900, 200, 560)).toBe(560);
  });

  it('never lets the response panel shrink below its minimum', () => {
    expect(responseMax(100)).toBe(RESPONSE_MIN);
    expect(responseMax(900)).toBe(640);
  });
});
