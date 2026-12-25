import { FileError } from './cells';

// A small forward-only XML reader for the parts of an .xlsx file. A sheet can have a
// million cells: walking the text needs far less memory than a DOM. It has no DTD
// support on purpose, so a file cannot define entities that expand without end.

export interface XmlHandler {
  /** `attrs` is the raw attribute text; read it with `attributes`. */
  open?: (name: string, attrs: string) => void;
  close?: (name: string) => void;
  text?: (text: string) => void;
}

const TAG = /<(\/?)([^\s/>]+)((?:\s+[^\s=/>]+\s*=\s*(?:"[^"]*"|'[^']*'))*)\s*(\/?)>/y;
const ATTRIBUTE = /([^\s=]+)\s*=\s*(?:"([^"]*)"|'([^']*)')/g;
const NAMED: Record<string, string> = { amp: '&', lt: '<', gt: '>', quot: '"', apos: "'" };

function decode(text: string): string {
  if (!text.includes('&')) return text;
  return text.replace(/&(#x[0-9a-f]+|#\d+|\w+);/gi, (whole, ref: string) => {
    if (!ref.startsWith('#')) return NAMED[ref] ?? whole;
    const code = /^#x/i.test(ref) ? parseInt(ref.slice(2), 16) : parseInt(ref.slice(1), 10);
    return code <= 0x10ffff ? String.fromCodePoint(code) : whole;
  });
}

/** The name without its namespace prefix: files may write <row> or <x:row>. */
function localName(name: string): string {
  return name.slice(name.indexOf(':') + 1);
}

export function attributes(raw: string): Record<string, string | undefined> {
  const out: Record<string, string> = {};
  for (const m of raw.matchAll(ATTRIBUTE)) {
    out[localName(m[1] ?? '')] = decode(m[2] ?? m[3] ?? '');
  }
  return out;
}

export function scanXml(xml: string, handler: XmlHandler): void {
  const damaged = () => new FileError('This .xlsx file is damaged: part of it cannot be read.');
  const skipTo = (end: string, from: number) => {
    const at = xml.indexOf(end, from);
    if (at === -1) throw damaged();
    return at;
  };
  let i = 0;
  while (i < xml.length) {
    const lt = xml.indexOf('<', i);
    const until = lt === -1 ? xml.length : lt;
    if (until > i) handler.text?.(decode(xml.slice(i, until)).replace(/\r\n?/g, '\n'));
    if (lt === -1) return;
    if (xml.startsWith('<?', lt)) {
      i = skipTo('?>', lt) + 2;
    } else if (xml.startsWith('<!--', lt)) {
      i = skipTo('-->', lt + 4) + 3;
    } else if (xml.startsWith('<![CDATA[', lt)) {
      const end = skipTo(']]>', lt);
      handler.text?.(xml.slice(lt + 9, end));
      i = end + 3;
    } else {
      TAG.lastIndex = lt;
      const m = TAG.exec(xml);
      if (!m) throw damaged(); // also <!DOCTYPE …>, which an .xlsx file never has
      const name = localName(m[2] ?? '');
      if (m[1] === '/') {
        handler.close?.(name);
      } else {
        handler.open?.(name, m[3] ?? '');
        if (m[4] === '/') handler.close?.(name);
      }
      i = TAG.lastIndex;
    }
  }
}
