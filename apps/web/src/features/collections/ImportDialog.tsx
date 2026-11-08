import { Alert, Modal } from '../../components/ui';

/** Postman / cURL import (phase 8). */
export function ImportDialog({ onClose }: { workspaceId: number; onClose: () => void }) {
  return (
    <Modal title="Import" onClose={onClose}>
      <Alert tone="info">Import is not available yet.</Alert>
    </Modal>
  );
}
