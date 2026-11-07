import { useThemeStore, type ThemePreference } from '../store/theme';

const options: { value: ThemePreference; label: string }[] = [
  { value: 'system', label: 'System' },
  { value: 'light', label: 'Light' },
  { value: 'dark', label: 'Dark' },
];

/** Segmented radio group for the color theme. Native radios keep it keyboard accessible. */
export function ThemeSwitcher() {
  const preference = useThemeStore((s) => s.preference);
  const setPreference = useThemeStore((s) => s.setPreference);

  return (
    <fieldset className="flex rounded-lg border border-zinc-200 p-0.5 text-sm dark:border-zinc-700">
      <legend className="sr-only">Theme</legend>
      {options.map((o) => (
        <label
          key={o.value}
          className="cursor-pointer rounded-md px-2.5 py-1 text-zinc-600 has-checked:bg-zinc-200 has-checked:text-zinc-900 has-focus-visible:ring-2 has-focus-visible:ring-indigo-500 dark:text-zinc-400 dark:has-checked:bg-zinc-700 dark:has-checked:text-zinc-50"
        >
          <input
            type="radio"
            name="theme"
            value={o.value}
            checked={preference === o.value}
            onChange={() => {
              setPreference(o.value);
            }}
            className="sr-only"
          />
          {o.label}
        </label>
      ))}
    </fieldset>
  );
}
