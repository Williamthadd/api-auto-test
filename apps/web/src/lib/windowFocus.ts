import { focusManager } from '@tanstack/react-query';

/**
 * Counts a return to the window as focus for queries with `refetchOnWindowFocus`.
 * TanStack Query only watches the visibility of the tab, which does not change
 * when an editor next to or partly above the browser was used, and that is where
 * an AI adds requests from (docs/decisions.md D116).
 */
export function watchWindowFocus() {
  focusManager.setEventListener((handleFocus) => {
    const onFocus = () => {
      handleFocus();
    };
    window.addEventListener('focus', onFocus);
    document.addEventListener('visibilitychange', onFocus);
    return () => {
      window.removeEventListener('focus', onFocus);
      document.removeEventListener('visibilitychange', onFocus);
    };
  });
}
