// @vitest-environment node
import { loadPyodide } from 'pyodide';
import { beforeAll, describe, expect, it } from 'vitest';
import { SHIFTS_PY } from '../../../test/fileScripts';
import type { Cell } from '../cells';
import { exampleScript } from '../examples';
import { buildTable } from '../table';
import harness from './harness.py?raw';
import { runJavaScript, runPython, type Job, type RunnerResult } from './runner';

const job = (over: Partial<Job> = {}): Job => ({
  fileName: 'shifts.xlsx',
  sheet: 'Shifts',
  columns: ['name', 'n'],
  rows: [
    { row: 2, cells: ['Ana', 1] },
    { row: 4, cells: ['Budi', null] },
  ],
  maxItems: 5,
  maxOutput: 200,
  ...over,
});

const bodies = (r: RunnerResult) => r.items.map((i) => i.body);

// Every example must work as it is, also for column names that need quoting.
const exampleTable = buildTable([
  { row: 1, cells: ['e"mail\\', 'from', 'day', 'hours', '{x}'] },
  {
    row: 2,
    cells: [
      'ana@example.test',
      { kind: 'time', iso: '08:00:00' },
      { kind: 'datetime', iso: '2026-11-16T00:00:00' },
      { kind: 'duration', seconds: 95_400 },
      { kind: 'integer', digits: '12345678901234567890' },
    ],
  },
  { row: 3, cells: ['', { kind: 'time', iso: '08:00:00' }, null, null, 1] },
]);
const exampleJob = { columns: exampleTable.columns, rows: exampleTable.rows };

