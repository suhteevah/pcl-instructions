// SPDX-License-Identifier: MIT

// The viewer's service layer: the file's bytes from the core, pdf.js and its
// worker, and the drawing of one page onto one canvas.
//
// pdf.js ships in the bundle. Its library is a chunk of its own, loaded the
// first time a PDF is opened, so the list page does not pay for it. Its worker,
// cmaps, standard fonts and wasm decoders are files of the bundle under
// `pdfjs/`, beside the entry (vite.config.ts copies them), and are fetched from
// the module's own address. Nothing is fetched from another origin.
//
// The worker is the bundle's own `pdfjs/build/pdf.worker.min.mjs`. A page that
// cannot start it (`new Worker` throws, or the worker dies before it speaks)
// runs the same module in this thread instead and says so in a warning. pdf.js
// stays in-thread for the rest of the page's life once it fell back.
import { ApiError, NetworkError } from '@prusa/connect';
import type { ModuleHost } from '@prusa/connect-ui/slots';
import type * as PdfJsModule from 'pdfjs-dist';
import type {
  PDFDocumentProxy,
  PDFPageProxy,
  PDFWorker,
  RenderTask,
} from 'pdfjs-dist';

import { scoped } from '../log';

const log = scoped('pdf');

type PdfJs = typeof PdfJsModule;

/** The folder the bundle's pdf.js files sit in, next to its entry. */
const PDFJS_DIR = 'pdfjs/';

/**
 * Where pdf.js's own files are. In the bundle that is `pdfjs/` beside this
 * chunk, which the host serves at /api/v1/modules/<namespace>/ui/pdfjs/. A
 * test names the package's folder in `VITE_PDFJS_BASE`, which has the same
 * layout.
 */
export const pdfjsBase = (): string =>
  import.meta.env.VITE_PDFJS_BASE ?? new URL(PDFJS_DIR, import.meta.url).href;

const workerUrl = (): string =>
  new URL('build/pdf.worker.min.mjs', new URL(pdfjsBase(), location.href)).href;

// ---------------------------------------------------------------------------
// Bytes

/**
 * What the storage answered: the bytes, or a redirect (or a fetch that
 * failed, which a cross-origin redirect looks like) this page cannot follow.
 */
export type Fetched =
  | { readonly kind: 'bytes'; readonly data: ArrayBuffer }
  | { readonly kind: 'redirect' };

/** The address a download link points at. The core answers an attachment. */
export const contentUrl = (
  host: ModuleHost,
  storage: string,
  path: string,
): string =>
  `${host.client.url}/api/v1/storages/${encodeURIComponent(storage)}/content?path=${encodeURIComponent(path)}`;

const isRedirect = (response: Response): boolean =>
  response.redirected ||
  response.type === 'opaqueredirect' ||
  (response.status >= 300 && response.status < 400);

/**
 * Reads one file's bytes through the core's storage route, as the person. A
 * storage that hands out its own URLs answers with a redirect; the viewer
 * does not follow one into another origin (no CORS work in v1) and offers the
 * download instead.
 */
export const fetchBytes = async (
  host: ModuleHost,
  storage: string,
  path: string,
  signal: AbortSignal,
): Promise<Fetched> => {
  const started = performance.now();
  log.debug('fetch bytes', { storage });
  let response: Response;
  try {
    response = await host.client.downloadStorageObject(
      { path: { storage }, query: { path } },
      signal,
    );
  } catch (thrown) {
    // An opaque redirect has status 0 and the transport refuses it as an
    // ApiError; a 3xx it was handed is refused the same way.
    if (
      thrown instanceof ApiError &&
      (thrown.status === 0 || (thrown.status >= 300 && thrown.status < 400))
    ) {
      log.warn('storage answered a redirect', { status: thrown.status });

      return { kind: 'redirect' };
    }
    // A storage that redirects to another origin without CORS makes fetch
    // throw, which the transport reports as a NetworkError: the redirect
    // can't be told from a dropped line here. The download link is the help
    // in both cases, so it is offered rather than a bare fault.
    if (
      !signal.aborted &&
      (thrown instanceof NetworkError || thrown instanceof TypeError)
    ) {
      log.warn('storage could not be read here, offering the download', {
        ms: Math.round(performance.now() - started),
        reason: thrown.message,
      });

      return { kind: 'redirect' };
    }
    log.error('fetch bytes failed', {
      ms: Math.round(performance.now() - started),
      network: thrown instanceof NetworkError,
      reason: thrown instanceof Error ? thrown.message : 'unknown',
    });
    throw thrown;
  }

  if (isRedirect(response)) {
    log.warn('storage answered a redirect', {
      status: response.status,
      redirected: response.redirected,
    });
    await response.body?.cancel();

    return { kind: 'redirect' };
  }

  const data = await response.arrayBuffer();
  log.debug('fetched bytes', () => ({
    bytes: data.byteLength,
    ms: Math.round(performance.now() - started),
  }));

  return { kind: 'bytes', data };
};

