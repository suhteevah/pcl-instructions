// SPDX-License-Identifier: MIT

// Writes the viewer's two test files. Run it from ui/ with
// `node scripts/make-fixtures.ts` (Node strips the types); the output is committed, so a test never
// depends on this script having run.
//
//   three-pages.pdf  three pages, each with its number drawn on it, and an
//                    outline of three entries, one per page
//   broken.pdf       bytes from a seeded generator: no PDF at all
//
// Both are deterministic, so running it again changes nothing in git.
import { writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import {
  PDFDocument,
  PDFName,
  PDFNumber,
  type PDFRef,
  PDFString,
  StandardFonts,
} from 'pdf-lib';

const OUT = fileURLToPath(new URL('../src/viewer/fixtures/', import.meta.url));
const EPOCH = new Date(0);
const STEPS = ['Step one', 'Step two', 'Step three'];

const threePages = async (): Promise<Uint8Array> => {
  const doc = await PDFDocument.create({ updateMetadata: false });
  doc.setCreationDate(EPOCH);
  doc.setModificationDate(EPOCH);
  const font = await doc.embedFont(StandardFonts.Helvetica);

  const pages = STEPS.map((title, index) => {
    // A5 portrait, in points.
    const page = doc.addPage([420, 595]);
    page.drawText(`Page ${String(index + 1)}`, {
      x: 60,
      y: 480,
      size: 48,
      font,
    });
    page.drawText(title, { x: 60, y: 420, size: 24, font });

    return page;
  });

  // pdf-lib has no outline API, so the dictionaries are written by hand:
  // an Outlines root and one item per page, chained First/Last/Prev/Next.
  const { context } = doc;
  const root = context.nextRef();
  const entries = pages.map((page, index) => ({
    page,
    title: STEPS[index] ?? '',
    ref: context.nextRef(),
  }));
  let previous: PDFRef | undefined;
  entries.forEach((entry, index) => {
    const item = context.obj({
      Title: PDFString.of(entry.title),
      Parent: root,
      Dest: [entry.page.ref, PDFName.of('Fit')],
    });
    if (previous) item.set(PDFName.of('Prev'), previous);
    const next = entries[index + 1];
    if (next) item.set(PDFName.of('Next'), next.ref);
    context.assign(entry.ref, item);
    previous = entry.ref;
  });
  const first = entries[0];
  if (!first || !previous) throw new Error('no outline entries');
  context.assign(
    root,
    context.obj({
      Type: 'Outlines',
      First: first.ref,
      Last: previous,
      Count: PDFNumber.of(entries.length),
    }),
  );
  doc.catalog.set(PDFName.of('Outlines'), root);

  return doc.save({ useObjectStreams: false });
};

const broken = (): Uint8Array => {
  // A linear congruential generator, so the bytes are the same every run.
  let seed = 0x5eed;
  const bytes = new Uint8Array(2048);
  for (let i = 0; i < bytes.length; i += 1) {
    seed = (seed * 1103515245 + 12345) >>> 0;
    bytes[i] = seed >>> 24;
  }
  // Never the start of a PDF header.
  if (bytes[0] === 0x25) bytes[0] = 0;

  return bytes;
};

writeFileSync(`${OUT}three-pages.pdf`, await threePages());
writeFileSync(`${OUT}broken.pdf`, broken());
process.stdout.write('wrote three-pages.pdf and broken.pdf\n');
