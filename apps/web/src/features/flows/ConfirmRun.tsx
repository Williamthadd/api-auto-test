import { useState } from 'react';
import { Button, Checkbox, Modal } from '../../components/ui';
import { methodClass } from '../requests/methods';

/** A step that may change data on the server. */
export interface WritingStep {
  nodeId: string;
  requestId: number;
  title: string;
  method: string;
}

/** Asks before a run that sends requests which may change data. */
export function ConfirmRun({
  steps,
  environment,
  onConfirm,
  onClose,
}: {
  steps: readonly WritingStep[];
  /** Name of the selected environment, if any. */
  environment: string | undefined;
  onConfirm: (remember: boolean) => void;
  onClose: () => void;
}) {
  const [remember, setRemember] = useState(false);
  return (
    <Modal
      title={environment === undefined ? 'Run this test?' : `Run this test on “${environment}”?`}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button
            variant="primary"
            onClick={() => {
              onConfirm(remember);
            }}
          >
            Run test
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3 text-sm">
        <p>
          {steps.length === 1 ? 'This step' : `These ${String(steps.length)} steps`} may change data
          on the server:
        </p>
        <ul aria-label="Steps that may change data" className="flex flex-col gap-1">
          {steps.map((s) => (
            <li key={s.nodeId} className="flex items-center gap-2">
              <span className={`w-14 text-[11px] font-bold ${methodClass(s.method)}`}>
                {s.method}
              </span>
              {s.title}
            </li>
          ))}
        </ul>
        <Checkbox
          label="Don’t ask again for these steps while this test is open"
          checked={remember}
          onChange={(e) => {
            setRemember(e.target.checked);
          }}
        />
      </div>
    </Modal>
  );
}
