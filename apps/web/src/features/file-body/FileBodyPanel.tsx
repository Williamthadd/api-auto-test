import { useEffect, useMemo, useRef, type ReactNode } from 'react';
import type { Environment, FileScript, RequestSpec } from '../../api/types';
import { Alert, Button } from '../../components/ui';
import { composeUrl } from '../../lib/url';
import { methodClass } from '../requests/methods';
import { FILE_BODY_METHODS } from '../requests/requestSpec';
import { UnknownVariables } from '../requests/UnknownVariables';
import { FileSection } from './FileSection';
import { RequestsSection } from './RequestsSection';
import { ScriptSection } from './ScriptSection';
import { generate, useFileSession } from './session';

const NEW_SCRIPT: FileScript = { language: 'python', source: '' };

/**
 * "From file": a spreadsheet goes through the user's script, which makes the JSON bodies
 * of one or more requests. Everything else about the request (URL, headers, auth, checks)
 * is the request itself, with its unsaved changes.
 */
export function FileBodyPanel({
  requestId,
  workspaceId,
  spec,
  onChange,
  readOnly,
  modKey,
  environmentId,
  environment,
}: {
  requestId: number;
  workspaceId: number;
  spec: RequestSpec;
  onChange: (patch: Partial<RequestSpec>) => void;
  readOnly: boolean;
  modKey: string;
  environmentId: number | null;
  environment: Environment | undefined;
}) {
  const session = useFileSession(requestId);
  const script = spec.fileScript ?? NEW_SCRIPT;
  const { generated, table, sending } = session;
  const isRest = spec.protocol === 'rest';
  const usable = isRest && FILE_BODY_METHODS.includes(spec.method);

  const url = composeUrl(spec.url, spec.queryParams);
  const known = useMemo(
    () => new Set((environment?.variables ?? []).map((v) => v.key)),
    [environment],
  );

  const scriptStep = useRef<HTMLDivElement>(null);
  const requestsStep = useRef<HTMLDivElement>(null);
  const run = () => {
    if (!table || script.source.trim() === '') return;
    void generate(requestId, script).then((outcome) => {
      // What came out is often below the visible part of the page.
      if (outcome === 'made') requestsStep.current?.scrollIntoView({ block: 'start' });
      if (outcome === 'failed') scriptStep.current?.scrollIntoView({ block: 'end' });
    });
  };
  const latest = useRef(run);
  useEffect(() => {
    latest.current = run;
  });
  // Ctrl/⌘+Enter runs the script here. Sending many requests always takes a click.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') latest.current();
    };
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('keydown', onKey);
    };
  }, []);

  if (!isRest) {
    return (
      <Alert tone="info" className="m-4">
        Only REST requests can take their body from a file.
      </Alert>
    );
  }

  const outdated =
    generated !== null &&
    (generated.table !== table ||
      generated.script.source !== script.source ||
      generated.script.language !== script.language);

  return (
    <div className="mx-auto flex max-w-6xl flex-col gap-6 px-4 py-4">
      <div className="flex flex-col gap-2 text-sm">
        <p className="text-zinc-600 dark:text-zinc-400">
          Turn the rows of a spreadsheet into JSON bodies with your own script, look at them, and
          send each one with this request. Its URL, headers, auth and checks are used; its own body
          is not.
        </p>
        <p className="font-mono text-[13px] break-all">
          <span className={`font-bold ${methodClass(spec.method)}`}>{spec.method}</span> {url}
        </p>
        <div className="-mx-4">
          <UnknownVariables url={url} known={known} hasEnvironment={environment !== undefined} />
        </div>
        {!usable && (
          <Alert tone="warn" className="flex flex-wrap items-center gap-3">
            <span>
              This request is a {spec.method}. Bodies from a file are sent with POST, PUT or PATCH.
            </span>
            {!readOnly &&
              FILE_BODY_METHODS.map((method) => (
                <Button
                  key={method}
                  size="sm"
                  onClick={() => {
                    onChange({ method });
                  }}
                >
                  Use {method}
                </Button>
              ))}
          </Alert>
        )}
      </div>
      <Step n={1} title="File">
        <FileSection requestId={requestId} session={session} busy={sending !== null} />
      </Step>
      <div ref={scriptStep} className="scroll-mb-4">
        <Step n={2} title="Script">
          <ScriptSection
            requestId={requestId}
            session={session}
            script={script}
            readOnly={readOnly}
            modKey={modKey}
            onChange={(fileScript) => {
              // An empty script is no script, so opening this view does not change the request.
              const none = fileScript.source === '' && fileScript.language === NEW_SCRIPT.language;
              onChange({ fileScript: none ? null : fileScript });
            }}
            onGenerate={run}
          />
        </Step>
      </div>
      <div ref={requestsStep} className="scroll-mt-4">
        <Step n={3} title="Requests">
          {generated && !generated.error ? (
            <RequestsSection
              requestId={requestId}
              workspaceId={workspaceId}
              session={session}
              generated={generated}
              outdated={outdated}
              spec={spec}
              environmentId={environmentId}
              environment={environment}
              canSend={usable && !readOnly}
            />
          ) : (
            <p className="text-sm text-zinc-500">
              The generated requests appear here. You can look at each one before anything is sent.
            </p>
          )}
        </Step>
      </div>
    </div>
  );
}

function Step({ n, title, children }: { n: number; title: string; children: ReactNode }) {
  return (
    <section aria-label={title} className="flex flex-col gap-3">
      <h3 className="flex items-center gap-2 font-semibold">
        <span
          aria-hidden="true"
          className="flex size-6 items-center justify-center rounded-full bg-zinc-200 text-xs dark:bg-zinc-800"
        >
          {n}
        </span>
        {title}
      </h3>
      {children}
    </section>
  );
}
