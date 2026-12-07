<!-- SPDX-License-Identifier: MIT -->
<!--
  "What you're making": the part's chosen cover, large, over the viewer. The
  bar's thumbnail opens it; Escape, the close control or a tap outside shuts
  it. The picture fits the screen and keeps its proportions, so a phone sees
  all of it.
-->
<script lang="ts">
  import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogHeader,
    DialogTitle,
  } from '@prusa/connect-ui/primitives';

  import CoverPicture from '../cover-picture.svelte';
  import { heldHost } from '../host';

  let {
    cover,
    name,
    open,
    onClose,
  }: {
    cover: { readonly storage: string; readonly path: string };
    name: string;
    open: boolean;
    onClose: () => void;
  } = $props();

  const t = heldHost().t;
</script>

<Dialog
  {open}
  onOpenChange={(next: boolean) => {
    if (!next) onClose();
  }}
>
  <DialogContent size="lg">
    <DialogHeader>
      <DialogTitle>{t('instructions.viewer.coverTitle')}</DialogTitle>
      <DialogDescription>{name}</DialogDescription>
    </DialogHeader>
    {#if open}
      <div data-part="cover-large" class="flex justify-center">
        <CoverPicture
          {cover}
          alt={name}
          eager
          fit="contain"
          class="aspect-4/3 w-full"
        />
      </div>
    {/if}
  </DialogContent>
</Dialog>
