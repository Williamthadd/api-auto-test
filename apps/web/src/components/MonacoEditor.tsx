import * as monaco from 'monaco-editor';
import editorWorker from 'monaco-editor/editor/editor.worker?worker';
import jsonWorker from 'monaco-editor/language/json/json.worker?worker';
import tsWorker from 'monaco-editor/language/typescript/ts.worker?worker';
import { useEffect, useRef } from 'react';
import { COMPLETIONS, CTX_DTS } from '../features/scripts/ctxTypes';
import type { CodeEditorProps, Completions } from './CodeEditor';

// Monaco runs its language services in web workers bundled by Vite (no CDN,
// so the app works offline and in air-gapped installs).
self.MonacoEnvironment = {
  getWorker(_id: string, label: string) {
    if (label === 'json') return new jsonWorker();
    if (label === 'typescript' || label === 'javascript') return new tsWorker();
    return new editorWorker();
  },
};

let configured = false;

/** What each open editor suggests. */
const completionsOf = new WeakMap<monaco.editor.ITextModel, Completions>();

/** One-time language setup: ctx typings, diagnostics and completions for hook scripts. */
function configure() {
  if (configured) return;
  configured = true;
  // The app uses Ctrl/⌘+Enter to send and to run; Monaco would insert a line and keep the key.
  monaco.editor.addKeybindingRule({
    keybinding: monaco.KeyMod.CtrlCmd | monaco.KeyCode.Enter,
    command: '-editor.action.insertLineAfter',
  });
  const js = monaco.typescript.javascriptDefaults;
  js.setCompilerOptions({
    allowJs: true,
    checkJs: false,
    target: monaco.typescript.ScriptTarget.ES2020,
    allowNonTsExtensions: true,
  });
  // Syntax errors come from Monaco; semantic checks stay off (scripts are untyped JavaScript),
  // and the API's validation adds the import policy as markers.
  js.setDiagnosticsOptions({ noSemanticValidation: true, noSyntaxValidation: false });
  js.addExtraLib(CTX_DTS, 'ts:aat-ctx.d.ts');

  monaco.languages.registerCompletionItemProvider(['javascript', 'python'], {
    triggerCharacters: ['.'],
    provideCompletionItems(model, position) {
      const before = model.getLineContent(position.lineNumber).slice(0, position.column - 1);
      const entry = Object.entries(completionsOf.get(model) ?? {}).find(([prefix]) =>
        before.endsWith(prefix),
      );
      if (!entry) return { suggestions: [] };
      const range = {
        startLineNumber: position.lineNumber,
        endLineNumber: position.lineNumber,
        startColumn: position.column,
        endColumn: position.column,
      };
      return {
        suggestions: entry[1].map((c) => ({
          label: c.name,
          kind: c.snippet
            ? monaco.languages.CompletionItemKind.Method
            : monaco.languages.CompletionItemKind.Property,
          insertText: c.snippet ?? c.name,
          insertTextRules: c.snippet
            ? monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet
            : undefined,
          documentation: c.doc,
          range,
        })),
      };
    },
  });
}

const isDark = () => document.documentElement.classList.contains('dark');

/** Monaco, wired to the app's dark mode, with problem markers from the API's validation. */
export default function MonacoEditor({
  value,
  onChange,
  language = 'javascript',
  completions = COMPLETIONS,
  readOnly = false,
  markers = [],
  label,
  height = '22rem',
}: CodeEditorProps) {
  const host = useRef<HTMLDivElement>(null);
  const editor = useRef<monaco.editor.IStandaloneCodeEditor | null>(null);
  const onChangeRef = useRef(onChange);
  const latest = useRef(value);

  useEffect(() => {
    onChangeRef.current = onChange;
    latest.current = value;
  });

  useEffect(() => {
    configure();
    if (!host.current) return;
    const model = monaco.editor.createModel(latest.current, language);
    completionsOf.set(model, completions);
    const ed = monaco.editor.create(host.current, {
      model,
      theme: isDark() ? 'vs-dark' : 'vs',
      ariaLabel: label,
      minimap: { enabled: false },
      scrollBeyondLastLine: false,
      automaticLayout: true,
      tabSize: language === 'python' ? 4 : 2,
      fontSize: 13,
      lineNumbers: 'on',
      renderLineHighlight: 'line',
      readOnly,
      fixedOverflowWidgets: true,
    });
    editor.current = ed;
    const sub = ed.onDidChangeModelContent(() => {
      onChangeRef.current(model.getValue());
    });
    // Follow the app theme (the `dark` class on <html>).
    const observer = new MutationObserver(() => {
      monaco.editor.setTheme(isDark() ? 'vs-dark' : 'vs');
    });
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] });
    return () => {
      observer.disconnect();
      sub.dispose();
      ed.dispose();
      model.dispose();
      editor.current = null;
    };
    // The editor is created once per language; value, markers and readOnly are synced below.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [language]);

  useEffect(() => {
    const ed = editor.current;
    if (ed && ed.getValue() !== value) ed.setValue(value);
  }, [value]);

  useEffect(() => {
    editor.current?.updateOptions({ readOnly });
  }, [readOnly]);

  useEffect(() => {
    const model = editor.current?.getModel();
    if (!model) return;
    monaco.editor.setModelMarkers(
      model,
      'aat',
      markers.map((m) => ({
        severity: monaco.MarkerSeverity.Error,
        message: m.message,
        startLineNumber: m.line,
        startColumn: m.column,
        endLineNumber: m.line,
        endColumn: Math.max(
          m.column + 1,
          model.getLineMaxColumn(Math.min(m.line, model.getLineCount())),
        ),
      })),
    );
  }, [markers]);

  return (
    <div
      ref={host}
      style={{ height }}
      className="overflow-hidden rounded-md border border-zinc-300 dark:border-zinc-700"
    />
  );
}
