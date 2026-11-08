import type { Protocol } from '../../api/types';

export type EditorTab =
  'params' | 'headers' | 'body' | 'graphql' | 'steps' | 'auth' | 'scripts' | 'checks' | 'settings';

/** The protocol-specific editor tabs shown before Auth/Scripts/Checks/Settings. */
export function protocolTabs(protocol: Protocol): EditorTab[] {
  switch (protocol) {
    case 'graphql':
      return ['graphql', 'headers'];
    case 'websocket':
      return ['steps', 'params', 'headers'];
    default:
      return ['params', 'headers', 'body'];
  }
}
