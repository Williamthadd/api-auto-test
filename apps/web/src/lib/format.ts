const numberFmt = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 });
const integerFmt = new Intl.NumberFormat(undefined);
const dateFmt = new Intl.DateTimeFormat(undefined, {
  dateStyle: 'medium',
  timeStyle: 'medium',
});

export function formatInt(n: number): string {
  return integerFmt.format(n);
}

/** Milliseconds with one decimal below 10 s, e.g. "12.4 ms", "1.2 s". */
export function formatMs(ms: number): string {
  if (!Number.isFinite(ms)) return '–';
  if (ms >= 10_000) return `${numberFmt.format(ms / 1000)} s`;
  return `${numberFmt.format(ms)} ms`;
}

export function formatBytes(n: number): string {
  if (n < 1024) return `${String(n)} B`;
  const units = ['KiB', 'MiB', 'GiB'];
  let v = n / 1024;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${numberFmt.format(v)} ${units[i] ?? 'GiB'}`;
}

export function formatRate(r: number): string {
  return `${numberFmt.format(r)} /s`;
}

export function formatPercent(fraction: number): string {
  return `${numberFmt.format(fraction * 100)} %`;
}

export function formatDateTime(iso: string | null): string {
  if (!iso) return '–';
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? '–' : dateFmt.format(d);
}

/** Seconds as "1h 02m", "3m 05s", "42s". */
export function formatDuration(sec: number): string {
  const s = Math.max(0, Math.round(sec));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const r = s % 60;
  if (h > 0) return `${String(h)}h ${String(m).padStart(2, '0')}m`;
  if (m > 0) return `${String(m)}m ${String(r).padStart(2, '0')}s`;
  return `${String(r)}s`;
}

const JSON_TOKEN = /"[^"\\]*(?:\\.[^"\\]*)*"|[{}[\],:]|[^\s{}[\],:"]+/g;

/**
 * Pretty-prints a JSON body; returns the input unchanged when it is not valid JSON. Only the
 * white space changes, and escapes that are not needed: numbers are copied as written, because
 * parsing would round 64-bit ids.
 */
export function prettyBody(text: string): string {
  if (!isJSON(text)) return text;
  const tokens = text.match(JSON_TOKEN) ?? [];
  const out: string[] = [];
  let depth = 0;
  const newLine = () => `\n${'  '.repeat(depth)}`;
  for (let i = 0; i < tokens.length; i++) {
    const t = tokens[i] ?? '';
    if (t === '{' || t === '[') {
      const next = tokens[i + 1];
      if (next === '}' || next === ']') {
        out.push(t, next);
        i++;
      } else {
        depth++;
        out.push(t, newLine());
      }
    } else if (t === '}' || t === ']') {
      depth--;
      out.push(newLine(), t);
    } else if (t === ',') out.push(t, newLine());
    else if (t === ':') out.push(': ');
    else out.push(t.startsWith('"') ? JSON.stringify(JSON.parse(t)) : t);
  }
  return out.join('');
}

export function isJSON(text: string): boolean {
  try {
    JSON.parse(text);
    return true;
  } catch {
    return false;
  }
}
