import { describe, expect, it } from 'vitest';
import { datasetUse } from './datasetChoice';

describe('datasetUse', () => {
  it('sends nothing without a dataset', () => {
    expect(datasetUse(null)).toEqual({});
  });

  it('sends the strategy, and the exhaustion policy only for unique-once', () => {
    expect(datasetUse({ datasetId: 4, strategy: 'per-vu', onExhausted: 'wrap' })).toEqual({
      datasetId: 4,
      datasetStrategy: 'per-vu',
    });
    expect(datasetUse({ datasetId: 4, strategy: 'unique-once', onExhausted: 'wrap' })).toEqual({
      datasetId: 4,
      datasetStrategy: 'unique-once',
      datasetOnExhausted: 'wrap',
    });
  });
});
