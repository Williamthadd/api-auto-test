// Runs the user's script. This is the only code of the app inside the sealed worker, and
// it is fixed: the script and the rows arrive as data. The app loads this file as text
// (see runScript.ts); tests import it directly.
//
// Both languages give the same result:
//   { items: [{ label, body }], skipped: [{ label, reason }], output, warnings?, error? }
// where `body` is JSON text and `error` is { message, line?, column?, hint?, details? }.

const SHAPE = '{ label: "...", body: ... }';

/** transform() returned something that cannot be sent. The text is for the user. */
class ResultError extends Error {}

/** Keeps what the script prints, up to a limit. */
class Output {
  #parts = [];
  #left;

  constructor(limit) {
    this.#left = limit;
  }

  write(args) {
    if (this.#left <= 0) return;
    const text = `${args.map(printable).join(' ')}\n`;
    this.#parts.push(text.slice(0, this.#left));
    this.#left -= text.length;
    if (this.#left <= 0) this.#parts.push('\n… more output was left out');
  }

  text() {
    return this.#parts.join('');
  }
}

function printable(value) {
  if (typeof value === 'string') return value;
  if (value instanceof Error) return String(value.stack ?? value);
  try {
    return JSON.stringify(value) ?? String(value);
  } catch {
    return String(value);
  }
}

function durationText(seconds) {
  const pad = (n) => String(n).padStart(2, '0');
  const total = Math.round(Math.abs(seconds));
  const text = `${pad(Math.floor(total / 3600))}:${pad(Math.floor(total / 60) % 60)}:${pad(total % 60)}`;
  return seconds < 0 && total > 0 ? `-${text}` : text;
}

/** Dates and times are text for JavaScript: a Date object would shift with the time zone. */
function cellValue(cell) {
  if (cell === null || typeof cell !== 'object') return cell;
  if (cell.kind === 'datetime') return cell.iso.replace(/T00:00:00$/, '');
  if (cell.kind === 'time') return cell.iso;
  if (cell.kind === 'duration') return durationText(cell.seconds);
  return cell.digits;
}

function rowObjects(columns, rows) {
  return rows.map((r) => {
    const entries = columns.map((name, i) => [name, cellValue(r.cells[i] ?? null)]);
    // fromEntries defines the keys, so a column called "__proto__" is just a column.
    return Object.fromEntries([['_row', r.row], ...entries]);
  });
}

/** Refuses what JSON.stringify would change without a word, and collects what it leaves out. */
function checkValue(value, path, warnings, parents) {
  const type = typeof value;
  if (type === 'number' && !Number.isFinite(value)) {
    throw new ResultError(`${path} is ${value}, which JSON cannot hold.`);
  }
  if (type === 'bigint') {
    throw new ResultError(`${path} is a BigInt, which JSON cannot hold. Use String(...).`);
  }
  if (type === 'undefined' || type === 'function' || type === 'symbol') {
    warnings.push(`${path} is ${type === 'undefined' ? 'undefined' : `a ${type}`}`);
    return;
  }
  if (type !== 'object' || value === null || typeof value.toJSON === 'function') return;
  if (value instanceof Map || value instanceof Set) {
    const use = value instanceof Map ? 'Object.fromEntries(...)' : '[...set]';
    throw new ResultError(
      `${path} is a ${value.constructor.name}, which JSON cannot hold. Use ${use}.`,
    );
  }
  if (parents.includes(value)) throw new ResultError(`${path} contains itself.`);
  const next = [...parents, value];
  if (Array.isArray(value)) {
    for (let i = 0; i < value.length; i += 1) checkValue(value[i], `${path}[${i}]`, warnings, next);
  } else {
    for (const key of Object.keys(value)) checkValue(value[key], `${path}.${key}`, warnings, next);
  }
}

function bodyText(body, where, warnings) {
  if (body === null || body === undefined) throw new ResultError(`${where} has the body ${body}.`);
  if (typeof body === 'string') {
    // The script already made JSON. Encoding it again would send one long text.
    try {
      const value = JSON.parse(body);
      if (typeof value === 'object' && value !== null) return body;
    } catch {
      // Not JSON: explained below.
    }
    throw new ResultError(
      `${where}: the body is text that is not JSON. Return an object or an array.`,
    );
  }
  const found = [];
  try {
    checkValue(body, 'body', found, []);
    if (found.length > 0 && warnings.length < 20) {
      warnings.push(`${where}: ${found.slice(0, 3).join(', ')}, so it is not in the JSON.`);
    }
    const text = JSON.stringify(body);
    if (text === undefined) throw new ResultError('the body is a function.');
    return text;
  } catch (e) {
    if (e instanceof ResultError) throw new ResultError(`${where}: ${e.message}`);
    throw e;
  }
}

function toItems(value, limit, warnings) {
  if (value === undefined || value === null) {
    throw new ResultError(`transform() returned nothing. It must return an array of ${SHAPE}.`);
  }
  let list = value;
  if (typeof value === 'object' && 'body' in value) list = [value];
  if (typeof list !== 'object' || typeof list[Symbol.iterator] !== 'function') {
    const what = typeof value === 'object' ? 'an object' : `a ${typeof value}`;
    throw new ResultError(`transform() returned ${what}. It must return an array of ${SHAPE}.`);
  }
  const out = [];
  for (const item of list) {
    const n = out.length + 1;
    if (n > limit) {
      throw new ResultError(
        `transform() made more than ${limit.toLocaleString('en-US')} requests, which is the limit. Split the file, or put more rows in each body.`,
      );
    }
    if (typeof item !== 'object' || item === null || !('body' in item)) {
      throw new ResultError(`Item ${n} has no "body". Each item must look like ${SHAPE}.`);
    }
    const label = String(item.label ?? '').trim() === '' ? `Request ${n}` : String(item.label);
    out.push({ label, body: bodyText(item.body, `Item ${n} (${label})`, warnings) });
  }
  return out;
}

function errorOf(e, url) {
  if (e instanceof ResultError) return { message: e.message };
  if (!(e instanceof Error)) return { message: `The script threw ${printable(e)}` };
  const message = `${e.name}: ${e.message}`.replaceAll(url, 'script.js');
  // Every browser words this differently, but all of them name the export.
  if (e instanceof SyntaxError && /export.*'transform'/i.test(e.message)) {
    return { message: 'The script needs a function called transform(rows, ctx).' };
  }
  const stack = String(e.stack ?? '');
  const at = stack.indexOf(`${url}:`);
  const place = at === -1 ? null : /^:(\d+):(\d+)/.exec(stack.slice(at + url.length));
  if (!place) {
    return e instanceof SyntaxError
      ? { message, hint: 'The editor underlines the place in red.' }
      : { message };
  }
  // Only the script's own frames: the rest is this file.
  const frames = stack
    .split('\n')
    .filter((line) => line.includes(`${url}:`))
    .map((line) => line.replaceAll(url, 'script.js').trim());
  return {
    message,
    line: Number(place[1]),
    column: Number(place[2]),
    details: [message, ...frames.map((f) => `    ${f}`)].join('\n'),
  };
}

const CONSOLE = ['log', 'info', 'warn', 'error', 'debug'];

/** `moduleUrl` turns source text into a URL that import() accepts. */
export async function runJavaScript(job, source, moduleUrl) {
  const output = new Output(job.maxOutput);
  const skipped = [];
  const warnings = [];
  const ctx = {
    fileName: job.fileName,
    sheet: job.sheet,
    skip(label, reason = '') {
      skipped.push({ label: String(label), reason: String(reason) });
    },
  };
  const original = CONSOLE.map((name) => [name, console[name]]);
  for (const name of CONSOLE) console[name] = (...args) => output.write(args);
  // The export goes after the source, so line numbers in errors are the user's.
  const url = moduleUrl(`${source}\n;export { transform as __transform };\n`);
  const result = { items: [], skipped };
  try {
    const { __transform: transform } = await import(/* @vite-ignore */ url);
    if (typeof transform !== 'function') {
      throw new ResultError('The script needs a function called transform(rows, ctx).');
    }
    const value = await transform(rowObjects(job.columns, job.rows), ctx);
    result.items = toItems(value, job.maxItems, warnings);
  } catch (e) {
    result.error = errorOf(e, url);
  } finally {
    for (const [name, fn] of original) console[name] = fn;
  }
  return { ...result, warnings, output: output.text() };
}

/** `python` is a started Pyodide; `harness` is the text of harness.py. */
export async function runPython(python, harness, job, source) {
  python.runPython(harness);
  return JSON.parse(await python.globals.get('run')(JSON.stringify(job), source));
}

const blobUrl = (text) => URL.createObjectURL(new Blob([text], { type: 'text/javascript' }));

/** Starts Pyodide from files in memory: this worker cannot download anything. */
async function startPython(files) {
  const served = {
    'pyodide.asm.wasm': [files.wasm, 'application/wasm'],
    'python_stdlib.zip': [files.stdlib, 'application/zip'],
  };
  const realFetch = self.fetch;
  self.fetch = async (url) => {
    const file = served[String(url).split('/').pop()];
    if (!file) throw new TypeError(`${url} is not available`);
    return new Response(file[0], { headers: { 'Content-Type': file[1] } });
  };
  try {
    const { loadPyodide } = await import(/* @vite-ignore */ blobUrl(files.loader));
    const { default: createPyodideModule } = await import(/* @vite-ignore */ blobUrl(files.module));
    return await loadPyodide({
      indexURL: 'https://python.invalid/', // never contacted
      lockFileContents: { info: files.lockInfo, packages: {} },
      createPyodideModule,
    });
  } finally {
    self.fetch = realFetch;
  }
}

/** Entry in the worker. `post` sends messages to the app: started, then done or failed. */
export async function start({ language, source, job, python }, post) {
  try {
    if (language === 'python') {
      const py = await startPython(python);
      post({ type: 'started' });
      post({ type: 'done', result: await runPython(py, python.harness, job, source) });
    } else {
      post({ type: 'started' });
      post({ type: 'done', result: await runJavaScript(job, source, blobUrl) });
    }
  } catch (e) {
    post({ type: 'failed', message: String(e?.message ?? e) });
  }
}
