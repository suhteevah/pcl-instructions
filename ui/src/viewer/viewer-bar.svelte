<!-- SPDX-License-Identifier: MIT -->
<!--
  The top bar: back, the title, `page x / y` (tap to type a page), the outline
  when the PDF has one, the part in Parts, and the download. On a narrow
  viewer it slides away while the person scrolls down and comes back when
  they scroll up; `collapsed` is the viewer's call.
-->
<script lang="ts">
  import { Button } from '@prusa/connect-ui/primitives';
  import ArrowLeftIcon from '@lucide/svelte/icons/arrow-left';
  import DownloadIcon from '@lucide/svelte/icons/download';
  import ListTreeIcon from '@lucide/svelte/icons/list-tree';
  import PackageIcon from '@lucide/svelte/icons/package';

  import { heldHost } from '../host';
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

  const ready = $derived(reader.status === 'ready');
  const title = $derived(reader.row?.part_name ?? reader.fileName);
  const hasOutline = $derived((reader.pdf?.outline.length ?? 0) > 0);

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

  {#if ready && hasOutline && outlineOpen}
    <OutlineList onJump={jumped} />
  {/if}
</header>
