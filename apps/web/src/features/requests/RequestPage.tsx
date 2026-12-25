import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useMemo, useRef, useState } from 'react';
import { Link, useParams } from 'react-router';
import { ApiError } from '../../api/client';
import { fetchRequest, sendRequest, updateRequest } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { Protocol, RequestSpec, StoredRequest } from '../../api/types';
import { Alert, Button, ErrorAlert, Select, Spinner, TabList } from '../../components/ui';
import { CurlParseError, applyCurl, looksLikeCurl, parseCurl } from '../../lib/curl';
import { folderPath, buildTree } from '../../lib/tree';
import { composeUrl, splitUrl } from '../../lib/url';
import { deepEqual } from '../../lib/deepEqual';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { ResizeHandle } from '../../components/ResizeHandle';
import { RESPONSE_MIN, responseMax } from '../../lib/layout';
import { AuthProfilesDialog } from '../auth-profiles/AuthProfilesDialog';
import { FileBodyPanel } from '../file-body/FileBodyPanel';
import { LoadTestPanel } from '../load/LoadTestPanel';
import {
  useAuthProfiles,
  useCanEdit,
  useSelectedEnvironment,
  useTree,
  useWorkspaceId,
} from '../workspace/hooks';
import { autoAuthTarget, isAutoAuth } from '../auth-profiles/autoAuth';
import { AuthEditor, type InheritedAuth } from './AuthEditor';
import { BodyEditor } from './BodyEditor';
import { ChecksEditor } from './ChecksEditor';
import { CurlExportDialog } from './CurlExportDialog';
import { curlAuthNote } from './curlAuthNote';
import { KeyValueEditor } from './KeyValueEditor';
import { ProtocolEditor } from './protocols';
import { protocolTabs, type EditorTab } from './protocolTabs';
import { ResponseViewer } from './ResponseViewer';
import { ScriptsEditor } from './ScriptsEditor';
import { SettingsEditor } from './SettingsEditor';
import { FILE_BODY_METHODS, HTTP_METHODS, cleanSpec, isDirty, specOf } from './requestSpec';
import { UnknownVariables } from './UnknownVariables';
import { VariableInput } from './VariableInput';
import { methodClass } from './methods';

const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform);
const modKey = isMac ? '⌘' : 'Ctrl';

/** The views of a request: the editor, …/load (load test) and …/file (bodies from a file). */
type Mode = 'edit' | 'load' | 'file';

/** Route element for /w/:workspaceId/r/:requestId and its views. */
export function RequestPage({ mode }: { mode: Mode }) {
  const ws = useWorkspaceId();
  const { requestId: raw } = useParams();
  const requestId = raw && /^\d+$/.test(raw) ? Number(raw) : NaN;
  const q = useQuery({
    queryKey: qk.request(ws, requestId),
    queryFn: () => fetchRequest(ws, requestId),
    enabled: Number.isFinite(requestId),
    refetchOnWindowFocus: 'always',
  });
  const openTab = useWorkspaceUI((s) => s.openTab);
  const loaded = q.data !== undefined;
  useEffect(() => {
    if (loaded) openTab(ws, requestId);
  }, [loaded, ws, requestId, openTab]);

  if (!Number.isFinite(requestId)) return <Alert className="m-6">Unknown request.</Alert>;
  if (q.isPending) {
    return (
      <div className="p-6">
        <Spinner />
      </div>
    );
  }
  // A refresh that failed for another reason keeps the request on the screen.
  const deleted = q.error instanceof ApiError && q.error.status === 404;
  if (q.data === undefined || deleted) return <ErrorAlert error={q.error} className="m-6" />;
  return <RequestWorkspace key={requestId} stored={q.data} mode={mode} />;
}

