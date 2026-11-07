import { create } from 'zustand';
import { createJSONStorage, persist } from 'zustand/middleware';

export type ThemePreference = 'system' | 'light' | 'dark';

interface ThemeState {
  preference: ThemePreference;
  setPreference: (p: ThemePreference) => void;
}

const DARK_QUERY = '(prefers-color-scheme: dark)';

function systemPrefersDark(): boolean {
  return typeof window.matchMedia === 'function' && window.matchMedia(DARK_QUERY).matches;
}

/** Applies the resolved theme to <html> (Tailwind's `dark` class + native color-scheme). */
export function applyTheme(preference: ThemePreference): void {
  const dark = preference === 'dark' || (preference === 'system' && systemPrefersDark());
  const root = document.documentElement;
  root.classList.toggle('dark', dark);
  root.style.colorScheme = dark ? 'dark' : 'light';
}

export const useThemeStore = create<ThemeState>()(
  persist(
    (set) => ({
      preference: 'system',
      setPreference: (preference) => {
        set({ preference });
      },
    }),
    {
      name: 'aat.theme',
      // Falls back to in-memory state when storage is unavailable (private mode, blocked cookies).
      storage: createJSONStorage(() => localStorage),
    },
  ),
);

/**
 * Keeps <html> in sync with the stored preference and, for "system", with OS
 * changes. Call once at startup; returns an unsubscribe function.
 */
export function initTheme(): () => void {
  applyTheme(useThemeStore.getState().preference);
  const unsubscribe = useThemeStore.subscribe((s) => {
    applyTheme(s.preference);
  });

  if (typeof window.matchMedia !== 'function') return unsubscribe;
  const mql = window.matchMedia(DARK_QUERY);
  const onChange = () => {
    if (useThemeStore.getState().preference === 'system') applyTheme('system');
  };
  mql.addEventListener('change', onChange);
  return () => {
    unsubscribe();
    mql.removeEventListener('change', onChange);
  };
}