describe('Python', () => {
  let python: unknown;
  beforeAll(async () => {
    python = await loadPyodide();
  }, 60_000);
  const run = (source: string, over: Partial<Job> = {}) =>
    runPython(python, harness, job(over), source);

  it.each(['rows', 'all'] as const)('example: %s', async (shape) => {
    const r = await run(exampleScript('python', shape, exampleTable), exampleJob);
    const body =
      '{"e\\"mail\\\\":"ana@example.test","from":"08:00","day":"2026-11-16","hours":"1 day, 2:30:00","{x}":12345678901234567890}';
    expect(r.error).toBeUndefined();
    expect(bodies(r)).toEqual([shape === 'rows' ? body : `[${body}]`]);
    expect(r.skipped).toEqual([{ label: 'row 3', reason: 'the first column is empty' }]);
    // Without a file there are no columns to use yet, but the example is still valid.
    expect(
      (await run(exampleScript('python', shape, null), { columns: ['email', 'name'], rows: [] }))
        .error,
    ).toBeUndefined();
  });

  it('runs a script that groups rows into one body', async () => {
    const at = (iso: string): Cell => ({ kind: 'time', iso });
    const day = (iso: string): Cell => ({ kind: 'datetime', iso: `${iso}T00:00:00` });
    const r = await run(SHIFTS_PY, {
      columns: ['email', 'warehouse', 'date', 'start_time', 'end_time'],
      rows: [
        {
          row: 2,
          cells: [
            'Ana@example.test',
            'North  Hub',
            day('2026-11-17'),
            at('08:00:00'),
            at('17:00:00'),
          ],
        },
        { row: 3, cells: ['ana@example.test', 'north hub', '2026-11-16', '09:00', '18:00'] },
        { row: 4, cells: [null, 'North Hub', null, null, null] },
        {
          row: 5,
          cells: ['budi@example.test', 'South', day('2026-11-16'), at('17:00:00'), at('08:00:00')],
        },
      ],
    });
    expect(r.error).toBeUndefined();
    expect(r.items.map((i) => i.label)).toEqual(['1 employee schedule group(s)']);
    // The fields keep the order of the script.
    expect(r.items[0]?.body).toBe(
      '[{"email":"ana@example.test","schedules":[' +
        '{"date":"2026-11-16","scheduled_time_end":"2026-11-16 18:00:00","scheduled_time_start":"2026-11-16 09:00:00","status":"off"},' +
        '{"date":"2026-11-17","scheduled_time_end":"2026-11-17 17:00:00","scheduled_time_start":"2026-11-17 08:00:00","status":"off"}' +
        '],"warehouse_name":"North  Hub"}]'.replace('  ', ' '),
    );
    expect(r.skipped).toEqual([
      { label: 'row 4', reason: 'email and warehouse are required' },
      { label: 'budi@example.test / South', reason: 'row 5: end_time must be after start_time' },
    ]);
  });

  it('gives cells the types that openpyxl gives', async () => {
    const r = await run(
      'def transform(rows, ctx):\n    r = rows[0]\n    return [{"body": {k: [type(v).__name__, str(v)] for k, v in r.items()}}]',
      {
        columns: ['date', 'time', 'long', 'big', 'float', 'int', 'yes', 'none'],
        rows: [
          {
            row: 7,
            cells: [
              { kind: 'datetime', iso: '2026-11-16T08:30:00.500' },
              { kind: 'time', iso: '08:30:00' },
              { kind: 'duration', seconds: 95_400 },
              { kind: 'integer', digits: '12345678901234567890' },
              1.5,
              3,
              true,
              null,
            ],
          },
        ],
      },
    );
    expect(JSON.parse(bodies(r)[0] ?? '')).toEqual({
      _row: ['int', '7'],
      date: ['datetime', '2026-11-16 08:30:00.500000'],
      time: ['time', '08:30:00'],
      long: ['timedelta', '1 day, 2:30:00'],
      big: ['int', '12345678901234567890'],
      float: ['float', '1.5'],
      int: ['int', '3'],
      yes: ['bool', 'True'],
      none: ['NoneType', 'None'],
    });
  });

  it('keeps numbers exact and text readable', async () => {
    const r = await run(
      'def transform(rows, ctx):\n    return [{"body": {"id": 12345678901234567890, "t": "é漢😀"}}]',
    );
    expect(bodies(r)).toEqual(['{"id":12345678901234567890,"t":"é漢😀"}']);
  });

  it.each([
    [
      'a generator',
      'def transform(rows, ctx):\n    for r in rows:\n        yield {"label": r["name"], "body": {"n": r["n"]}}',
      ['{"n":1}', '{"n":null}'],
    ],
    ['one item without a list', 'def transform(rows, ctx):\n    return {"body": [1]}', ['[1]']],
    ['an async function', 'async def transform(rows, ctx):\n    return [{"body": {}}]', ['{}']],
    [
      'a function that only takes rows',
      'def transform(rows):\n    return [{"body": [len(rows)]}]',
      ['[2]'],
    ],
    [
      'JSON made by the script',
      'import json\ndef transform(rows, ctx):\n    return [{"body": json.dumps({"a": 1})}]',
      ['{"a": 1}'],
    ],
    ['nothing to send', 'def transform(rows, ctx):\n    return []', []],
    [
      'a dataclass',
      'from __future__ import annotations\nfrom dataclasses import dataclass, asdict\n@dataclass\nclass P:\n    n: int\ndef transform(rows, ctx):\n    return [{"body": asdict(P(1))}]',
      ['{"n":1}'],
    ],
  ])('accepts %s', async (_, source, want) => {
    const r = await run(source);
    expect(r.error).toBeUndefined();
    expect(bodies(r)).toEqual(want);
  });

  it('numbers items without a label', async () => {
    const r = await run(
      'def transform(rows, ctx):\n    return [{"body": {}}, {"label": " ", "body": {}}, {"label": 7, "body": {}}]',
    );
    expect(r.items.map((i) => i.label)).toEqual(['Request 1', 'Request 2', '7']);
  });

  it.each([
    ['no transform', 'x = 1', 'needs a function called transform(rows, ctx)'],
    ['no return', 'def transform(rows, ctx):\n    pass', 'transform() returned nothing'],
    [
      'a dict without a body',
      'def transform(rows, ctx):\n    return {"a": 1}',
      'returned a dict. It must return a list',
    ],
    [
      'items without a body',
      'def transform(rows, ctx):\n    return [{"email": "x"}]',
      'Item 1 has no "body"',
    ],
    [
      'a body of None',
      'def transform(rows, ctx):\n    return [{"label": "A", "body": None}]',
      'Item 1 (A) has the body None',
    ],
    [
      'plain text',
      'def transform(rows, ctx):\n    return [{"body": "hello"}]',
      'the body is text that is not JSON',
    ],
    [
      'a date',
      'import datetime\ndef transform(rows, ctx):\n    return [{"body": {"days": [{"date": datetime.date(2026, 1, 1)}]}}]',
      'body.days[0].date is a date, which JSON cannot hold. Use .isoformat()',
    ],
    [
      'not a number',
      'def transform(rows, ctx):\n    return [{"body": {"n": float("nan")}}]',
      'body.n is nan, which JSON cannot hold',
    ],
    [
      'a loop in the data',
      'def transform(rows, ctx):\n    a = []\n    a.append(a)\n    return [{"body": a}]',
      'the body contains itself',
    ],
    [
      'too many items',
      'def transform(rows, ctx):\n    return [{"body": {}}] * 6',
      'more than 5 requests, which is the limit',
    ],
  ])('explains %s', async (_, source, message) => {
    const r = await run(source);
    expect(r.error?.message).toContain(message);
    expect(r.items).toEqual([]);
  });

  it('points at the line of an error in the script, not at the harness', async () => {
    const r = await run(
      'def total(r):\n    return r["n"] + 1\n\ndef transform(rows, ctx):\n    return [{"body": total(r)} for r in rows]',
    );
    expect(r.error).toMatchObject({ line: 2 });
    expect(r.error?.message).toMatch(/^TypeError: unsupported operand/);
    expect(r.error?.details).toContain('return r["n"] + 1');
    expect(r.error?.details).not.toContain('<exec>');
  });

  it('points at a syntax error', async () => {
    const r = await run('def transform(rows, ctx)\n    return []');
    expect(r.error).toMatchObject({ message: "SyntaxError: expected ':'", line: 1, column: 25 });
  });

  it.each([
    ['import pandas', 'your rows', "Only Python's standard library"],
    ['open("shifts.xlsx")', '', 'cannot open files'],
    ['from zoneinfo import ZoneInfo\nZoneInfo("Asia/Jakarta")', '', 'timezone(timedelta(hours=7))'],
  ])('gives a hint for %s', async (source, _, hint) => {
    expect((await run(source)).error?.hint).toContain(hint);
  });

  it('names the columns when a script asks for one that does not exist', async () => {
    const r = await run(
      'def transform(rows, ctx):\n    return [{"body": r["Name"]} for r in rows]',
    );
    expect(r.error).toMatchObject({
      message: "KeyError: 'Name'",
      hint: expect.stringContaining('name, n') as string,
    });
  });

  it('keeps what the script reported before it failed, and survives exit()', async () => {
    const r = await run(
      'import sys\ndef transform(rows, ctx):\n    print("hello", rows[0]["name"])\n    ctx.skip("row 2", "bad")\n    sys.exit(1)',
    );
    expect(r).toMatchObject({
      output: 'hello Ana\n',
      skipped: [{ label: 'row 2', reason: 'bad' }],
      error: { message: 'The script stopped itself with exit().' },
    });
  });

  it('cuts long output', async () => {
    const r = await run(
      'def transform(rows, ctx):\n    for i in range(1000): print("x" * 50)\n    return []',
    );
    expect(r.output.length).toBeLessThan(300);
    expect(r.output).toContain('more output was left out');
  });

  it('starts clean on every run and does not run a __main__ block', async () => {
    await run('import builtins\nseen = 1\ndef transform(rows, ctx):\n    return []');
    const r = await run(
      'def transform(rows, ctx):\n    return [{"body": ["seen" in globals(), ctx.file_name, ctx.sheet]}]\nif __name__ == "__main__":\n    raise SystemExit',
    );
    expect(bodies(r)).toEqual(['[false,"shifts.xlsx","Shifts"]']);
  });

  it('treats the script and the data as data', async () => {
    const nasty = `"""'\\'); import os #`;
    const r = await run('def transform(rows, ctx):\n    return [{"body": rows[0]}]', {
      columns: [nasty],
      rows: [{ row: 2, cells: [nasty] }],
    });
    expect(JSON.parse(bodies(r)[0] ?? '')).toEqual({ _row: 2, [nasty]: nasty });
  });
});

