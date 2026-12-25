import { vi } from 'vitest';

/**
 * React Flow measures its boxes; jsdom has no layout. These stand-ins report a fixed size once,
 * which is enough for boxes to render and to be selected. Dragging needs a real browser.
 */
export function stubLayout() {
  class FakeResizeObserver {
    readonly callback: ResizeObserverCallback;
    constructor(callback: ResizeObserverCallback) {
      this.callback = callback;
    }
    observe(target: Element) {
      this.callback([{ target } as ResizeObserverEntry], this);
    }
    unobserve() {
      // nothing to stop
    }
    disconnect() {
      // nothing to stop
    }
  }
  vi.stubGlobal('ResizeObserver', FakeResizeObserver);
  vi.stubGlobal(
    'DOMMatrixReadOnly',
    class {
      m22 = 1;
    },
  );
  // Line labels are SVG text; jsdom has no getBBox at all, so there is nothing to spy on.
  Object.defineProperty(SVGElement.prototype, 'getBBox', {
    configurable: true,
    value: () => ({ x: 0, y: 0, width: 50, height: 10 }),
  });
  vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(240);
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(80);
}
