// SPDX-License-Identifier: MIT

// Where the person is in one file, kept on the server and, when the server
// refuses, in this browser.
//
// A place is written 2 s after the page stops moving, so flicking through ten
// pages writes once, and at once when the page is hidden (the tab closes, the
// phone locks, the app goes to the background). A save refused with 401 or
// 403 means this person may read but not write: the place goes to
// localStorage under `pcl-instructions:<partId>:<fileName>` from then on, and
// the viewer says so. Any other failure is logged and the next settle tries
// again.
import { ApiError } from '@prusa/connect';

import { scoped } from '../log';

const log = scoped('position');

/** What one save carries, the route's PositionInput. */
export interface Place {
  readonly page: number;
  readonly page_count: number;
  readonly zoom?: number;
}

/** How long a page must stay put before it is written. */
export const SETTLE_MS = 2000;

/** The localStorage key of one file's place on this device. */
export const localKey = (partId: number, fileName: string): string =>
  `pcl-instructions:${String(partId)}:${fileName}`;

const whole = (value: unknown): value is number =>
  typeof value === 'number' && Number.isInteger(value) && value >= 1;

/** The place this device kept for a file, or undefined. */
export const readLocal = (
  partId: number,
  fileName: string,
): Place | undefined => {
  try {
    const raw = localStorage.getItem(localKey(partId, fileName));
    if (raw === null) return undefined;
    const kept = JSON.parse(raw) as Partial<Record<keyof Place, unknown>>;
    if (!whole(kept.page) || !whole(kept.page_count)) return undefined;

    return { page: kept.page, page_count: kept.page_count };
  } catch {
    return undefined;
  }
};

const writeLocal = (partId: number, fileName: string, place: Place): void => {
  try {
    localStorage.setItem(
      localKey(partId, fileName),
      JSON.stringify({ ...place, updated_at: new Date().toISOString() }),
    );
  } catch (thrown) {
    log.warn('device storage refused the place', {
      reason: thrown instanceof Error ? thrown.name : 'unknown',
    });
  }
};

export interface SaverOptions {
  readonly partId: number;
  readonly fileName: string;
  /** Sends one place to the server. Throws the transport's ApiError. */
  readonly send: (place: Place) => Promise<void>;
  /**
   * Sends one place as the page goes away (pagehide, hidden). It must outlive
   * the page, so it is a keepalive request; it throws an ApiError on a
   * refusal like `send`. Absent, `send` is used.
   */
  readonly sendLeaving?: (place: Place) => Promise<void>;
  /** Called once, when places start going to this device instead. */
  readonly onLocal: () => void;
  readonly settleMs?: number;
}

/**
 * The debounced writer. A plain class rather than a store: nothing draws from
 * it, and the viewer reads `local` through the callback.
 */
export class PositionSaver {
  readonly #options: SaverOptions;
  #timer: ReturnType<typeof setTimeout> | undefined;
  #pending: Place | undefined;
  #local = false;
  #stopped = false;

  constructor(options: SaverOptions) {
    this.#options = options;
  }

  /** The page moved. The place is written once it has stayed put. */
  settle(place: Place): void {
    if (this.#stopped) return;
    this.#pending = place;
    clearTimeout(this.#timer);
    this.#timer = setTimeout(() => {
      void this.flush();
    }, this.#options.settleMs ?? SETTLE_MS);
  }

  /**
   * Writes the waiting place now, if there is one. `leaving` is the page
   * going away, and the write is sent so that it survives that.
   */
  async flush(leaving = false): Promise<void> {
    clearTimeout(this.#timer);
    this.#timer = undefined;
    const place = this.#pending;
    this.#pending = undefined;
    if (place === undefined) return;
    const { partId, fileName } = this.#options;

    if (this.#local) {
      writeLocal(partId, fileName, place);

      return;
    }

    const started = performance.now();
    log.debug('save place', { page: place.page, leaving });
    const send =
      (leaving ? this.#options.sendLeaving : undefined) ?? this.#options.send;
    try {
      await send(place);
      log.debug('saved place', () => ({
        page: place.page,
        ms: Math.round(performance.now() - started),
      }));
    } catch (thrown) {
      if (
        thrown instanceof ApiError &&
        (thrown.status === 401 || thrown.status === 403)
      ) {
        log.info('save refused, keeping places on this device', {
          status: thrown.status,
        });
        this.#local = true;
        writeLocal(partId, fileName, place);
        this.#options.onLocal();

        return;
      }
      log.warn('save place failed', {
        ms: Math.round(performance.now() - started),
        reason: thrown instanceof Error ? thrown.message : 'unknown',
      });
    }
  }

  /** Writes what waits and stops taking more. */
  stop(): void {
    void this.flush();
    this.#stopped = true;
  }
}
