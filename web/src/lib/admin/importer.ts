// Sending a family-tree file for analysis (docs/API.md, "Import"): the file
// itself as the body, labelled as GEDCOM or as a ZIP export by its first
// bytes, never with its name (the server neither wants nor keeps it). The
// analysis changes nothing; the answer is what the file holds and a token
// for the confirmation.
//
// XMLHttpRequest, as for a photo (lib/photos/upload.ts): the page says how
// much of a large file has left ("Küldés… 40%"), then that the server is
// reading it. The answer is read by the same rules as every other answer.
import { NetworkError } from '../api';
import { readXhrAnswer, type Xhr } from '../photos/upload';
import type { ImportPlan } from './api';

/** The server's limits (docs/API.md, "Import"): 20 MiB for GEDCOM, 32 MiB for a ZIP. */
export const MAX_GEDCOM = 20 * 1024 * 1024;
export const MAX_ZIP = 32 * 1024 * 1024;

export type ImportKind = 'gedcom' | 'zip';

/**
 * What a chosen file is, from its first bytes: a ZIP starts with "PK\x03\x04"
 * (or "PK\x05\x06" when empty); anything else is sent as GEDCOM, and the
 * server says if it is not one. null for an empty file.
 */
export function importKind(head: Uint8Array): ImportKind | null {
  if (head.length === 0) return null;
  if (
    head.length >= 4 &&
    head[0] === 0x50 &&
    head[1] === 0x4b &&
    ((head[2] === 0x03 && head[3] === 0x04) || (head[2] === 0x05 && head[3] === 0x06))
  ) {
    return 'zip';
  }
  return 'gedcom';
}

/** The refusal of a file before it is sent: empty, or over its limit. */
export type TooBig = { code: 'empty' } | { code: 'too-large'; kind: ImportKind; max: number };

/** Checks the size against the limit of its kind; null when it may be sent. */
export function checkSize(kind: ImportKind | null, size: number): TooBig | null {
  if (kind === null || size === 0) return { code: 'empty' };
  const max = kind === 'zip' ? MAX_ZIP : MAX_GEDCOM;
  return size > max ? { code: 'too-large', kind, max } : null;
}

/** How far the analysis is: bytes leaving the browser, then the server reading the file. */
export type ImportProgress =
  { phase: 'sending'; sent: number; total: number } | { phase: 'reading' };

export interface ImportSending {
  answer: Promise<ImportPlan>;
}

export type ImportSend = (
  body: Blob,
  kind: ImportKind,
  progress: (now: ImportProgress) => void,
) => ImportSending;

/** The real sender, over XMLHttpRequest (the tests give a stand-in Xhr). */
export function xhrImport(make: () => Xhr = () => new XMLHttpRequest()): ImportSend {
  return (body, kind, progress) => {
    const xhr = make();
    let sent = false;
    const answer = new Promise<ImportPlan>((resolve, reject) => {
      xhr.open('POST', '/api/admin/import');
      // The label is for the cross-origin check only; the server decides
      // from the bytes what the file is.
      xhr.setRequestHeader(
        'Content-Type',
        kind === 'zip' ? 'application/zip' : 'application/x-gedcom',
      );
      xhr.setRequestHeader('X-FT-Request', '1');
      const total = body.size;
      xhr.upload.onprogress = (event) => {
        if (sent) return;
        progress({ phase: 'sending', sent: Math.min(event.loaded, total), total });
      };
      xhr.upload.onload = () => {
        sent = true;
        progress({ phase: 'reading' });
      };
      xhr.onload = () => {
        readXhrAnswer<ImportPlan>(
          xhr.status,
          xhr.getResponseHeader('Content-Type') ?? '',
          xhr.responseText,
        ).then(resolve, reject);
      };
      xhr.onerror = () => reject(new NetworkError());
      xhr.ontimeout = () => reject(new NetworkError());
      xhr.onabort = () => reject(new NetworkError());
      progress({ phase: 'sending', sent: 0, total });
      xhr.send(body);
    });
    return { answer };
  };
}
