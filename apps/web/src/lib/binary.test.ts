import { describe, expect, it } from 'vitest';
import {
  base64ToBytes,
  downloadName,
  extensionFor,
  fileNameFromDisposition,
  mediaTypeOf,
} from './binary';

describe('binary helpers', () => {
  it('takes the media type without parameters, lower-cased', () => {
    expect(mediaTypeOf('Application/PDF; charset=binary')).toBe('application/pdf');
    expect(mediaTypeOf('')).toBe('');
  });

  it('names extensions for known types and falls back to bin', () => {
    expect(
      extensionFor('application/vnd.openxmlformats-officedocument.wordprocessingml.document'),
    ).toBe('docx');
    expect(extensionFor('application/pdf')).toBe('pdf');
    expect(extensionFor('application/x-unknown')).toBe('bin');
  });

  it('reads the file name from Content-Disposition', () => {
    expect(fileNameFromDisposition('attachment; filename="report.docx"')).toBe('report.docx');
    expect(fileNameFromDisposition('inline; filename=a.pdf')).toBe('a.pdf');
    expect(fileNameFromDisposition("attachment; filename*=UTF-8''r%C3%A9sum%C3%A9.pdf")).toBe(
      'résumé.pdf',
    );
    expect(fileNameFromDisposition('attachment; filename="../../etc/passwd"')).toBe(
      '.._.._etc_passwd',
    );
    expect(fileNameFromDisposition('attachment; filename=""')).toBeUndefined();
    expect(fileNameFromDisposition('inline')).toBeUndefined();
  });

  it('falls back to response.<extension> when the server sends no name', () => {
    expect(downloadName('', 'application/pdf')).toBe('response.pdf');
    expect(downloadName('attachment; filename="x.xlsx"', 'application/zip')).toBe('x.xlsx');
  });

  it('decodes base64 into bytes', () => {
    expect(Array.from(base64ToBytes(btoa('%PDF')))).toEqual([37, 80, 68, 70]);
    expect(base64ToBytes('')).toHaveLength(0);
  });
});
