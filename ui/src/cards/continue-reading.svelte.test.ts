// SPDX-License-Identifier: MIT

import { describe, expect, it } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';

import setup from '../index';
import { MOUNT, refusal, type Route, stubHost } from '../test/host';

const POSITIONS = `GET ${MOUNT}/positions`;

const position = (over: Record<string, unknown> = {}) => ({
  part_id: 6,
  file_name: 'bracket.pdf',
  page: 3,
  page_count: 12,
  updated_at: '2026-11-28T10:00:00Z',
  part_name: 'Shelf bracket',
  folder_path: 'Garage',
  ...over,
});

const NS = 'com.github.aux.suhteevah.pcl-instructions';

const draw = async (
  routes: Record<string, Route>,
  config: Record<string, unknown> = { count: '5' },
) => {
  const stub = stubHost(routes);
  await setup(stub.host);
  const Card = stub.cards.continue;
  if (Card === undefined) throw new Error('the module registered no card');
  await render(Card, {
    config,
    title: '',
    size: { w: 2, h: 2 },
    editing: false,
  });

  return stub;
};

describe('continue reading card', () => {
  it('card lists recent positions', async () => {
    await draw({
      [POSITIONS]: {
        status: 200,
        body: {
          positions: [
            position(),
            position({
              part_id: 7,
              part_name: 'Hook',
              file_name: 'h.pdf',
              page: 1,
              page_count: 4,
            }),
          ],
        },
      },
    });
    await expect.element(page.getByText('Shelf bracket')).toBeVisible();
    await expect.element(page.getByText('bracket.pdf')).toBeVisible();
    await expect.element(page.getByText('page 3 / 12')).toBeVisible();
    await expect.element(page.getByText('Hook')).toBeVisible();
    await expect.element(page.getByText('Continue reading')).toBeVisible();
  });

  it('card respects count', async () => {
    const stub = await draw(
      {
        [POSITIONS]: {
          status: 200,
          body: {
            positions: [1, 2, 3, 4].map((n) =>
              position({ part_id: n, part_name: `Part ${String(n)}` }),
            ),
          },
        },
      },
      { count: '2' },
    );
    await expect.element(page.getByText('Part 1')).toBeVisible();
    expect(page.getByText('Part 3').elements()).toHaveLength(0);
    expect(stub.made(POSITIONS)[0]?.query.get('limit')).toBe('2');
  });

  it('card links open the viewer at the page', async () => {
    await draw({
      [POSITIONS]: {
        status: 200,
        body: { positions: [position({ file_name: 'a b&c.pdf' })] },
      },
    });
    await expect
      .element(page.getByRole('link', { name: /Shelf bracket/ }))
      .toHaveAttribute(
        'href',
        `/m/${NS}/instructions?part=6&file=a+b%26c.pdf&page=3`,
      );
  });

  it('card empty and error states', async () => {
    await draw({ [POSITIONS]: { status: 200, body: { positions: [] } } });
    await expect.element(page.getByText('Nothing read yet')).toBeVisible();
  });

  it('card says one line when parts is unavailable', async () => {
    await draw({
      [POSITIONS]: refusal(503, 'instructions/PARTS_UNAVAILABLE'),
    });
    await expect
      .element(page.getByText('Parts is not available'))
      .toBeVisible();
    expect(page.getByRole('link').elements()).toHaveLength(0);
  });

  it('card says one line when the call fails', async () => {
    await draw({ [POSITIONS]: refusal(500, 'instructions/BOOM') });
    await expect
      .element(page.getByText("Couldn't load your reading places"))
      .toBeVisible();
    expect(page.getByRole('link').elements()).toHaveLength(0);
  });
});
