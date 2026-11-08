import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { BodyEditor } from './BodyEditor';
import { newRequestSpec } from './requestSpec';

describe('BodyEditor content type', () => {
  it('shows the Content-Type that a form URL-encoded body is sent with', async () => {
    const onChange = vi.fn();
    render(
      <BodyEditor
        spec={newRequestSpec('form')}
        onChange={onChange}
        readOnly={false}
        knownVariables={new Set()}
      />,
    );
    expect(screen.queryByTestId('body-content-type')).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole('radio', { name: 'Form URL-encoded' }));
    expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ bodyType: 'form_urlencoded' }));
  });

  it('shows the header for the selected body type', () => {
    const spec = { ...newRequestSpec('form'), bodyType: 'form_urlencoded' as const };
    render(
      <BodyEditor spec={spec} onChange={vi.fn()} readOnly={false} knownVariables={new Set()} />,
    );
    expect(screen.getByTestId('body-content-type')).toHaveTextContent(
      'Content-Type: application/x-www-form-urlencoded',
    );
  });

  it('shows no Content-Type for raw bodies', () => {
    const spec = { ...newRequestSpec('raw'), bodyType: 'raw' as const, body: '' };
    render(
      <BodyEditor spec={spec} onChange={vi.fn()} readOnly={false} knownVariables={new Set()} />,
    );
    expect(screen.queryByTestId('body-content-type')).not.toBeInTheDocument();
  });
});
