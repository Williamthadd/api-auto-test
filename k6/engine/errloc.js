// Turns an error thrown by a user script into a short message with the line
// number in the user's own file. hooks.js is written verbatim, so the numbers
// match what the editor shows. Portable.

const FRAME = /hooks\.js:(\d+):(\d+)/;

/** { line, column } of the first stack frame inside hooks.js, or null. */
export function locationOf(stack) {
  if (typeof stack !== 'string') return null;
  const m = FRAME.exec(stack);
  return m ? { line: Number(m[1]), column: Number(m[2]) } : null;
}

/** "message (hooks.js:12:5)" for any thrown value. */
export function describe(e) {
  const message = e && typeof e.message === 'string' ? e.message : String(e);
  const loc = e && locationOf(e.stack);
  return loc ? `${message} (hooks.js:${loc.line}:${loc.column})` : message;
}
