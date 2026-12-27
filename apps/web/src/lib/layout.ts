/** Panel sizes in px. The panels can be dragged within these bounds. */
export const SIDEBAR_DEFAULT = 288;
export const SIDEBAR_MIN = 200;
export const SIDEBAR_MAX = 560;
export const RESPONSE_DEFAULT = 280;
export const RESPONSE_MIN = 96;
export const RESULTS_DEFAULT = 320;
export const RESULTS_MIN = 140;
export const CHAT_DEFAULT = 380;
export const CHAT_MIN = 300;
export const CHAT_MAX = 800;

/** The response panel may take most of the window but always leaves room for the request. */
export function responseMax(viewportHeight: number): number {
  return Math.max(RESPONSE_MIN, viewportHeight - 260);
}

export function clamp(n: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, n));
}
