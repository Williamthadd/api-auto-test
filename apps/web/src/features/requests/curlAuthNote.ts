import type { AuthProfile, Collection, RequestSpec } from '../../api/types';

/**
 * Says which auth profile a copied cURL command leaves out, or undefined when the request uses
 * none. `folders` is the request's folder chain, outermost first (for inherited auth).
 */
export function curlAuthNote(
  spec: RequestSpec,
  profiles: readonly AuthProfile[],
  folders: readonly Collection[],
): string | undefined {
  let profileId: number | null = null;
  let from = '';
  if (spec.authMode === 'profile') {
    profileId = spec.authProfileId;
  } else if (spec.authMode === 'inherit') {
    const folder = [...folders].reverse().find((c) => c.authProfileId !== null);
    profileId = folder?.authProfileId ?? null;
    from = folder ? ` (inherited from the folder “${folder.name}”)` : '';
  }
  if (profileId === null) return undefined;
  const name = profiles.find((p) => p.id === profileId)?.name ?? 'its auth profile';
  return `Authentication from the auth profile “${name}”${from} is not included: its secrets stay on the server. Add the header or -u to the command yourself if you need it.`;
}