// ---------------------------------------------------------------------------
// pdf.js and its worker

let library: Promise<PdfJs> | undefined;

const pdfjs = (): Promise<PdfJs> => {
  library ??= import('pdfjs-dist');

  return library;
};

/** True once a worker failed to start on this page. */
let inThread = false;

/** How long a new worker may take to say it is ready. */
const WORKER_READY_MS = 10_000;

/**
 * Starts the bundle's worker and waits for its first message, which pdf.js
 * sends as soon as the module evaluated. A worker that errors first (a 404, a
 * wrong type, a policy) or stays silent is terminated.
 */
const startWorker = (url: string): Promise<Worker> =>
  new Promise((resolve, reject) => {
    // Throws synchronously when the page may not start a worker at all.
    const worker = new Worker(url, { type: 'module' });
    const timer = setTimeout(() => {
      done();
      worker.terminate();
      reject(new Error('the worker did not answer'));
    }, WORKER_READY_MS);
    const ready = (): void => {
      done();
      resolve(worker);
    };
    const failed = (event: Event): void => {
      done();
      worker.terminate();
      reject(
        new Error(
          event instanceof ErrorEvent ? event.message : 'the worker failed',
        ),
      );
    };
    const done = (): void => {
      clearTimeout(timer);
      worker.removeEventListener('message', ready);
      worker.removeEventListener('error', failed);
    };
    worker.addEventListener('message', ready);
    worker.addEventListener('error', failed);
  });

/** pdf.js reads its in-thread worker from this global. */
interface WithWorkerGlobal {
  pdfjsWorker?: unknown;
}

/** Loads the worker module into this thread, once. */
const runInThread = async (): Promise<void> => {
  const global = globalThis as WithWorkerGlobal;
  if (global.pdfjsWorker !== undefined) return;
  global.pdfjsWorker = (await import(
    /* @vite-ignore */ workerUrl()
  )) as unknown;
};

/** The worker one document is opened on, and how to let it go. */
interface Threading {
  readonly worker: PDFWorker | undefined;
  release(): void;
}

const threading = async (lib: PdfJs): Promise<Threading> => {
  if (!inThread) {
    try {
      const raw = await startWorker(workerUrl());
      const worker = new lib.PDFWorker({ port: raw as never });
      log.debug('worker started');

      return {
        worker,
        release: () => {
          worker.destroy();
          raw.terminate();
        },
      };
    } catch (thrown) {
      inThread = true;
      log.warn('the pdf worker could not start, pdf.js runs in-thread', {
        reason: thrown instanceof Error ? thrown.message : 'unknown',
      });
    }
  }
  await runInThread();

  return { worker: undefined, release: () => undefined };
};

// ---------------------------------------------------------------------------
// Documents

/** One entry of the outline, flattened, with the page it leads to. */
export interface OutlineEntry {
  readonly title: string;
  readonly page: number;
  readonly depth: number;
}

/** The natural size of a page, in CSS pixels at zoom 1. */
export interface PageSize {
  readonly width: number;
  readonly height: number;
}

/** An open PDF. */
export interface Pdf {
  readonly pageCount: number;
  readonly outline: readonly OutlineEntry[];
  /** Every page's natural size, from 1. Read once when the file opens. */
  size(page: number): PageSize;
  /**
   * Draws one page onto one canvas at a CSS width, sharp for the screen's
   * pixel ratio. Answers when the page is painted; a newer call for the same
   * canvas cancels the older one, which then answers false.
   */
  render(
    page: number,
    canvas: HTMLCanvasElement,
    cssWidth: number,
  ): Promise<boolean>;
  /**
   * Releases one page as it leaves the window: cancels the render still
   * running on its canvas, so a fast flick does not queue full-size renders
   * behind the page the person lands on, then lets pdf.js drop the page.
   */
  release(page: number, canvas?: HTMLCanvasElement): void;
  /** How many renders are running now. */
  readonly rendering: number;
  destroy(): Promise<void>;
}

/** The largest canvas drawn, in device pixels. iOS refuses above 16.7M. */
export const MAX_CANVAS_PIXELS = 8_000_000;

type Destination = string | unknown[] | null;

const pageOfDestination = async (
  doc: PDFDocumentProxy,
  dest: Destination,
): Promise<number | undefined> => {
  const explicit =
    typeof dest === 'string' ? await doc.getDestination(dest) : dest;
  if (!Array.isArray(explicit) || explicit.length === 0) return undefined;
  const target: unknown = explicit[0];
  if (typeof target === 'number') return target + 1;
  if (target !== null && typeof target === 'object') {
    return (await doc.getPageIndex(target as never)) + 1;
  }

  return undefined;
};

interface RawOutlineItem {
  title: string;
  dest: Destination;
  items: RawOutlineItem[];
}

