import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client';
import { describeError } from './errors';
import { ErrorAlert, Modal } from './ui';

describe('Modal', () => {
  it('moves focus to the first form field, not the close button', () => {
    render(
      <Modal title="New folder" onClose={() => undefined}>
        <label>
          Name <input />
        </label>
      </Modal>,
    );
    expect(screen.getByLabelText('Name')).toHaveFocus();
  });

  it('falls back to a button when the body has no field', () => {
    render(
      <Modal title="Info" onClose={() => undefined}>
        <p>Nothing to type</p>
      </Modal>,
    );
    expect(screen.getByRole('dialog')).toContainElement(document.activeElement as HTMLElement);
  });

  it('is labelled by its title and closes on Escape and on the backdrop', async () => {
    const onClose = vi.fn();
    render(
      <Modal title="Environments" onClose={onClose}>
        <input aria-label="x" />
      </Modal>,
    );
    expect(screen.getByRole('dialog', { name: 'Environments' })).toBeInTheDocument();
    await userEvent.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(1);
    await userEvent.click(screen.getByRole('button', { name: 'Close dialog' }));
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it('does not steal focus again when the parent re-renders with a new onClose', async () => {
    const { rerender } = render(
      <Modal title="T" onClose={() => undefined}>
        <input aria-label="first" />
        <input aria-label="second" />
      </Modal>,
    );
    await userEvent.click(screen.getByLabelText('second'));
    rerender(
      <Modal title="T" onClose={() => undefined}>
        <input aria-label="first" />
        <input aria-label="second" />
      </Modal>,
    );
    expect(screen.getByLabelText('second')).toHaveFocus();
  });
});

describe('describeError / ErrorAlert', () => {
  it('lists per-field validation messages', () => {
    const err = new ApiError('validation failed', 400, 'validation_failed', 'r1', {
      fields: [{ field: 'spec.vus', message: 'must be between 1 and 100000' }],
    });
    expect(describeError(err)).toEqual({
      message: 'validation failed',
      details: ['spec.vus: must be between 1 and 100000'],
    });
    render(<ErrorAlert error={err} />);
    expect(screen.getByRole('alert')).toHaveTextContent('spec.vus: must be between 1 and 100000');
  });

  it('copes with non-API errors', () => {
    expect(describeError(new Error('boom')).message).toBe('boom');
    expect(describeError('x').message).toBe('Something went wrong.');
  });
});
