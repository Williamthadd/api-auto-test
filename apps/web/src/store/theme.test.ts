import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { applyTheme, initTheme, useThemeStore } from './theme';

type Listener = () => void;

/** Installs a controllable matchMedia (jsdom has none). */
function stubMatchMedia(initialDark: boolean) {
  const listeners = new Set<Listener>();
  const mql = {
    matches: initialDark,
    addEventListener: (_: string, l: Listener) => listeners.add(l),
    removeEventListener: (_: string, l: Listener) => listeners.delete(l),
  };
  vi.stubGlobal(
    'matchMedia',
    vi.fn(() => mql),
  );
  return {
    setDark(dark: boolean) {
      mql.matches = dark;
      listeners.forEach((l) => {
        l();
      });
    },
  };
}

const isDark = () => document.documentElement.classList.contains('dark');

describe('theme', () => {
  beforeEach(() => {
    useThemeStore.setState({ preference: 'system' });
    document.documentElement.className = '';
  });
  afterEach(() => {
    localStorage.clear();
  });

  it.each([
    { preference: 'light', systemDark: true, wantDark: false },
    { preference: 'dark', systemDark: false, wantDark: true },
    { preference: 'system', systemDark: true, wantDark: true },
    { preference: 'system', systemDark: false, wantDark: false },
  ] as const)(
    'applyTheme($preference) with systemDark=$systemDark → dark=$wantDark',
    ({ preference, systemDark, wantDark }) => {
      stubMatchMedia(systemDark);
      applyTheme(preference);
      expect(isDark()).toBe(wantDark);
      expect(document.documentElement.style.colorScheme).toBe(wantDark ? 'dark' : 'light');
    },
  );

  it('works without matchMedia', () => {
    vi.stubGlobal('matchMedia', undefined);
    applyTheme('system');
    expect(isDark()).toBe(false);
  });

  it('follows store changes and OS changes while on "system"', () => {
    const media = stubMatchMedia(false);
    const stop = initTheme();
    expect(isDark()).toBe(false);

    media.setDark(true);
    expect(isDark()).toBe(true);

    useThemeStore.getState().setPreference('light');
    expect(isDark()).toBe(false);
    media.setDark(true); // ignored: explicit preference wins
    expect(isDark()).toBe(false);

    stop();
  });

  it('persists the preference', () => {
    useThemeStore.getState().setPreference('dark');
    expect(localStorage.getItem('aat.theme')).toContain('"dark"');
  });
});
