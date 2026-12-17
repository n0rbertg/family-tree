import { describe, expect, it } from 'vitest';
import { ApiError, NetworkError } from '../api';
import {
  UploadAborted,
  readXhrAnswer,
  uploadPath,
  xhrTransport,
  type UploadProgress,
  type Xhr,
} from './upload';

/** A stand-in for XMLHttpRequest that the test drives by hand. */
class FakeXhr implements Xhr {
  method = '';
  url = '';
  headers: Record<string, string> = {};
  body: Blob | null = null;
  status = 0;
  responseText = '';
  responseType = '';
  aborted = false;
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
    this.aborted = true;
    this.onabort?.(event);
  }
  progress(loaded: number, total: number): void {
    this.upload.onprogress?.({ loaded, total, lengthComputable: true } as ProgressEvent);
  }
  answer(status: number, json: unknown, type = 'application/json'): void {
    this.status = status;
    this.responseType = type;
    this.responseText = typeof json === 'string' ? json : JSON.stringify(json);
    this.onload?.(event);
  }
}

/** What the handlers are called with (Node has no ProgressEvent; nothing reads it). */
const event = {} as ProgressEvent;
const picture = new Blob([new Uint8Array(1000)], { type: 'image/jpeg' });
const id = '3f9a'.padEnd(64, '0');

function start() {
  const xhr = new FakeXhr();
  const seen: UploadProgress[] = [];
  const sending = xhrTransport(() => xhr).send(
    { body: picture, type: 'image/png', person: 'I12', rotate: 90 },
    (now) => seen.push(now),
  );
  return { xhr, seen, sending };
}

describe('xhrTransport', () => {
  it('sends the picture as the body, labelled as the page found it, with the API header', () => {
    const { xhr } = start();
    expect(xhr.method).toBe('POST');
    expect(xhr.url).toBe('/api/media/upload?person=I12&rotate=90');
    expect(xhr.headers).toEqual({ 'Content-Type': 'image/png', 'X-FT-Request': '1' });
    expect(xhr.body).toBe(picture);
  });

  it('reports the bytes the browser has sent, then the server at work, then the answer', async () => {
    const { xhr, seen, sending } = start();
    xhr.progress(400, 1000);
    xhr.progress(1000, 1000);
    xhr.upload.onload?.(event);
    // Nothing the browser says after the last byte moves the count back.
    xhr.progress(1000, 1000);
    const answer = {
      photo: { id, width: 800, height: 600, existed: false },
      change: { rev: 4, seq: 3 },
    };
    xhr.answer(200, answer);
    await expect(sending.answer).resolves.toEqual(answer);
    expect(seen).toEqual([
      { phase: 'sending', sent: 0, total: 1000 },
      { phase: 'sending', sent: 400, total: 1000 },
      { phase: 'sending', sent: 1000, total: 1000 },
      { phase: 'processing' },
    ]);
  });

  it('turns a refusal into the ApiError of its code, with its fields', async () => {
    const { xhr, sending } = start();
    xhr.answer(415, { error: { code: 'photo-format', kind: 'heif' } });
    const error = await sending.answer.catch((e: unknown) => e);
    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).code).toBe('photo-format');
    expect((error as ApiError).fields).toEqual({ kind: 'heif' });
  });

  it("takes nginx's own HTML answers by their status alone", async () => {
    const big = start();
    big.xhr.answer(413, '<html>Request Entity Too Large</html>', 'text/html');
    await expect(big.sending.answer).rejects.toMatchObject({ status: 413, code: 'unavailable' });
    const busy = start();
    busy.xhr.answer(429, '<html>Too Many</html>', 'text/html');
    await expect(busy.sending.answer).rejects.toMatchObject({ status: 429, code: 'rate-limited' });
    const away = start();
    away.xhr.answer(502, '<html>Bad Gateway</html>', 'text/html');
    await expect(away.sending.answer).rejects.toMatchObject({ status: 502, code: 'unavailable' });
  });

  it('says "no connection" when the request broke off', async () => {
    const { xhr, sending } = start();
    xhr.onerror?.(event);
    await expect(sending.answer).rejects.toBeInstanceOf(NetworkError);
  });

  it('stops while the bytes are leaving, and not once the server has them all', async () => {
    const early = start();
    early.sending.abort();
    expect(early.xhr.aborted).toBe(true);
    await expect(early.sending.answer).rejects.toBeInstanceOf(UploadAborted);

    const late = start();
    late.xhr.upload.onload?.(event);
    late.sending.abort();
    expect(late.xhr.aborted).toBe(false);
  });
});

describe('readXhrAnswer', () => {
  it('reads a success only when it is JSON', async () => {
    await expect(readXhrAnswer(200, 'application/json', '{"a":1}')).resolves.toEqual({ a: 1 });
    await expect(readXhrAnswer(200, 'text/html', '<html>')).rejects.toBeInstanceOf(ApiError);
    await expect(readXhrAnswer(0, '', '')).rejects.toBeInstanceOf(NetworkError);
  });
});

describe('uploadPath', () => {
  it('carries only the id and the turn, escaped', () => {
    expect(uploadPath('I1', 0)).toBe('/api/media/upload?person=I1&rotate=0');
    expect(uploadPath('I/1&x', 270)).toBe('/api/media/upload?person=I%2F1%26x&rotate=270');
  });
});
