// SPDX-License-Identifier: MIT

import { afterEach, describe, expect, it } from 'vitest';
import { formatBytes } from '@prusa/connect-ui/i18n';
import { page, userEvent } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';

import setup from '../index';
import { MOUNT, refusal, type Route, stubHost } from '../test/host';
import { goTo } from './spot';

// The whole module, driven the way the app drives it: the stub host runs the
// bundle's own setup, the setup registers its page, and each case renders the
// component that was registered.

const DOCUMENTS = `GET ${MOUNT}/documents`;

const doc = (over: Record<string, unknown> = {}) => ({
  part_id: 5,
  part_name: 'Bike hook',
  folder_path: 'Garage / Bikes',
  version: 2,
  file_name: 'hook-assembly.pdf',
  storage: 'local',
  path: 'parts/5/a1/hook-assembly.pdf',
  size: 2048,
  sha256: 'ab'.repeat(32),
  ...over,
});

const HOOK = doc();
const SHELF = doc({
  part_id: 6,
  part_name: 'Shelf bracket',
  file_name: 'bracket.pdf',
  position: {
    page: 3,
    page_count: 12,
    updated_at: '2026-11-28T10:00:00Z',
  },
});
const LOOSE = doc({
  part_id: 7,
  part_name: 'Loose clip',
  folder_path: '',
  file_name: 'clip.pdf',
});

const page1 = (documents: unknown[], extra: Record<string, unknown> = {}) => ({
  status: 200,
  body: { documents, total: documents.length, ...extra },
});

const open = async (routes: Record<string, Route> = {}) => {
  const stub = stubHost(routes);
  await setup(stub.host);
  const Page = stub.pages.instructions;
  if (Page === undefined)
    throw new Error('the module registered no instructions page');
  await render(Page);

  return stub;
};

afterEach(() => {
  history.replaceState(null, '', location.pathname);
});

describe('instructions page', () => {
  it('page lists documents grouped by folder', async () => {
    await open({ [DOCUMENTS]: page1([HOOK, SHELF, LOOSE]) });

    await expect
      .element(page.getByRole('heading', { name: 'Garage / Bikes' }))
      .toBeVisible();
    await expect
      .element(page.getByRole('heading', { name: 'Top of Parts' }))
      .toBeVisible();
    // Two parts share the one header.
    expect(
      page.getByRole('heading', { name: 'Garage / Bikes' }).elements(),
    ).toHaveLength(1);
    await expect.element(page.getByText('Bike hook')).toBeVisible();
    await expect.element(page.getByText('hook-assembly.pdf')).toBeVisible();
    await expect.element(page.getByText('Loose clip')).toBeVisible();
    await expect
      .element(page.getByText(formatBytes(2048)).first())
      .toBeVisible();
  });

  it('search narrows the list', async () => {
    const stub = await open({
      [DOCUMENTS]: (call) => {
        const q = (call.query.get('q') ?? '').toLowerCase();
        const all = [HOOK, SHELF];

        return page1(all.filter((d) => d.part_name.toLowerCase().includes(q)));
      },
    });
    await expect.element(page.getByText('Shelf bracket')).toBeVisible();

    await userEvent.fill(page.getByRole('searchbox'), 'hook');

    await expect
      .element(page.getByText('Shelf bracket'))
      .not.toBeInTheDocument();
    await expect.element(page.getByText('Bike hook')).toBeVisible();
    const last = stub.made(DOCUMENTS).at(-1);
    expect(last?.query.get('q')).toBe('hook');
    // One request for the whole word, not one per key.
    expect(stub.made(DOCUMENTS)).toHaveLength(2);
  });

  it('row shows position chip', async () => {
    await open({ [DOCUMENTS]: page1([HOOK, SHELF]) });

    await expect.element(page.getByText('page 3 / 12')).toBeVisible();
    expect(page.getByText(/^page \d+ \/ \d+$/).elements()).toHaveLength(1);
  });

  it('row links to the part', async () => {
    await open({ [DOCUMENTS]: page1([HOOK]) });
    await expect.element(page.getByText('Bike hook')).toBeVisible();

    const link = page.getByRole('link', {
      name: /Bike hook.*Parts|Parts.*Bike hook/,
    });
    await expect
      .element(link)
      .toHaveAttribute('href', '/m/com.github.aux.prusa3d.parts/parts?part=5');
    const box = link.element().getBoundingClientRect();
    expect(box.height).toBeGreaterThanOrEqual(44);
    expect(box.width).toBeGreaterThanOrEqual(44);
  });

  it('row opens the viewer link with part and file', async () => {
    await open({ [DOCUMENTS]: page1([SHELF]) });
    await expect.element(page.getByText('Shelf bracket')).toBeVisible();

    const row = page.getByRole('link', { name: /bracket\.pdf/ });
    const href = row.element().getAttribute('href') ?? '';
    const query = new URLSearchParams(href.slice(href.indexOf('?')));
    expect(query.get('part')).toBe('6');
    expect(query.get('file')).toBe('bracket.pdf');
    expect(query.get('page')).toBe('3');
    expect(row.element().getBoundingClientRect().height).toBeGreaterThanOrEqual(
      44,
    );
  });

  it('load more appends the next page', async () => {
    const stub = await open({
      [DOCUMENTS]: (call) =>
        call.query.get('offset') === '1'
          ? { status: 200, body: { documents: [SHELF], total: 2 } }
          : { status: 200, body: { documents: [HOOK], total: 2, next: 1 } },
    });
    await expect.element(page.getByText('Bike hook')).toBeVisible();

    await userEvent.click(page.getByRole('button', { name: 'Load more' }));

    await expect.element(page.getByText('Shelf bracket')).toBeVisible();
    await expect.element(page.getByText('Bike hook')).toBeVisible();
    await expect
      .element(page.getByRole('button', { name: 'Load more' }))
      .not.toBeInTheDocument();
    expect(stub.made(DOCUMENTS).at(-1)?.query.get('offset')).toBe('1');
  });

  it('page shows parts unavailable', async () => {
    await open({
      [DOCUMENTS]: refusal(
        503,
        'instructions/PARTS_UNAVAILABLE',
        'Parts is not installed',
      ),
    });

    await expect
      .element(page.getByText('Parts is not available'))
      .toBeVisible();
    await expect
      .element(page.getByText('instructions/PARTS_UNAVAILABLE'))
      .toBeVisible();
    await expect
      .element(page.getByText('No PDFs in Parts yet'))
      .not.toBeInTheDocument();
  });

  it('page shows empty state', async () => {
    await open({ [DOCUMENTS]: page1([]) });

    await expect.element(page.getByText('No PDFs in Parts yet')).toBeVisible();
  });

  it('query params open the viewer', async () => {
    history.replaceState(
      null,
      '',
      `${location.pathname}?part=6&file=bracket.pdf&page=3`,
    );
    const stub = await open({ [DOCUMENTS]: page1([SHELF]) });

    await expect.element(page.getByText('bracket.pdf')).toBeVisible();
    await expect.element(page.getByTestId('viewer')).toBeInTheDocument();
    await expect
      .element(page.getByRole('heading', { name: 'Shelf bracket' }))
      .toBeVisible();
    // The list is not drawn behind the viewer. The one documents call is the
    // viewer finding its file by name, not the list's first page.
    await expect.element(page.getByRole('searchbox')).not.toBeInTheDocument();
    await expect.poll(() => stub.made(DOCUMENTS).length).toBe(1);
    expect(stub.made(DOCUMENTS)[0]?.query.get('q')).toBe('bracket.pdf');
  });

  it('popstate on another path leaves the page as it is', async () => {
    const ours = location.pathname;
    history.replaceState(null, '', `${ours}?part=6&file=bracket.pdf&page=3`);
    await open({ [DOCUMENTS]: page1([SHELF]) });
    await expect.element(page.getByTestId('viewer')).toBeInTheDocument();

    // The app's router moved to another screen. This page is about to be
    // unmounted and must not redraw the list under the next one.
    history.pushState(null, '', '/m/elsewhere');
    window.dispatchEvent(new PopStateEvent('popstate'));
    await new Promise((resolve) => setTimeout(resolve, 50));

    await expect.element(page.getByTestId('viewer')).toBeInTheDocument();
    await expect.element(page.getByRole('searchbox')).not.toBeInTheDocument();
    history.replaceState(null, '', ours);
  });
});