describe('JavaScript', () => {
  it.each(['rows', 'all'] as const)('example: %s', async (shape) => {
    const r = await run(exampleScript('javascript', shape, exampleTable), exampleJob);
    const body =
      '{"e\\"mail\\\\":"ana@example.test","from":"08:00:00","day":"2026-11-16","hours":"26:30:00","{x}":"12345678901234567890"}';
    expect(r.error).toBeUndefined();
    expect(bodies(r)).toEqual([shape === 'rows' ? body : `[${body}]`]);
    expect(r.skipped).toEqual([{ label: 'row 3', reason: 'the first column is empty' }]);
  });

  const run = (source: string, over: Partial<Job> = {}) =>
    runJavaScript(job(over), source, (text) => `data:text/javascript,${encodeURIComponent(text)}`);

  it('gives rows as objects, with dates as text', async () => {
    const r = await run(
      'const transform = (rows, ctx) => [{ body: { ...rows[0], file: ctx.fileName, sheet: ctx.sheet } }];',
      {
        columns: ['date', 'at', 'time', 'long', 'big', 'n', '__proto__'],
        rows: [
          {
            row: 7,
            cells: [
              { kind: 'datetime', iso: '2026-11-16T00:00:00' },
              { kind: 'datetime', iso: '2026-11-16T08:30:00' },
              { kind: 'time', iso: '08:30:00' },
              { kind: 'duration', seconds: 95_400 },
              { kind: 'integer', digits: '12345678901234567890' },
              1.5,
              'x',
            ],
          },
        ],
      },
    );
    expect(bodies(r)).toEqual([
      '{"_row":7,"date":"2026-11-16","at":"2026-11-16T08:30:00","time":"08:30:00","long":"26:30:00","big":"12345678901234567890","n":1.5,"__proto__":"x","file":"shifts.xlsx","sheet":"Shifts"}',
    ]);
  });

  it.each([
    [
      'one request per row',
      'function transform(rows) { return rows.map((r) => ({ label: r.name, body: { n: r.n } })); }',
      ['{"n":1}', '{"n":null}'],
    ],
    [
      'an exported function',
      'export function transform(rows, ctx) { return [{ body: [] }]; }',
      ['[]'],
    ],
    ['an async function', 'async function transform() { return [{ body: {} }]; }', ['{}']],
    [
      'a generator',
      'function* transform(rows) { for (const r of rows) yield { body: r }; }',
      ['{"_row":2,"name":"Ana","n":1}', '{"_row":4,"name":"Budi","n":null}'],
    ],
    ['one item without a list', 'function transform() { return { body: { a: 1 } }; }', ['{"a":1}']],
    [
      'JSON made by the script',
      'function transform() { return [{ body: JSON.stringify({ a: 1 }) }]; }',
      ['{"a":1}'],
    ],
    [
      'a Date',
      'function transform() { return [{ body: { d: new Date(0) } }]; }',
      ['{"d":"1970-01-01T00:00:00.000Z"}'],
    ],
    ['nothing to send', 'function transform() { return []; }', []],
  ])('accepts %s', async (_, source, want) => {
    const r = await run(source);
    expect(r.error).toBeUndefined();
    expect(bodies(r)).toEqual(want);
  });

  it.each([
    ['no transform', 'const x = 1;', 'needs a function called transform(rows, ctx)'],
    [
      'transform that is not a function',
      'const transform = 1;',
      'needs a function called transform',
    ],
    ['no return', 'function transform() {}', 'transform() returned nothing'],
    ['a number', 'function transform() { return 4; }', 'returned a number'],
    [
      'an object without a body',
      'function transform() { return { a: 1 }; }',
      'returned an object. It must return an array',
    ],
    [
      'items without a body',
      'function transform() { return [{ email: "x" }]; }',
      'Item 1 has no "body"',
    ],
    [
      'an undefined body',
      'function transform() { return [{ label: "A", body: undefined }]; }',
      'Item 1 (A) has the body undefined',
    ],
    [
      'not a number',
      'function transform() { return [{ body: { a: [{ n: NaN }] } }]; }',
      'body.a[0].n is NaN, which JSON cannot hold',
    ],
    ['a BigInt', 'function transform() { return [{ body: { n: 1n } }]; }', 'body.n is a BigInt'],
    [
      'a Map',
      'function transform() { return [{ body: { m: new Map() } }]; }',
      'body.m is a Map, which JSON cannot hold. Use Object.fromEntries',
    ],
    [
      'a loop in the data',
      'function transform() { const a = {}; a.self = a; return [{ body: a }]; }',
      'body.self contains itself',
    ],
    [
      'too many items',
      'function transform() { return Array(6).fill({ body: {} }); }',
      'more than 5 requests',
    ],
  ])('explains %s', async (_, source, message) => {
    const r = await run(source);
    expect(r.error?.message).toContain(message);
    expect(r.items).toEqual([]);
  });

  it('points at the line of an error', async () => {
    const r = await run('function transform(rows) {\n  const x = null;\n  return x.name;\n}');
    expect(r.error).toMatchObject({
      line: 3,
      message: expect.stringMatching(/^TypeError: /) as string,
    });
    expect(r.error?.details).toContain('script.js:3');
  });

  it('warns about a value that JSON leaves out, usually a misspelled column', async () => {
    const r = await run(
      'function transform(rows) { return rows.map((r) => ({ label: r.name, body: { name: r.name, nr: r.Nr } })); }',
    );
    expect(bodies(r)).toEqual(['{"name":"Ana"}', '{"name":"Budi"}']);
    expect(r.warnings).toEqual([
      'Item 1 (Ana): body.nr is undefined, so it is not in the JSON.',
      'Item 2 (Budi): body.nr is undefined, so it is not in the JSON.',
    ]);
  });

  it('collects output and skipped rows, and gives the console back', async () => {
    const before = console.log;
    const r = await run(
      'function transform(rows, ctx) { console.log("n", rows.length, { a: 1 }); ctx.skip("row 4", "empty"); return []; }',
    );
    expect(r.output).toBe('n 2 {"a":1}\n');
    expect(r.skipped).toEqual([{ label: 'row 4', reason: 'empty' }]);
    expect(console.log).toBe(before);
  });
});
