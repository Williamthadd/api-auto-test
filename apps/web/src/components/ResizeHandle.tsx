import { useRef, type KeyboardEvent, type PointerEvent } from 'react';

const KEY_STEP = 16;

/**
 * A draggable divider between two panels. It reports each movement in px along its axis
 * (right or down is positive); the owner decides what that means for its panel. Keyboard:
 * the arrow keys move it by 16 px, so resizing does not need a mouse.
 */
export function ResizeHandle({
  axis,
  label,
  onMove,
  className = '',
}: {
  axis: 'x' | 'y';
  label: string;
  onMove: (delta: number) => void;
  className?: string;
}) {
  const last = useRef<number | null>(null);
  const along = (x: number, y: number) => (axis === 'x' ? x : y);
  const keys: Record<string, number> =
    axis === 'x'
      ? { ArrowRight: KEY_STEP, ArrowLeft: -KEY_STEP }
      : { ArrowDown: KEY_STEP, ArrowUp: -KEY_STEP };

  return (
    <div
      role="separator"
      tabIndex={0}
      aria-label={label}
      aria-orientation={axis === 'x' ? 'vertical' : 'horizontal'}
      onPointerDown={(e: PointerEvent<HTMLDivElement>) => {
        last.current = along(e.clientX, e.clientY);
        e.currentTarget.setPointerCapture(e.pointerId);
      }}
      onPointerMove={(e: PointerEvent<HTMLDivElement>) => {
        if (last.current === null) return;
        const now = along(e.clientX, e.clientY);
        const delta = now - last.current;
        last.current = now;
        if (delta !== 0) onMove(delta);
      }}
      onPointerUp={(e: PointerEvent<HTMLDivElement>) => {
        last.current = null;
        if (e.currentTarget.hasPointerCapture(e.pointerId)) {
          e.currentTarget.releasePointerCapture(e.pointerId);
        }
      }}
      onPointerCancel={() => {
        last.current = null;
      }}
      onKeyDown={(e: KeyboardEvent<HTMLDivElement>) => {
        const delta = keys[e.key];
        if (delta !== undefined) {
          e.preventDefault();
          onMove(delta);
        }
      }}
      className={`group flex shrink-0 touch-none items-center justify-center ${
        axis === 'x' ? 'w-2 cursor-col-resize' : 'h-2 cursor-row-resize'
      } ${className}`}
    >
      <span
        aria-hidden="true"
        className={`rounded-full bg-zinc-300 transition-colors group-hover:bg-indigo-400 group-focus-visible:bg-indigo-500 dark:bg-zinc-700 ${
          axis === 'x' ? 'h-10 w-0.5' : 'h-0.5 w-10'
        }`}
      />
    </div>
  );
}
