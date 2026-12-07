// SPDX-License-Identifier: MIT

import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { page, userEvent } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';

import setup from '../index';
import { MOUNT, refusal, type Route, stubHost } from '../test/host';
import { bytesOf } from '../test/fixture';
import brokenData from './fixtures/broken.pdf?inline';
import threePagesData from './fixtures/three-pages.pdf?inline';
import { localKey } from './position';
import Viewer from './Viewer.svelte';

// The viewer against the real pdf.js: the bundle's own worker, the fixture's
// real bytes, real canvases. Nothing here mocks pdf.ts. The worker fallback has
// a file of its own, because a page that fell back stays in-thread for good.

const DOCUMENTS = `GET ${MOUNT}/documents`;
const CONTENT = 'GET /api/v1/storages/local/content';
const PUT = `PUT ${MOUNT}/positions/5/hook-assembly.pdf`;

const HOOK = {
  part_id: 5,
  part_name: 'Bike hook',
  folder_path: 'Garage / Bikes',
  version: 2,
  file_name: 'hook-assembly.pdf',
  storage: 'local',
  path: 'parts/5/a1/hook-assembly.pdf',
  size: 2048,
  sha256: 'ab'.repeat(32),
};

let threePages: ArrayBuffer;
let broken: ArrayBuffer;

beforeAll(() => {
  threePages = bytesOf(threePagesData);
  broken = bytesOf(brokenData);
});

const pdf = (bytes: ArrayBuffer) => () =>
  new Response(bytes.slice(0), {
    status: 200,
    headers: { 'content-type': 'application/pdf' },
  });

const listing = (row: Record<string, unknown> = HOOK) => ({
  status: 200,
  body: { documents: [row], total: 1 },
});

const open = async (
  routes: Record<string, Route> = {},
  props: { page?: number } = {},
) => {
  const stub = stubHost({
    [DOCUMENTS]: listing(),
    [CONTENT]: pdf(threePages),
    [PUT]: (call) => ({ status: 200, body: call.body }),
    ...routes,
  });
  await setup(stub.host);
  await render(Viewer, { partId: 5, fileName: 'hook-assembly.pdf', ...props });

  return stub;
};

const indicator = () => page.getByRole('button', { name: /^Page \d+ of 3/ });

const rendered = (): number[] =>
  [
    ...document.querySelectorAll<HTMLElement>(
      '[data-part="viewer-page"][data-rendered]',
    ),
  ]
    .map((el) => Number(el.dataset.page))
    .sort((a, b) => a - b);

const stage = (): HTMLElement => {
  const el = document.querySelector<HTMLElement>('[data-part="viewer-stage"]');
  if (!el) throw new Error('no stage');

  return el;
};

const touch = (type: string, x: number, y: number) =>
  new PointerEvent(type, {
    pointerId: 1,
    pointerType: 'touch',
    isPrimary: true,
    clientX: x,
    clientY: y,
    bubbles: true,
    cancelable: true,
  });

const swipe = (from: number, to: number) => {
  const el = stage();
  el.dispatchEvent(touch('pointerdown', from, 300));
  el.dispatchEvent(touch('pointermove', (from + to) / 2, 302));
  el.dispatchEvent(touch('pointerup', to, 304));
};

// One finger of a pinch: a touch pointer of its own id.
const finger = (type: string, id: number, x: number, y: number) =>
  new PointerEvent(type, {
    pointerId: id,
    pointerType: 'touch',
    isPrimary: id === 1,
    clientX: x,
    clientY: y,
    bubbles: true,
    cancelable: true,
  });

const frame = (): Promise<void> =>
  new Promise((resolve) => {
    requestAnimationFrame(() => {
      resolve();
    });
  });

const pagesOf = (): HTMLElement[] => [
  ...document.querySelectorAll<HTMLElement>('[data-part="viewer-page"]'),
];

const currentPage = (): HTMLElement => {
  const el = document.querySelector<HTMLElement>(
    '[data-part="viewer-page"]:not(.hidden)',
  );
  if (!el) throw new Error('no current page');

  return el;
};

const wrapper = (): HTMLElement => {
  const el = document.querySelector<HTMLElement>('[data-part="viewer-pages"]');
  if (!el) throw new Error('no page wrapper');

  return el;
};

