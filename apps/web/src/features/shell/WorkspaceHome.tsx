import { Navigate } from 'react-router';
import { Alert, Spinner } from '../../components/ui';
import { SystemStatus } from '../health/SystemStatus';
import { useMe } from '../workspace/hooks';
import { CreateWorkspaceDialog } from './AppShell';

/** Landing page of a workspace: getting started and system status. */
export function WorkspaceHome() {
  return (
    <div className="mx-auto flex max-w-3xl flex-col gap-6 px-4 py-8">
      <section className="flex flex-col gap-2">
        <h2 className="text-lg font-semibold">Getting started</h2>
        <ol className="list-decimal space-y-1 pl-5 text-sm text-zinc-700 dark:text-zinc-300">
          <li>
            Create an environment (⚙ next to the environment picker) with a variable such as{' '}
            <code>baseUrl = http://127.0.0.1:8090</code> (the local testbed).
          </li>
          <li>Create a folder in the sidebar, then a request inside it.</li>
          <li>
            Set the URL to <code>{'{{baseUrl}}'}/items</code> and press <strong>Send</strong>{' '}
            (Ctrl/⌘+Enter).
          </li>
          <li>
            Save it, open <strong>Load test</strong>, pick a preset and start: the live dashboard
            opens. Finished runs stay under <strong>Runs</strong>.
          </li>
          <li>
            To check several requests in one go, open <strong>Automation</strong>, drag them onto
            the canvas, connect them and press <strong>Run</strong>.
          </li>
        </ol>
      </section>
      <SystemStatus />
    </div>
  );
}

/** "/": sends you to your first workspace, or lets you create one. */
export function RootRedirect() {
  const me = useMe();
  if (me.isPending) {
    return (
      <div className="p-6">
        <Spinner />
      </div>
    );
  }
  if (me.error) {
    return (
      <div className="mx-auto flex max-w-2xl flex-col gap-4 p-10">
        <Alert>{me.error.message}</Alert>
        <SystemStatus />
      </div>
    );
  }
  const first = me.data.workspaces[0];
  if (first) return <Navigate to={`/w/${String(first.id)}`} replace />;
  return (
    <div className="mx-auto flex max-w-md flex-col gap-4 p-10">
      <h1 className="text-xl font-semibold">Create your first workspace</h1>
      <CreateWorkspaceDialog />
    </div>
  );
}
