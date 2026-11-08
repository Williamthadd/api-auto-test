import { useState, type InputHTMLAttributes } from 'react';
import { tokenizeTemplate, type VariableStatus } from '../../lib/template';

const varClass: Record<VariableStatus, string> = {
  known: 'rounded-sm bg-indigo-100 text-indigo-800 dark:bg-indigo-900/60 dark:text-indigo-200',
  builtin:
    'rounded-sm bg-emerald-100 text-emerald-800 dark:bg-emerald-900/60 dark:text-emerald-200',
  unknown:
    'rounded-sm bg-red-100 text-red-800 underline decoration-wavy dark:bg-red-900/60 dark:text-red-200',
};

/**
 * A text input that highlights `{{variables}}`: known environment variables,
 * built-ins (`{{$uuid}}`) and undefined names each get their own color. The
 * real input stays on top (transparent text, visible caret), so editing,
 * selection and accessibility are those of a native input; a mirrored layer
 * underneath draws the colors and follows horizontal scrolling.
 */
export function VariableInput({
  label,
  value,
  onChange,
  knownVariables,
  className = '',
  ...rest
}: Omit<InputHTMLAttributes<HTMLInputElement>, 'value' | 'onChange'> & {
  label: string;
  value: string;
  onChange: (value: string) => void;
  knownVariables: ReadonlySet<string>;
}) {
  const [scrollLeft, setScrollLeft] = useState(0);
  const segments = tokenizeTemplate(value, knownVariables);
  const highlighted = segments.some((s) => s.kind === 'var');
  const unknown = segments.filter((s) => s.kind === 'var' && s.status === 'unknown');

  const sync = (el: HTMLInputElement) => {
    setScrollLeft(el.scrollLeft);
  };

  return (
    <div className="relative min-w-0 flex-1">
      {highlighted && (
        <div
          aria-hidden="true"
          className={`${className} pointer-events-none absolute inset-0 flex items-center overflow-hidden border-transparent whitespace-pre`}
        >
          <span style={{ transform: `translateX(-${String(scrollLeft)}px)` }}>
            {segments.map((s, i) =>
              s.kind === 'text' ? (
                <span key={i}>{s.text}</span>
              ) : (
                <span key={i} className={varClass[s.status]}>
                  {s.text}
                </span>
              ),
            )}
          </span>
        </div>
      )}
      <input
        {...rest}
        aria-label={label}
        title={
          unknown.length > 0
            ? `Undefined: ${unknown.map((s) => (s.kind === 'var' ? s.name : '')).join(', ')}`
            : rest.title
        }
        value={value}
        spellCheck={false}
        autoComplete="off"
        onChange={(e) => {
          onChange(e.target.value);
          sync(e.target);
        }}
        onScroll={(e) => {
          sync(e.currentTarget);
        }}
        onSelect={(e) => {
          sync(e.currentTarget);
        }}
        className={`${className} relative ${
          highlighted ? 'bg-transparent text-transparent caret-zinc-900 dark:caret-zinc-100' : ''
        }`}
      />
    </div>
  );
}
