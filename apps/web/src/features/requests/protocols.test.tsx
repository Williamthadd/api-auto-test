import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { RequestSpec } from '../../api/types';
import { ProtocolEditor } from './protocols';
import { newRequestSpec } from './requestSpec';

function graphqlSpec(): RequestSpec {
  return {
    ...newRequestSpec('gql'),
    protocol: 'graphql',
    graphql: { query: '', variables: '{}', operationName: '' },
  };
}

describe('GraphQL editor', () => {
  it('reports each edit of the query as a graphql patch', async () => {
    const onChange = vi.fn();
    render(
      <ProtocolEditor
        tab="graphql"
        spec={graphqlSpec()}
        onChange={onChange}
        readOnly={false}
        knownVariables={new Set()}
      />,
    );
    await userEvent.type(screen.getByLabelText('Query or mutation'), 'h');
    expect(onChange).toHaveBeenLastCalledWith({
      graphql: { query: 'h', variables: '{}', operationName: '' },
    });
  });

  it('lets the user choose how queries are sent', async () => {
    const onChange = vi.fn();
    render(
      <ProtocolEditor
        tab="graphql"
        spec={graphqlSpec()}
        onChange={onChange}
        readOnly={false}
        knownVariables={new Set()}
      />,
    );
    await userEvent.selectOptions(screen.getByLabelText('Send queries as'), 'GET');
    expect(onChange).toHaveBeenLastCalledWith({
      settings: expect.objectContaining({ graphqlMethod: 'GET' }) as unknown,
    });
  });

  it('is read-only for viewers', () => {
    render(
      <ProtocolEditor
        tab="graphql"
        spec={graphqlSpec()}
        onChange={vi.fn()}
        readOnly
        knownVariables={new Set()}
      />,
    );
    expect(screen.getByLabelText('Query or mutation')).toHaveAttribute('readonly');
  });
});

describe('WebSocket editor', () => {
  it('adds a step and reports the new steps list', async () => {
    const onChange = vi.fn();
    const spec: RequestSpec = {
      ...newRequestSpec('ws'),
      protocol: 'websocket',
      ws: { subprotocols: [], sessionMode: 'steps', steps: [] },
    };
    render(
      <ProtocolEditor
        tab="steps"
        spec={spec}
        onChange={onChange}
        readOnly={false}
        knownVariables={new Set()}
      />,
    );
    await userEvent.click(screen.getByRole('button', { name: 'Add step' }));
    expect(onChange).toHaveBeenLastCalledWith({
      ws: {
        subprotocols: [],
        sessionMode: 'steps',
        steps: [{ type: 'send', payloadType: 'text', payload: '' }],
      },
    });
  });
});
