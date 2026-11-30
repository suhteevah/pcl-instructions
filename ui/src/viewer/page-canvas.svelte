<!-- SPDX-License-Identifier: MIT -->
<!--
  One page on one canvas. The viewer draws the current page and its two
  neighbours; a neighbour is painted but hidden, so turning to it shows a
  finished page. When this component goes the canvas is emptied and pdf.js lets
  the page go, which is what keeps a 200-page manual inside a phone's memory.

  A change of width (a committed zoom, rotation) stretches the painted bitmap
  at once and repaints after a short pause, so a run of ctrl-wheel notches
  repaints once. A pinch never changes the width while the fingers are down
  (the stage scales the pages with a transform), so it repaints once, after
  the fingers lift.
-->
<script lang="ts">
  import { onDestroy } from 'svelte';

  import { scoped } from '../log';
  import type { Pdf } from './pdf';

  let {
    pdf,
    page,
    width,
    current,
  }: { pdf: Pdf; page: number; width: number; current: boolean } = $props();

  /** How long a new width waits before it is repainted. */
  const REPAINT_MS = 150;

  const log = scoped('page');

  let canvas = $state<HTMLCanvasElement>();
  let painted = $state(false);
  let lastWidth = 0;

  const height = $derived.by(() => {
    const size = pdf.size(page);

    return (width * size.height) / size.width;
  });

  $effect(() => {
    const target = canvas;
    const at = width;
    if (!target || at <= 0) return;
    // The first paint goes at once; a resize waits for the gesture to rest.
    const wait = lastWidth === 0 ? 0 : REPAINT_MS;
    const timer = setTimeout(() => {
      lastWidth = at;
      pdf.render(page, target, at).then(
        (done) => {
          if (done) painted = true;
        },
        (thrown: unknown) => {
          log.error('paint failed', {
            page,
            reason: thrown instanceof Error ? thrown.message : 'unknown',
          });
        },
      );
    }, wait);

    return () => {
      clearTimeout(timer);
    };
  });

  onDestroy(() => {
    // The render still running on this canvas is cancelled first, then the
    // canvas is emptied: a zero-sized canvas hands its bitmap back at once,
    // and iOS counts canvas memory per page and kills a tab that holds too
    // much.
    pdf.release(page, canvas);
    if (canvas) {
      canvas.width = 0;
      canvas.height = 0;
    }
  });
</script>

<div
  data-part="viewer-page"
  data-page={page}
  data-rendered={painted ? '' : undefined}
  class="mx-auto bg-white shadow-sm"
  class:hidden={!current}
  style:width="{width}px"
  style:height="{height}px"
  aria-hidden={!current}
>
  <canvas bind:this={canvas} class="block h-full w-full"></canvas>
</div>
