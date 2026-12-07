<!-- SPDX-License-Identifier: MIT -->
<!--
  The top bar: back, the cover the part has in Parts when one was chosen (tap
  it for a larger one), the title, `page x / y` (tap to type a page), the
  outline when the PDF has one, the part in Parts, and the download. The cover
  is a thumbnail in the bar, so it takes no room from the page. On a narrow
  viewer it slides away while the person scrolls down and comes back when
  they scroll up; `collapsed` is the viewer's call.
-->
<script lang="ts">
  import { Button } from '@prusa/connect-ui/primitives';
  import ArrowLeftIcon from '@lucide/svelte/icons/arrow-left';
  import DownloadIcon from '@lucide/svelte/icons/download';
  import ListTreeIcon from '@lucide/svelte/icons/list-tree';
  import PackageIcon from '@lucide/svelte/icons/package';

  import CoverPicture from '../cover-picture.svelte';
  import { heldHost } from '../host';
  import { scoped } from '../log';
  import CoverDialog from './cover-dialog.svelte';
  import { goTo, partHref } from '../instructions-page/spot';
  import OutlineList from './outline-list.svelte';
  import PageJump from './page-jump.svelte';
  import { useReader } from './reader.svelte';

  let { collapsed }: { collapsed: boolean } = $props();

  const t = heldHost().t;
  const reader = useReader();
  /** The list is the page's own path with no query. */
  const listHref = location.pathname;

  let outlineOpen = $state(false);
  let coverOpen = $state(false);
  const log = scoped('viewer-bar');

  const ready = $derived(reader.status === 'ready');
  const title = $derived(reader.row?.part_name ?? reader.fileName);
  const hasOutline = $derived((reader.pdf?.outline.length ?? 0) > 0);
  const cover = $derived(reader.row?.cover);

  const back = (event: MouseEvent): void => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey) return;
    event.preventDefault();
    goTo(listHref);
  };

  const jumped = (): void => {
    outlineOpen = false;
  };
</script>

<header
  data-part="viewer-bar"
  data-collapsed={collapsed ? '' : undefined}
  class="sticky top-0 z-10 border-b border-border bg-background/95 backdrop-blur transition-transform duration-200 motion-reduce:transition-none"
  class:-translate-y-full={collapsed}
>
  <div class="flex items-center gap-1 px-2 py-1">
    <Button
      size="icon-lg"
      variant="ghost"
      label={t('instructions.viewer.back')}
    >
      {#snippet child({ props })}
        <a {...props} href={listHref} onclick={back}><ArrowLeftIcon /></a>
      {/snippet}
    </Button>

    {#if cover}
      <Button
        size="icon-lg"
        variant="ghost"
        data-part="cover-button"
        label={t('instructions.viewer.coverOpen', { name: title })}
        aria-haspopup="dialog"
        onclick={() => {
          log.debug('cover enlarged');
          coverOpen = true;
        }}
      >
        <CoverPicture {cover} alt={title} eager class="size-10" />
      </Button>
    {/if}

    <div class="flex min-w-0 flex-1 flex-col">
      <h1 class="truncate text-sm font-semibold">{title}</h1>
      <span class="truncate text-xs text-muted-foreground @max-2xl:hidden"
        >{reader.fileName}</span
      >
    </div>

    {#if ready}
      <PageJump />
      {#if hasOutline}
        <Button
          size="icon-lg"
          variant="ghost"
          label={t('instructions.viewer.outline')}
          aria-expanded={outlineOpen}
          aria-controls="instructions-viewer-outline"
          onclick={() => (outlineOpen = !outlineOpen)}
        >
          <ListTreeIcon />
        </Button>
      {/if}
    {/if}
    <Button
      size="icon-lg"
      variant="ghost"
      label={t('instructions.viewer.openPart')}
    >
      {#snippet child({ props })}
        <a {...props} href={partHref(reader.partId)}><PackageIcon /></a>
      {/snippet}
    </Button>
    {#if ready && reader.downloadUrl}
      <Button
        size="icon-lg"
        variant="ghost"
        label={t('instructions.viewer.download')}
      >
        {#snippet child({ props })}
          <a {...props} href={reader.downloadUrl} download><DownloadIcon /></a>
        {/snippet}
      </Button>
    {/if}
  </div>

  {#if cover}
    <CoverDialog
      {cover}
      name={title}
      open={coverOpen}
      onClose={() => (coverOpen = false)}
    />
  {/if}

  {#if ready && hasOutline && outlineOpen}
    <OutlineList onJump={jumped} />
  {/if}
</header>
