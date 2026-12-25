import { useEffect, useState, type ComponentType } from 'react';
import { Spinner, Textarea } from './ui';

export interface EditorMarker {
  line: number;
  column: number;
  message: string;
}

export interface Completion {
  name: string;
  /** Text to insert when it is not the name, with ${1:placeholders}. */
  snippet?: string;
  doc: string;
}

/** Suggestions by the text before the cursor. */
export type Completions = Record<string, readonly Completion[]>;

export interface CodeEditorProps {
  value: string;
  onChange: (value: string) => void;
  language?: 'javascript' | 'json' | 'python';
  /** Suggestions after a prefix such as "ctx."; the default is for hook scripts. */
  completions?: Completions;
  readOnly?: boolean;
  /** Problems to underline (line and column are 1-based). */
  markers?: readonly EditorMarker[];
  /** Accessible name of the editor. */
  label: string;
  /** Height of the editor in CSS units. */
  height?: string;
}

/**
 * Code editor. Monaco is large, so it loads on demand; until it arrives, or if
 * it cannot be loaded (offline, blocked), a plain text area with the same
 * contract is used so editing never depends on it.
 */
export function CodeEditor(props: CodeEditorProps) {
  const [Editor, setEditor] = useState<ComponentType<CodeEditorProps> | 'failed' | null>(null);

  useEffect(() => {
    let cancelled = false;
    import('./MonacoEditor').then(
      (m) => {
        if (!cancelled) setEditor(() => m.default);
      },
      () => {
        if (!cancelled) setEditor('failed');
      },
    );
    return () => {
      cancelled = true;
    };
  }, []);

  if (Editor !== null && Editor !== 'failed') return <Editor {...props} />;
  return (
    <div className="flex flex-col gap-1">
      {Editor === null && <Spinner label="Loading editor" />}
      <Textarea
        aria-label={props.label}
        rows={14}
        spellCheck={false}
        value={props.value}
        readOnly={props.readOnly}
        onChange={(e) => {
          props.onChange(e.target.value);
        }}
        style={{ minHeight: props.height ?? '18rem' }}
      />
    </div>
  );
}
