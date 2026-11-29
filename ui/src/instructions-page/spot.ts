// SPDX-License-Identifier: MIT

// Where the person is, as the query of the address says it. The page has one
// route, `/m/<namespace>/instructions`, so the open file rides in the query:
// `?part=6&file=bracket.pdf&page=3`. Plain functions over strings, so a test
// reads them without a browser.
import type { DocumentRow } from './documents.svelte';

/** One file opened in the viewer. */
export interface Open {
  readonly partId: number;
  readonly fileName: string;
  readonly page: number | undefined;
}

/** Whole numbers only, and from 1: anything else is no number at all. */
const counted = (written: string | null): number | undefined => {
  if (written === null || !/^\d{1,9}$/.test(written)) return undefined;
  const n = Number(written);

  return n >= 1 ? n : undefined;
};

/** The file a query names, or undefined when it names none. */
export const openOf = (search: string): Open | undefined => {
  const query = new URLSearchParams(search);
  const partId = counted(query.get('part'));
  const fileName = query.get('file') ?? '';
  if (partId === undefined || fileName === '') return undefined;

  return { partId, fileName, page: counted(query.get('page')) };
};

/** The address that opens a document, at the place its position holds. */
export const viewerHref = (path: string, row: DocumentRow): string => {
  const query = new URLSearchParams({
    part: String(row.part_id),
    file: row.file_name,
  });
  if (row.position) query.set('page', String(row.position.page));

  return `${path}?${query.toString()}`;
};

/** Where the Parts page shows one part. */
export const partHref = (id: number): string =>
  `/m/com.github.aux.prusa3d.parts/parts?part=${String(id)}`;

/** The folder headers: consecutive rows of one folder path share one. */
export interface Group {
  readonly path: string;
  readonly rows: readonly DocumentRow[];
}

/** Groups rows, which arrive in folder order, under their folder path. */
export const groupByFolder = (rows: readonly DocumentRow[]): Group[] => {
  const groups: { path: string; rows: DocumentRow[] }[] = [];
  for (const row of rows) {
    const last = groups.at(-1);
    if (last?.path === row.folder_path) last.rows.push(row);
    else groups.push({ path: row.folder_path, rows: [row] });
  }

  return groups;
};

/** The part of a window `goTo` touches, so a test hands in its own. */
export interface Address {
  readonly location: { readonly pathname: string; readonly search: string };
  readonly history: Pick<History, 'pushState'>;
  dispatchEvent(event: Event): boolean;
}

/**
 * Moves the address to `href` and tells the app's router, which reads the
 * address on `popstate` and on no other event. An address that would not
 * change is left alone, so a double tap writes one history entry
 * (the Parts page's navigation does the same).
 */
export const goTo = (href: string, at: Address = window): void => {
  if (`${at.location.pathname}${at.location.search}` === href) return;
  at.history.pushState(null, '', href);
  at.dispatchEvent(new PopStateEvent('popstate'));
};
