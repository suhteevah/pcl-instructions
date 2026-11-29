<!-- SPDX-License-Identifier: MIT -->
<!--
  The "Continue reading" dashboard card: the person's latest places, newest
  first, each a link into the viewer at its page. `count` (a number setting of
  module.yaml, held as text) says how many; the route allows ten at most.
  Parts being away or the call failing leaves one muted line and no list.
-->
<script lang="ts">
  import { TilePanel } from '@prusa/connect-ui/primitives';
  import type { CardProps } from '@prusa/connect-ui/slots';
  import { bind, type components } from 'instructions-client';
  import { onMount } from 'svelte';

  import { describeFault } from '@prusa/connect-ui/i18n';

  import { heldHost } from '../host';
  import { scoped } from '../log';

  type Recent = components['schemas']['RecentPosition'];

  let { config, title }: CardProps = $props();

  const host = heldHost();
  const t = host.t;
  const log = scoped('continue-card');

  const DEFAULT_COUNT = 5;
  const MAX_COUNT = 10;

  /** The setting as a whole number from 1 to 10, or the default. */
  const countOf = (written: unknown): number => {
    // A blank setting is unset, not 0 (Number('') is 0).
    const n =
      typeof written === 'string' && written.trim() !== ''
        ? Number(written)
        : written;
    if (typeof n !== 'number' || !Number.isInteger(n)) return DEFAULT_COUNT;

    return Math.min(MAX_COUNT, Math.max(1, n));
  };

  const count = $derived(countOf(config.count));

  let positions = $state.raw<readonly Recent[]>([]);
  let status = $state<'loading' | 'ready' | 'unavailable' | 'failed'>(
    'loading',
  );

  /** Where one place opens: the viewer at its page. */
  const hrefOf = (row: Recent): string => {
    const query = new URLSearchParams({
      part: String(row.part_id),
      file: row.file_name,
      page: String(row.page),
    });

    return `${host.pageHref('instructions')}?${query.toString()}`;
  };

  onMount(() => {
    const api = bind(host.client);
    const mine = new AbortController();
    const signal = AbortSignal.any([mine.signal, host.signal]);
    const started = performance.now();
    const asked = count;
    log.debug('list positions', { limit: asked });

    api
      .listPositions({ query: { limit: asked } }, signal)
      .then((answered) => {
        positions = answered.positions.slice(0, asked);
        status = 'ready';
        log.debug('listed positions', () => ({
          count: positions.length,
          ms: Math.round(performance.now() - started),
        }));
      })
      .catch((thrown: unknown) => {
        if (signal.aborted) return;
        const code = describeFault(thrown).code;
        status =
          code === 'instructions/PARTS_UNAVAILABLE' ? 'unavailable' : 'failed';
        log.error('list positions failed', {
          code: code ?? 'none',
          ms: Math.round(performance.now() - started),
        });
      });

    return () => {
      mine.abort();
    };
  });
</script>

<div class="contents" data-part="instructions-continue-card">
  <TilePanel
    title={title.trim() === '' ? t('instructions.card.continue.name') : title}
  >
    {#if status === 'unavailable'}
      <p class="text-sm text-muted-foreground">
        {t('error.instructions/PARTS_UNAVAILABLE')}
      </p>
    {:else if status === 'failed'}
      <p class="text-sm text-muted-foreground">
        {t('instructions.card.continue.failed')}
      </p>
    {:else if status === 'ready' && positions.length === 0}
      <p class="text-sm text-muted-foreground">
        {t('instructions.card.continue.empty')}
      </p>
    {:else if status === 'ready'}
      <ul class="flex flex-col">
        {#each positions as row (`${String(row.part_id)}/${row.file_name}`)}
          <li class="border-b border-border last:border-b-0">
            <a
              href={hrefOf(row)}
              class="flex min-h-touch-target min-w-0 flex-col justify-center gap-0.5 py-1.5 outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <span class="truncate text-sm font-medium">{row.part_name}</span>
              <span class="flex items-center gap-2">
                <span class="truncate text-xs text-muted-foreground"
                  >{row.file_name}</span
                >
                <span
                  class="shrink-0 text-xs text-muted-foreground tabular-nums"
                  >{t('instructions.row.position', {
                    page: row.page,
                    count: row.page_count,
                  })}</span
                >
              </span>
            </a>
          </li>
        {/each}
      </ul>
    {/if}
  </TilePanel>
</div>
