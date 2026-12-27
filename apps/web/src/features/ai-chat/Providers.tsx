import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import {
  cancelAiLogin,
  connectAiProvider,
  disconnectAiProvider,
  startAiLogin,
} from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { AiProvider } from '../../api/types';
import { Alert, Badge, Button, ErrorAlert, ExternalLink, Field, Input } from '../../components/ui';
import { formatDateTime } from '../../lib/format';

interface About {
  /** What it is and who pays. */
  text: string;
  /** Where the person creates a key. */
  keysAt?: string;
  /** The text of the button to log in, and what the login leaves behind. */
  login?: { button: string; note?: string };
}

const about: Record<string, About> = {
  claude: {
    text: 'Paid by use, from your Claude Console account. A Claude subscription does not include it.',
    keysAt: 'https://platform.claude.com/settings/keys',
  },
  chatgpt: {
    text: 'Uses your ChatGPT plan or credits.',
    login: { button: 'Continue with ChatGPT' },
  },
  openai: {
    text: 'Paid by use, from your OpenAI Platform account. A ChatGPT plan does not include it.',
    keysAt: 'https://platform.openai.com/api-keys',
  },
  openrouter: {
    text: 'Models of many companies, paid by use from your OpenRouter credits.',
    keysAt: 'https://openrouter.ai/keys',
    login: {
      button: 'Log in with OpenRouter',
      note: 'The login creates a key in your OpenRouter account. It stays there until you delete it.',
    },
  },
};

/** Connects the AI providers, and disconnects them. */
export function Providers({ providers }: { providers: readonly AiProvider[] }) {
  return (
    <div className="flex flex-col gap-3 p-3">
      <p className="text-sm text-zinc-600 dark:text-zinc-400">
        Choose who answers in the chat. Your messages and the saved requests that the AI reads are
        sent to that provider. Passwords and tokens in requests are hidden from it, as far as the
        app can recognize them.
      </p>
      {providers.map((p) => (
        <Provider key={p.id} provider={p} />
      ))}
    </div>
  );
}

function Provider({ provider: p }: { provider: AiProvider }) {
  const qc = useQueryClient();
  const disconnect = useMutation({
    mutationFn: () => disconnectAiProvider(p.id),
    onSettled: () => qc.invalidateQueries({ queryKey: qk.aiProviders }),
  });
  const info = about[p.id];
  const both = p.methods.length > 1;

  return (
    <section
      aria-label={p.name}
      className="flex flex-col gap-2 rounded-lg border border-zinc-200 p-3 dark:border-zinc-800"
    >
      <header className="flex items-center justify-between gap-2">
        <h3 className="text-sm font-semibold">{p.name}</h3>
        {p.connection && <Badge tone="ok">Connected</Badge>}
      </header>
      {info && <p className="text-xs text-zinc-500">{info.text}</p>}
      {p.connection ? (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="text-xs text-zinc-500">
            {p.connection.account ||
              (p.connection.method === 'login' ? 'Logged in' : 'With an API key')}
            , since {formatDateTime(p.connection.connectedAt)}
          </p>
          <Button
            size="sm"
            disabled={disconnect.isPending}
            onClick={() => {
              if (window.confirm(disconnectQuestion(p))) disconnect.mutate();
            }}
          >
            Disconnect
          </Button>
        </div>
      ) : (
        <>
          {p.methods.includes('login') && <Login provider={p} />}
          {both && <p className="text-xs text-zinc-500">Or with a key:</p>}
          {p.methods.includes('key') && <KeyForm provider={p} />}
        </>
      )}
      {disconnect.error && <ErrorAlert error={disconnect.error} />}
      {!p.connection && disconnect.data === false && (
        <Alert tone="warn">
          {p.name} is disconnected here, but {p.name} could not be told. To end the login there too,
          remove Bichon Test in the settings of {p.name}.
        </Alert>
      )}
    </section>
  );
}

function disconnectQuestion(p: AiProvider): string {
  if (p.connection?.method !== 'login') return `Disconnect ${p.name}? The stored key is deleted.`;
  const question = `Disconnect ${p.name}? You have to log in again to use it.`;
  return p.id === 'openrouter'
    ? `${question} The key that the login created stays valid until you delete it at OpenRouter.`
    : question;
}

