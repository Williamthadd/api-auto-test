import { useState } from 'react';
import type { Check, Protocol } from '../../api/types';
import { Button, Input, Select } from '../../components/ui';
import { CHECK_TYPES, describeCheck, newCheck, parseStatusList } from './requestSpec';

const small = 'w-24';

/** Text field that keeps what you type and reports a parsed value only when valid. */
function ParsedInput({
  label,
  initial,
  parse,
  onValue,
  readOnly,
  className = '',
  error,
}: {
  label: string;
  initial: string;
  parse: (text: string) => { ok: true; value: unknown } | { ok: false };
  onValue: (v: unknown) => void;
  readOnly: boolean;
  className?: string;
  error: string;
}) {
  const [text, setText] = useState(initial);
  const valid = parse(text).ok;
  return (
    <span className="flex flex-col">
      <Input
        aria-label={label}
        aria-invalid={!valid}
        value={text}
        readOnly={readOnly}
        className={className}
        onChange={(e) => {
          setText(e.target.value);
          const r = parse(e.target.value);
          if (r.ok) onValue(r.value);
        }}
      />
      {!valid && <span className="text-xs text-red-600 dark:text-red-400">{error}</span>}
    </span>
  );
}

function CheckFields({
  check,
  n,
  onChange,
  readOnly,
}: {
  check: Check;
  n: string;
  onChange: (c: Check) => void;
  readOnly: boolean;
}) {
  const num = (field: keyof Check, label: string) => (
    <Input
      aria-label={`Check ${n} ${label}`}
      type="number"
      className={small}
      value={typeof check[field] === 'number' ? check[field] : ''}
      readOnly={readOnly}
      onChange={(e) => {
        onChange({ ...check, [field]: Number(e.target.value) });
      }}
    />
  );
  switch (check.type) {
    case 'status_range':
      return (
        <span className="flex items-center gap-2 text-sm">
          {num('min', 'minimum status')} to {num('max', 'maximum status')}
        </span>
      );
    case 'status_in':
      return (
        <ParsedInput
          label={`Check ${n} status codes`}
          initial={(check.statuses ?? []).join(', ')}
          readOnly={readOnly}
          className="w-48"
          error="Use 3-digit status codes, e.g. 200, 201"
          parse={(t) => {
            const v = parseStatusList(t);
            return v ? { ok: true, value: v } : { ok: false };
          }}
          onValue={(v) => {
            onChange({ ...check, statuses: v as number[] });
          }}
        />
      );
    case 'response_time_lt':
      return (
        <span className="flex items-center gap-2 text-sm">{num('maxMs', 'milliseconds')} ms</span>
      );
    case 'body_contains':
      return (
        <Input
          aria-label={`Check ${n} text`}
          className="min-w-48 flex-1"
          value={check.contains ?? ''}
          readOnly={readOnly}
          onChange={(e) => {
            onChange({ ...check, contains: e.target.value });
          }}
        />
      );
    case 'jsonpath_equals':
      return (
        <span className="flex flex-1 flex-wrap items-start gap-2">
          <Input
            aria-label={`Check ${n} JSONPath`}
            className="w-56 font-mono"
            value={check.path ?? ''}
            placeholder="$.data.id"
            readOnly={readOnly}
            onChange={(e) => {
              onChange({ ...check, path: e.target.value });
            }}
          />
          <span className="pt-1.5 text-sm">equals</span>
          <ParsedInput
            label={`Check ${n} expected JSON value`}
            initial={
              check.equals === undefined || check.equals === '' ? '' : JSON.stringify(check.equals)
            }
            readOnly={readOnly}
            className="w-48 font-mono"
            error='A JSON value, e.g. 42, "ok", true or {"a":1}'
            parse={(t) => {
              try {
                return { ok: true, value: JSON.parse(t) as unknown };
              } catch {
                return { ok: false };
              }
            }}
            onValue={(v) => {
              onChange({ ...check, equals: v });
            }}
          />
        </span>
      );
    default:
      return <span className="text-sm text-zinc-500">{describeCheck(check)}</span>;
  }
}

/**
 * Response checks evaluated on every response (debug Send and load runs).
 * With no checks, the engine checks that the status is 2xx.
 */
export function ChecksEditor({
  checks,
  onChange,
  readOnly,
  protocol,
}: {
  checks: Check[];
  onChange: (checks: Check[]) => void;
  readOnly: boolean;
  protocol: Protocol;
}) {
  const types: readonly { type: string; label: string }[] =
    protocol === 'graphql'
      ? [...CHECK_TYPES, { type: 'graphql_no_errors', label: 'No GraphQL errors' }]
      : CHECK_TYPES;
  return (
    <div className="flex flex-col gap-3">
      {checks.length === 0 && (
        <p className="text-sm text-zinc-500">
          No checks: every response is checked for a 2xx status
          {protocol === 'graphql' ? ' and an empty "errors" list' : ''}.
        </p>
      )}
      {checks.map((c, i) => {
        const n = String(i + 1);
        return (
          <div
            // Remount when the type changes so local text state starts fresh.
            key={`${String(i)}-${c.type}`}
            className="flex flex-wrap items-start gap-2 border-t border-zinc-200 pt-3 dark:border-zinc-800"
          >
            <Select
              aria-label={`Check ${n} type`}
              className="w-52"
              value={c.type}
              disabled={readOnly}
              onChange={(e) => {
                onChange(checks.map((x, j) => (j === i ? newCheck(e.target.value) : x)));
              }}
            >
              {types.map((t) => (
                <option key={t.type} value={t.type}>
                  {t.label}
                </option>
              ))}
            </Select>
            <CheckFields
              check={c}
              n={n}
              readOnly={readOnly}
              onChange={(next) => {
                onChange(checks.map((x, j) => (j === i ? next : x)));
              }}
            />
            {!readOnly && (
              <Button
                variant="ghost"
                size="sm"
                aria-label={`Remove check ${n}`}
                onClick={() => {
                  onChange(checks.filter((_, j) => j !== i));
                }}
              >
                ✕
              </Button>
            )}
          </div>
        );
      })}
      {!readOnly && (
        <div>
          <Button
            size="sm"
            onClick={() => {
              onChange([...checks, newCheck('status_range')]);
            }}
          >
            Add check
          </Button>
        </div>
      )}
    </div>
  );
}
