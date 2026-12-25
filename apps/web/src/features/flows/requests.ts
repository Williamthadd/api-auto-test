import type { DebugResponse, RequestSpec, RequestSummary } from '../../api/types';
import { folderPath, type FolderNode, type TreeIndex } from '../../lib/tree';
import { templateVariables } from '../../lib/template';
import { jsonFieldNames, parseForDisplay } from './jsonPath';

/** Whether the request can be a step (WebSocket requests cannot, yet). */
export function canBeStep(r: RequestSummary): boolean {
  return r.protocol !== 'websocket';
}

/** Every request with the path of its folder, in sidebar order. */
export function listRequests(index: TreeIndex): { request: RequestSummary; folder: string }[] {
  const out: { request: RequestSummary; folder: string }[] = [];
  const visit = (node: FolderNode) => {
    const folder = folderPath(index, node.collection.id)
      .map((c) => c.name)
      .join(' / ');
    for (const f of node.folders) visit(f);
    for (const request of node.requests) out.push({ request, folder });
  };
  index.roots.forEach(visit);
  return out;
}

/** The requests of a folder and its sub-folders that can be steps, in sidebar order. */
export function requestsInFolder(index: TreeIndex, folderId: number): RequestSummary[] {
  const folder = index.folders.get(folderId);
  if (!folder) return [];
  const out: RequestSummary[] = [];
  const visit = (node: FolderNode) => {
    node.folders.forEach(visit);
    out.push(...node.requests);
  };
  visit(folder);
  return out.filter(canBeStep);
}

/** Names the request already has at each destination, offered while typing. */
export function destinationNames(spec: RequestSpec): {
  query: string[];
  header: string[];
  body: string[];
  variable: string[];
} {
  const keys = (rows: readonly { key: string }[]) =>
    rows.map((r) => r.key.trim()).filter((k) => k !== '' && !k.includes('{{'));
  const form = spec.bodyType === 'form_urlencoded' || spec.bodyType === 'multipart';
  const body =
    spec.protocol === 'graphql'
      ? jsonFieldNames(spec.graphql?.variables ?? '')
      : spec.bodyType === 'json'
        ? jsonFieldNames(spec.body ?? '')
        : form
          ? keys(spec.form)
          : [];
  const text = [
    spec.url,
    spec.body ?? '',
    spec.graphql?.query ?? '',
    spec.graphql?.variables ?? '',
    ...[...spec.queryParams, ...spec.headers, ...spec.cookies].map((r) => r.value),
    ...spec.form.map((f) => f.value ?? ''),
  ].join('\n');
  const unique = (names: string[]) => [...new Set(names)];
  return {
    query: unique(keys(spec.queryParams)),
    header: unique(keys(spec.headers)),
    body: unique(body),
    variable: unique(templateVariables(text)),
  };
}

/** Whether the request has a body that a value can be put into. */
export function takesBodyFields(spec: RequestSpec): boolean {
  return (
    spec.protocol === 'graphql' || ['json', 'form_urlencoded', 'multipart'].includes(spec.bodyType)
  );
}

/** Names of the cookies a response sets. */
export function cookieNames(response: DebugResponse): string[] {
  const key = Object.keys(response.headers).find((h) => h.toLowerCase() === 'set-cookie');
  const lines = key === undefined ? [] : (response.headers[key] ?? []);
  const names = lines.map((l) => l.split('=')[0]?.trim() ?? '');
  return [...new Set(names.filter((n) => n !== ''))];
}

/** The JSON body of a response, when it is JSON and complete. */
export function jsonBody(response: DebugResponse): { value: unknown } | undefined {
  if (response.bodyEncoding === 'base64' || response.bodyTruncated) return undefined;
  return parseForDisplay(response.body);
}

/** True when a GraphQL document has a mutation, which may change data on the server. */
export function hasMutation(query: string): boolean {
  const code = query
    .replace(/"""[\s\S]*?"""/g, '')
    .replace(/"(?:[^"\\\n]|\\.)*"/g, '')
    .replace(/#[^\n]*/g, '');
  return /(^|\})\s*mutation\b/.test(code);
}

/**
 * Whether sending the request may change data. A GraphQL request counts unless its query is
 * known to have no mutation.
 */
export function mayChangeData(request: RequestSummary, spec: RequestSpec | undefined): boolean {
  if (request.protocol === 'graphql')
    return spec === undefined || hasMutation(spec.graphql?.query ?? '');
  return !['GET', 'HEAD', 'OPTIONS'].includes(request.method);
}
