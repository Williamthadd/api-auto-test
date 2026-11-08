import { useMutation } from '@tanstack/react-query';
import { testAuthProfile } from '../../api/endpoints';
import type { AuthProfile } from '../../api/types';
import { Button } from '../../components/ui';
import { ResponseViewer } from '../requests/ResponseViewer';
import { useCanEdit, useSelectedEnvironment } from '../workspace/hooks';
import { isAcquiredType } from './authTypes';

/**
 * "Test auth": makes the worker acquire the profile's credential once (an
 * OAuth2 token or a login) with the selected environment, and shows the
 * exchange. Every secret, including the token it obtains, arrives masked.
 * Static credentials (bearer, basic, digest, API key) have nothing to acquire.
 * Callers key this component by profile id so a result never outlives its profile.
 */
export function AuthTest({
  workspaceId,
  profile,
  disabledReason,
}: {
  workspaceId: number;
  profile: AuthProfile;
  /** Why testing is unavailable right now (for example unsaved changes). */
  disabledReason?: string;
}) {
  const { environmentId, environment } = useSelectedEnvironment(workspaceId);
  const canEdit = useCanEdit();
  const test = useMutation({
    mutationFn: () => testAuthProfile(workspaceId, profile.id, environmentId),
  });

  if (!isAcquiredType(profile.type)) {
    return (
      <p className="text-sm text-zinc-500">
        These credentials are static, so there is nothing to acquire. Use <strong>Send</strong> on a
        request to try them.
      </p>
    );
  }
  const blocked =
    disabledReason ?? (canEdit ? undefined : 'You need the editor role to test auth.');

  return (
    <section aria-label="Test auth" className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-3">
        <Button
          disabled={test.isPending || blocked !== undefined}
          onClick={() => {
            test.mutate();
          }}
        >
          {test.isPending ? 'Testing…' : 'Test auth'}
        </Button>
        <span className="text-xs text-zinc-500">
          {blocked ??
            `Requests the token or logs in once, using the ${environment ? `“${environment.name}”` : 'selected'} environment.`}
        </span>
      </div>
      {(test.isPending || test.isSuccess || test.isError) && (
        <div className="rounded-lg border border-zinc-200 dark:border-zinc-800">
          <ResponseViewer result={test.data} pending={test.isPending} error={test.error} />
        </div>
      )}
    </section>
  );
}