/**
 * Two fingers spread from `spread` px apart to twice that around `mid`, in
 * `steps` moves with `pause` ms between them; `during` runs after each move.
 * Answers a function that lifts both fingers.
 */
const pinchOut = async (
  mid: { x: number; y: number },
  {
    spread = 200,
    steps = 4,
    pause = 0,
    during,
  }: {
    spread?: number;
    steps?: number;
    pause?: number;
    during?: () => void;
  } = {},
) => {
  const el = stage();
  const half = spread / 2;
  el.dispatchEvent(finger('pointerdown', 1, mid.x - half, mid.y));
  el.dispatchEvent(finger('pointerdown', 2, mid.x + half, mid.y));
  for (let step = 1; step <= steps; step += 1) {
    const now = half + (half * step) / steps;
    el.dispatchEvent(finger('pointermove', 1, mid.x - now, mid.y));
    el.dispatchEvent(finger('pointermove', 2, mid.x + now, mid.y));
    await frame();
    if (pause > 0) await new Promise((resolve) => setTimeout(resolve, pause));
    during?.();
  }

  return () => {
    el.dispatchEvent(finger('pointerup', 1, mid.x - spread, mid.y));
    el.dispatchEvent(finger('pointerup', 2, mid.x + spread, mid.y));
  };
};

/** Counts the sizes pdf.js gives the viewer's canvases: one per render. */
const countRenders = () => {
  const own = Object.getOwnPropertyDescriptor(
    HTMLCanvasElement.prototype,
    'width',
  );
  if (!own) throw new Error('no canvas width');
  const { get, set } = own as {
    get: (this: HTMLCanvasElement) => number;
    set: (this: HTMLCanvasElement, value: number) => void;
  };
  const counts = new Map<number, number>();
  Object.defineProperty(HTMLCanvasElement.prototype, 'width', {
    configurable: true,
    get(this: HTMLCanvasElement) {
      return get.call(this);
    },
    set(this: HTMLCanvasElement, value: number) {
      const at = this.closest<HTMLElement>('[data-part="viewer-page"]');
      if (at && value > 0) {
        const n = Number(at.dataset.page);
        counts.set(n, (counts.get(n) ?? 0) + 1);
      }
      set.call(this, value);
    },
  });

  return {
    counts,
    total: () => [...counts.values()].reduce((a, b) => a + b, 0),
    restore: () => {
      Object.defineProperty(HTMLCanvasElement.prototype, 'width', own);
    },
  };
};

afterEach(() => {
  localStorage.removeItem(localKey(5, 'hook-assembly.pdf'));
});

