import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useMemo, useState } from 'react';
import { useNavigate } from 'react-router';
import { createCollection, createRequest, fetchRequest, updateRequest } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import {
  Alert,
  Button,
  ErrorAlert,
  Field,
  Input,
  Modal,
  Select,
  Textarea,
} from '../../components/ui';
import {
  CurlParseError,
  applyCurl,
  describeImport,
  parseCurl,
  type CurlImport,
} from '../../lib/curl';
import { buildTree, type FolderNode } from '../../lib/tree';
import { methodClass } from '../requests/methods';
import { cleanSpec, newRequestSpec, specOf } from '../requests/requestSpec';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { useTree } from '../workspace/hooks';

/** Folder choice that creates a new top-level folder for the import. */
const NEW_FOLDER = 'new';
const NEW_FOLDER_NAME = 'Imported';

/** Every folder with its full path ("API / Users"), in tree order. */
function folderOptions(roots: FolderNode[]): { id: number; label: string }[] {
  const out: { id: number; label: string }[] = [];
  const walk = (node: FolderNode, prefix: string) => {
    const label = prefix === '' ? node.collection.name : `${prefix} / ${node.collection.name}`;
    out.push({ id: node.collection.id, label });
    for (const child of node.folders) walk(child, label);
  };
  for (const root of roots) walk(root, '');
  return out;
}

type Parsed = { ok: true; imp: CurlImport } | { ok: false; message: string } | null;

function parse(text: string): Parsed {
  if (text.trim() === '') return null;
  try {
    return { ok: true, imp: parseCurl(text) };
  } catch (e) {
    if (e instanceof CurlParseError) return { ok: false, message: e.message };
    throw e;
  }
}

/**
 * Creates a request from a pasted cURL command (in `collectionId` when given), or, with
 * `replace`, replaces that request's setup with the command.
 */
export function ImportDialog({
  workspaceId,
  onClose,
  collectionId,
  replace,
}: {
  workspaceId: number;
  onClose: () => void;
  collectionId?: number;
  replace?: { id: number; name: string };
}) {
  const qc = useQueryClient();
  const clearDraft = useWorkspaceUI((s) => s.clearDraft);
  const hasDraft = useWorkspaceUI((s) => replace !== undefined && replace.id in s.drafts);
  const navigate = useNavigate();
  const tree = useTree(workspaceId);
  const folders = useMemo(
    () => (tree.data ? folderOptions(buildTree(tree.data).roots) : []),
    [tree.data],
  );
  const [text, setText] = useState('');
  // null: use the name suggested by the command.
  const [name, setName] = useState<string | null>(null);
  const [folder, setFolder] = useState(collectionId !== undefined ? String(collectionId) : '');
  const parsed = useMemo(() => parse(text), [text]);
  const imp = parsed?.ok ? parsed.imp : undefined;
  const firstFolder = folders[0];
  const folderValue = folder !== '' ? folder : firstFolder ? String(firstFolder.id) : NEW_FOLDER;
  const requestName = (name ?? imp?.name ?? '').trim();

  const m = useMutation({
    mutationFn: async () => {
      if (!imp) throw new Error('Paste a cURL command first.');
      if (replace) {
        const stored = await qc.query({
          queryKey: qk.request(workspaceId, replace.id),
          queryFn: () => fetchRequest(workspaceId, replace.id),
        });
        return updateRequest(workspaceId, replace.id, cleanSpec(applyCurl(specOf(stored), imp)));
      }
      let targetId = Number(folderValue);
      if (folderValue === NEW_FOLDER) {
        const created = await createCollection(workspaceId, null, {
          name: NEW_FOLDER_NAME,
          authProfileId: null,
          hooksScript: null,
        });
        targetId = created.id;
      }
      return createRequest(workspaceId, targetId, applyCurl(newRequestSpec(requestName), imp));
    },
    onSuccess: (r) => {
      qc.setQueryData(qk.request(workspaceId, r.id), r);
      // The stored request now holds the import: an older unsaved edit would hide it.
      if (replace) clearDraft(r.id);
      void qc.invalidateQueries({ queryKey: qk.tree(workspaceId) });
      onClose();
      void navigate(`/w/${String(workspaceId)}/r/${String(r.id)}`);
    },
  });

  return (
    <Modal
      title={replace ? `Replace “${replace.name}” with cURL` : 'Import cURL'}
      onClose={onClose}
      wide
    >
      <form
        className="flex flex-col gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          if (imp && (replace || requestName !== '')) m.mutate();
        }}
      >
        <p className="text-sm text-zinc-600 dark:text-zinc-400">
          Paste a cURL command, for example from your browser&apos;s developer tools (
          <em>Copy as cURL</em>), from API documentation or from <strong>cURL</strong> on another
          request.{' '}
          {replace
            ? 'Its URL, method, headers, cookies, body and options replace those of this request and are saved; the name, folder, checks, auth and scripts stay.'
            : 'Its URL, method, headers, cookies, body and options become a new request.'}
        </p>
        {replace && hasDraft && (
          <Alert tone="warn">This request has unsaved changes. Replacing it discards them.</Alert>
        )}
        <Field label="cURL command">
          {(id) => (
            <Textarea
              id={id}
              rows={8}
              value={text}
              spellCheck={false}
              placeholder="curl https://api.example.com/items -H 'Accept: application/json'"
              onChange={(e) => {
                setText(e.target.value);
              }}
            />
          )}
        </Field>

        {parsed && !parsed.ok && <Alert>{parsed.message}</Alert>}
        {imp && (
          <section
            aria-label="Import preview"
            className="flex flex-col gap-1 rounded-md border border-zinc-200 p-3 text-sm dark:border-zinc-800"
          >
            <p className="font-mono text-[13px] break-all">
              <span className={`font-semibold ${methodClass(imp.method)}`}>{imp.method}</span>{' '}
              {imp.url}
            </p>
            <p className="text-zinc-600 dark:text-zinc-400">{describeImport(imp)}</p>
          </section>
        )}
        {imp && imp.warnings.length > 0 && (
          <Alert tone="warn">
            <ul className="list-disc pl-4">
              {imp.warnings.map((w) => (
                <li key={w}>{w}</li>
              ))}
            </ul>
          </Alert>
        )}
        {imp && !replace && (
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label="Request name">
              {(id) => (
                <Input
                  id={id}
                  value={name ?? imp.name}
                  onChange={(e) => {
                    setName(e.target.value);
                  }}
                />
              )}
            </Field>
            <Field label="Folder">
              {(id) => (
                <Select
                  id={id}
                  value={folderValue}
                  onChange={(e) => {
                    setFolder(e.target.value);
                  }}
                >
                  {folders.map((f) => (
                    <option key={f.id} value={String(f.id)}>
                      {f.label}
                    </option>
                  ))}
                  <option value={NEW_FOLDER}>New folder “{NEW_FOLDER_NAME}”</option>
                </Select>
              )}
            </Field>
          </div>
        )}

        {m.error && <ErrorAlert error={m.error} />}
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button
            type="submit"
            variant="primary"
            disabled={!imp || (!replace && requestName === '') || m.isPending}
          >
            {m.isPending ? (replace ? 'Replacing…' : 'Importing…') : replace ? 'Replace' : 'Import'}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
