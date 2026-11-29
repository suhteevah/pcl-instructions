<!-- SPDX-License-Identifier: MIT -->
<!--
  The bottom controls: previous, zoom out, fit, zoom in, next. They stay at the
  foot of the screen while the page scrolls. On a narrow viewer they are the
  thumb's controls and grow to a full-width row of large targets; on a wide one
  they are a small group in the corner, because the keys and the wheel do the
  same.
-->
<script lang="ts">
  import { Button } from '@prusa/connect-ui/primitives';
  import ChevronLeftIcon from '@lucide/svelte/icons/chevron-left';
  import ChevronRightIcon from '@lucide/svelte/icons/chevron-right';
  import MoveHorizontalIcon from '@lucide/svelte/icons/move-horizontal';
  import ZoomInIcon from '@lucide/svelte/icons/zoom-in';
  import ZoomOutIcon from '@lucide/svelte/icons/zoom-out';

  import { heldHost } from '../host';
  import { useReader } from './reader.svelte';

  let { narrow }: { narrow: boolean } = $props();

  /** One zoom step of the buttons. */
  const STEP = 1.25;

  const t = heldHost().t;
  const reader = useReader();
</script>

<nav
  data-part="viewer-controls"
  aria-label={t('instructions.viewer.controls')}
  class="sticky bottom-0 z-10 flex justify-center border-t border-border bg-background/95 backdrop-blur"
  class:justify-end={!narrow}
>
  <div
    class="flex items-center gap-1 p-1"
    class:w-full={narrow}
    class:justify-between={narrow}
  >
    <Button
      variant="ghost"
      size="icon-lg"
      class={narrow ? 'size-14!' : ''}
      label={t('instructions.viewer.previous')}
      disabled={reader.page <= 1}
      onclick={() => {
        reader.previous();
      }}
    >
      <ChevronLeftIcon class={narrow ? 'size-7!' : ''} />
    </Button>
    <Button
      variant="ghost"
      size="icon-lg"
      class={narrow ? 'size-14!' : ''}
      label={t('instructions.viewer.zoomOut')}
      onclick={() => {
        reader.zoom /= STEP;
      }}
    >
      <ZoomOutIcon class={narrow ? 'size-6!' : ''} />
    </Button>
    <Button
      variant="ghost"
      size="icon-lg"
      class={narrow ? 'size-14!' : ''}
      label={t('instructions.viewer.fit')}
      onclick={() => {
        reader.zoom = 1;
      }}
    >
      <MoveHorizontalIcon class={narrow ? 'size-6!' : ''} />
    </Button>
    <Button
      variant="ghost"
      size="icon-lg"
      class={narrow ? 'size-14!' : ''}
      label={t('instructions.viewer.zoomIn')}
      onclick={() => {
        reader.zoom *= STEP;
      }}
    >
      <ZoomInIcon class={narrow ? 'size-6!' : ''} />
    </Button>
    <Button
      variant="ghost"
      size="icon-lg"
      class={narrow ? 'size-14!' : ''}
      label={t('instructions.viewer.next')}
      disabled={reader.page >= reader.pageCount}
      onclick={() => {
        reader.next();
      }}
    >
      <ChevronRightIcon class={narrow ? 'size-7!' : ''} />
    </Button>
  </div>
</nav>
