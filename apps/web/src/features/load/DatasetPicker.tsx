export interface DatasetChoice {
  datasetId: number;
  strategy: string;
}

/** Dataset selection for a run (phase 5). */
export function DatasetPicker(_props: {
  workspaceId: number;
  value: DatasetChoice | null;
  onChange: (v: DatasetChoice | null) => void;
}) {
  return <p className="text-sm text-zinc-500">Datasets are not available yet.</p>;
}
