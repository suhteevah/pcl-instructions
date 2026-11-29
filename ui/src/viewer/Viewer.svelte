<!-- SPDX-License-Identifier: MIT -->
<!--
  The PDF viewer: one part's one file, read through the core, drawn by pdf.js.

  It takes the file the address names (`partId`, `fileName`) and the page the
  address asks for, which wins over the saved place. Everything else is read:
  the file's row from the module's index, the bytes from the core's storage
  route, the pages from pdf.js. The bar, the stage and the controls read one
  reader from context.

  Arrow keys and PgUp/PgDn turn pages on a desktop. The place is saved 2 s
  after the page settles and at once when the page is hidden. Below 640 px of
  viewer width the bar slides away on scroll down and back on scroll up. The
  colours are the host's tokens, so the viewer follows the host's theme; the
  page itself stays paper white.
-->
<script lang="ts">
  import {
    Alert,
    AlertDescription,
    AlertTitle,
    FaultAlert,
    Skeleton,
  } from '@prusa/connect-ui/primitives';
  import { onMount } from 'svelte';

  import { faultText } from '../faults';
  import { heldHost } from '../host';
  import { scoped } from '../log';
  import { provideReader, Reader } from './reader.svelte';
  import ViewerBar from './viewer-bar.svelte';
  import ViewerControls from './viewer-controls.svelte';
  import ViewerStage from './viewer-stage.svelte';

  let {
    partId,
    fileName,
    page,
  }: { partId: number; fileName: string; page?: number | undefined } = $props();

  /** Below this viewer width the layout is a phone's. */
  const NARROW_PX = 640;
  /** Scroll this far in one direction before the bar moves. */
  const SCROLL_SLACK_PX = 8;
  /** Near the top the bar always shows. */
  const SCROLL_TOP_PX = 48;

  const host = heldHost();
  const t = host.t;
  const log = scoped('viewer');
  // The address is read once: a new file is a new viewer, keyed by the page.
  // svelte-ignore state_referenced_locally
  const reader = provideReader(new Reader(host, partId, fileName, page));

  let width = $state(0);
  let collapsed = $state(false);
  const lastTop = new WeakMap<Element, number>();

  const narrow = $derived(width > 0 && width < NARROW_PX);
  const fault = $derived(
    reader.status === 'failed' ? faultText(reader.fault, t) : undefined,
  );

  const typing = (target: EventTarget | null): boolean =>
    target instanceof HTMLElement &&
    (target.isContentEditable ||
      ['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName));

  const keyed = (event: KeyboardEvent): void => {
    if (reader.status !== 'ready' || typing(event.target)) return;
    if (event.altKey || event.ctrlKey || event.metaKey) return;
    if (event.key === 'ArrowRight' || event.key === 'PageDown') {
      event.preventDefault();
      reader.next();
    } else if (event.key === 'ArrowLeft' || event.key === 'PageUp') {
      event.preventDefault();
      reader.previous();
    }
  };

  /** Any scroller on the page: the host's, the document, or the stage. */
  const scrolled = (event: Event): void => {
    const source =
      event.target === document
        ? (document.scrollingElement ?? document.documentElement)
        : event.target;
    if (!(source instanceof Element)) return;
    const top = source.scrollTop;
    const before = lastTop.get(source) ?? top;
    if (Math.abs(top - before) < SCROLL_SLACK_PX) return;
    lastTop.set(source, top);
    if (!narrow) {
      collapsed = false;

      return;
    }
    const next = top > before && top > SCROLL_TOP_PX;
    if (next !== collapsed) {
      collapsed = next;
      log.trace('bar', { collapsed });
    }
  };

  const hidden = (): void => {
    if (document.visibilityState === 'hidden') reader.flush();
  };

  const leaving = (): void => {
    reader.flush();
  };

  onMount(() => {
    void reader.open();
    window.addEventListener('keydown', keyed);
    window.addEventListener('pagehide', leaving);
    document.addEventListener('visibilitychange', hidden);
    window.addEventListener('scroll', scrolled, {
      capture: true,
      passive: true,
    });

    return () => {
      window.removeEventListener('keydown', keyed);
      window.removeEventListener('pagehide', leaving);
      document.removeEventListener('visibilitychange', hidden);
      window.removeEventListener('scroll', scrolled, { capture: true });
      reader.close();
    };
  });
</script>

<section
  bind:clientWidth={width}
  data-part="viewer"
  data-status={reader.status}
  data-page={reader.page}
  aria-busy={reader.status === 'loading'}
  class="@container flex min-h-full flex-col bg-muted/40"
>
  <ViewerBar {collapsed} />

  {#if reader.status === 'loading'}
    <div
      role="status"
      aria-label={t('instructions.viewer.loading')}
      class="mx-auto w-full max-w-3xl p-4"
    >
      <Skeleton class="aspect-3/4 w-full" />
    </div>
  {:else if reader.status === 'ready'}
    {#if reader.local}
      <p
        role="status"
        class="px-4 pt-2 text-center text-xs text-muted-foreground"
      >
        {t('instructions.viewer.local')}
      </p>
    {/if}
    <ViewerStage />
    <ViewerControls {narrow} />
  {:else if reader.status === 'failed'}
    {#if fault}
      <div class="mx-auto w-full max-w-3xl p-4">
        <FaultAlert {fault} />
      </div>
    {/if}
  {:else}
    <div class="mx-auto w-full max-w-md p-4">
      <Alert variant={reader.status === 'missing' ? 'default' : 'warning'}>
        <AlertTitle>
          {#if reader.status === 'broken'}
            {t('instructions.viewer.broken')}
          {:else if reader.status === 'redirect'}
            {t('instructions.viewer.redirect')}
          {:else}
            {t('instructions.viewer.missing')}
          {/if}
        </AlertTitle>
        {#if reader.downloadUrl}
          <AlertDescription>
            <a
              href={reader.downloadUrl}
              download
              class="inline-flex min-h-touch-target items-center text-link underline-offset-4 hover:underline"
              >{t('instructions.viewer.download')}</a
            >
          </AlertDescription>
        {/if}
      </Alert>
    </div>
  {/if}
</section>
