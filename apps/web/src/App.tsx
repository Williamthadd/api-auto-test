import { ThemeSwitcher } from './components/ThemeSwitcher';
import { SystemStatus } from './features/health/SystemStatus';

export function App() {
  return (
    <div className="flex min-h-dvh flex-col">
      <header className="flex items-center justify-between gap-4 border-b border-zinc-200 px-4 py-3 dark:border-zinc-800">
        <div className="flex items-center gap-2">
          <img src="/favicon.svg" alt="" className="size-6" />
          <h1 className="text-lg font-semibold tracking-tight">API Auto Test</h1>
        </div>
        <ThemeSwitcher />
      </header>

      <main className="mx-auto w-full max-w-2xl flex-1 px-4 py-10">
        <p className="mb-6 text-zinc-600 dark:text-zinc-400">
          Design API requests and run load, stress, spike and soak tests against them with k6.
        </p>
        <SystemStatus />
      </main>
    </div>
  );
}
