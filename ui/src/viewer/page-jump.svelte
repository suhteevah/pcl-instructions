<!-- SPDX-License-Identifier: MIT -->
<!--
  `page x / y`. Tapped, it becomes a number field: type a page and press
  enter to jump there; Escape or leaving the field puts the label back.
-->
<script lang="ts">
  import { Button, Input } from '@prusa/connect-ui/primitives';
  import { tick } from 'svelte';

  import { heldHost } from '../host';
  import { useReader } from './reader.svelte';

  const t = heldHost().t;
  const reader = useReader();

  let editing = $state(false);
  let typed = $state('');
  let form = $state<HTMLFormElement>();

  const start = async (): Promise<void> => {
    typed = String(reader.page);
    editing = true;
    await tick();
    form?.querySelector('input')?.select();
  };

  const submit = (event: SubmitEvent): void => {
    event.preventDefault();
    const n = Number(typed);
    if (Number.isInteger(n)) reader.page = n;
    editing = false;
  };

  const typedIn = (event: Event): void => {
    if (event.currentTarget instanceof HTMLInputElement) {
      typed = event.currentTarget.value;
    }
  };

  const keyed = (event: KeyboardEvent): void => {
    // The viewer's own keys turn pages; inside the field they edit it.
    event.stopPropagation();
    if (event.key === 'Escape') editing = false;
  };
</script>

{#if editing}
  <form bind:this={form} class="flex items-center gap-1" onsubmit={submit}>
    <Input
      value={typed}
      type="number"
      inputmode="numeric"
      min="1"
      max={reader.pageCount}
      aria-label={t('instructions.viewer.jumpLabel')}
      class="w-16 tabular-nums"
      oninput={typedIn}
      onkeydown={keyed}
      onblur={() => (editing = false)}
    />
  </form>
{:else}
  <Button
    variant="ghost"
    size="md"
    class="tabular-nums"
    aria-label={t('instructions.viewer.pageLabel', {
      page: reader.page,
      count: reader.pageCount,
    })}
    onclick={() => void start()}
  >
    {t('instructions.viewer.page', {
      page: reader.page,
      count: reader.pageCount,
    })}
  </Button>
{/if}
