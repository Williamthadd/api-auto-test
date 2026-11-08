import { ApiError } from '../api/client';

/** Human-readable text for any thrown value, including per-field validation messages. */
export function describeError(err: unknown): { message: string; details: string[] } {
  if (err instanceof ApiError) {
    return {
      message: err.message,
      details: err.fields.map((f) => `${f.field}: ${f.message}`),
    };
  }
  if (err instanceof Error) return { message: err.message, details: [] };
  return { message: 'Something went wrong.', details: [] };
}
