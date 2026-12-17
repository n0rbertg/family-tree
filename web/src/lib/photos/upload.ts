// Sending a photo (docs/API.md, "POST /api/media/upload"): the picture itself
// as the body, with the type the page found in its first bytes, the person
// and the user's quarter turns in the query, and the API's header.
//
// XMLHttpRequest, not fetch: the progress the family reads ("Feltöltés…
// 40%") is what the browser really reports of the bytes sent
// (`xhr.upload.onprogress`), and the moment the last byte has left is known
// (`xhr.upload.onload`), after which the words change to "A kép
// feldolgozása…" until the answer comes. fetch reports nothing of an
// upload's progress (a streamed request body would need HTTP/2 and
// still says nothing of what has left the browser). The answer is read by
// the same rules as every other answer of the API (api.ts, readAnswer).
import { NetworkError, readAnswer, type Change } from '../api';
import type { Rotation } from './rotation';
import type { UploadType } from './sniff';

export interface StoredPhoto {
  id: string;
  width: number;
  height: number;
  /** The same photo was stored already: nothing new was stored. */
  existed: boolean;
}

/** The answer to an upload (`change`: the attachment to the person, when one was asked for). */
export interface UploadAnswer {
  photo: StoredPhoto;
  change?: Change;
}

export interface UploadRequest {
  body: Blob;
  type: UploadType;
  /** The person the photo is attached to in the same request. */
  person: string;
  rotate: Rotation;
}

/** How far an upload is: bytes leaving the browser, then the server at work. */
export type UploadProgress =
  { phase: 'sending'; sent: number; total: number } | { phase: 'processing' };

/** The upload was stopped on purpose (Mégse while it was being sent). */
export class UploadAborted extends Error {
  constructor() {
    super('aborted');
    this.name = 'UploadAborted';
  }
}

export interface Sending {
  answer: Promise<UploadAnswer>;
  /** Stops it while its bytes are being sent; does nothing afterwards. */
  abort(): void;
}

export interface Transport {
  send(request: UploadRequest, progress: (now: UploadProgress) => void): Sending;
}

/** The address of an upload: only an id and a number travel in it, never a file name. */
export function uploadPath(person: string, rotate: Rotation): string {
  return `/api/media/upload?person=${encodeURIComponent(person)}&rotate=${rotate}`;
}

/** Statuses whose answer has no body (a Response cannot be made with one). */
const NO_BODY = new Set([101, 103, 204, 205, 304]);

/** An answer as XMLHttpRequest gives it, read like every other answer of the API. */
export function readXhrAnswer<T>(status: number, contentType: string, text: string): Promise<T> {
  if (status < 200 || status > 599) return Promise.reject(new NetworkError());
  const response = new Response(NO_BODY.has(status) ? null : text, {
    status,
    headers: contentType === '' ? {} : { 'Content-Type': contentType },
  });
  return readAnswer<T>(response);
}

/** The part of XMLHttpRequest an upload uses (the tests give a stand-in). */
export interface Xhr {
  open(method: string, url: string): void;
  setRequestHeader(name: string, value: string): void;
  getResponseHeader(name: string): string | null;
  send(body: Blob): void;
  abort(): void;
  readonly status: number;
  readonly responseText: string;
  readonly upload: {
    onprogress: ((event: ProgressEvent) => void) | null;
    onload: ((event: ProgressEvent) => void) | null;
  };
  onload: ((event: ProgressEvent) => void) | null;
  onerror: ((event: ProgressEvent) => void) | null;
  onabort: ((event: ProgressEvent) => void) | null;
  ontimeout: ((event: ProgressEvent) => void) | null;
}

export function xhrTransport(make: () => Xhr = () => new XMLHttpRequest()): Transport {
  return {
    send(request, progress) {
      const xhr = make();
      let sent = false;
      const answer = new Promise<UploadAnswer>((resolve, reject) => {
        xhr.open('POST', uploadPath(request.person, request.rotate));
        // Exactly what the server's cross-site check asks of a request that
        // changes something (docs/API.md, "Conventions").
        xhr.setRequestHeader('Content-Type', request.type);
        xhr.setRequestHeader('X-FT-Request', '1');
        const total = request.body.size;
        xhr.upload.onprogress = (event) => {
          if (sent) return;
          progress({
            phase: 'sending',
            sent: Math.min(event.loaded, total),
            total: event.lengthComputable && event.total > 0 ? event.total : total,
          });
        };
        xhr.upload.onload = () => {
          sent = true;
          progress({ phase: 'processing' });
        };
        xhr.onload = () => {
          readXhrAnswer<UploadAnswer>(
            xhr.status,
            xhr.getResponseHeader('Content-Type') ?? '',
            xhr.responseText,
          ).then(resolve, reject);
        };
        xhr.onerror = () => reject(new NetworkError());
        xhr.ontimeout = () => reject(new NetworkError());
        xhr.onabort = () => reject(new UploadAborted());
        progress({ phase: 'sending', sent: 0, total });
        xhr.send(request.body);
      });
      return {
        answer,
        abort() {
          if (!sent) xhr.abort();
        },
      };
    },
  };
}