describe('goTo', () => {
  const fakeWindow = (pathname: string, search: string) => {
    const pushed: string[] = [];
    const told: string[] = [];

    return {
      pushed,
      told,
      target: {
        location: { pathname, search },
        history: {
          pushState: (_data: unknown, _unused: string, href: string) => {
            pushed.push(href);
          },
        },
        dispatchEvent: (event: Event) => {
          told.push(event.type);

          return true;
        },
      },
    };
  };

  it('goTo pushes once and skips an unchanged address', () => {
    const at = fakeWindow('/m/x/instructions', '?part=6&file=a.pdf');

    goTo('/m/x/instructions?part=6&file=a.pdf', at.target);
    expect(at.pushed).toHaveLength(0);
    expect(at.told).toHaveLength(0);

    goTo('/m/x/instructions?part=7&file=b.pdf', at.target);
    expect(at.pushed).toEqual(['/m/x/instructions?part=7&file=b.pdf']);
    expect(at.told).toEqual(['popstate']);
  });
});

describe('cover thumbnails', () => {
  it('a row with a chosen cover draws it from the storage route', async () => {
    const covered = doc({
      cover: { storage: 'local', path: 'parts/5/c9/built hook.png' },
    });
    await open({ [DOCUMENTS]: page1([covered, SHELF]) });

    const thumb = page.getByRole('img', { name: 'Bike hook' });
    await expect.element(thumb).toBeInTheDocument();
    const img = thumb.element() as HTMLImageElement;
    // The host's storage route, as the person: never inline data.
    expect(img.getAttribute('src')).toBe(
      '/api/v1/storages/local/content?path=parts%2F5%2Fc9%2Fbuilt%20hook.png',
    );
    expect(img.getAttribute('loading')).toBe('lazy');
    // The box has its size before the image arrives.
    const box = img.closest<HTMLElement>('[data-part="cover"]');
    const rect = box?.getBoundingClientRect();
    expect(rect?.width).toBeGreaterThan(0);
    expect(rect?.width).toBe(rect?.height);
  });

  it('a row without a cover draws no picture at all', async () => {
    await open({ [DOCUMENTS]: page1([HOOK, SHELF, LOOSE]) });

    await expect
      .element(page.getByRole('heading', { name: 'Garage / Bikes' }))
      .toBeVisible();
    expect(document.querySelectorAll('[data-part="cover"]')).toHaveLength(0);
    expect(document.querySelectorAll('img')).toHaveLength(0);
  });
});
