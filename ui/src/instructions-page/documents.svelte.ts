// SPDX-License-Identifier: MIT

// The list the page shows: one search, and the pages of the answer so far.
//
// A class, because it is state the whole page shares (svelte-5.md). The rows
// are `$state.raw` and replaced wholesale: a server collection is not worth a
// proxy per row.
import type { ModuleHost } from '@prusa/connect-ui/slots';
import { bind, type components } from 'instructions-client';

import { scoped } from '../log';

/** One PDF of a part's newest version, with the caller's place when there is one. */
export type DocumentRow = components['schemas']['Document'];

/** What one call asks for at most. The route's own default is 50. */
export const PAGE_SIZE = 50;

export type Status = 'loading' | 'ready' | 'failed';

const log = scoped('documents');

export class Documents {
  readonly #api: ReturnType<typeof bind>;
  readonly #hostSignal: AbortSignal;
  /** The request in flight. A newer one aborts it, so an old answer never lands. */
  #inflight: AbortController | undefined;

  rows = $state.raw<readonly DocumentRow[]>([]);
  total = $state(0);
  /** The offset of the next page, undefined on the last. */
  next = $state<number | undefined>(undefined);
  status = $state<Status>('loading');
  /** What the last refusal threw. Kept whole: its code is what a line is keyed by. */
  fault = $state.raw<unknown>(undefined);
  /** A "Load more" is on its way. */
  more = $state(false);
  q = $state('');

  constructor(host: ModuleHost) {
    this.#api = bind(host.client);
    this.#hostSignal = host.signal;
  }

  /** Stops whatever is in flight. The page calls it when it goes. */
  stop(): void {
    this.#inflight?.abort();
    this.#inflight = undefined;
  }

  /** Reads the first page for a search, replacing what was shown. */
  async search(q: string): Promise<void> {
    this.q = q;
    this.status = 'loading';
    this.fault = undefined;
    this.more = false;
    const answered = await this.#fetch(q, 0);
    if (answered === undefined) return;
    this.rows = answered.documents;
    this.total = answered.total;
    this.next = answered.next;
    this.status = 'ready';
  }

  /** Reads the page after the last and appends it. */
  async loadMore(): Promise<void> {
    const from = this.next;
    if (from === undefined || this.more) return;
    this.more = true;
    const answered = await this.#fetch(this.q, from, true);
    if (answered === undefined) return;
    this.rows = [...this.rows, ...answered.documents];
    this.total = answered.total;
    this.next = answered.next;
    this.more = false;
  }

  async #fetch(q: string, offset: number, appending = false) {
    // Any newer request, a search or a further page, replaces this one.
    this.#inflight?.abort();
    const mine = new AbortController();
    this.#inflight = mine;
    const signal = AbortSignal.any([mine.signal, this.#hostSignal]);
    const started = performance.now();
    log.debug('list documents', { offset, searching: q !== '' });

    try {
      const answered = await this.#api.listDocuments(
        { query: { q, offset, limit: PAGE_SIZE } },
        signal,
      );
      if (mine.signal.aborted) return undefined;
      log.debug('listed documents', () => ({
        count: answered.documents.length,
        total: answered.total,
        ms: Math.round(performance.now() - started),
      }));

      return answered;
    } catch (thrown) {
      // A request that a newer one replaced, or that the person leaving cut
      // short, is not a fault.
      if (mine.signal.aborted || this.#hostSignal.aborted) return undefined;
      log.error('list documents failed', {
        offset,
        ms: Math.round(performance.now() - started),
        reason: thrown instanceof Error ? thrown.message : 'unknown',
      });
      this.fault = thrown;
      // A page that failed to append leaves the rows already read on screen.
      if (!appending) this.status = 'failed';
      this.more = false;

      return undefined;
    }
  }
}