function RequestWorkspace({ stored, mode }: { stored: StoredRequest; mode: Mode }) {
  const ws = useWorkspaceId();
  const qc = useQueryClient();
  const canEdit = useCanEdit();
  const readOnly = !canEdit;

  const saved = useMemo(() => specOf(stored), [stored]);
  const draft = useWorkspaceUI((s) => s.drafts[stored.id]);
  const setDraft = useWorkspaceUI((s) => s.setDraft);
  const clearDraft = useWorkspaceUI((s) => s.clearDraft);
  const lastSend = useWorkspaceUI((s) => s.lastSend[stored.id]);
  const responseHeight = useWorkspaceUI((s) => s.layout.responseHeight);
  const nudgeLayout = useWorkspaceUI((s) => s.nudgeLayout);
  const setLastSend = useWorkspaceUI((s) => s.setLastSend);
  const spec = draft ?? saved;
  const dirty = isDirty(draft, saved);

  const update = (patch: Partial<RequestSpec>) => {
    setDraft(stored.id, { ...spec, ...patch });
  };

  // What was typed in the URL bar, shown as long as it still describes the request, so
  // that "?a=" or a trailing "&" is not rewritten under the cursor.
  const [typedUrl, setTypedUrl] = useState<string | null>(null);
  const fullUrl =
    typedUrl !== null &&
    deepEqual(splitUrl(typedUrl, spec.queryParams), {
      url: spec.url,
      queryParams: spec.queryParams,
    })
      ? typedUrl
      : composeUrl(spec.url, spec.queryParams);

  const { environmentId, environment } = useSelectedEnvironment(ws);
  const known = useMemo(
    () => new Set((environment?.variables ?? []).map((v) => v.key)),
    [environment],
  );
  const treeData = useTree(ws).data;
  const profilesData = useAuthProfiles(ws).data;
  const profiles = useMemo(() => profilesData ?? [], [profilesData]);
  const inherited: InheritedAuth = useMemo(() => {
    if (!treeData) return { from: null, profile: undefined };
    const path = folderPath(buildTree(treeData), stored.collectionId).reverse();
    const from = path.find((c) => c.authProfileId !== null) ?? null;
    return { from, profile: profiles.find((p) => p.id === from?.authProfileId) };
  }, [treeData, stored.collectionId, profiles]);

  // The Auto-Auth client this request uses (its own or the folder's), if any.
  const autoAuth = useMemo(() => {
    const p =
      spec.authMode === 'profile'
        ? profiles.find((x) => x.id === spec.authProfileId)
        : spec.authMode === 'inherit'
          ? inherited.profile
          : undefined;
    return p && isAutoAuth(p.type) ? p : undefined;
  }, [spec.authMode, spec.authProfileId, profiles, inherited.profile]);
  const manualAuthorization =
    autoAuth !== undefined &&
    autoAuthTarget(autoAuth).startsWith('Authorization') &&
    spec.headers.some((h) => h.enabled && h.key.trim().toLowerCase() === 'authorization');

  // The nearest folder with a script: what runs when this request has none.
  const scriptFolder = useMemo(() => {
    if (!treeData) return null;
    const path = folderPath(buildTree(treeData), stored.collectionId).reverse();
    return path.find((c) => c.hooksScript !== null && c.hooksScript.trim() !== '') ?? null;
  }, [treeData, stored.collectionId]);

  const save = useMutation({
    mutationFn: () => updateRequest(ws, stored.id, cleanSpec(spec)),
    onSuccess: (r) => {
      qc.setQueryData(qk.request(ws, r.id), r);
      clearDraft(r.id);
      void qc.invalidateQueries({ queryKey: qk.tree(ws) });
    },
  });

  const send = useMutation({
    mutationFn: () =>
      sendRequest(ws, stored.id, {
        environmentId,
        request: cleanSpec(spec),
      }),
    onSuccess: (r) => {
      setLastSend(stored.id, r);
    },
  });

  const [tab, setTab] = useState<EditorTab>(
    spec.protocol === 'rest' ? 'params' : (protocolTabs(spec.protocol)[0] ?? 'params'),
  );
  const [profilesOpen, setProfilesOpen] = useState(false);
  const [curlOpen, setCurlOpen] = useState(false);
  // The outcome of the last cURL command pasted into the URL bar.
  const [curlNotice, setCurlNotice] = useState<{ error?: string; warnings: string[] } | null>(null);

  /** Fills the request from a pasted cURL command. Returns false for any other text. */
  const pasteCurl = (text: string): boolean => {
    if (readOnly || !looksLikeCurl(text)) return false;
    try {
      const imp = parseCurl(text);
      setDraft(stored.id, applyCurl(spec, imp));
      setCurlNotice({ warnings: imp.warnings });
    } catch (e) {
      if (!(e instanceof CurlParseError)) throw e;
      setCurlNotice({ error: e.message, warnings: [] });
    }
    return true;
  };

  const doSend = () => {
    // The file view has its own Ctrl/⌘+Enter: it must not send the request's saved body.
    if (mode !== 'file' && !send.isPending && canEdit) send.mutate();
  };
  const doSave = () => {
    if (dirty && !save.isPending && canEdit) save.mutate();
  };

  // Keyboard shortcuts: Ctrl/⌘+Enter sends, Ctrl/⌘+S saves. The ref always
  // holds the latest handlers so the listener is registered once.
  const actions = useRef({ send: doSend, save: doSave });
  useEffect(() => {
    actions.current = { send: doSend, save: doSave };
  });
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.ctrlKey || e.metaKey)) return;
      if (e.key === 'Enter') {
        e.preventDefault();
        actions.current.send();
      } else if (e.key.toLowerCase() === 's') {
        e.preventDefault();
        actions.current.save();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('keydown', onKey);
    };
  }, []);

  const base = `/w/${String(ws)}/r/${String(stored.id)}`;
  const isRest = spec.protocol === 'rest';
  const takesFile = isRest && FILE_BODY_METHODS.includes(spec.method);
  const views: { mode: Mode; to: string; label: string }[] = [
    { mode: 'edit', to: base, label: 'Request' },
    ...(takesFile || mode === 'file'
      ? [{ mode: 'file' as const, to: `${base}/file`, label: 'From file' }]
      : []),
    { mode: 'load', to: `${base}/load`, label: 'Load test' },
  ];
  const editorTabs: { id: EditorTab; label: string; count?: number }[] = [
    ...(isRest
      ? [
          { id: 'params' as const, label: 'Params', count: spec.queryParams.length },
          { id: 'headers' as const, label: 'Headers', count: spec.headers.length },
          { id: 'body' as const, label: 'Body' },
        ]
      : protocolTabs(spec.protocol).map((id) => ({
          id,
          label:
            id === 'graphql'
              ? 'Query'
              : id === 'steps'
                ? 'Steps'
                : id === 'params'
                  ? 'Params'
                  : 'Headers',
          count:
            id === 'headers'
              ? spec.headers.length
              : id === 'params'
                ? spec.queryParams.length
                : undefined,
        }))),
    { id: 'auth', label: 'Auth' },
    { id: 'scripts', label: 'Scripts' },
    { id: 'checks', label: 'Checks', count: spec.checks.length },
    { id: 'settings', label: 'Settings' },
  ];

  return (
    <div className="flex h-full min-h-0 flex-col">
      <header className="flex flex-wrap items-center gap-2 border-b border-zinc-200 px-4 py-2 dark:border-zinc-800">
        <input
          aria-label="Request name"
          value={spec.name}
          readOnly={readOnly}
          onChange={(e) => {
            update({ name: e.target.value });
          }}
          className="min-w-40 flex-1 rounded border border-transparent bg-transparent px-1.5 py-1 font-semibold hover:border-zinc-300 focus:border-indigo-500 focus:outline-none dark:hover:border-zinc-700"
        />
        {dirty && (
          <span className="flex items-center gap-1 text-xs text-amber-700 dark:text-amber-400">
            <span aria-hidden="true" className="size-2 rounded-full bg-amber-500" />
            Unsaved changes
          </span>
        )}
        <nav
          aria-label="Request view"
          className="flex rounded-md border border-zinc-200 p-0.5 text-sm dark:border-zinc-700"
        >
          {views.map((v) => (
            <Link
              key={v.mode}
              to={v.to}
              aria-current={mode === v.mode ? 'page' : undefined}
              className={`rounded px-2.5 py-1 ${mode === v.mode ? 'bg-zinc-200 font-medium dark:bg-zinc-700' : 'text-zinc-600 dark:text-zinc-400'}`}
            >
              {v.label}
            </Link>
          ))}
        </nav>
        <Button
          variant="ghost"
          disabled={spec.protocol === 'websocket'}
          title={
            spec.protocol === 'websocket'
              ? 'A WebSocket request cannot be written as a cURL command'
              : 'Copy this request (with unsaved changes) as a cURL command'
          }
          onClick={() => {
            setCurlOpen(true);
          }}
        >
          cURL
        </Button>
        {canEdit && (
          <Button onClick={doSave} disabled={!dirty || save.isPending} title={`Save (${modKey}+S)`}>
            {save.isPending ? 'Saving…' : 'Save'}
          </Button>
        )}
        {dirty && canEdit && (
          <Button
            variant="ghost"
            onClick={() => {
              clearDraft(stored.id);
            }}
          >
            Discard
          </Button>
        )}
      </header>
      {save.error && <ErrorAlert error={save.error} className="mx-4 mt-2" />}
      {readOnly && (
        <Alert tone="info" className="mx-4 mt-2">
          You have the viewer role in this workspace: requests are read-only.
        </Alert>
      )}

      {mode === 'load' ? (
        <div className="min-h-0 flex-1 overflow-y-auto">
          <LoadTestPanel requestId={stored.id} requestName={spec.name} dirty={dirty} />
        </div>
      ) : mode === 'file' ? (
        <div className="min-h-0 flex-1 overflow-y-auto">
          <FileBodyPanel
            requestId={stored.id}
            workspaceId={ws}
            spec={spec}
            onChange={update}
            readOnly={readOnly}
            modKey={modKey}
            environmentId={environmentId}
            environment={environment}
          />
        </div>
      ) : (
        <div className="flex min-h-0 flex-1 flex-col">
          <div className="flex flex-wrap items-center gap-2 px-4 pt-3">
            <Select
              aria-label="Protocol"
              className="w-32"
              value={spec.protocol}
              disabled={readOnly}
              onChange={(e) => {
                const protocol = e.target.value as Protocol;
                update(protocolDefaults(spec, protocol));
                setTab(protocol === 'rest' ? 'params' : (protocolTabs(protocol)[0] ?? 'params'));
              }}
            >
              <option value="rest">REST</option>
              <option value="graphql">GraphQL</option>
              <option value="websocket">WebSocket</option>
            </Select>
            {isRest && (
              <Select
                aria-label="Method"
                className={`w-28 font-semibold ${methodClass(spec.method)}`}
                value={spec.method}
                disabled={readOnly}
                onChange={(e) => {
                  update({ method: e.target.value });
                }}
              >
                {HTTP_METHODS.map((m) => (
                  <option key={m} value={m}>
                    {m}
                  </option>
                ))}
              </Select>
            )}
            <div className="flex min-w-60 flex-1 rounded-md border border-zinc-300 bg-white focus-within:ring-2 focus-within:ring-indigo-500 dark:border-zinc-700 dark:bg-zinc-900">
              <VariableInput
                label="URL"
                value={fullUrl}
                readOnly={readOnly}
                knownVariables={known}
                placeholder={
                  spec.protocol === 'websocket' ? 'wss://{{host}}/socket' : '{{baseUrl}}/items'
                }
                onChange={(text) => {
                  setTypedUrl(text);
                  update(splitUrl(text, spec.queryParams));
                }}
                onPaste={(e) => {
                  if (pasteCurl(e.clipboardData.getData('text'))) e.preventDefault();
                }}
                className="w-full rounded-md border border-transparent px-2.5 py-1.5 font-mono text-sm focus:outline-none"
              />
            </div>
            <Button
              variant="primary"
              onClick={doSend}
              disabled={send.isPending || !canEdit}
              title={`Send once (${modKey}+Enter)`}
            >
              {send.isPending ? 'Sending…' : 'Send'}
            </Button>
          </div>
          <UnknownVariables
            url={fullUrl}
            known={known}
            hasEnvironment={environment !== undefined}
          />
          {curlNotice && (
            <div className="px-4 pt-2">
              <Alert
                tone={
                  curlNotice.error !== undefined
                    ? 'error'
                    : curlNotice.warnings.length > 0
                      ? 'warn'
                      : 'info'
                }
                className="flex items-start justify-between gap-3"
              >
                <div>
                  {curlNotice.error !== undefined ? (
                    <p>This cURL command could not be imported: {curlNotice.error}</p>
                  ) : (
                    <>
                      <p>Imported from cURL. Review the request and save it to keep it.</p>
                      {curlNotice.warnings.length > 0 && (
                        <ul className="mt-1 list-disc pl-4">
                          {curlNotice.warnings.map((w) => (
                            <li key={w}>{w}</li>
                          ))}
                        </ul>
                      )}
                    </>
                  )}
                </div>
                <button
                  type="button"
                  aria-label="Dismiss"
                  className="shrink-0 rounded px-1 leading-none opacity-70 hover:opacity-100"
                  onClick={() => {
                    setCurlNotice(null);
                  }}
                >
                  ×
                </button>
              </Alert>
            </div>
          )}

          <div className="px-4 pt-3">
            <TabList label="Request sections" tabs={editorTabs} value={tab} onChange={setTab} />
          </div>
          <div className="flex min-h-0 flex-1 flex-col">
            <div
              role="tabpanel"
              id={`panel-Request sections-${tab}`}
              className="min-h-0 flex-1 overflow-y-auto px-4 py-3"
            >
              {tab === 'params' && (
                <KeyValueEditor
                  label="Query parameters"
                  rows={spec.queryParams}
                  readOnly={readOnly}
                  knownVariables={known}
                  onChange={(queryParams) => {
                    update({ queryParams });
                  }}
                />
              )}
              {tab === 'headers' && (
                <div className="flex flex-col gap-4">
                  {autoAuth && (
                    <Alert tone={manualAuthorization ? 'warn' : 'info'}>
                      <strong>{autoAuthTarget(autoAuth)}</strong> is added by Auto-Auth “
                      {autoAuth.name}” each time the request is sent.
                      {manualAuthorization && (
                        <>
                          {' '}
                          This request also has its own Authorization header, which Auto-Auth
                          replaces.{' '}
                          {!readOnly && (
                            <button
                              type="button"
                              className="font-medium underline underline-offset-2"
                              onClick={() => {
                                update({
                                  headers: spec.headers.filter(
                                    (h) => h.key.trim().toLowerCase() !== 'authorization',
                                  ),
                                });
                              }}
                            >
                              Remove the manual header
                            </button>
                          )}
                        </>
                      )}
                    </Alert>
                  )}
                  <KeyValueEditor
                    label="Headers"
                    rows={spec.headers}
                    readOnly={readOnly}
                    knownVariables={known}
                    onChange={(headers) => {
                      update({ headers });
                    }}
                  />
                  {isRest && (
                    <KeyValueEditor
                      label="Cookies"
                      keyPlaceholder="Cookie"
                      rows={spec.cookies}
                      readOnly={readOnly}
                      knownVariables={known}
                      onChange={(cookies) => {
                        update({ cookies });
                      }}
                    />
                  )}
                </div>
              )}
              {tab === 'body' && (
                <div className="flex flex-col gap-3">
                  <BodyEditor
                    spec={spec}
                    onChange={update}
                    readOnly={readOnly}
                    knownVariables={known}
                  />
                  {takesFile && (
                    <p className="text-sm text-zinc-500">
                      Is the data in a spreadsheet?{' '}
                      <Link
                        to={`${base}/file`}
                        className="font-medium underline underline-offset-2"
                      >
                        Make the body from a file
                      </Link>
                    </p>
                  )}
                </div>
              )}
              {(tab === 'graphql' || tab === 'steps') && (
                <ProtocolEditor
                  tab={tab}
                  spec={spec}
                  onChange={update}
                  readOnly={readOnly}
                  knownVariables={known}
                />
              )}
              {tab === 'auth' && (
                <AuthEditor
                  spec={spec}
                  onChange={update}
                  profiles={profiles}
                  inherited={inherited}
                  readOnly={readOnly}
                  onManageProfiles={() => {
                    setProfilesOpen(true);
                  }}
                />
              )}
              {tab === 'scripts' && (
                <ScriptsEditor
                  value={spec.hooksScript}
                  readOnly={readOnly}
                  requestId={stored.id}
                  environmentId={environmentId}
                  spec={spec}
                  inheritedFrom={scriptFolder}
                  onChange={(hooksScript) => {
                    update({ hooksScript });
                  }}
                />
              )}
              {tab === 'checks' && (
                <ChecksEditor
                  checks={spec.checks}
                  protocol={spec.protocol}
                  readOnly={readOnly}
                  onChange={(checks) => {
                    update({ checks });
                  }}
                />
              )}
              {tab === 'settings' && (
                <SettingsEditor spec={spec} onChange={update} readOnly={readOnly} />
              )}
            </div>
            <ResizeHandle
              axis="y"
              label="Resize response panel"
              onMove={(d) => {
                // Dragging down makes the response panel smaller.
                nudgeLayout('responseHeight', -d, RESPONSE_MIN, responseMax(window.innerHeight));
              }}
            />
            <div
              style={{ height: responseHeight }}
              className="shrink-0 overflow-y-auto border-t border-zinc-200 dark:border-zinc-800"
            >
              <ResponseViewer result={lastSend} pending={send.isPending} error={send.error} />
            </div>
          </div>
        </div>
      )}
      {curlOpen && (
        <CurlExportDialog
          spec={cleanSpec(spec)}
          authNote={curlAuthNote(
            spec,
            profiles,
            treeData ? folderPath(buildTree(treeData), stored.collectionId) : [],
          )}
          onClose={() => {
            setCurlOpen(false);
          }}
        />
      )}
      {profilesOpen && (
        <AuthProfilesDialog
          workspaceId={ws}
          onClose={() => {
            setProfilesOpen(false);
          }}
        />
      )}
    </div>
  );
}

/** Switching protocol fills in what the new protocol requires. */
function protocolDefaults(spec: RequestSpec, protocol: Protocol): Partial<RequestSpec> {
  if (protocol === spec.protocol) return {};
  if (protocol === 'graphql') {
    return {
      protocol,
      method: 'POST',
      bodyType: 'none',
      body: null,
      form: [],
      graphql: spec.graphql ?? {
        query: 'query {\n  __typename\n}',
        variables: '{}',
        operationName: '',
      },
    };
  }
  if (protocol === 'websocket') {
    return {
      protocol,
      method: 'GET',
      bodyType: 'none',
      body: null,
      form: [],
      cookies: [],
      url: spec.url.replace(/^http(s?):\/\//, 'ws$1://'),
      ws: spec.ws ?? {
        subprotocols: [],
        sessionMode: 'steps',
        steps: [
          { type: 'send', payloadType: 'text', payload: 'hello' },
          { type: 'expect', match: { type: 'contains', value: 'hello' }, timeoutMs: 5000 },
          { type: 'close' },
        ],
      },
    };
  }
  return {
    protocol,
    method: 'GET',
    url: spec.url.replace(/^ws(s?):\/\//, 'http$1://'),
    graphql: null,
    ws: null,
  };
}
