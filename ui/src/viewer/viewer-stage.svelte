<!-- SPDX-License-Identifier: MIT -->
<!--
  The page, fit to the stage's width at zoom 1, with what a finger and a wheel
  do to it.

  - one finger flicked sideways turns the page, while the page is not zoomed
    past its fit (zoomed in, a finger pans instead)
  - two fingers pinch the zoom, from 0.25 to 8, around the point between them
  - ctrl and the wheel (a trackpad pinch on a desktop sends the same) zoom
    around the pointer

  `touch-action` hands vertical panning to the browser at fit and both axes
  when zoomed in, and never the pinch, which is this component's.
-->
<script lang="ts">
  import { tick } from 'svelte';

  import { heldHost } from '../host';
  import { scoped } from '../log';
  import {
    distance,
    midpoint,
    pinchZoom,
    type Point,
    swipeOf,
    wheelZoom,
  } from './gestures';
  import PageCanvas from './page-canvas.svelte';
  import { useReader } from './reader.svelte';

  const t = heldHost().t;
  const reader = useReader();
  const log = scoped('stage');

  /** Room left and right of the page at fit, in CSS pixels. */
  const GUTTER = 16;

  let stage = $state<HTMLDivElement>();
  let stageWidth = $state(0);

  const fitWidth = $derived(Math.max(0, stageWidth - GUTTER * 2));
  const pageWidth = $derived(fitWidth * reader.zoom);
  const shown = $derived.by(() => {
    const count = reader.pageCount;
    const at = reader.page;

    return [at - 1, at, at + 1].filter((n) => n >= 1 && n <= count);
  });

  // Fingers on the stage, by pointer id. Plain, not reactive: nothing draws
  // from it.
  let fingers: { id: number; at: Point }[] = [];
  const touching = (id: number): boolean => fingers.some((f) => f.id === id);
  const place = (id: number, at: Point): void => {
    fingers = [...fingers.filter((f) => f.id !== id), { id, at }];
  };
  const lift = (id: number): void => {
    fingers = fingers.filter((f) => f.id !== id);
  };
  const points = (): Point[] => fingers.map((f) => f.at);
  let stroke: { from: Point; at: number } | undefined;
  let pinch: { distance: number; zoom: number } | undefined;

  const pointOf = (event: PointerEvent): Point => ({
    x: event.clientX,
    y: event.clientY,
  });

  /** Zooms to `next`, keeping the screen point `focus` over the same spot. */
  const zoomAround = async (next: number, focus: Point): Promise<void> => {
    const before = reader.zoom;
    reader.zoom = next;
    const ratio = reader.zoom / before;
    if (ratio === 1 || !stage) return;
    const current = stage.querySelector<HTMLElement>(
      '[data-part="viewer-page"]:not(.hidden)',
    );
    const box = current?.getBoundingClientRect();
    await tick();
    if (!box) return;
    stage.scrollLeft += (focus.x - box.left) * (ratio - 1);
    scrollParentOf(stage).scrollBy({ top: (focus.y - box.top) * (ratio - 1) });
    log.trace('zoom', { zoom: reader.zoom });
  };

  /** The element that scrolls the page vertically: the host's, or the document. */
  const scrollParentOf = (el: HTMLElement): Element => {
    for (let up = el.parentElement; up !== null; up = up.parentElement) {
      const { overflowY } = getComputedStyle(up);
      if (
        (overflowY === 'auto' || overflowY === 'scroll') &&
        up.scrollHeight > up.clientHeight
      ) {
        return up;
      }
    }

    return document.scrollingElement ?? document.documentElement;
  };

  /**
   * Brings the stage's top into view, and its left edge when zoomed in, if the
   * reader had scrolled past it.
   */
  const toTop = (el: HTMLElement): void => {
    const scroller = scrollParentOf(el);
    const root =
      scroller === document.scrollingElement ||
      scroller === document.documentElement;
    const top = root ? 0 : scroller.getBoundingClientRect().top;
    const offset = el.getBoundingClientRect().top - top;
    el.scrollLeft = 0;
    // Whole pixels, rounded up the page, so the top is never a fraction short.
    if (offset < 0) scroller.scrollBy({ top: Math.floor(offset) });
    log.debug('page top', { page: reader.page, offset });
  };

  // A turned page starts at its top. Pages are swapped in place inside the
  // host's scroller, so without this the next page opens at the offset the
  // last one was left at: the bottom of page 5 becomes the bottom of page 6.
  // Keys, buttons, swipes, the outline and the jump all move reader.page, so
  // this one effect covers every way of turning.
  let lastPage = 0;
  $effect(() => {
    const at = reader.page;
    const el = stage;
    const turned = lastPage !== 0 && at !== lastPage;
    lastPage = at;
    if (el && turned) toTop(el);
  });

  const down = (event: PointerEvent): void => {
    if (event.pointerType !== 'touch') return;
    place(event.pointerId, pointOf(event));
    const [a, b] = points();
    if (fingers.length === 1 && a) {
      stroke = { from: a, at: performance.now() };
    } else if (fingers.length === 2 && a && b) {
      stroke = undefined;
      pinch = { distance: distance(a, b), zoom: reader.zoom };
      log.trace('pinch start', { zoom: reader.zoom });
    }
  };

  const move = (event: PointerEvent): void => {
    if (!touching(event.pointerId)) return;
    place(event.pointerId, pointOf(event));
    const [a, b] = points();
    if (pinch && a && b) {
      void zoomAround(
        pinchZoom(pinch.zoom, pinch.distance, distance(a, b)),
        midpoint(a, b),
      );
    }
  };

  const up = (event: PointerEvent): void => {
    if (!touching(event.pointerId)) return;
    lift(event.pointerId);
    if (pinch) {
      if (fingers.length === 0) pinch = undefined;

      return;
    }
    const begun = stroke;
    stroke = undefined;
    // Zoomed in, a sideways stroke pans the page.
    if (!begun || reader.zoom > 1) return;
    const turn = swipeOf(
      begun.from,
      pointOf(event),
      performance.now() - begun.at,
    );
    if (turn === 'next') reader.next();
    if (turn === 'previous') reader.previous();
    if (turn) log.debug('swipe', { turn, page: reader.page });
  };

  const cancel = (event: PointerEvent): void => {
    lift(event.pointerId);
    stroke = undefined;
    if (fingers.length === 0) pinch = undefined;
  };

  /** Ctrl-wheel zoom. Not passive: the browser's own page zoom is stopped. */
  const wheel = (el: HTMLElement) => {
    const onWheel = (event: WheelEvent): void => {
      if (!event.ctrlKey) return;
      event.preventDefault();
      void zoomAround(wheelZoom(reader.zoom, event.deltaY), {
        x: event.clientX,
        y: event.clientY,
      });
    };
    // Safari's own pinch, which would zoom the whole page.
    const onGesture = (event: Event): void => {
      event.preventDefault();
    };
    el.addEventListener('wheel', onWheel, { passive: false });
    el.addEventListener('gesturestart', onGesture);

    return () => {
      el.removeEventListener('wheel', onWheel);
      el.removeEventListener('gesturestart', onGesture);
    };
  };
</script>

<div
  bind:this={stage}
  bind:clientWidth={stageWidth}
  {@attach wheel}
  data-part="viewer-stage"
  role="region"
  aria-label={t('instructions.viewer.stage')}
  data-zoom={reader.zoom}
  class="w-full overflow-x-auto py-4"
  style:touch-action={reader.zoom <= 1 ? 'pan-y' : 'pan-x pan-y'}
  onpointerdown={down}
  onpointermove={move}
  onpointerup={up}
  onpointercancel={cancel}
>
  {#if reader.pdf && fitWidth > 0}
    {#each shown as n (n)}
      <PageCanvas
        pdf={reader.pdf}
        page={n}
        width={pageWidth}
        current={n === reader.page}
      />
    {/each}
  {/if}
</div>
