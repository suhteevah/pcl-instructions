<!-- SPDX-License-Identifier: MIT -->
<!--
  The PDF's outline, flattened and indented by depth. A tap jumps to the
  entry's page and closes the list. Long outlines scroll inside the bar.
-->
<script lang="ts">
  import { Button } from '@prusa/connect-ui/primitives';

  import { heldHost } from '../host';
  import { useReader } from './reader.svelte';

  let { onJump }: { onJump: () => void } = $props();

  const t = heldHost().t;
  const reader = useReader();
  const entries = $derived(reader.pdf?.outline ?? []);

  const jump = (page: number): void => {
    reader.page = page;
    onJump();
  };
</script>

<nav
  id="instructions-viewer-outline"
  aria-label={t('instructions.viewer.outline')}
  class="max-h-96 overflow-y-auto border-t border-border px-2 py-1"
>
  <ul>
    {#each entries as entry, index (index)}
      <li>
        <Button
          variant="ghost"
          size="md"
          class={[
            'w-full justify-between text-start',
            entry.page === reader.page && 'font-semibold',
          ]}
          style="padding-inline-start: {0.5 + entry.depth}rem"
          aria-current={entry.page === reader.page ? 'page' : undefined}
          onclick={() => {
            jump(entry.page);
          }}
        >
          <span class="truncate">{entry.title}</span>
          <!-- The number is what the eye scans; the name is the title. -->
          <span
            aria-hidden="true"
            class="text-xs text-muted-foreground tabular-nums"
            >{entry.page}</span
          >
        </Button>
      </li>
    {/each}
  </ul>
</nav>