/** The login at the website of the provider, in a window of its own. */
function Login({ provider: p }: { provider: AiProvider }) {
  const qc = useQueryClient();
  const refresh = () => qc.invalidateQueries({ queryKey: qk.aiProviders });
  const start = useMutation({
    mutationFn: async ({ page, another }: { page: Window | null; another: boolean }) => {
      const url = await startAiLogin(p.id, another);
      page?.location.replace(url);
      return { url, opened: page !== null };
    },
    onError: (_, { page }) => page?.close(),
    onSettled: refresh,
  });
  const cancel = useMutation({
    mutationFn: () => cancelAiLogin(p.id),
    onSettled: refresh,
  });
  const begin = (another: boolean) => {
    // Browsers only allow a new window right at the click, before its address is known.
    const page = window.open('', '_blank');
    // The website of the provider must not reach this page.
    if (page) page.opener = null;
    start.mutate({ page, another });
  };
  const info = about[p.id]?.login;

  if (p.login?.waiting) {
    return (
      <div role="status" className="flex flex-col items-start gap-2 text-sm">
        <p>
          {start.data?.opened === false
            ? 'Your browser did not open the login page. '
            : `Log in at ${p.name} in the other window, then come back here. `}
          {start.data && (
            <ExternalLink href={start.data.url}>
              {start.data.opened ? 'Open it again' : 'Open the login page'}
            </ExternalLink>
          )}
        </p>
        <Button
          size="sm"
          disabled={cancel.isPending}
          onClick={() => {
            cancel.mutate();
          }}
        >
          Cancel the login
        </Button>
        {cancel.error && <ErrorAlert error={cancel.error} />}
      </div>
    );
  }
  return (
    <div className="flex flex-col items-start gap-2">
      <button
        type="button"
        disabled={start.isPending}
        className="rounded-md bg-black px-3 py-1.5 text-sm font-medium text-white hover:bg-zinc-800 focus-visible:ring-2 focus-visible:ring-indigo-500 focus-visible:ring-offset-1 focus-visible:outline-none disabled:opacity-60 dark:bg-white dark:text-black dark:hover:bg-zinc-200"
        onClick={() => {
          begin(false);
        }}
      >
        {info?.button ?? `Log in with ${p.name}`}
      </button>
      {p.account !== '' && (
        <p className="text-xs text-zinc-500">
          Last used with {p.account}.{' '}
          <button
            type="button"
            disabled={start.isPending}
            className="text-indigo-600 underline focus-visible:ring-2 focus-visible:ring-indigo-500 focus-visible:outline-none dark:text-indigo-400"
            onClick={() => {
              begin(true);
            }}
          >
            Use another account
          </button>
        </p>
      )}
      {info?.note && <p className="text-xs text-zinc-500">{info.note}</p>}
      {start.error ? (
        <ErrorAlert error={start.error} />
      ) : (
        p.login?.problem && <Alert>{p.login.problem}</Alert>
      )}
    </div>
  );
}

function KeyForm({ provider: p }: { provider: AiProvider }) {
  const qc = useQueryClient();
  const [key, setKey] = useState('');
  const connect = useMutation({
    mutationFn: () => connectAiProvider(p.id, key.trim()),
    onSuccess: () => {
      setKey('');
      return qc.invalidateQueries({ queryKey: qk.aiProviders });
    },
  });
  const keysAt = about[p.id]?.keysAt;

  return (
    <form
      className="flex flex-col gap-2"
      onSubmit={(e) => {
        e.preventDefault();
        if (key.trim() !== '') connect.mutate();
      }}
    >
      <Field
        label={`${p.name} API key`}
        hint={
          <>
            Stored encrypted on this computer, and never shown again.{' '}
            {keysAt && <ExternalLink href={keysAt}>Create a key</ExternalLink>}
          </>
        }
      >
        {(id) => (
          <Input
            id={id}
            type="password"
            autoComplete="off"
            spellCheck={false}
            value={key}
            onChange={(e) => {
              setKey(e.target.value);
            }}
          />
        )}
      </Field>
      <Button
        type="submit"
        variant="primary"
        size="sm"
        className="self-start"
        disabled={key.trim() === '' || connect.isPending}
      >
        {connect.isPending ? 'Checking the key…' : 'Connect'}
      </Button>
      {connect.error && <ErrorAlert error={connect.error} />}
    </form>
  );
}
