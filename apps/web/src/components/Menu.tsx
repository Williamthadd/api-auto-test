import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactNode,
} from 'react';
import { createPortal } from 'react-dom';

export interface MenuItem {
  label: string;
  onSelect: () => void;
  disabled?: boolean;
  danger?: boolean;
}

/** Space kept between the menu and the window edge, and between the menu and its button. */
const EDGE = 8;
const GAP = 4;

/**
 * A "⋯" button that opens a list of actions (ARIA menu button pattern).
 * Escape or a click outside closes it; arrow keys move between items.
 *
 * The list is drawn on the page itself (a portal), not inside the button's parent, so a
 * scrolling or clipping container such as the sidebar cannot cut it off. It opens below the
 * button, or above it when there is not enough room below, and closes when the page scrolls
 * or resizes.
 */
export function Menu({
  label,
  items,
  trigger = '⋯',
}: {
  label: string;
  items: MenuItem[];
  trigger?: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const id = useId();
  const button = useRef<HTMLButtonElement>(null);
  const list = useRef<HTMLDivElement>(null);

  // Place the list next to the button, then focus its first item.
  useLayoutEffect(() => {
    const el = list.current;
    const anchor = button.current;
    if (!open || !el || !anchor) return;
    const a = anchor.getBoundingClientRect();
    const { width, height } = el.getBoundingClientRect();
    const below = window.innerHeight - a.bottom - GAP - EDGE;
    const above = a.top - GAP - EDGE;
    const top =
      height <= below || below >= above ? a.bottom + GAP : Math.max(EDGE, a.top - GAP - height);
    const left = Math.max(EDGE, Math.min(a.right - width, window.innerWidth - width - EDGE));
    el.style.top = `${String(top)}px`;
    el.style.left = `${String(left)}px`;
    // Very long lists scroll inside the menu instead of leaving the window.
    el.style.maxHeight = `${String(Math.max(120, window.innerHeight - 2 * EDGE))}px`;
    el.style.visibility = 'visible';
    el.querySelector<HTMLButtonElement>('[role="menuitem"]:not([disabled])')?.focus();
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      const t = e.target as Node;
      if (!list.current?.contains(t) && !button.current?.contains(t)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false);
        button.current?.focus();
      }
    };
    // The button moves when the list behind it scrolls; the menu would be left behind.
    const onScroll = (e: Event) => {
      if (!list.current?.contains(e.target as Node)) setOpen(false);
    };
    const close = () => {
      setOpen(false);
    };
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onKey);
    window.addEventListener('scroll', onScroll, true);
    window.addEventListener('resize', close);
    return () => {
      document.removeEventListener('mousedown', onDown);
      document.removeEventListener('keydown', onKey);
      window.removeEventListener('scroll', onScroll, true);
      window.removeEventListener('resize', close);
    };
  }, [open]);

  const move = (e: ReactKeyboardEvent<HTMLDivElement>) => {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
    e.preventDefault();
    const els = [
      ...(list.current?.querySelectorAll<HTMLButtonElement>('[role="menuitem"]:not([disabled])') ??
        []),
    ];
    const i = els.indexOf(document.activeElement as HTMLButtonElement);
    const next = els[(i + (e.key === 'ArrowDown' ? 1 : -1) + els.length) % els.length];
    next?.focus();
  };

  return (
    <div className="relative">
      <button
        ref={button}
        type="button"
        aria-label={label}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={(e) => {
          e.stopPropagation();
          setOpen(!open);
        }}
        className="rounded px-1.5 text-zinc-500 hover:bg-zinc-200 hover:text-zinc-900 focus-visible:ring-2 focus-visible:ring-indigo-500 focus-visible:outline-none dark:hover:bg-zinc-700 dark:hover:text-zinc-100"
      >
        {trigger}
      </button>
      {open &&
        createPortal(
          <div
            ref={list}
            id={id}
            role="menu"
            aria-label={label}
            onKeyDown={move}
            // Hidden until placed, so it never flashes at the wrong spot.
            style={{ visibility: 'hidden' }}
            className="fixed top-0 left-0 z-50 flex min-w-44 flex-col overflow-y-auto rounded-md border border-zinc-200 bg-white py-1 shadow-lg dark:border-zinc-700 dark:bg-zinc-800"
          >
            {items.map((item) => (
              <button
                key={item.label}
                type="button"
                role="menuitem"
                disabled={item.disabled}
                onClick={(e) => {
                  e.stopPropagation();
                  setOpen(false);
                  item.onSelect();
                }}
                className={`px-3 py-1.5 text-left text-sm hover:bg-zinc-100 focus:bg-zinc-100 focus:outline-none disabled:opacity-40 dark:hover:bg-zinc-700 dark:focus:bg-zinc-700 ${item.danger ? 'text-red-600 dark:text-red-400' : ''}`}
              >
                {item.label}
              </button>
            ))}
          </div>,
          document.body,
        )}
    </div>
  );
}
