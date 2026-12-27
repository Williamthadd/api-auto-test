import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { connectAiProvider, disconnectAiProvider } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { AiProvider } from '../../api/types';
import { Badge, Button, ErrorAlert, Field, Input } from '../../components/ui';
import { formatDateTime } from '../../lib/format';

/** Where a key comes from and who pays, by provider. */
const about: Record<string, { text: string; keysAt?: string }> = {
  claude: {
    text: 'Paid by use, from your Claude Console account. A Claude subscription does not include it.',
    keysAt: 'https://platform.claude.com/settings/keys',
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
  const [key, setKey] = useState('');
  const refresh = () => qc.invalidateQueries({ queryKey: qk.aiProviders });
  const connect = useMutation({
    mutationFn: () => connectAiProvider(p.id, key.trim()),
    onSuccess: () => {
      setKey('');
      return refresh();
    },
  });
  const disconnect = useMutation({
    mutationFn: () => disconnectAiProvider(p.id),
    onSettled: refresh,
  });
  const info = about[p.id];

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
            {p.connection.account || 'With an API key'}, since{' '}
            {formatDateTime(p.connection.connectedAt)}
          </p>
          <Button
            size="sm"
            disabled={disconnect.isPending}
            onClick={() => {
              if (window.confirm(`Disconnect ${p.name}? The stored key is deleted.`)) {
                disconnect.mutate();
              }
            }}
          >
            Disconnect
          </Button>
        </div>
      ) : (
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
                Stored encrypted on this computer, and never shown again.
                {info?.keysAt && (
                  <>
                    {' '}
                    <a
                      href={info.keysAt}
                      target="_blank"
                      rel="noreferrer"
                      className="text-indigo-600 underline dark:text-indigo-400"
                    >
                      Create a key
                    </a>
                  </>
                )}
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
        </form>
      )}
      {(connect.error ?? disconnect.error) && (
        <ErrorAlert error={connect.error ?? disconnect.error} />
      )}
    </section>
  );
}
