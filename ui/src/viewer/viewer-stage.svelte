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

  A pinch changes no layout while the fingers are down: the pages are scaled
  and moved with a CSS transform that follows the fingers, and native panning
  is stopped while two fingers touch. When the last finger lifts the zoom is
  committed once, the transform goes, and the scroll is set once so the spot
  under the fingers stays under them. The page then repaints once, at its new
  width. Nothing is animated, so there is no motion to reduce.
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
  let pages = $state<HTMLDivElement>();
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

  /** A pinch in progress: where it began and where the fingers are now. */
  interface Pinch {
    distance: number;
    zoom: number;
    /** The fingers' midpoint at the start, in screen pixels. */
    from: Point;
    /** The midpoint now. */
    mid: Point;
    /** The zoom asked for now. */
    next: number;
    /** The start midpoint on the current page, in that page's pixels. */
    onPage: Point;
    /** The current page's width at the start. */
    pageWidth: number;
    /** The scroll offsets at the start, to discount a scroll under the pinch. */
    scrollLeft: number;
    scrollTop: number;
  }
  let pinch: Pinch | undefined;

  // What a pinch draws while the fingers are down: the transform on the page
  // wrapper, its origin, and the touch-action held for the whole gesture.
  let transform = $state<string | undefined>();
  let origin = $state<string | undefined>();
  let heldAction = $state<string | undefined>();

  const touchAction = $derived(
    heldAction ?? (reader.zoom <= 1 ? 'pan-y' : 'pan-x pan-y'),
  );

  const pointOf = (event: PointerEvent): Point => ({
    x: event.clientX,
    y: event.clientY,
  });

  const currentPage = (): HTMLElement | null =>
    stage?.querySelector<HTMLElement>(
      '[data-part="viewer-page"]:not(.hidden)',
    ) ?? null;

  const nextFrame = (): Promise<void> =>
    new Promise((resolve) => {
      requestAnimationFrame(() => {
        resolve();
      });
    });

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

  const vertical = (): Element | undefined =>
    stage ? scrollParentOf(stage) : undefined;

  /**
   * Sets the zoom to `next`, waits for the layout, then scrolls once so the
   * spot `onPage` of the current page (in its pixels at width `before`, ahead
   * of the zoom) sits at the screen point `focus`. Measured after the layout
   * settles, from the committed geometry.
   */
  const settleZoom = async (
    next: number,
    onPage: Point,
    before: number,
    focus: Point,
  ): Promise<void> => {
    const from = reader.zoom;
    reader.zoom = next;
    await tick();
    await nextFrame();
    const el = stage;
    const box = currentPage()?.getBoundingClientRect();
    if (!el || !box) return;
    const k = before > 0 ? box.width / before : 1;
    const dx = box.left + onPage.x * k - focus.x;
    const dy = box.top + onPage.y * k - focus.y;
    if (dx !== 0) el.scrollLeft += dx;
    if (dy !== 0) scrollParentOf(el).scrollBy({ top: dy });
    log.trace('zoom', () => ({
      from,
      zoom: reader.zoom,
      dx: Math.round(dx),
      dy: Math.round(dy),
    }));
  };

  /** Zooms to `next` around the screen point `focus` (ctrl-wheel). */
  const zoomAround = async (next: number, focus: Point): Promise<void> => {
    const box = currentPage()?.getBoundingClientRect();
    if (!box) {
      reader.zoom = next;

      return;
    }
    await settleZoom(
      next,
      { x: focus.x - box.left, y: focus.y - box.top },
      box.width,
      focus,
    );
  };

  /** Starts a pinch: measures once, before anything moves. */
  const startPinch = (a: Point, b: Point): void => {
    const from = midpoint(a, b);
    const box = currentPage()?.getBoundingClientRect();
    const wrap = pages?.getBoundingClientRect();
    pinch = {
      distance: distance(a, b),
      zoom: reader.zoom,
      from,
      mid: from,
      next: reader.zoom,
      onPage: box ? { x: from.x - box.left, y: from.y - box.top } : from,
      pageWidth: box?.width ?? 0,
      scrollLeft: stage?.scrollLeft ?? 0,
      scrollTop: vertical()?.scrollTop ?? 0,
    };
    heldAction = touchAction;
    origin = wrap
      ? `${String(from.x - wrap.left)}px ${String(from.y - wrap.top)}px`
      : '0 0';
    log.trace('pinch start', { zoom: reader.zoom });
  };

  /** Follows the fingers with the transform alone: no layout, no scroll. */
  const followPinch = (p: Pinch, a: Point, b: Point): void => {
    p.mid = midpoint(a, b);
    p.next = pinchZoom(p.zoom, p.distance, distance(a, b));
    const scale = p.zoom > 0 ? p.next / p.zoom : 1;
    const dx = p.mid.x - p.from.x;
    const dy = p.mid.y - p.from.y;
    transform = `translate(${String(dx)}px, ${String(dy)}px) scale(${String(scale)})`;
  };

  /** Ends a pinch: commits the zoom once and places the scroll once. */
  const commitPinch = async (p: Pinch): Promise<void> => {
    // A scroll that happened under the pinch moved the focus with it.
    const focus = {
      x: p.mid.x - ((stage?.scrollLeft ?? 0) - p.scrollLeft),
      y: p.mid.y - ((vertical()?.scrollTop ?? 0) - p.scrollTop),
    };
    transform = undefined;
    origin = undefined;
    try {
      await settleZoom(p.next, p.onPage, p.pageWidth, focus);
    } finally {
      heldAction = undefined;
    }
    log.debug('pinch end', { from: p.zoom, zoom: reader.zoom });
  };

  const endPinch = (): void => {
    const p = pinch;
    pinch = undefined;
    if (!p) return;
    commitPinch(p).catch((thrown: unknown) => {
      log.error('pinch commit failed', {
        reason: thrown instanceof Error ? thrown.message : 'unknown',
      });
    });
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
    } else if (fingers.length === 2 && a && b && !pinch) {
      stroke = undefined;
      startPinch(a, b);
    }
  };

  const move = (event: PointerEvent): void => {
    if (!touching(event.pointerId)) return;
    place(event.pointerId, pointOf(event));
    const [a, b] = points();
    if (pinch && a && b) followPinch(pinch, a, b);
  };

  const up = (event: PointerEvent): void => {
    if (!touching(event.pointerId)) return;
    lift(event.pointerId);
    if (pinch) {
      if (fingers.length === 0) endPinch();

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
    if (pinch && fingers.length === 0) endPinch();
  };

  // Ctrl-wheel notches, folded into one zoom per animation frame. A zoom
  // waits for the one before it to settle, so no two measure at once.
  let wheelAsk: { zoom: number; focus: Point } | undefined;
  let wheelFrame = 0;
  let wheelBusy = false;
  const runWheel = (): void => {
    if (wheelFrame !== 0 || wheelBusy || !wheelAsk) return;
    wheelFrame = requestAnimationFrame(() => {
      wheelFrame = 0;
      const ask = wheelAsk;
      wheelAsk = undefined;
      if (!ask) return;
      wheelBusy = true;
      zoomAround(ask.zoom, ask.focus)
        .catch((thrown: unknown) => {
          log.error('wheel zoom failed', {
            reason: thrown instanceof Error ? thrown.message : 'unknown',
          });
        })
        .finally(() => {
          wheelBusy = false;
          runWheel();
        });
    });
  };

  /**
   * Ctrl-wheel zoom, Safari's own pinch, and native panning under two
   * fingers. Not passive: each of them is stopped here.
   */
  const wheel = (el: HTMLElement) => {
    const onWheel = (event: WheelEvent): void => {
      if (!event.ctrlKey) return;
      event.preventDefault();
      wheelAsk = {
        zoom: wheelZoom(wheelAsk?.zoom ?? reader.zoom, event.deltaY),
        focus: { x: event.clientX, y: event.clientY },
      };
      runWheel();
    };
    // Safari's own pinch, which would zoom the whole page.
    const onGesture = (event: Event): void => {
      event.preventDefault();
    };
    // Two fingers are the pinch's: the browser does not pan under it. One
    // finger always scrolls.
    const onTouchMove = (event: TouchEvent): void => {
      if (event.touches.length >= 2 && event.cancelable) event.preventDefault();
    };
    el.addEventListener('wheel', onWheel, { passive: false });
    el.addEventListener('gesturestart', onGesture);
    el.addEventListener('gesturechange', onGesture);
    el.addEventListener('touchmove', onTouchMove, { passive: false });

    return () => {
      el.removeEventListener('wheel', onWheel);
      el.removeEventListener('gesturestart', onGesture);
      el.removeEventListener('gesturechange', onGesture);
      el.removeEventListener('touchmove', onTouchMove);
      if (wheelFrame !== 0) cancelAnimationFrame(wheelFrame);
      wheelFrame = 0;
      wheelAsk = undefined;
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
  style:touch-action={touchAction}
  onpointerdown={down}
  onpointermove={move}
  onpointerup={up}
  onpointercancel={cancel}
>
  <!--
    The outer box keeps the pages' own size, so a transform that shrinks them
    mid-pinch does not shrink the scroll area and move the scroll.
  -->
  <div class="w-max min-w-full">
    <div
      bind:this={pages}
      data-part="viewer-pages"
      style:transform
      style:transform-origin={origin}
      style:will-change={transform ? 'transform' : undefined}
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
  </div>
</div>
