<!-- SPDX-License-Identifier: MIT -->
<!--
  The catalogue's PDFs under their folder paths, with one search box and a
  "Load more". A single column at every width, centred with a ceiling, so a
  phone and a desktop read the same list.
-->
<script lang="ts">
  import {
    Button,
    Card,
    CardContent,
    EmptyState,
    FaultAlert,
    ListingSearch,
    PageHeader,
    Skeleton,
  } from '@prusa/connect-ui/primitives';
  import { onMount } from 'svelte';

  import { faultText } from '../faults';
  import { heldHost } from '../host';
  import { scoped } from '../log';
  import DocumentRow from './document-row.svelte';
  import { type DocumentRow as Row, Documents } from './documents.svelte';
  import { groupByFolder } from './spot';

  let { onOpen }: { onOpen: (row: Row) => void } = $props();

  const host = heldHost();
  const t = host.t;
  const log = scoped('list');
  const documents = new Documents(host);

  /** How long the box waits after the last key before it asks. */
  const DEBOUNCE_MS = 250;
  const MAX_QUERY = 120;

  let text = $state('');
  let timer: ReturnType<typeof setTimeout> | undefined;

  const groups = $derived(groupByFolder(documents.rows));
  const fault = $derived(
    documents.fault === undefined ? undefined : faultText(documents.fault, t),
  );

  const ask = (q: string): void => {
    log.debug('search', { length: q.length });
    void documents.search(q);
  };

  const typed = (next: string): void => {
    text = next;
    clearTimeout(timer);
    timer = setTimeout(() => {
      ask(next.trim());
    }, DEBOUNCE_MS);
  };

  onMount(() => {
    ask('');

    // The timer and the request in flight stop with the page.
    return () => {
      clearTimeout(timer);
      documents.stop();
    };
  });
</script>

<div class="mx-auto flex w-full max-w-3xl flex-col gap-4">
  <PageHeader title={t('instructions.page.title')} />

  <ListingSearch
    value={text}
    onValue={typed}
    label={t('instructions.search.label')}
    placeholder={t('instructions.search.placeholder')}
    maxlength={MAX_QUERY}
  />

  {#if fault}
    <FaultAlert {fault} />
  {/if}
  {#if documents.status === 'failed'}
    <!-- The refusal above is the whole answer. -->
  {:else if documents.status === 'loading'}
    <div
      role="status"
      aria-label={t('instructions.loading')}
      class="grid gap-2"
    >
      {#each { length: 4 }, row (row)}
        <Skeleton class="h-11 w-full" />
      {/each}
    </div>
  {:else if documents.rows.length === 0}
    <EmptyState
      heading={documents.q === ''
        ? t('instructions.empty')
        : t('instructions.noMatch')}
      headingLevel="h2"
    />
  {:else}
    {#each groups as group (group.path)}
      <Card>
        <CardContent class="gap-1">
          <h2 class="text-sm font-semibold">
            {group.path === '' ? t('instructions.topFolder') : group.path}
          </h2>
          <ul>
            {#each group.rows as row (`${String(row.part_id)}/${row.file_name}`)}
              <DocumentRow document={row} {onOpen} />
            {/each}
          </ul>
        </CardContent>
      </Card>
    {/each}
    {#if documents.next !== undefined}
      <Button
        variant="secondary"
        class="min-h-touch-target"
        disabled={documents.more}
        aria-busy={documents.more}
        onclick={() => void documents.loadMore()}
      >
        {t('instructions.loadMore')}
      </Button>
    {/if}
  {/if}
</div>
