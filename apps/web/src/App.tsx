import { BrowserRouter, Route, Routes } from 'react-router';
import { Alert } from './components/ui';
import { FlowPage } from './features/flows/FlowPage';
import { FlowsPage } from './features/flows/FlowsPage';
import { RequestPage } from './features/requests/RequestPage';
import { RunPage } from './features/runs/RunPage';
import { RunsPage } from './features/runs/RunsPage';
import { AiActivityPage } from './features/ai-activity/AiActivityPage';
import { AppShell } from './features/shell/AppShell';
import { RootRedirect, WorkspaceHome } from './features/shell/WorkspaceHome';

export function AppRoutes() {
  return (
    <Routes>
      <Route path="/" element={<RootRedirect />} />
      <Route path="/w/:workspaceId" element={<AppShell />}>
        <Route index element={<WorkspaceHome />} />
        <Route path="r/:requestId" element={<RequestPage mode="edit" />} />
        <Route path="r/:requestId/load" element={<RequestPage mode="load" />} />
        <Route path="r/:requestId/file" element={<RequestPage mode="file" />} />
        <Route path="runs" element={<RunsPage />} />
        <Route path="runs/:runId" element={<RunPage />} />
        <Route path="flows" element={<FlowsPage />} />
        <Route path="flows/:flowId" element={<FlowPage />} />
        <Route path="ai-activity" element={<AiActivityPage />} />
      </Route>
      <Route
        path="*"
        element={
          <Alert className="m-10">
            Page not found.{' '}
            <a href="/" className="underline">
              Home
            </a>
          </Alert>
        }
      />
    </Routes>
  );
}

export function App() {
  return (
    <BrowserRouter>
      <AppRoutes />
    </BrowserRouter>
  );
}
