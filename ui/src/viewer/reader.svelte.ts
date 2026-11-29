// SPDX-License-Identifier: MIT

// The state of one open file: which document it is, whether it opened, the
// page and the zoom. A class, because the viewer's bar, stage and controls all
// read it (svelte-5.md). The page and the zoom are setters that clamp, so no
// caller can put the viewer on page 0 or at zoom 40.
//
// Opening is three steps: find the file's row in the module's index (it names
// the storage, the path, the part and the saved place), read the bytes
// through the core, and open them with pdf.js.
import type { ModuleHost } from '@prusa/connect-ui/slots';
import { ApiError } from '@prusa/connect';
import { getContext, setContext } from 'svelte';
import { bind, type components, operationTable } from 'instructions-client';

import { scoped } from '../log';
import { clampZoom } from './gestures';
import {
  contentUrl,
  fetchBytes,
  openPdf,
  type Pdf,
  PdfParseError,
} from './pdf';
import { type Place, PositionSaver, readLocal } from './position';

export type DocumentRow = components['schemas']['Document'];

export type Status =
  | 'loading'
  | 'ready'
  /** The index holds no such file. */
  | 'missing'
  /** The storage answered with a redirect. */
  | 'redirect'
  /** pdf.js could not read the bytes. */
  | 'broken'
  /** A request was refused or failed; `fault` holds what was thrown. */
  | 'failed';

export { MAX_ZOOM, MIN_ZOOM } from './gestures';

/** The index is searched by name; this many pages of it at most. */
const LOOKUP_PAGES = 10;
const LOOKUP_LIMIT = 100;

const log = scoped('reader');

const clamp = (value: number, low: number, high: number): number =>
  Math.min(high, Math.max(low, value));

export class Reader {
  readonly #host: ModuleHost;
  readonly #partId: number;
  readonly #fileName: string;
  readonly #asked: number | undefined;
  readonly #stop = new AbortController();
  #saver: PositionSaver | undefined;

  #status = $state<Status>('loading');
  #fault = $state.raw<unknown>(undefined);
  #row = $state.raw<DocumentRow | undefined>(undefined);
  #pdf = $state.raw<Pdf | undefined>(undefined);
  #page = $state(1);
  #zoom = $state(1);
  #local = $state(false);

  constructor(
    host: ModuleHost,
    partId: number,
    fileName: string,
    page: number | undefined,
  ) {
    this.#host = host;
    this.#partId = partId;
    this.#fileName = fileName;
    this.#asked = page;
  }

  get status(): Status {
    return this.#status;
  }

  /** What the failed request threw. Read-only: the reader sets it. */
  get fault(): unknown {
    return this.#fault;
  }

  /** The file's row in the index, once found. Read-only by design. */
  get row(): DocumentRow | undefined {
    return this.#row;
  }

  /** The open PDF. Read-only by design. */
  get pdf(): Pdf | undefined {
    return this.#pdf;
  }

  get pageCount(): number {
    return this.#pdf?.pageCount ?? 0;
  }

  get fileName(): string {
    return this.#fileName;
  }

  get partId(): number {
    return this.#partId;
  }

  /** Places go to this device only: the server refused a save. */
  get local(): boolean {
    return this.#local;
  }

