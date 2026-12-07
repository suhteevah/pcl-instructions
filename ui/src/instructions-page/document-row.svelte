<!-- SPDX-License-Identifier: MIT -->
<!--
  One PDF: what it is, how big, where the person stopped, and the two places
  to go. A part whose cover was chosen in Parts shows it as a small square
  before the name; a part with none shows nothing there. The whole left side opens the viewer; the part link is beside it
  rather than inside it, because a link cannot hold a link. Both are at least
  44 px, which is what a finger needs.
-->
<script lang="ts">
  import { formatBytes } from '@prusa/connect-ui/i18n';

  import CoverPicture from '../cover-picture.svelte';
  import { heldHost } from '../host';
  import type { DocumentRow } from './documents.svelte';
  import { partHref, viewerHref } from './spot';

  let {
    document: row,
    onOpen,
  }: { document: DocumentRow; onOpen: (row: DocumentRow) => void } = $props();

  const t = heldHost().t;
  const position = $derived(row.position);

  /** A plain click is the page's to take; a new-tab click is the browser's. */
  const open = (event: MouseEvent): void => {
    if (
      event.defaultPrevented ||
      event.button !== 0 ||
      event.metaKey ||
      event.ctrlKey ||
      event.shiftKey ||
      event.altKey
    ) {
      return;
    }
    event.preventDefault();
    onOpen(row);
  };
</script>

<li class="flex items-stretch gap-2 border-b border-border last:border-b-0">
  <a
    href={viewerHref(location.pathname, row)}
    onclick={open}
    class="flex min-h-touch-target min-w-0 flex-1 items-center gap-3 py-2 outline-none focus-visible:ring-2 focus-visible:ring-ring"
  >
    {#if row.cover}
      <CoverPicture cover={row.cover} alt={row.part_name} class="size-12" />
    {/if}
    <span class="flex min-w-0 flex-1 flex-col justify-center gap-0.5">
      <span class="truncate text-sm font-medium">{row.part_name}</span>
      <span class="flex flex-wrap items-center gap-x-2 gap-y-1">
        <span class="truncate text-xs text-muted-foreground"
          >{row.file_name}</span
        >
        <span class="text-xs text-muted-foreground tabular-nums"
          >{formatBytes(row.size)}</span
        >
        {#if position}
          <span
            class="rounded-xs border border-border px-1.5 py-0.5 text-xs tabular-nums"
            >{t('instructions.row.position', {
              page: position.page,
              count: position.page_count,
            })}</span
          >
        {/if}
      </span>
    </span>
  </a>
  <a
    href={partHref(row.part_id)}
    aria-label={t('instructions.row.part', { name: row.part_name })}
    class="flex min-h-touch-target min-w-touch-target items-center justify-center px-2 text-xs text-muted-foreground underline-offset-2 outline-none hover:text-foreground hover:underline focus-visible:ring-2 focus-visible:ring-ring"
  >
    {t('instructions.row.partLink')}
  </a>
</li>
