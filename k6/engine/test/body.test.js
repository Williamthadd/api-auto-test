import assert from 'node:assert/strict';
import test from 'node:test';
import {
  bodyView,
  effectiveMime,
  headerValue,
  isImage,
  isTextual,
  sniffMime,
  textOf,
  textResponse,
  utf8Decode,
} from '../body.js';

const b64 = (buf) => Buffer.from(buf).toString('base64');
const ab = (s) => Uint8Array.from(Buffer.from(s, 'utf8')).buffer;

test('textual media types are text, binary ones are not', () => {
  for (const ct of ['application/json; charset=utf-8', 'text/html', 'application/vnd.api+json', 'application/xml', '']) {
    assert.equal(isTextual(ct), true, ct);
  }
  for (const ct of ['image/png', 'application/pdf', 'application/octet-stream', 'application/zip']) {
    assert.equal(isTextual(ct), false, ct);
  }
});

test('images are recognized by media type', () => {
  assert.equal(isImage('image/png'), true);
  assert.equal(isImage('IMAGE/JPEG; q=1'), true);
  assert.equal(isImage('text/plain'), false);
});

test('header lookup is case-insensitive and takes the first of a list', () => {
  assert.equal(headerValue({ 'Content-Type': 'image/png' }, 'content-type'), 'image/png');
  assert.equal(headerValue({ 'content-type': ['text/plain', 'x'] }, 'content-type'), 'text/plain');
  assert.equal(headerValue({}, 'content-type'), '');
});

test('utf8Decode matches the platform decoder for valid text', () => {
  for (const s of ['plain', 'héllo ✓', 'emoji 😀 and 中文', '']) {
    assert.equal(utf8Decode(ab(s)), Buffer.from(s, 'utf8').toString('utf8'), s);
  }
});

test('utf8Decode replaces invalid sequences with U+FFFD', () => {
  assert.equal(utf8Decode(Uint8Array.from([0x61, 0xff, 0x62])), 'a�b');
  assert.equal(utf8Decode(Uint8Array.from([0xe2, 0x82])), '��'); // truncated euro sign
  assert.equal(utf8Decode(Uint8Array.from([0xc0, 0x80])), '��'); // overlong
});

test('bodyView keeps text bodies as text and encodes binary ones', () => {
  const json = bodyView({ headers: { 'Content-Type': 'application/json' }, body: ab('{"ok":1}') }, b64);
  assert.deepEqual(json, { text: '{"ok":1}', encoding: 'text', bytes: 8, mime: 'application/json', truncated: false });

  const png = Uint8Array.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]).buffer;
  const img = bodyView({ headers: { 'content-type': 'image/png' }, body: png }, b64);
  assert.equal(img.encoding, 'base64');
  assert.equal(img.text, b64(png));
  assert.equal(img.bytes, 8);

  assert.deepEqual(bodyView({ headers: {}, body: '' }, b64), {
    text: '',
    encoding: 'text',
    bytes: 0,
    mime: '',
    truncated: false,
  });
  assert.deepEqual(bodyView({ headers: {}, body: undefined }, b64), {
    text: '',
    encoding: 'text',
    bytes: 0,
    mime: '',
    truncated: false,
  });
});

const PDF = Buffer.from('%PDF-1.5\n%âã\n1 0 obj\n<< >>\nendobj\n', 'latin1');
const DOCX_ZIP = Buffer.concat([
  Buffer.from('PK\x03\x04', 'latin1'),
  Buffer.alloc(26),
  Buffer.from('word/document.xml', 'latin1'),
]);

test('a PDF with no content type, or a generic one, is recognized from its bytes', () => {
  for (const headers of [{}, { 'content-type': 'application/octet-stream' }, { 'Content-Type': '' }]) {
    const view = bodyView({ headers, body: PDF.buffer.slice(PDF.byteOffset, PDF.byteOffset + PDF.length) }, b64);
    assert.equal(view.encoding, 'base64', JSON.stringify(headers));
    assert.equal(view.mime, 'application/pdf', JSON.stringify(headers));
    assert.equal(view.text, b64(PDF), JSON.stringify(headers));
  }
});

test('a declared specific type wins over the bytes', () => {
  assert.equal(effectiveMime('application/pdf', Uint8Array.from([0x41])), 'application/pdf');
  assert.equal(effectiveMime('text/plain', PDF), 'text/plain');
});

test('Office documents are told apart by their part names', () => {
  assert.equal(sniffMime(new Uint8Array(DOCX_ZIP)), 'application/vnd.openxmlformats-officedocument.wordprocessingml.document');
  const plainZip = Buffer.concat([Buffer.from('PK\x03\x04', 'latin1'), Buffer.from('readme.txt', 'latin1')]);
  assert.equal(sniffMime(new Uint8Array(plainZip)), 'application/zip');
});

test('unlabeled text stays text; unlabeled binary without a known signature is octet-stream', () => {
  const text = bodyView({ headers: {}, body: ab('just words') }, b64);
  assert.deepEqual([text.encoding, text.mime], ['text', '']);
  assert.equal(text.text, 'just words');
  const junk = bodyView({ headers: {}, body: Uint8Array.from([0x01, 0x00, 0x02]).buffer }, b64);
  assert.deepEqual([junk.encoding, junk.mime], ['base64', 'application/octet-stream']);
});

test('a binary body is cut to maxBinary bytes before encoding, and says so', () => {
  const big = new Uint8Array(1000);
  big.set(PDF);
  const view = bodyView({ headers: {}, body: big.buffer }, b64, 100);
  assert.equal(view.truncated, true);
  assert.equal(view.bytes, 1000);
  assert.equal(view.text, b64(big.slice(0, 100)));
  assert.equal(bodyView({ headers: {}, body: big.buffer }, b64, 1000).truncated, false);
});

test('images are binary even when their type looks textual (svg)', () => {
  const view = bodyView({ headers: { 'content-type': 'image/svg+xml' }, body: ab('<svg/>') }, b64);
  assert.equal(view.encoding, 'base64');
});

test('checks and hooks see text: binary bodies read as empty', () => {
  const png = Uint8Array.from([0x89, 0x50]).buffer;
  const res = { status: 200, headers: { 'content-type': 'image/png' }, body: png, timings: { duration: 1 } };
  assert.equal(textOf(res), '');
  assert.deepEqual(textResponse(res), { status: 200, headers: res.headers, body: '', timings: { duration: 1 } });
  assert.equal(textOf({ headers: {}, body: ab('ok') }), 'ok');
});
