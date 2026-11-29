// SPDX-License-Identifier: MIT

// A fixture file's bytes. Vite hands a `?inline` import over as a base64
// data URL, which is decoded here rather than fetched: a module reaches
// nothing over the network but through the host's client, its tests included.
export const bytesOf = (dataUrl: string): ArrayBuffer => {
  const base64 = dataUrl.slice(dataUrl.indexOf(',') + 1);
  const text = atob(base64);
  const bytes = new Uint8Array(text.length);
  for (let i = 0; i < text.length; i += 1) bytes[i] = text.charCodeAt(i);

  return bytes.buffer;
};
