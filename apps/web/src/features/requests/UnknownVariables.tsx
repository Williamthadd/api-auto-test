/** Names the variables in a URL that the selected environment does not define. */
export function UnknownVariables({
  url,
  known,
  hasEnvironment,
}: {
  url: string;
  known: ReadonlySet<string>;
  hasEnvironment: boolean;
}) {
  const names = [...url.matchAll(/\{\{\s*([A-Za-z_][\w-]*)\s*\}\}/g)]
    .map((m) => m[1] ?? '')
    .filter((n) => n && !known.has(n));
  if (names.length === 0) return null;
  return (
    <p className="px-4 pt-1 text-xs text-red-700 dark:text-red-400">
      {hasEnvironment
        ? `Not defined in the selected environment: ${[...new Set(names)].join(', ')}`
        : `Select an environment that defines: ${[...new Set(names)].join(', ')}`}
    </p>
  );
}
