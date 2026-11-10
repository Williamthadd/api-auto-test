import { useMemo, useState } from 'react';
import type { RequestSpec } from '../../api/types';
import { Alert, Button, Field, Modal, Textarea } from '../../components/ui';
import { CurlParseError, toCurl } from '../../lib/curl';

type Copy = 'idle' | 'done' | 'failed';

/** Shows a request as a cURL command, with a button to copy it. */
export function CurlExportDialog({
  spec,
  authNote,
  onClose,
}: {
  spec: RequestSpec;
  /** What the command leaves out about authentication, if anything. */
  authNote?: string;
  onClose: () => void;
}) {
  const result = useMemo(() => {
    try {
      return { ok: true as const, ...toCurl(spec) };
    } catch (e) {
      if (e instanceof CurlParseError) return { ok: false as const, message: e.message };
      throw e;
    }
  }, [spec]);
  const [copy, setCopy] = useState<Copy>('idle');
  const notes = result.ok ? [...(authNote ? [authNote] : []), ...result.notes] : [];

  const doCopy = async () => {
    if (!result.ok) return;
    try {
      await navigator.clipboard.writeText(result.command);
      setCopy('done');
    } catch {
      setCopy('failed');
    }
  };

  return (
    <Modal title="Copy as cURL" onClose={onClose} wide>
      <div className="flex flex-col gap-3">
        {!result.ok ? (
          <Alert>{result.message}</Alert>
        ) : (
          <>
            <Field label="cURL command">
              {(id) => (
                <Textarea
                  id={id}
                  readOnly
                  rows={Math.min(14, result.command.split('\n').length + 1)}
                  value={result.command}
                  spellCheck={false}
                  onFocus={(e) => {
                    e.currentTarget.select();
                  }}
                />
              )}
            </Field>
            {notes.length > 0 && (
              <Alert tone="info">
                <ul className="list-disc pl-4">
                  {notes.map((n) => (
                    <li key={n}>{n}</li>
                  ))}
                </ul>
              </Alert>
            )}
            <p role="status" className="min-h-5 text-sm text-zinc-600 dark:text-zinc-400">
              {copy === 'done' && 'Copied to the clipboard.'}
              {copy === 'failed' &&
                'The browser did not allow copying. Select the command and copy it with Ctrl/⌘+C.'}
            </p>
          </>
        )}
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Close</Button>
          {result.ok && (
            <Button variant="primary" onClick={() => void doCopy()}>
              Copy
            </Button>
          )}
        </div>
      </div>
    </Modal>
  );
}
