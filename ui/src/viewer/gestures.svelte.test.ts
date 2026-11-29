// SPDX-License-Identifier: MIT

import { describe, expect, it } from 'vitest';

import {
  clampZoom,
  MAX_ZOOM,
  MIN_ZOOM,
  pinchZoom,
  SWIPE_MAX_MS,
  SWIPE_MIN_PX,
  swipeOf,
  wheelZoom,
} from './gestures';

// The arithmetic behind the fingers and the wheel. Pure functions; the file
// name carries `.svelte.` only because the browser lane includes nothing else.

const at = (x: number, y = 0) => ({ x, y });

describe('gestures', () => {
  it('swipe turns only past the threshold, sideways and quick', () => {
    // A finger moving left pulls the next page in.
    expect(swipeOf(at(300), at(300 - SWIPE_MIN_PX), 200)).toBe('next');
    expect(swipeOf(at(100), at(100 + SWIPE_MIN_PX), 200)).toBe('previous');
    // Just short of the threshold is reading, not turning.
    expect(swipeOf(at(300), at(300 - SWIPE_MIN_PX + 1), 200)).toBeUndefined();
    // Mostly vertical is a scroll.
    expect(swipeOf(at(300, 0), at(200, 100), 200)).toBeUndefined();
    expect(swipeOf(at(300, 0), at(140, 100), 200)).toBe('next');
    // A slow drag is not a flick.
    expect(swipeOf(at(300), at(100), SWIPE_MAX_MS + 1)).toBeUndefined();
    expect(swipeOf(at(300), at(100), SWIPE_MAX_MS)).toBe('next');
  });

  it('pinch scales by the spread and clamps to 0.25..8', () => {
    expect(pinchZoom(1, 100, 200)).toBe(2);
    expect(pinchZoom(2, 100, 50)).toBe(1);
    expect(pinchZoom(4, 100, 1000)).toBe(MAX_ZOOM);
    expect(pinchZoom(0.5, 100, 10)).toBe(MIN_ZOOM);
    // Fingers that started on one spot change nothing.
    expect(pinchZoom(1.5, 0, 300)).toBe(1.5);
    expect(MIN_ZOOM).toBe(0.25);
    expect(MAX_ZOOM).toBe(8);
  });

  it('wheel zooms in on a scroll up and clamps', () => {
    expect(wheelZoom(1, -100)).toBeGreaterThan(1);
    expect(wheelZoom(1, 100)).toBeLessThan(1);
    expect(wheelZoom(MAX_ZOOM, -1000)).toBe(MAX_ZOOM);
    expect(wheelZoom(MIN_ZOOM, 1000)).toBe(MIN_ZOOM);
    expect(clampZoom(Number.NaN, 2)).toBe(2);
  });
});
