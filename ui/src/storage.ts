// SPDX-License-Identifier: MIT

// The one address this bundle builds for a file of a storage: the core's
// storage route, read as the person. The viewer reads a PDF's bytes and its
// download link from it, and a cover picture is drawn straight from it, the way
// Parts draws a picture file. Nothing is inlined as data.
import type { ModuleHost } from '@prusa/connect-ui/slots';

/** The core's content route for one file. It answers an attachment. */
export const contentUrl = (
  host: ModuleHost,
  storage: string,
  path: string,
): string =>
  `${host.client.url}/api/v1/storages/${encodeURIComponent(storage)}/content?path=${encodeURIComponent(path)}`;
