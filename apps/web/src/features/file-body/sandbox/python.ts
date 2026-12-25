import { info as lockInfo } from 'pyodide/pyodide-lock.json';
import module from 'pyodide/pyodide.asm.mjs?raw';
import wasmUrl from 'pyodide/pyodide.asm.wasm?url';
import loader from 'pyodide/pyodide.mjs?raw';
import stdlibUrl from 'pyodide/python_stdlib.zip?url';
import harness from './harness.py?raw';

// Python (Pyodide, about 12 MB). It is part of the app's own files, so it works offline;
// import this module on demand only. The sealed worker cannot download anything, so the
// app reads the files and hands them over.

async function bytes(url: string): Promise<ArrayBuffer> {
  const res = await fetch(url);
  if (!res.ok) throw new Error(`HTTP ${String(res.status)}`);
  return res.arrayBuffer();
}

export async function loadPython() {
  const [wasm, stdlib] = await Promise.all([bytes(wasmUrl), bytes(stdlibUrl)]);
  return { loader, module, wasm, stdlib, lockInfo, harness };
}
