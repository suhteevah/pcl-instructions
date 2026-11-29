// SPDX-License-Identifier: MIT

// The one variable the bundle reads from Vite's env. Unset in the bundle,
// where pdf.js's files sit beside the entry; the test config points it at the
// package's own folder, which has the same layout.
interface ImportMetaEnv {
  readonly VITE_PDFJS_BASE?: string;
}

interface ImportMeta {
  readonly env: ImportMetaEnv;
}
