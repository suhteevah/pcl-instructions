// SPDX-License-Identifier: MIT

import { afterEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';

import setup from '../index';
import { MOUNT, stubHost } from '../test/host';
import { bytesOf } from '../test/fixture';
import threePagesData from './fixtures/three-pages.pdf?inline';
import Viewer from './Viewer.svelte';

// A browser that refuses the worker: a page whose policy blocks workers throws
// from `new Worker`. The real pdf.js then runs in this thread, with the same
// worker module the bundle ships, and the viewer says so in a warning. This
// file is its own page, because pdf.js stays in-thread once it fell back.

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('viewer worker', () => {
  it('worker failure falls back to in-thread', async () => {
    const bytes = bytesOf(threePagesData);
    const warn = vi.spyOn(console, 'warn');
    let tried = 0;
    vi.stubGlobal('Worker', function Blocked() {
      tried += 1;
      throw new DOMException('workers are blocked', 'SecurityError');
    });

    const stub = stubHost({
      [`GET ${MOUNT}/documents`]: {
        status: 200,
        body: {
          documents: [
            {
              part_id: 5,
              part_name: 'Bike hook',
              folder_path: '',
              version: 1,
              file_name: 'hook-assembly.pdf',
              storage: 'local',
              path: 'parts/5/a1/hook-assembly.pdf',
              size: bytes.byteLength,
              sha256: 'ab'.repeat(32),
            },
          ],
          total: 1,
        },
      },
      'GET /api/v1/storages/local/content': () =>
        new Response(bytes.slice(0), { status: 200 }),
    });
    await setup(stub.host);
    await render(Viewer, { partId: 5, fileName: 'hook-assembly.pdf' });

    await expect
      .element(page.getByRole('button', { name: /^Page 1 of 3/ }))
      .toBeVisible();
    await expect
      .poll(
        () =>
          document.querySelectorAll('[data-part="viewer-page"][data-rendered]')
            .length,
      )
      .toBeGreaterThan(0);
    expect(tried).toBeGreaterThan(0);
    expect(
      warn.mock.calls.some((args) =>
        args.some(
          (arg) => typeof arg === 'string' && arg.includes('in-thread'),
        ),
      ),
    ).toBe(true);
  });
});
