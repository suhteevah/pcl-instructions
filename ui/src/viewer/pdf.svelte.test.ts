// SPDX-License-Identifier: MIT

import { describe, expect, it } from 'vitest';

import { bytesOf } from '../test/fixture';
import threePagesData from './fixtures/three-pages.pdf?inline';
import { openPdf } from './pdf';

// pdf.ts against the real pdf.js and its real worker, below the components.

describe('pdf', () => {
  it('fast page flicks cancel off-window renders', async () => {
    const pdf = await openPdf(bytesOf(threePagesData));
    const canvases = [1, 2, 3].map(() => document.createElement('canvas'));
    try {
      // Three full-size renders start at once, the way a flick from page 1
      // to page 3 mounts and unmounts pages faster than they paint.
      const painted = canvases.map((canvas, index) =>
        pdf.render(index + 1, canvas, 2400),
      );
      expect(pdf.rendering).toBe(3);

      // Pages 1 and 2 leave the window before they finish.
      pdf.release(1, canvases[0]);
      pdf.release(2, canvases[1]);

      // Their renders answer false (cancelled, not a fault); page 3 paints.
      expect(await Promise.all(painted)).toEqual([false, false, true]);
      expect(pdf.rendering).toBe(0);
    } finally {
      await pdf.destroy();
    }
  });
});
