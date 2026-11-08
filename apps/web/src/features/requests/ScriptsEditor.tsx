import type { RequestSpec } from '../../api/types';
import { Alert, Textarea } from '../../components/ui';

/** Hooks script editor (phase 5). Shows a stored script read-only until then. */
export function ScriptsEditor({
  value,
}: {
  value: string | null;
  readOnly: boolean;
  requestId: number;
  environmentId: number | null;
  spec: RequestSpec;
  onChange: (value: string | null) => void;
}) {
  return (
    <div className="flex flex-col gap-3">
      <Alert tone="info">Custom hook scripts are not available yet.</Alert>
      {value && <Textarea aria-label="Hooks script" rows={10} readOnly value={value} />}
    </div>
  );
}
