import type { RequestSpec } from '../../api/types';
import { Alert } from '../../components/ui';

/** GraphQL and WebSocket editors (later phases). */
export function ProtocolEditor({
  tab,
}: {
  tab: 'graphql' | 'steps';
  spec: RequestSpec;
  onChange: (patch: Partial<RequestSpec>) => void;
  readOnly: boolean;
  knownVariables: ReadonlySet<string>;
}) {
  return (
    <Alert tone="info">
      {tab === 'graphql' ? 'The GraphQL editor' : 'The WebSocket step builder'} is not available
      yet.
    </Alert>
  );
}
