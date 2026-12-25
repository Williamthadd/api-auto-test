// Evaluated first (main.js and flow.js import it before anything else), so it runs before
// the user's hooks.js. k6 exposes `open()` (reads any file the worker user can
// read) and `require()` (loads local and remote modules, and the module loader
// is not covered by --blacklist-ip) to every script. User code gets neither:
// the engine keeps the real open() for itself and readFile() is its only user.
//
// Static imports in hooks.js are restricted separately, by the API and the
// worker, to a list of k6 built-in modules (apps/api/internal/scriptcheck).

const realOpen = globalThis.open;
const realRequire = globalThis.require;

/** Reads a file of the run directory. For engine modules only: hooks.js cannot import this one. */
export function readFile(path) {
  return realOpen(path);
}

/**
 * Loads the hooks module of one step of a flow. Only during init, and only
 * these files: the worker writes them after checking their imports.
 */
export function loadStepHooks(step) {
  return realRequire(`./step-${Number(step)}/hooks.js`);
}

function blocked(name) {
  return function () {
    throw new Error(`${name}() is not available in scripts`);
  };
}

globalThis.open = blocked('open');
globalThis.require = blocked('require');