  /** The download address, once the row named the file's storage. */
  get downloadUrl(): string | undefined {
    const row = this.#row;

    return row && contentUrl(this.#host, row.storage, row.path);
  }

  get page(): number {
    return this.#page;
  }

  /** Moves to a page. Out of range is clamped; the place is saved once it settles. */
  set page(next: number) {
    const count = this.pageCount;
    if (count === 0 || !Number.isFinite(next)) return;
    const page = clamp(Math.round(next), 1, count);
    if (page === this.#page) return;
    this.#page = page;
    log.debug('page', { page, count });
    this.#saver?.settle(this.#place());
  }

  /** The zoom, as a factor of the fit-to-width size. */
  get zoom(): number {
    return this.#zoom;
  }

  set zoom(next: number) {
    if (!Number.isFinite(next)) return;
    this.#zoom = clampZoom(next);
  }

  next(): void {
    this.page = this.#page + 1;
  }

  previous(): void {
    this.page = this.#page - 1;
  }

  /** Finds, reads and opens the file. */
  async open(): Promise<void> {
    const started = performance.now();
    const signal = AbortSignal.any([this.#stop.signal, this.#host.signal]);
    // Read through a function: the compiler takes a property it checked once
    // for one that cannot change across an await.
    const stopped = (): boolean => signal.aborted;
    log.info('open', { part: this.#partId, asked: this.#asked });
    try {
      const row = await this.#lookup(signal);
      if (stopped()) return;
      if (row === undefined) {
        this.#status = 'missing';
        log.warn('file is not in the index', { part: this.#partId });

        return;
      }
      this.#row = row;

      const fetched = await fetchBytes(
        this.#host,
        row.storage,
        row.path,
        signal,
      );
      if (stopped()) return;
      if (fetched.kind === 'redirect') {
        this.#status = 'redirect';

        return;
      }

      const pdf = await openPdf(fetched.data);
      if (stopped()) {
        await pdf.destroy();

        return;
      }
      this.#pdf = pdf;
      this.#page = clamp(this.#startPage(row), 1, pdf.pageCount);
      this.#saver = new PositionSaver({
        partId: this.#partId,
        fileName: this.#fileName,
        send: (place) => this.#send(place),
        sendLeaving: (place) => this.#sendLeaving(place),
        onLocal: () => {
          this.#local = true;
        },
      });
      this.#status = 'ready';
      log.info('opened', {
        page: this.#page,
        count: pdf.pageCount,
        ms: Math.round(performance.now() - started),
      });
    } catch (thrown) {
      if (stopped()) return;
      if (thrown instanceof PdfParseError) {
        this.#status = 'broken';

        return;
      }
      log.error('open failed', {
        ms: Math.round(performance.now() - started),
        reason: thrown instanceof Error ? thrown.message : 'unknown',
      });
      this.#fault = thrown;
      this.#status = 'failed';
    }
  }

  /** Writes the waiting place now: the page is being hidden. */
  flush(): void {
    void this.#saver?.flush(true);
  }

  /** Writes what waits, stops the requests and lets pdf.js go. */
  close(): void {
    this.#saver?.stop();
    this.#stop.abort();
    const pdf = this.#pdf;
    this.#pdf = undefined;
    void pdf?.destroy();
    log.debug('closed', { part: this.#partId });
  }

  #place(): Place {
    return { page: this.#page, page_count: this.pageCount };
  }

  /** `?page`, else the saved place, else this device's, else page 1. */
  #startPage(row: DocumentRow): number {
    if (this.#asked !== undefined) return this.#asked;
    if (row.position) return row.position.page;

    return readLocal(this.#partId, this.#fileName)?.page ?? 1;
  }

  async #lookup(signal: AbortSignal): Promise<DocumentRow | undefined> {
    const api = bind(this.#host.client);
    // The key may be `<upload>/<file name>`; the index matches on the name.
    const q = this.#fileName.slice(this.#fileName.lastIndexOf('/') + 1);
    let offset: number | undefined = 0;
    for (
      let round = 0;
      round < LOOKUP_PAGES && offset !== undefined;
      round += 1
    ) {
      const answered = await api.listDocuments(
        { query: { q, offset, limit: LOOKUP_LIMIT } },
        signal,
      );
      const found = answered.documents.find(
        (row) =>
          row.part_id === this.#partId && row.file_name === this.#fileName,
      );
      if (found) return found;
      offset = answered.next;
    }

    return undefined;
  }

  /**
   * The same PUT, sent with `keepalive` so the browser finishes it after the
   * tab closes or iOS suspends it. The core transport takes no `keepalive`
   * (it builds its own RequestInit), so this one call goes to fetch directly,
   * with the session cookie the transport would send.
   */
  async #sendLeaving(place: Place): Promise<void> {
    const operation = operationTable['put-position'];
    const path = operation.path
      .replace('{part_id}', encodeURIComponent(String(this.#partId)))
      .replace('{file_name}', encodeURIComponent(this.#fileName));
    // eslint-disable-next-line no-restricted-globals -- keepalive is not an option of the SDK's transport
    const answer = await fetch(`${this.#host.client.url}${path}`, {
      method: operation.method,
      keepalive: true,
      credentials: 'same-origin',
      headers: { 'Content-Type': operation.body },
      body: JSON.stringify(place),
    });
    if (!answer.ok) throw new ApiError(answer.status, undefined);
  }

  async #send(place: Place): Promise<void> {
    // The generated method's request type leaves the path parameters out
    // (they are `$ref`s in the fragment), so the operation is sent through
    // the transport with them.
    await this.#host.client.transport.call(
      operationTable['put-position'],
      {
        path: { part_id: this.#partId, file_name: this.#fileName },
        body: place,
      },
      this.#host.signal,
    );
  }
}

// One reader per viewer. Its bar, stage and controls read it from context,
// because two viewers on one page would share a module singleton.
const KEY = Symbol('instructions.reader');

/** Called by the viewer, once, with the reader it made. */
export const provideReader = (reader: Reader): Reader =>
  setContext(KEY, reader);

/** The reader of the viewer this component is inside. */
export const useReader = (): Reader => {
  const reader = getContext<Reader | undefined>(KEY);
  if (!reader) throw new Error('a viewer part was drawn outside a viewer');

  return reader;
};
