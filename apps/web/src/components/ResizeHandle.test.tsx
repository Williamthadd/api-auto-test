import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { ResizeHandle } from './ResizeHandle';

describe('ResizeHandle', () => {
  it('moves by 16 px per arrow key along its own axis only', async () => {
    const onMove = vi.fn();
    render(<ResizeHandle axis="x" label="Resize sidebar" onMove={onMove} />);
    const handle = screen.getByRole('separator', { name: 'Resize sidebar' });
    expect(handle).toHaveAttribute('aria-orientation', 'vertical');

    handle.focus();
    await userEvent.keyboard('{ArrowRight}{ArrowLeft}{ArrowDown}');
    expect(onMove.mock.calls).toEqual([[16], [-16]]);
  });

  it('uses up and down for a horizontal divider', async () => {
    const onMove = vi.fn();
    render(<ResizeHandle axis="y" label="Resize response" onMove={onMove} />);
    screen.getByRole('separator', { name: 'Resize response' }).focus();
    await userEvent.keyboard('{ArrowUp}{ArrowRight}');
    expect(onMove.mock.calls).toEqual([[-16]]);
  });
});
