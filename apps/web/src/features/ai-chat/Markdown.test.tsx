import { render, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { must } from '../../test/must';
import { Markdown } from './Markdown';

describe('Markdown', () => {
  it('shows paragraphs, bold text, code and headings', () => {
    const { container } = render(
      <Markdown
        text={
          '## Done\nI added **two** requests:\n`GET /users`\n\n```json\n{"a": 1}\n\n**x**\n```\nEnd'
        }
      />,
    );
    expect(screen.getByText('Done')).toHaveClass('font-semibold');
    expect(screen.getByText('two').tagName).toBe('STRONG');
    expect(screen.getByText('GET /users').tagName).toBe('CODE');
    expect(container.querySelector('pre')).toHaveTextContent('{"a": 1} **x**');
    expect(screen.getByText('End').tagName).toBe('P');
  });

  it('shows lists with their numbers', () => {
    render(
      <Markdown
        text={'1. Log in\n   with the test user\n   - reads the token\n1. Load\n\n- one\n- two'}
      />,
    );
    const lists = screen.getAllByRole('list');
    expect(lists.map((l) => l.tagName)).toEqual(['OL', 'UL']);
    const items = within(must(lists[0])).getAllByRole('listitem');
    expect(items.map((i) => [i.getAttribute('value'), i.textContent])).toEqual([
      ['1', 'Log in\nwith the test user'],
      [null, 'reads the token'],
      ['2', 'Load'],
    ]);
  });

  it('shows unfinished code while the answer is written', () => {
    const { container } = render(<Markdown text={'Like this:\n```\nGET /a'} />);
    expect(container.querySelector('pre')).toHaveTextContent('GET /a');
  });

  it('makes no links and loads no pictures', () => {
    const text =
      '![x](https://evil.test/?d=1) [open](https://api.test/delete) https://api.test <b>hi</b>';
    const { container } = render(<Markdown text={text} />);
    expect(container.querySelector('a, img, b')).toBeNull();
    expect(container).toHaveTextContent(text);
  });
});
