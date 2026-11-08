import { useId, useState } from 'react';
import type { BodyType, FormField, KV, RequestSpec } from '../../api/types';
import { Alert, Button, Textarea } from '../../components/ui';
import { formatBytes, isJSON, prettyBody } from '../../lib/format';
import { KeyValueEditor } from './KeyValueEditor';

/**
 * Body types and the Content-Type the engine sends with them (k6/engine/protocols/rest.js).
 * Raw sends no Content-Type of its own; a header you set yourself always wins.
 */
const BODY_TYPES: { id: BodyType; label: string; contentType?: string }[] = [
  { id: 'none', label: 'None' },
  { id: 'json', label: 'JSON', contentType: 'application/json' },
  { id: 'raw', label: 'Raw' },
  {
    id: 'form_urlencoded',
    label: 'Form URL-encoded',
    contentType: 'application/x-www-form-urlencoded',
  },
  { id: 'multipart', label: 'Multipart', contentType: 'multipart/form-data' },
  { id: 'binary', label: 'Binary', contentType: 'application/octet-stream' },
];

/** Same limit as MAX_STORED_BODY_BYTES on the server (1 MiB). */
const MAX_FILE_BYTES = 1 << 20;

function readBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onerror = () => {
      reject(r.error ?? new Error('could not read the file'));
    };
    r.onload = () => {
      const url = typeof r.result === 'string' ? r.result : '';
      resolve(url.slice(url.indexOf(',') + 1));
    };
    r.readAsDataURL(file);
  });
}

function textFields(form: FormField[]): KV[] {
  return form.map((f) => ({ key: f.key, value: f.value ?? '', enabled: f.enabled }));
}

export function BodyEditor({
  spec,
  onChange,
  readOnly,
  knownVariables,
}: {
  spec: RequestSpec;
  onChange: (patch: Partial<RequestSpec>) => void;
  readOnly: boolean;
  knownVariables: ReadonlySet<string>;
}) {
  const groupId = useId();
  const [fileError, setFileError] = useState<string | null>(null);
  const body = spec.body ?? '';
  const jsonInvalid =
    spec.bodyType === 'json' && body.trim() !== '' && !isJSON(body.replace(/\{\{[^{}]*\}\}/g, '0'));

  const pickFile = async (file: File | undefined, apply: (b64: string) => void) => {
    setFileError(null);
    if (!file) return;
    if (file.size > MAX_FILE_BYTES) {
      setFileError(
        `${file.name} is ${formatBytes(file.size)}; the limit is ${formatBytes(MAX_FILE_BYTES)}.`,
      );
      return;
    }
    try {
      apply(await readBase64(file));
    } catch (e) {
      setFileError(e instanceof Error ? e.message : 'could not read the file');
    }
  };

  return (
    <div className="flex flex-col gap-3">
      <fieldset className="flex flex-wrap gap-x-4 gap-y-1">
        <legend className="sr-only">Body type</legend>
        {BODY_TYPES.map((t) => (
          <label key={t.id} className="inline-flex items-center gap-1.5 text-sm">
            <input
              type="radio"
              name={`${groupId}-body-type`}
              value={t.id}
              checked={spec.bodyType === t.id}
              disabled={readOnly}
              onChange={() => {
                // Binary bodies are base64 and text bodies are not: never carry one into the other.
                const keep = t.id !== 'none' && t.id !== 'binary' && spec.bodyType !== 'binary';
                onChange({
                  bodyType: t.id,
                  body: keep ? spec.body : null,
                  // URL-encoded forms carry text fields only.
                  form:
                    t.id === 'form_urlencoded'
                      ? spec.form.filter((f) => f.type === 'text')
                      : spec.form,
                });
              }}
            />
            {t.label}
          </label>
        ))}
      </fieldset>
      {BODY_TYPES.find((t) => t.id === spec.bodyType)?.contentType && (
        <p className="text-xs text-zinc-500" data-testid="body-content-type">
          Sent with{' '}
          <code className="font-mono">
            Content-Type: {BODY_TYPES.find((t) => t.id === spec.bodyType)?.contentType}
          </code>
          {spec.bodyType === 'multipart' && ' (with the boundary k6 generates)'}
        </p>
      )}

      {(spec.bodyType === 'json' || spec.bodyType === 'raw') && (
        <>
          <Textarea
            aria-label="Request body"
            rows={12}
            value={body}
            readOnly={readOnly}
            spellCheck={false}
            placeholder={spec.bodyType === 'json' ? '{\n  "name": "{{name}}"\n}' : ''}
            onChange={(e) => {
              onChange({ body: e.target.value });
            }}
          />
          <div className="flex items-center justify-between gap-2 text-xs text-zinc-500">
            <span>
              {'{{variables}}'} are substituted verbatim before sending.
              {jsonInvalid && (
                <span className="ml-2 text-amber-700 dark:text-amber-400">
                  This does not look like valid JSON.
                </span>
              )}
            </span>
            {spec.bodyType === 'json' && !readOnly && (
              <Button
                size="sm"
                variant="ghost"
                disabled={!isJSON(body)}
                onClick={() => {
                  onChange({ body: prettyBody(body) });
                }}
              >
                Format JSON
              </Button>
            )}
          </div>
        </>
      )}

      {spec.bodyType === 'form_urlencoded' && (
        <KeyValueEditor
          label="Form fields"
          rows={textFields(spec.form)}
          readOnly={readOnly}
          knownVariables={knownVariables}
          onChange={(rows) => {
            onChange({ form: rows.map((r) => ({ ...r, type: 'text' as const })) });
          }}
        />
      )}

      {spec.bodyType === 'multipart' && (
        <MultipartEditor
          form={spec.form}
          readOnly={readOnly}
          onChange={(form) => {
            onChange({ form });
          }}
          onPick={pickFile}
        />
      )}

      {spec.bodyType === 'binary' && (
        <div className="flex flex-col gap-2 text-sm">
          <label className="inline-flex items-center gap-2">
            <span>File</span>
            <input
              type="file"
              disabled={readOnly}
              onChange={(e) => {
                void pickFile(e.target.files?.[0], (b64) => {
                  onChange({ body: b64 });
                });
              }}
            />
          </label>
          <p className="text-zinc-500">
            {spec.body
              ? `${formatBytes(Math.floor((spec.body.length * 3) / 4))} stored (base64).`
              : 'No file chosen.'}
          </p>
        </div>
      )}

      {fileError && <Alert>{fileError}</Alert>}
    </div>
  );
}

