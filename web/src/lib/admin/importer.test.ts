// Sending a family-tree file for analysis: what kind it is from its first
// bytes, its size against the limits before anything is sent, and the
// request itself (route, labels, progress, the answer read as every other).
import { describe, expect, it } from 'vitest';
import { ApiError, NetworkError } from '../api';
import type { Xhr } from '../photos/upload';
import {
  MAX_GEDCOM,
  MAX_ZIP,
  checkSize,
  importKind,
  xhrImport,
  type ImportProgress,
} from './importer';

class FakeXhr implements Xhr {
  method = '';
  url = '';
  headers: Record<string, string> = {};
  body: Blob | null = null;
  status = 0;
  responseText = '';
  responseType = '';
  upload: Xhr['upload'] = { onprogress: null, onload: null };
  onload: Xhr['onload'] = null;
  onerror: Xhr['onerror'] = null;
  onabort: Xhr['onabort'] = null;
  ontimeout: Xhr['ontimeout'] = null;

  open(method: string, url: string): void {
    this.method = method;
    this.url = url;
  }
  setRequestHeader(name: string, value: string): void {
    this.headers[name] = value;
  }
  getResponseHeader(name: string): string | null {
    return name === 'Content-Type' ? this.responseType : null;
  }
  send(body: Blob): void {
    this.body = body;
  }
  abort(): void {
    this.onabort?.(event);
  }
  answer(status: number, json: unknown): void {
    this.status = status;
    this.responseType = 'application/json';
    this.responseText = JSON.stringify(json);
    this.onload?.(event);
  }
}

const event = {} as ProgressEvent;
const bytes = (...values: number[]) => new Uint8Array(values);

describe('what a file is', () => {
  it('knows a ZIP by its first bytes, anything else is sent as GEDCOM', () => {
    expect(importKind(bytes(0x50, 0x4b, 0x03, 0x04, 0x14))).toBe('zip');
    expect(importKind(bytes(0x50, 0x4b, 0x05, 0x06))).toBe('zip');
    expect(importKind(new TextEncoder().encode('0 HEAD\n'))).toBe('gedcom');
    expect(importKind(bytes(0xef, 0xbb, 0xbf, 0x30))).toBe('gedcom');
    expect(importKind(bytes(0x50, 0x4b))).toBe('gedcom');
    expect(importKind(bytes())).toBeNull();
  });

  it('checks the size against the limit of its kind before sending', () => {
    expect(checkSize('gedcom', 1000)).toBeNull();
    expect(checkSize('gedcom', MAX_GEDCOM)).toBeNull();
    expect(checkSize('gedcom', MAX_GEDCOM + 1)).toEqual({
      code: 'too-large',
      kind: 'gedcom',
      max: MAX_GEDCOM,
    });
    expect(checkSize('zip', MAX_GEDCOM + 1)).toBeNull();
    expect(checkSize('zip', MAX_ZIP + 1)).toEqual({ code: 'too-large', kind: 'zip', max: MAX_ZIP });
    expect(checkSize(null, 0)).toEqual({ code: 'empty' });
    expect(checkSize('gedcom', 0)).toEqual({ code: 'empty' });
  });
});

describe('sending it', () => {
  function start(kind: 'gedcom' | 'zip' = 'gedcom') {
    const xhr = new FakeXhr();
    const seen: ImportProgress[] = [];
    const body = new Blob([new Uint8Array(1000)]);
    const sending = xhrImport(() => xhr)(body, kind, (now) => seen.push(now));
    return { xhr, seen, sending, body };
  }

  it('posts the raw file with its label and the cross-site header', async () => {
    const { xhr, seen, sending, body } = start();
    expect(xhr.method).toBe('POST');
    expect(xhr.url).toBe('/api/admin/import');
    expect(xhr.headers['Content-Type']).toBe('application/x-gedcom');
    expect(xhr.headers['X-FT-Request']).toBe('1');
    expect(xhr.body).toBe(body);
    xhr.upload.onprogress?.({ loaded: 400, total: 1000 } as ProgressEvent);
    xhr.upload.onload?.(event);
    xhr.answer(200, { token: 'x', people: 2 });
    await expect(sending.answer).resolves.toEqual({ token: 'x', people: 2 });
    expect(seen).toEqual([
      { phase: 'sending', sent: 0, total: 1000 },
      { phase: 'sending', sent: 400, total: 1000 },
      { phase: 'reading' },
    ]);
  });

  it('labels a ZIP as a ZIP', () => {
    expect(start('zip').xhr.headers['Content-Type']).toBe('application/zip');
  });

  it('gives the refusal as an API error', async () => {
    const { xhr, sending } = start();
    xhr.answer(422, { error: { code: 'import-gedcom7' } });
    const error = await sending.answer.catch((e: unknown) => e);
    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).code).toBe('import-gedcom7');
  });

  it('gives a broken connection as a network error', async () => {
    const { xhr, sending } = start();
    xhr.onerror?.(event);
    await expect(sending.answer).rejects.toBeInstanceOf(NetworkError);
  });
});
