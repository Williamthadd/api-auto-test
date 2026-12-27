import type { ReactNode } from 'react';

interface Item {
  text: string;
  level: number;
  /** null: a bullet. */
  number: number | null;
}

type Block = { type: 'code' | 'text' | 'heading'; text: string } | { type: 'list'; items: Item[] };

const ITEM = /^(\s*)(?:[-*+]|(\d{1,9})[.)])\s+(.*)$/;

function blocks(source: string): Block[] {
  const out: Block[] = [];
  let paragraph: string[] = [];
  const flush = () => {
    if (paragraph.length > 0) out.push({ type: 'text', text: paragraph.join('\n') });
    paragraph = [];
  };
  let code: string[] | null = null;
  /** The next number of each level: writers often give every item the number 1. */
  let next: number[] = [];
  for (const line of source.split('\n')) {
    if (/^\s*```/.test(line)) {
      if (code) out.push({ type: 'code', text: code.join('\n') });
      else flush();
      code = code ? null : [];
      continue;
    }
    if (code) {
      code.push(line);
      continue;
    }
    const last = out[out.length - 1];
    const item = ITEM.exec(line);
    const heading = /^#{1,6}\s+(.*)$/.exec(line);
    if (line.trim() === '') {
      flush();
    } else if (item) {
      flush();
      const [, indent = '', number, text = ''] = item;
      const level = Math.min(3, Math.floor(indent.length / 2));
      const previous = out[out.length - 1];
      const joins =
        previous?.type === 'list' &&
        (level > 0 || (previous.items[0]?.number === null) === (number === undefined));
      next = joins ? next.slice(0, level + 1) : [];
      let position: number | null = null;
      if (number !== undefined) {
        position = next[level] ?? Number(number);
        next[level] = position + 1;
      }
      const entry: Item = { text, level, number: position };
      if (joins) previous.items.push(entry);
      else out.push({ type: 'list', items: [entry] });
    } else if (heading) {
      flush();
      out.push({ type: 'heading', text: heading[1] ?? '' });
    } else if (last?.type === 'list' && paragraph.length === 0 && /^\s{2,}/.test(line)) {
      const entry = last.items[last.items.length - 1];
      if (entry) entry.text += `\n${line.trim()}`;
    } else {
      paragraph.push(line);
    }
  }
  flush();
  // While the answer is written, the end of the code is not there yet.
  if (code && code.length > 0) out.push({ type: 'code', text: code.join('\n') });
  return out;
}

const codeClass =
  'rounded bg-zinc-200/70 px-1 py-0.5 font-mono text-[12px] break-words dark:bg-zinc-800';

function inline(text: string): ReactNode[] {
  return text.split(/(`[^`\n]+`|\*\*[^*\n]+\*\*)/).map((part, i) => {
    if (i % 2 === 0) return part;
    return part.startsWith('`') ? (
      <code key={i} className={codeClass}>
        {part.slice(1, -1)}
      </code>
    ) : (
      <strong key={i}>{part.slice(2, -2)}</strong>
    );
  });
}

/**
 * Shows an answer of an AI: paragraphs, lists, bold text and code. Links and pictures stay
 * text on purpose: a click on the address of a saved request would send it, and a picture
 * could carry data to another server.
 */
export function Markdown({ text }: { text: string }) {
  return (
    <div className="flex flex-col gap-2 text-sm leading-relaxed break-words">
      {blocks(text).map((b, i) => {
        switch (b.type) {
          case 'code':
            return (
              <pre
                key={i}
                className="overflow-x-auto rounded-md bg-zinc-200/70 p-2 font-mono text-[12px] leading-relaxed dark:bg-zinc-800"
              >
                {b.text}
              </pre>
            );
          case 'heading':
            return (
              <p key={i} className="font-semibold">
                {inline(b.text)}
              </p>
            );
          case 'text':
            return (
              <p key={i} className="whitespace-pre-line">
                {inline(b.text)}
              </p>
            );
          case 'list': {
            const items = b.items.map((item, j) => (
              <li
                key={j}
                value={item.number ?? undefined}
                className={`whitespace-pre-line ${item.number === null ? 'list-disc' : 'list-decimal'}`}
                style={{ marginLeft: `${String(item.level)}rem` }}
              >
                {inline(item.text)}
              </li>
            ));
            const List = b.items[0]?.number === null ? 'ul' : 'ol';
            return (
              <List key={i} className="flex flex-col gap-1 pl-5">
                {items}
              </List>
            );
          }
        }
      })}
    </div>
  );
}
