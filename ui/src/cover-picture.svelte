<!-- SPDX-License-Identifier: MIT -->
<!--
  The picture a person chose in Parts to stand for a part: "what you're
  making". It is drawn from the core's storage route, like the PDF, and only
  when the row carries a `cover`; a part with none draws nothing, so the
  caller leaves this out rather than drawing an empty box.

  The box has a fixed size and aspect before the image arrives, so nothing
  moves when it loads. An image that fails keeps the box and shows a muted
  glyph. The address that failed is kept rather than a flag, which resets the
  fallback when the box is handed another cover.
-->
<script lang="ts">
  import ImageOffIcon from '@lucide/svelte/icons/image-off';
  import type { ClassValue } from 'svelte/elements';

  import { heldHost } from './host';
  import { scoped } from './log';
  import { contentUrl } from './storage';

  let {
    cover,
    alt,
    eager = false,
    fit = 'cover',
    class: className,
  }: {
    cover: { readonly storage: string; readonly path: string };
    alt: string;
    /** Load at once instead of when scrolled near; the viewer's own picture. */
    eager?: boolean;
    /** Fill the box (a thumbnail) or show the whole picture (enlarged). */
    fit?: 'cover' | 'contain';
    class?: ClassValue | undefined;
  } = $props();

  const host = heldHost();
  const log = scoped('cover');

  const url = $derived(contentUrl(host, cover.storage, cover.path));
  let brokenUrl = $state<string | undefined>(undefined);
  const shown = $derived(brokenUrl !== url);
</script>

<span
  data-part="cover"
  data-broken={shown ? undefined : ''}
  class={[
    'flex shrink-0 items-center justify-center overflow-hidden rounded-sm border border-border bg-muted',
    className,
  ]}
>
  {#if shown}
    <img
      src={url}
      {alt}
      loading={eager ? 'eager' : 'lazy'}
      decoding="async"
      class={[
        'size-full',
        fit === 'contain' ? 'object-contain' : 'object-cover',
      ]}
      onload={() => {
        log.debug('cover loaded', { storage: cover.storage });
      }}
      onerror={() => {
        log.warn('cover failed to load', { storage: cover.storage });
        brokenUrl = url;
      }}
    />
  {:else}
    <ImageOffIcon
      role="img"
      aria-label={alt}
      class="size-1/2 text-muted-foreground"
    />
  {/if}
</span>
