import type { Environment, EnvironmentInput } from '../../api/types';

/** One editable variable row. */
export interface VarRow {
  key: string;
  isSecret: boolean;
  /** Plain value, or the new secret value typed by the user. */
  value: string;
  /** A secret value is stored on the server (never sent to the browser). */
  stored: boolean;
}

export interface EnvDraft {
  name: string;
  rows: VarRow[];
}

export function draftFromEnvironment(e: Environment | null): EnvDraft {
  if (!e) return { name: '', rows: [] };
  return {
    name: e.name,
    rows: e.variables.map((v) => ({
      key: v.key,
      isSecret: v.isSecret,
      value: v.isSecret ? '' : (v.value ?? ''),
      stored: v.isSecret && v.hasValue === true,
    })),
  };
}

/**
 * The PUT/POST body. A secret row left empty sends `value: null`, which keeps
 * the stored secret, so secrets never travel back to the server unchanged.
 * Empty scratch rows are dropped.
 */
export function toEnvironmentInput(d: EnvDraft): EnvironmentInput {
  return {
    name: d.name.trim(),
    variables: d.rows
      .filter((r) => r.key.trim() !== '' || r.value !== '')
      .map((r) => ({
        key: r.key.trim(),
        isSecret: r.isSecret,
        value: r.isSecret && r.value === '' && r.stored ? null : r.value,
      })),
  };
}

/** Immediate feedback for the form (the server validates again). */
export function envDraftErrors(d: EnvDraft): string[] {
  const errors: string[] = [];
  if (d.name.trim() === '') errors.push('Name is required.');
  const seen = new Set<string>();
  d.rows.forEach((r, i) => {
    const key = r.key.trim();
    if (key === '' && r.value === '') return;
    const n = String(i + 1);
    if (!/^[A-Za-z_][A-Za-z0-9_-]{0,63}$/.test(key)) {
      errors.push(
        `Row ${n}: the name must start with a letter or _ and use letters, digits, _ or - (max 64).`,
      );
    } else if (seen.has(key)) {
      errors.push(`Row ${n}: duplicate name ${key}.`);
    }
    seen.add(key);
    if (r.isSecret && !r.stored && r.value === '')
      errors.push(`Row ${n}: enter a value for the new secret ${key}.`);
  });
  return errors;
}
