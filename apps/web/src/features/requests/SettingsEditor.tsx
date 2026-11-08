import type { RequestSpec } from '../../api/types';
import { Checkbox, Field, Input } from '../../components/ui';

export function SettingsEditor({
  spec,
  onChange,
  readOnly,
}: {
  spec: RequestSpec;
  onChange: (patch: Partial<RequestSpec>) => void;
  readOnly: boolean;
}) {
  const s = spec.settings;
  return (
    <div className="grid max-w-2xl gap-4 sm:grid-cols-2">
      <Field label="Timeout (ms)" hint="100 – 600000">
        {(id) => (
          <Input
            id={id}
            type="number"
            min={100}
            max={600_000}
            value={s.timeoutMs}
            readOnly={readOnly}
            onChange={(e) => {
              onChange({ settings: { ...s, timeoutMs: Number(e.target.value) } });
            }}
          />
        )}
      </Field>
      <Field label="Max redirects" hint="0 – 20; every hop is re-checked by the target guard">
        {(id) => (
          <Input
            id={id}
            type="number"
            min={0}
            max={20}
            value={s.maxRedirects}
            readOnly={readOnly}
            disabled={!s.followRedirects}
            onChange={(e) => {
              onChange({ settings: { ...s, maxRedirects: Number(e.target.value) } });
            }}
          />
        )}
      </Field>
      <Checkbox
        label="Follow redirects"
        checked={s.followRedirects}
        disabled={readOnly}
        onChange={(e) => {
          onChange({ settings: { ...s, followRedirects: e.target.checked } });
        }}
      />
      <Checkbox
        label="Skip TLS certificate verification (insecure)"
        checked={spec.insecureSkipTlsVerify}
        disabled={readOnly}
        onChange={(e) => {
          onChange({ insecureSkipTlsVerify: e.target.checked });
        }}
      />
    </div>
  );
}
