import { strToU8, zipSync } from 'fflate';

const REL = 'http://schemas.openxmlformats.org/officeDocument/2006/relationships';

export interface SheetSource {
  name: string;
  /** What goes inside <worksheet>. */
  xml: string;
  state?: string;
}

/** Builds a small .xlsx file from XML, the way Excel lays it out. */
export function xlsxFile({
  sheets,
  strings = [],
  styles = '',
  workbook = '',
}: {
  sheets: SheetSource[];
  /** The XML inside each <si>. */
  strings?: string[];
  styles?: string;
  /** Extra elements before <sheets>. */
  workbook?: string;
}): Uint8Array<ArrayBuffer> {
  const files: Record<string, string> = {
    '_rels/.rels': `<Relationships><Relationship Id="rId1" Type="${REL}/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
    'xl/workbook.xml': `<?xml version="1.0" encoding="UTF-8"?><workbook xmlns:r="${REL}">${workbook}<sheets>${sheets
      .map(
        (s, i) =>
          `<sheet name="${s.name}" sheetId="${String(i + 1)}" ${s.state ? `state="${s.state}" ` : ''}r:id="rId${String(i + 1)}"/>`,
      )
      .join('')}</sheets></workbook>`,
    'xl/_rels/workbook.xml.rels': `<Relationships>${sheets
      .map(
        (_, i) =>
          `<Relationship Id="rId${String(i + 1)}" Type="${REL}/worksheet" Target="worksheets/sheet${String(i + 1)}.xml"/>`,
      )
      .join(
        '',
      )}<Relationship Id="s" Type="${REL}/sharedStrings" Target="/xl/sharedStrings.xml"/></Relationships>`,
    'xl/sharedStrings.xml': `<sst>${strings.map((s) => `<si>${s}</si>`).join('')}</sst>`,
    'xl/styles.xml': `<styleSheet>${styles}</styleSheet>`,
  };
  sheets.forEach((s, i) => {
    files[`xl/worksheets/sheet${String(i + 1)}.xml`] = `<worksheet>${s.xml}</worksheet>`;
  });
  const zipped = zipSync(
    Object.fromEntries(Object.entries(files).map(([name, xml]) => [name, strToU8(xml)])),
  );
  return new Uint8Array(zipped);
}
