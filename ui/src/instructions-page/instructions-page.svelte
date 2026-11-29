<!-- SPDX-License-Identifier: MIT -->
<!--
  The page: the list of PDFs, or the viewer when the address names a file.

  The page has one route and the app's router serves no path under it, so the
  open file rides in the query (`?part=&file=&page=`). A row writes the history
  itself and then fires `popstate`, which is how the app's router learns the
  address changed; the browser's back button walks back to the list. A
  `popstate` for another path is the router leaving, and the page ignores it.
-->
<script lang="ts">
  import { onMount } from 'svelte';

  import Viewer from '../viewer/Viewer.svelte';
  import type { DocumentRow } from './documents.svelte';
  import DocumentList from './document-list.svelte';
  import { goTo, type Open, openOf, viewerHref } from './spot';

  /** The page's own path. Another path is another screen of the app. */
  const ours = location.pathname;

  let open = $state.raw<Open | undefined>(openOf(location.search));

  const read = (): void => {
    // The router is moving to another screen and this page is about to go.
    // Redrawing the list under it would fetch for nobody.
    if (location.pathname !== ours) return;
    open = openOf(location.search);
  };

  const openRow = (row: DocumentRow): void => {
    goTo(viewerHref(ours, row));
  };

  onMount(() => {
    window.addEventListener('popstate', read);

    return () => {
      window.removeEventListener('popstate', read);
    };
  });
</script>

{#if open}
  <!-- Another file is another viewer: the reader is built once per file. -->
  {#key `${String(open.partId)}/${open.fileName}`}
    <Viewer partId={open.partId} fileName={open.fileName} page={open.page} />
  {/key}
{:else}
  <DocumentList onOpen={openRow} />
{/if}
