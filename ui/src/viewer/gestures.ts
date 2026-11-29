// SPDX-License-Identifier: MIT

// What a finger means, as plain functions over numbers, so the stage's
// handlers stay small and the arithmetic reads without a browser.

/** The zoom range, as a factor of the fit-to-width size. */
export const MIN_ZOOM = 0.25;
export const MAX_ZOOM = 8;

/** A zoom held to the range. Anything not a number keeps `fallback`. */
export const clampZoom = (zoom: number, fallback = 1): number =>
  Number.isFinite(zoom)
    ? Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, zoom))
    : fallback;

/** One touch point. */
export interface Point {
  readonly x: number;
  readonly y: number;
}

/** How far a finger must travel sideways to turn a page, in CSS pixels. */
export const SWIPE_MIN_PX = 50;
/** A swipe is mostly sideways: this much more horizontal than vertical. */
export const SWIPE_RATIO = 1.5;
/** A slow drag is reading, not turning. */
export const SWIPE_MAX_MS = 800;

/** The page a finger's stroke turns to, or undefined for no turn. */
export const swipeOf = (
  from: Point,
  to: Point,
  elapsedMs: number,
): 'next' | 'previous' | undefined => {
  const dx = to.x - from.x;
  const dy = to.y - from.y;
  if (elapsedMs > SWIPE_MAX_MS) return undefined;
  if (Math.abs(dx) < SWIPE_MIN_PX) return undefined;
  if (Math.abs(dx) < Math.abs(dy) * SWIPE_RATIO) return undefined;

  // A finger moving left pulls the next page in from the right.
  return dx < 0 ? 'next' : 'previous';
};

export const distance = (a: Point, b: Point): number =>
  Math.hypot(a.x - b.x, a.y - b.y);

export const midpoint = (a: Point, b: Point): Point => ({
  x: (a.x + b.x) / 2,
  y: (a.y + b.y) / 2,
});

/**
 * The zoom two fingers ask for: the start zoom times how far they spread,
 * held to the range. Fingers that started on one spot change nothing.
 */
export const pinchZoom = (
  startZoom: number,
  startDistance: number,
  nowDistance: number,
): number =>
  startDistance <= 0
    ? clampZoom(startZoom)
    : clampZoom(startZoom * (nowDistance / startDistance), startZoom);

/** One ctrl-wheel notch: about 10% per 100 px of wheel, in or out. */
export const wheelZoom = (zoom: number, deltaY: number): number =>
  clampZoom(zoom * Math.exp(-deltaY / 1000), zoom);