const flattenOutline = async (
  doc: PDFDocumentProxy,
  items: readonly RawOutlineItem[],
  depth: number,
  into: OutlineEntry[],
): Promise<void> => {
  for (const item of items) {
    try {
      const page = await pageOfDestination(doc, item.dest);
      if (page !== undefined) into.push({ title: item.title, page, depth });
    } catch (thrown) {
      log.warn('outline entry has no page', {
        reason: thrown instanceof Error ? thrown.message : 'unknown',
      });
    }
    await flattenOutline(doc, item.items, depth + 1, into);
  }
};

/** Thrown when pdf.js cannot read the bytes as a PDF. */
export class PdfParseError extends Error {
  override readonly name = 'PdfParseError';
}

/** Opens a PDF from its bytes. */
export const openPdf = async (data: ArrayBuffer): Promise<Pdf> => {
  const started = performance.now();
  const lib = await pdfjs();
  const thread = await threading(lib);
  const base = new URL(pdfjsBase(), location.href).href;
  const task = lib.getDocument({
    data: new Uint8Array(data),
    worker: thread.worker,
    cMapUrl: `${base}cmaps/`,
    cMapPacked: true,
    standardFontDataUrl: `${base}standard_fonts/`,
    wasmUrl: `${base}wasm/`,
    iccUrl: `${base}iccs/`,
    // A PDF's scripts never run here: the viewer starts no scripting.
  });

  let doc: PDFDocumentProxy;
  try {
    doc = await task.promise;
  } catch (thrown) {
    await task.destroy();
    thread.release();
    log.warn('pdf could not be opened', {
      ms: Math.round(performance.now() - started),
      reason: thrown instanceof Error ? thrown.name : 'unknown',
    });
    throw new PdfParseError(
      thrown instanceof Error ? thrown.message : 'unreadable',
    );
  }

  const sizes: PageSize[] = [];
  const pages = new Map<number, PDFPageProxy>();
  for (let n = 1; n <= doc.numPages; n += 1) {
    const one = await doc.getPage(n);
    const viewport = one.getViewport({ scale: 1 });
    sizes.push({ width: viewport.width, height: viewport.height });
    pages.set(n, one);
  }

  const outline: OutlineEntry[] = [];
  try {
    const raw = (await doc.getOutline()) as RawOutlineItem[] | null;
    if (raw) await flattenOutline(doc, raw, 0, outline);
  } catch (thrown) {
    log.warn('outline could not be read', {
      reason: thrown instanceof Error ? thrown.message : 'unknown',
    });
  }

  log.info('pdf opened', {
    pages: doc.numPages,
    outline: outline.length,
    inThread,
    ms: Math.round(performance.now() - started),
  });

  const tasks = new WeakMap<HTMLCanvasElement, RenderTask>();
  let rendering = 0;

  return {
    get rendering() {
      return rendering;
    },
    pageCount: doc.numPages,
    outline,
    size: (page) => sizes[page - 1] ?? { width: 1, height: 1 },
    render: async (page, canvas, cssWidth) => {
      const proxy = pages.get(page) ?? (await doc.getPage(page));
      pages.set(page, proxy);
      tasks.get(canvas)?.cancel();

      const natural = proxy.getViewport({ scale: 1 });
      const ratio = globalThis.devicePixelRatio || 1;
      let scale = (cssWidth / natural.width) * ratio;
      const area = natural.width * natural.height * scale * scale;
      if (area > MAX_CANVAS_PIXELS)
        scale *= Math.sqrt(MAX_CANVAS_PIXELS / area);
      const viewport = proxy.getViewport({ scale });

      const drawn = performance.now();
      canvas.width = Math.floor(viewport.width);
      canvas.height = Math.floor(viewport.height);
      const task = proxy.render({ canvas, viewport });
      tasks.set(canvas, task);
      rendering += 1;
      try {
        await task.promise;
      } catch (thrown) {
        // A cancel is the viewer's own doing (a newer size, a page that left
        // the window) and never a fault the person sees.
        if (
          thrown !== null &&
          typeof thrown === 'object' &&
          'name' in thrown &&
          thrown.name === 'RenderingCancelledException'
        ) {
          log.debug('render cancelled', { page });

          return false;
        }
        log.error('render failed', {
          page,
          reason: thrown instanceof Error ? thrown.message : 'unknown',
        });
        throw thrown;
      } finally {
        rendering -= 1;
        if (tasks.get(canvas) === task) tasks.delete(canvas);
      }
      log.debug('page rendered', () => ({
        page,
        width: canvas.width,
        height: canvas.height,
        ms: Math.round(performance.now() - drawn),
      }));

      return true;
    },
    release: (page, canvas) => {
      if (canvas) tasks.get(canvas)?.cancel();
      pages.get(page)?.cleanup();
      log.trace('page released', { page });
    },
    destroy: async () => {
      await task.destroy();
      thread.release();
      log.debug('pdf closed');
    },
  };
};