describe('viewer', () => {
  it('viewer opens at saved page', async () => {
    const stub = await open({
      [DOCUMENTS]: listing({
        ...HOOK,
        position: {
          page: 2,
          page_count: 3,
          updated_at: '2026-11-28T10:00:00Z',
        },
      }),
    });

    await expect.element(indicator()).toHaveTextContent('2 / 3');
    await expect.poll(rendered).toContain(2);
    // The lookup asked by the file's name, and the bytes came from the core.
    expect(stub.made(DOCUMENTS)[0]?.query.get('q')).toBe('hook-assembly.pdf');
    expect(stub.made(CONTENT)[0]?.query.get('path')).toBe(HOOK.path);
    await expect
      .element(page.getByRole('heading', { name: 'Bike hook' }))
      .toBeVisible();
  });

  it('query page wins over saved page', async () => {
    await open(
      {
        [DOCUMENTS]: listing({
          ...HOOK,
          position: {
            page: 2,
            page_count: 3,
            updated_at: '2026-11-28T10:00:00Z',
          },
        }),
      },
      { page: 3 },
    );

    await expect.element(indicator()).toHaveTextContent('3 / 3');
  });

  it('swipe and keys change page', async () => {
    await open();
    await expect.element(indicator()).toHaveTextContent('1 / 3');

    // A finger moving left turns to the next page.
    swipe(400, 100);
    await expect.element(indicator()).toHaveTextContent('2 / 3');
    swipe(100, 400);
    await expect.element(indicator()).toHaveTextContent('1 / 3');

    await userEvent.keyboard('{ArrowRight}');
    await expect.element(indicator()).toHaveTextContent('2 / 3');
    await userEvent.keyboard('{PageDown}');
    await expect.element(indicator()).toHaveTextContent('3 / 3');
    // The last page is the last.
    await userEvent.keyboard('{ArrowRight}');
    await expect.element(indicator()).toHaveTextContent('3 / 3');
    await userEvent.keyboard('{PageUp}');
    await expect.element(indicator()).toHaveTextContent('2 / 3');
    await userEvent.keyboard('{ArrowLeft}');
    await expect.element(indicator()).toHaveTextContent('1 / 3');
  });

  it('viewer keeps at most three rendered pages', async () => {
    await open();

    // Page 1 and its one neighbour.
    await expect.poll(rendered).toEqual([1, 2]);

    await userEvent.keyboard('{ArrowRight}');
    await expect.poll(rendered).toEqual([1, 2, 3]);

    // At page 3, page 1 is no neighbour and its canvas is let go.
    await userEvent.keyboard('{ArrowRight}');
    await expect.poll(rendered).toEqual([2, 3]);
    expect(
      document.querySelectorAll('[data-part="viewer-page"] canvas').length,
    ).toBeLessThanOrEqual(3);
  });

  it('position saves after settling', async () => {
    const stub = await open();
    await expect.element(indicator()).toHaveTextContent('1 / 3');

    await userEvent.keyboard('{ArrowRight}');
    await userEvent.keyboard('{ArrowRight}');
    await expect.element(indicator()).toHaveTextContent('3 / 3');

    // Nothing is written while the page may still move.
    await new Promise((resolve) => setTimeout(resolve, 1000));
    expect(stub.made(PUT)).toHaveLength(0);

    await expect.poll(() => stub.made(PUT).length, { timeout: 4000 }).toBe(1);
    expect(stub.made(PUT)[0]?.body).toEqual({ page: 3, page_count: 3 });
  });

  it('viewer falls back to local position when save is refused', async () => {
    await open({
      [PUT]: refusal(403, 'core/FORBIDDEN', 'operate_resource is required'),
    });
    await expect.element(indicator()).toHaveTextContent('1 / 3');

    await userEvent.keyboard('{ArrowRight}');

    await expect
      .element(page.getByText('Your place is saved on this device only'), {
        timeout: 5000,
      })
      .toBeVisible();
    const kept = JSON.parse(
      localStorage.getItem(localKey(5, 'hook-assembly.pdf')) ?? 'null',
    ) as unknown;
    expect(kept).toMatchObject({ page: 2, page_count: 3 });
  });

  it('page hide saves with keepalive', async () => {
    // The SDK's transport takes no keepalive, so the save made as the page
    // goes away is a fetch of its own; a 403 there keeps the place locally.
    const sent: { url: string; init: RequestInit | undefined }[] = [];
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      sent.push({ url, init });

      return Promise.resolve(new Response(null, { status: 403 }));
    });
    try {
      const stub = await open();
      await expect.element(indicator()).toHaveTextContent('1 / 3');

      await userEvent.keyboard('{ArrowRight}');
      window.dispatchEvent(new PageTransitionEvent('pagehide'));

      await expect.poll(() => sent.length).toBe(1);
      expect(sent[0]?.url).toBe(`${MOUNT}/positions/5/hook-assembly.pdf`);
      expect(sent[0]?.init).toMatchObject({
        method: 'PUT',
        keepalive: true,
        credentials: 'same-origin',
      });
      expect(
        JSON.parse(
          typeof sent[0]?.init?.body === 'string' ? sent[0].init.body : 'null',
        ),
      ).toEqual({
        page: 2,
        page_count: 3,
      });
      // Not sent again through the transport.
      expect(stub.made(PUT)).toHaveLength(0);
      await expect
        .element(page.getByText('Your place is saved on this device only'))
        .toBeVisible();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('network failure shows the download fallback', async () => {
    // A storage that redirects to another origin without CORS: fetch throws.
    await open({
      [CONTENT]: () => Promise.reject(new TypeError('Failed to fetch')),
    });

    await expect
      .element(page.getByText("This storage's files can't be shown here"))
      .toBeVisible();
    await expect
      .element(page.getByRole('link', { name: 'Download' }))
      .toBeVisible();
    expect(rendered()).toEqual([]);
  });

  it('viewer shows an error for a broken pdf', async () => {
    await open({ [CONTENT]: pdf(broken) });

    await expect
      .element(page.getByText("This PDF couldn't be opened"))
      .toBeVisible();
    const link = page.getByRole('link', { name: 'Download' });
    await expect.element(link).toBeVisible();
    expect(link.element().getAttribute('href')).toContain(
      '/api/v1/storages/local/content?path=parts%2F5%2Fa1%2Fhook-assembly.pdf',
    );
    expect(rendered()).toEqual([]);
  });

  it('viewer shows the redirect fallback', async () => {
    await open({
      [CONTENT]: () => {
        const answer = new Response(threePages.slice(0), { status: 200 });
        // What fetch reports after following a storage's 307.
        Object.defineProperty(answer, 'redirected', { value: true });

        return answer;
      },
    });

    await expect
      .element(page.getByText("This storage's files can't be shown here"))
      .toBeVisible();
    await expect
      .element(page.getByRole('link', { name: 'Download' }))
      .toBeVisible();
    expect(rendered()).toEqual([]);
  });

  it('turning a page starts the new page at its top', async () => {
    await open();
    await expect.element(indicator()).toHaveTextContent('1 / 3');
    await expect.poll(rendered).toContain(1);

    // Room below the page, so the document scrolls the way a tall page at
    // fit-to-width does on a desktop or a tablet.
    const room = document.createElement('div');
    room.style.height = '4000px';
    document.body.append(room);
    const scroller = document.scrollingElement ?? document.documentElement;

    const scrolledDown = async (): Promise<void> => {
      scroller.scrollTop = 2000;
      await expect
        .poll(() => stage().getBoundingClientRect().top)
        .toBeLessThan(0);
    };
    const atTop = async (): Promise<void> => {
      await expect
        .poll(() => stage().getBoundingClientRect().top)
        .toBeGreaterThanOrEqual(0);
      expect(scroller.scrollTop).toBeLessThan(2000);
    };

    try {
      // Keys.
      await scrolledDown();
      await userEvent.keyboard('{ArrowRight}');
      await expect.element(indicator()).toHaveTextContent('2 / 3');
      await atTop();

      // A swipe.
      await scrolledDown();
      swipe(100, 400);
      await expect.element(indicator()).toHaveTextContent('1 / 3');
      await atTop();

      // The outline.
      await userEvent.click(page.getByRole('button', { name: 'Outline' }));
      await scrolledDown();
      await userEvent.click(page.getByRole('button', { name: 'Step three' }));
      await expect.element(indicator()).toHaveTextContent('3 / 3');
      await atTop();
    } finally {
      room.remove();
    }
  });

  it('pinch does not change layout or scroll until fingers lift', async () => {
    await open();
    await expect.poll(rendered).toEqual([1, 2]);
    const el = stage();
    const scroller = document.scrollingElement ?? document.documentElement;
    const widths = pagesOf().map((p) => p.style.width);
    const top = scroller.scrollTop;
    const left = el.scrollLeft;

    const lift = await pinchOut(
      { x: 640, y: 450 },
      {
        steps: 5,
        during: () => {
          expect(el.dataset.zoom).toBe('1');
          expect(pagesOf().map((p) => p.style.width)).toEqual(widths);
          expect(wrapper().style.transform).toContain('scale(');
          expect(scroller.scrollTop).toBe(top);
          expect(el.scrollLeft).toBe(left);
        },
      },
    );
    lift();

    await expect.poll(() => el.dataset.zoom).toBe('2');
    expect(wrapper().style.transform).toBe('');
  });

  it('pinch commits zoom once on lift and keeps the focus point', async () => {
    await open();
    await expect.poll(rendered).toEqual([1, 2]);
    const mid = { x: 640, y: 450 };
    const before = currentPage().getBoundingClientRect();
    const q = { x: mid.x - before.left, y: mid.y - before.top };

    const lift = await pinchOut(mid);
    lift();

    await expect.poll(() => stage().dataset.zoom).toBe('2');
    await frame();
    await frame();
    const after = currentPage().getBoundingClientRect();
    const k = after.width / before.width;
    expect(k).toBeCloseTo(2, 2);
    expect(Math.abs(after.left + q.x * k - mid.x)).toBeLessThanOrEqual(3);
    expect(Math.abs(after.top + q.y * k - mid.y)).toBeLessThanOrEqual(3);
  });

  it('pinch repaints once after commit', async () => {
    await open();
    await expect.poll(rendered).toEqual([1, 2]);
    // Let the first paints finish before counting.
    await new Promise((resolve) => setTimeout(resolve, 300));
    const renders = countRenders();
    try {
      // A slow pinch: each pause is longer than the repaint wait.
      const lift = await pinchOut({ x: 640, y: 450 }, { steps: 3, pause: 250 });
      expect(renders.total()).toBe(0);
      lift();

      await expect.poll(() => stage().dataset.zoom).toBe('2');
      await expect.poll(() => renders.counts.get(1) ?? 0).toBe(1);
      await new Promise((resolve) => setTimeout(resolve, 500));
      for (const n of renders.counts.values()) expect(n).toBeLessThanOrEqual(1);
    } finally {
      renders.restore();
    }
  });

  it('two-finger touchmove is prevented, one-finger is not', async () => {
    await open();
    await expect.poll(rendered).toContain(1);
    const el = stage();
    const moved = (count: number): boolean => {
      const touches = Array.from(
        { length: count },
        (_, i) =>
          new Touch({
            identifier: i + 1,
            target: el,
            clientX: 400 + i * 200,
            clientY: 400,
          }),
      );

      return el.dispatchEvent(
        new TouchEvent('touchmove', {
          touches,
          targetTouches: touches,
          changedTouches: touches,
          bubbles: true,
          cancelable: true,
        }),
      );
    };

    // dispatchEvent answers false when the default was prevented.
    expect(moved(2)).toBe(false);
    expect(moved(1)).toBe(true);
  });

  it('ctrl-wheel zooms around the pointer once per frame', async () => {
    await open();
    await expect.poll(rendered).toEqual([1, 2]);
    const el = stage();
    const at = { x: 640, y: 450 };
    const before = currentPage().getBoundingClientRect();
    const q = { x: at.x - before.left, y: at.y - before.top };
    for (let i = 0; i < 5; i += 1) {
      el.dispatchEvent(
        new WheelEvent('wheel', {
          deltaY: -100,
          ctrlKey: true,
          clientX: at.x,
          clientY: at.y,
          bubbles: true,
          cancelable: true,
        }),
      );
    }

    await expect.poll(() => Number(el.dataset.zoom)).toBeGreaterThan(1.6);
    await frame();
    await frame();
    const after = currentPage().getBoundingClientRect();
    const k = after.width / before.width;
    expect(k).toBeCloseTo(Math.exp(0.5), 2);
    expect(Math.abs(after.left + q.x * k - at.x)).toBeLessThanOrEqual(3);
    expect(Math.abs(after.top + q.y * k - at.y)).toBeLessThanOrEqual(3);
  });

  it('outline jumps to its page', async () => {
    await open();
    await expect.element(indicator()).toHaveTextContent('1 / 3');

    await userEvent.click(page.getByRole('button', { name: 'Outline' }));
    await userEvent.click(page.getByRole('button', { name: 'Step three' }));

    await expect.element(indicator()).toHaveTextContent('3 / 3');
    await expect.poll(rendered).toContain(3);
  });
});

describe('viewer cover', () => {
  const COVERED = {
    ...HOOK,
    cover: { storage: 'local', path: 'parts/5/c9/built.png' },
  };

  it('shows the chosen cover in the bar and enlarges it on a tap', async () => {
    await open({ [DOCUMENTS]: listing(COVERED) });

    const button = page.getByRole('button', {
      name: "What you're making: Bike hook. Show it larger",
    });
    await expect.element(button).toBeVisible();
    const thumb = button.element().querySelector('img');
    expect(thumb?.getAttribute('src')).toBe(
      '/api/v1/storages/local/content?path=parts%2F5%2Fc9%2Fbuilt.png',
    );
    expect(thumb?.getAttribute('alt')).toBe('Bike hook');

    await userEvent.click(button);
    const dialog = page.getByRole('dialog');
    await expect.element(dialog).toBeVisible();
    await expect.element(dialog.getByText("What you're making")).toBeVisible();
    await expect
      .element(dialog.getByRole('img', { name: 'Bike hook' }))
      .toBeInTheDocument();

    await userEvent.keyboard('{Escape}');
    await expect.element(dialog).not.toBeInTheDocument();
  });

  it('draws no cover when the part has none', async () => {
    await open();

    await expect.element(indicator()).toBeVisible();
    expect(document.querySelector('[data-part="cover-button"]')).toBeNull();
    expect(document.querySelector('[data-part="cover"]')).toBeNull();
  });
});
