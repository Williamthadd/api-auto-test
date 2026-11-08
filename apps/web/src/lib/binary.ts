// Helpers for binary response bodies: their media type, a file name to save them under, and
// decoding the base64 that the debug output carries.

const EXTENSIONS: Record<string, string> = {
  'application/pdf': 'pdf',
  'application/msword': 'doc',
  'application/x-ole-storage': 'doc',
  'application/vnd.openxmlformats-officedocument.wordprocessingml.document': 'docx',
  'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet': 'xlsx',
  'application/vnd.openxmlformats-officedocument.presentationml.presentation': 'pptx',
  'application/zip': 'zip',
  'application/gzip': 'gz',
  'image/png': 'png',
  'image/jpeg': 'jpg',
  'image/gif': 'gif',
  'image/webp': 'webp',
  'image/svg+xml': 'svg',
};

/** The media type without parameters, lower-cased ("application/pdf; x=1" → "application/pdf"). */
export function mediaTypeOf(contentType: string): string {
  return (contentType.split(';')[0] ?? '').trim().toLowerCase();
}

/** A file extension for a media type, "bin" when it is not one we know. */
export function extensionFor(mime: string): string {
  return EXTENSIONS[mime] ?? 'bin';
}

/** A safe file name, or undefined when nothing usable is left. Path separators are removed. */
function cleanName(name: string): string | undefined {
  const cleaned = name
    .replace(/[\\/]+/g, '_')
    .trim()
    .slice(0, 120);
  return cleaned === '' ? undefined : cleaned;
}

/** The file name a Content-Disposition header gives (filename* wins over filename). */
export function fileNameFromDisposition(disposition: string): string | undefined {
  const encoded = /filename\*\s*=\s*(?:[\w-]+'[^']*')?([^;]+)/i.exec(disposition);
  if (encoded?.[1] !== undefined) {
    try {
      return cleanName(decodeURIComponent(encoded[1].trim()));
    } catch {
      // Not valid percent-encoding: use the plain filename instead.
    }
  }
  const plain = /filename\s*=\s*(?:"([^"]*)"|([^;]+))/i.exec(disposition);
  const name = plain?.[1] ?? plain?.[2];
  return name === undefined ? undefined : cleanName(name);
}

/** The name to save a binary response under: the server's own name, else "response.<ext>". */
export function downloadName(disposition: string, mime: string): string {
  return fileNameFromDisposition(disposition) ?? `response.${extensionFor(mime)}`;
}

/** Decodes standard base64 into bytes. */
export function base64ToBytes(b64: string): Uint8Array<ArrayBuffer> {
  const bin = atob(b64);
  const bytes = new Uint8Array(new ArrayBuffer(bin.length));
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
  return bytes;
}