function MultipartEditor({
  form,
  onChange,
  onPick,
  readOnly,
}: {
  form: FormField[];
  onChange: (form: FormField[]) => void;
  onPick: (file: File | undefined, apply: (b64: string) => void) => Promise<void>;
  readOnly: boolean;
}) {
  const set = (i: number, patch: Partial<FormField>) => {
    onChange(form.map((f, j) => (j === i ? { ...f, ...patch } : f)));
  };
  return (
    <div className="flex flex-col gap-2">
      {form.map((f, i) => {
        const n = String(i + 1);
        return (
          <div
            key={i}
            className="flex flex-wrap items-center gap-2 border-t border-zinc-200 pt-2 dark:border-zinc-800"
          >
            <input
              type="checkbox"
              aria-label={`Part ${n} enabled`}
              checked={f.enabled}
              disabled={readOnly}
              onChange={(e) => {
                set(i, { enabled: e.target.checked });
              }}
            />
            <input
              aria-label={`Part ${n} name`}
              value={f.key}
              placeholder="name"
              readOnly={readOnly}
              onChange={(e) => {
                set(i, { key: e.target.value });
              }}
              className="w-40 rounded border border-zinc-300 bg-transparent px-2 py-1 font-mono text-[13px] dark:border-zinc-700"
            />
            <select
              aria-label={`Part ${n} type`}
              value={f.type}
              disabled={readOnly}
              onChange={(e) => {
                const type = e.target.value === 'file' ? 'file' : 'text';
                set(
                  i,
                  type === 'file' ? { type, value: '' } : { type, contentBase64: '', fileName: '' },
                );
              }}
              className="rounded border border-zinc-300 bg-transparent px-2 py-1 text-sm dark:border-zinc-700"
            >
              <option value="text">Text</option>
              <option value="file">File</option>
            </select>
            {f.type === 'text' ? (
              <input
                aria-label={`Part ${n} value`}
                value={f.value ?? ''}
                readOnly={readOnly}
                onChange={(e) => {
                  set(i, { value: e.target.value });
                }}
                className="min-w-40 flex-1 rounded border border-zinc-300 bg-transparent px-2 py-1 font-mono text-[13px] dark:border-zinc-700"
              />
            ) : (
              <span className="flex flex-1 items-center gap-2 text-sm">
                <input
                  type="file"
                  aria-label={`Part ${n} file`}
                  disabled={readOnly}
                  onChange={(e) => {
                    const file = e.target.files?.[0];
                    void onPick(file, (b64) => {
                      set(i, {
                        contentBase64: b64,
                        fileName: file?.name ?? 'file',
                        contentType:
                          file && file.type !== '' ? file.type : 'application/octet-stream',
                      });
                    });
                  }}
                />
                {f.fileName && <span className="text-zinc-500">{f.fileName}</span>}
              </span>
            )}
            {!readOnly && (
              <Button
                variant="ghost"
                size="sm"
                aria-label={`Remove part ${n}`}
                onClick={() => {
                  onChange(form.filter((_, j) => j !== i));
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
              onChange([...form, { key: '', type: 'text', value: '', enabled: true }]);
            }}
          >
            Add part
          </Button>
        </div>
      )}
    </div>
  );
}
