import '@testing-library/jest-dom/vitest';
import { cleanup } from '@testing-library/react';
import { afterEach } from 'vitest';

// jsdom does no layout, so it has no scrolling. (Some tests run in plain Node, without a DOM.)
if (typeof Element !== 'undefined') Element.prototype.scrollIntoView = () => undefined;

afterEach(() => {
  cleanup();
});
