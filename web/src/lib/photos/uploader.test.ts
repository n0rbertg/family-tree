import { describe, expect, it } from 'vitest';
import { ApiError, NetworkError, type Change } from '../api';
import { Uploader, type UploaderEnv } from './uploader.svelte';
import { MAX_UPLOAD } from './sniff';
import {
  UploadAborted,
  type Sending,
  type Transport,
  type UploadAnswer,
  type UploadProgress,
  type UploadRequest,
} from './upload';

const PHOTO = 'ab'.repeat(32);
const OTHER = 'cd'.repeat(32);

/** A JPEG start: enough for the page's checks. */
const JPEG = new Uint8Array([0xff, 0xd8, 0xff, 0xc0, 0, 17, 8, 0, 100, 0, 200, 3, 1, 2, 3]);
const jpeg = (size = JPEG.length) => {
  const bytes = new Uint8Array(size);
  bytes.set(JPEG);
  return new Blob([bytes]);
};

/** One upload the test answers by hand. */
interface Pending {
  request: UploadRequest;
  progress: (now: UploadProgress) => void;
  resolve: (answer: UploadAnswer) => void;
  reject: (error: unknown) => void;
  aborted: boolean;
}

function setup() {
  const uploads: Pending[] = [];
  const transport: Transport = {
    send(request, progress): Sending {
      let pending!: Pending;
      const answer = new Promise<UploadAnswer>((resolve, reject) => {
        pending = { request, progress, resolve, reject, aborted: false };
      });
      uploads.push(pending);
      return {
        answer,
        abort() {
          pending.aborted = true;
          pending.reject(new UploadAborted());
        },
      };
    },
  };
  const attaches: { person: string; rev: number; photo: string }[] = [];
  const attachAnswers: (() => Promise<Change>)[] = [];
  const committed: Change[] = [];
  const timers: { run: () => void; ms: number }[] = [];
  let readOnly = 0;
  let refreshed = 0;
  let rev = 7;
  const env: UploaderEnv = {
    transport,
    attach(person, at, photo) {
      attaches.push({ person, rev: at, photo });
      const next = attachAnswers.shift();
      return next ? next() : Promise.resolve({ rev: at + 1, seq: 9 });
    },
    rev: () => rev,
    async refresh() {
      refreshed += 1;
      rev += 1;
    },
    async commit(change) {
      committed.push(change);
    },
    readOnly() {
      readOnly += 1;
    },
    setTimeout(run, ms) {
      const timer = { run, ms };
      timers.push(timer);
      return timer;
    },
    clearTimeout(handle) {
      const at = timers.indexOf(handle as (typeof timers)[number]);
      if (at >= 0) timers.splice(at, 1);
    },
  };
  const uploader = new Uploader(env);
  const settle = () => new Promise((resolve) => setTimeout(resolve, 0));
  return {
    uploader,
    uploads,
    attaches,
    attachAnswers,
    committed,
    timers,
    settle,
    get readOnly() {
      return readOnly;
    },
    get refreshed() {
      return refreshed;
    },
    /** One second passes. */
    tick() {
      const timer = timers.shift();
      timer?.run();
    },
  };
}

const ok = (seq = 3): UploadAnswer => ({
  photo: { id: PHOTO, width: 100, height: 200, existed: false },
  change: {
    rev: 8,
    seq,
    changed: { persons: [], families: [], deletedPersons: [], deletedFamilies: [] },
  },
});

describe('Uploader: choosing', () => {
  it('checks the chosen file and offers it with its preview, unturned', async () => {
    const { uploader } = setup();
    await uploader.choose('I12', jpeg());
    expect(uploader.stage).toBe('ready');
    expect(uploader.kind).toBe('jpeg');
    expect(uploader.rotation).toBe(0);
    expect(uploader.heldFor('I12')).toBe(true);
    expect(uploader.heldFor('I13')).toBe(false);
  });

  it('refuses what cannot be a photo with the reason, before anything is sent', async () => {
    const { uploader, uploads } = setup();
    await uploader.choose('I12', new Blob(['Kedves Mária, ez nem kép.']));
    expect(uploader.stage).toBe('refused');
    expect(uploader.failure).toEqual({ code: 'photo-format', kind: 'unknown' });
    await uploader.choose('I12', new Blob([]));
    expect(uploader.failure).toEqual({ code: 'photo-empty' });
    await uploader.send();
    expect(uploads).toHaveLength(0);
  });

  it('makes a picture over 32 MB smaller instead of refusing it, and refuses it only when this browser cannot open it', async () => {
    const { uploader, uploads, settle } = setup();
    const big = jpeg(MAX_UPLOAD + 1);
    await uploader.choose('I12', big);
    expect(uploader.stage).toBe('ready');
    expect(uploader.convert).toBe(true);
    const made = jpeg();
    void uploader.send(() => Promise.resolve(made));
    await settle();
    expect(uploads[0]?.request.body).toBe(made);
    expect(uploads[0]?.request.type).toBe('image/jpeg');
    uploader.cancel();

    await uploader.choose('I12', big);
    uploader.unreadable();
    expect(uploader.stage).toBe('refused');
    expect(uploader.failure).toEqual({ code: 'photo-too-large' });
  });

  it('makes a 108 megapixel phone photo smaller; one this browser cannot shrink is "too many pixels"', async () => {
    // 12000 x 9000 in the frame header.
    const huge = new Blob([
      new Uint8Array([0xff, 0xd8, 0xff, 0xc0, 0, 17, 8, 0x23, 0x28, 0x2e, 0xe0, 3, 1, 2, 3]),
    ]);
    const { uploader, uploads, settle } = setup();
    await uploader.choose('I12', huge);
    expect(uploader.stage).toBe('ready');
    void uploader.send(() => Promise.resolve(null));
    await settle();
    expect(uploads).toHaveLength(0);
    expect(uploader.stage).toBe('refused');
    expect(uploader.failure).toEqual({ code: 'photo-too-many-pixels' });
  });

  it('makes the picture smaller and sends it again when the server says it has too many pixels', async () => {
    const { uploader, uploads, settle } = setup();
    const file = jpeg();
    await uploader.choose('I12', file);
    const made = jpeg(30);
    let asked = 0;
    void uploader.send(() => {
      asked += 1;
      return Promise.resolve(made);
    });
    expect(asked).toBe(0);
    uploads[0]?.reject(new ApiError(422, 'photo-too-many-pixels', {}));
    await settle();
    expect(asked).toBe(1);
    expect(uploads).toHaveLength(2);
    expect(uploads[1]?.request.body).toBe(made);
    // Refused again, made smaller already: said, not tried a third time.
    uploads[1]?.reject(new ApiError(422, 'photo-too-many-pixels', {}));
    await settle();
    expect(uploads).toHaveLength(2);
    expect(uploader.stage).toBe('refused');
    expect(uploader.failure?.code).toBe('photo-too-many-pixels');
  });

  it('turns a quarter at a time, and sends the turn with the photo', async () => {
    const { uploader, uploads } = setup();
    await uploader.choose('I12', jpeg());
    uploader.rotate();
    uploader.rotate();
    uploader.rotate();
    expect(uploader.rotation).toBe(270);
    void uploader.send();
    expect(uploads[0]?.request).toMatchObject({ person: 'I12', rotate: 270, type: 'image/jpeg' });
  });

  it('refuses a HEIC this browser cannot read, and turns one it can read into a JPEG', async () => {
    const heic = new Blob([
      new Uint8Array([
        0,
        0,
        0,
        24,
        ...'ftypheic'.split('').map((c) => c.charCodeAt(0)),
        0,
        0,
        0,
        0,
        ...'mif1heic'.split('').map((c) => c.charCodeAt(0)),
      ]),
    ]);
    const { uploader, uploads, settle } = setup();
    await uploader.choose('I12', heic);
    expect(uploader.stage).toBe('ready');
    expect(uploader.convert).toBe(true);
    uploader.unreadable();
    expect(uploader.stage).toBe('refused');
    expect(uploader.failure).toEqual({ code: 'photo-format', kind: 'heif' });

    await uploader.choose('I12', heic);
    const made = jpeg();
    void uploader.send(() => Promise.resolve(made));
    await settle();
    expect(uploads[0]?.request.body).toBe(made);
    expect(uploads[0]?.request.type).toBe('image/jpeg');
  });
});

describe('Uploader: sending', () => {
  it('goes through sending and processing to done, and hands the change on', async () => {
    const { uploader, uploads, committed, settle } = setup();
    await uploader.choose('I12', jpeg(1000));
    void uploader.send();
    expect(uploader.stage).toBe('sending');
    uploads[0]?.progress({ phase: 'sending', sent: 400, total: 1000 });
    expect([uploader.sent, uploader.total]).toEqual([400, 1000]);
    uploads[0]?.progress({ phase: 'processing' });
    expect(uploader.stage).toBe('processing');
    uploads[0]?.resolve(ok());
    await settle();
    expect(uploader.stage).toBe('done');
    expect(uploader.photo).toBe(PHOTO);
    expect(uploader.seq).toBe(3);
    expect(uploader.file).toBeNull();
    expect(committed).toEqual([ok().change]);
  });

  it('sends one photo at a time: a second press while one is on its way does nothing', async () => {
    const { uploader, uploads } = setup();
    await uploader.choose('I12', jpeg());
    void uploader.send();
    void uploader.send();
    await uploader.choose('I12', jpeg());
    uploader.rotate();
    expect(uploads).toHaveLength(1);
    expect(uploader.rotation).toBe(0);
  });

  it('keeps the file after a lost connection, and "Próbálja újra" sends the same file again', async () => {
    const { uploader, uploads, settle } = setup();
    const file = jpeg();
    await uploader.choose('I12', file);
    uploader.rotate();
    void uploader.send();
    uploads[0]?.reject(new NetworkError());
    await settle();
    expect(uploader.stage).toBe('failed');
    expect(uploader.failure).toEqual({ code: 'network' });
    expect(uploader.file).toBe(file);
    void uploader.send();
    expect(uploads).toHaveLength(2);
    expect(uploads[1]?.request).toMatchObject({ body: file, rotate: 90 });
  });

  it('waits and sends again by itself while the server is busy, a few times at most', async () => {
    const { uploader, uploads, timers, settle, tick } = setup();
    await uploader.choose('I12', jpeg());
    void uploader.send();
    for (let round = 0; round < 3; round += 1) {
      uploads[round]?.reject(new ApiError(503, 'photo-busy', { retryAfter: 2 }));
      await settle();
      expect(uploader.stage).toBe('waiting');
      expect(uploader.wait).toBe(2);
      tick();
      expect(uploader.wait).toBe(1);
      tick();
      expect(uploads).toHaveLength(round + 2);
    }
    uploads[3]?.reject(new ApiError(503, 'photo-busy', { retryAfter: 2 }));
    await settle();
    // Then the family decides: "Próbálja újra".
    expect(uploader.stage).toBe('failed');
    expect(timers).toHaveLength(0);
    void uploader.send();
    expect(uploads).toHaveLength(5);
  });

  it('attaches a photo the server kept, without sending the file again', async () => {
    const { uploader, uploads, attaches, committed, settle } = setup();
    await uploader.choose('I12', jpeg());
    void uploader.send();
    uploads[0]?.reject(new ApiError(503, 'needs-admin', { photo: PHOTO }));
    await settle();
    expect(uploader.stage).toBe('failed');
    expect(uploader.photo).toBe(PHOTO);
    await uploader.send();
    expect(uploads).toHaveLength(1);
    expect(attaches).toEqual([{ person: 'I12', rev: 7, photo: PHOTO }]);
    expect(uploader.stage).toBe('done');
    expect(committed).toEqual([{ rev: 8, seq: 9 }]);
  });

  it('says it is unfinished while it holds what "Próbálja újra" needs', async () => {
    const { uploader, uploads, settle } = setup();
    await uploader.choose('I12', jpeg());
    expect(uploader.unfinished).toBe(false);
    void uploader.send();
    uploads[0]?.reject(new NetworkError());
    await settle();
    expect(uploader.unfinished).toBe(true);
    void uploader.send();
    uploads[1]?.reject(new ApiError(503, 'needs-admin', { photo: PHOTO }));
    await settle();
    expect(uploader.unfinished).toBe(true);
    uploader.clear();
    expect(uploader.unfinished).toBe(false);
    // Nothing to send again: not unfinished.
    await uploader.choose('I12', jpeg());
    void uploader.send();
    uploads[2]?.reject(new ApiError(403, 'forbidden', {}));
    await settle();
    expect(uploader.stage).toBe('failed');
    expect(uploader.unfinished).toBe(false);
  });

  it('marks the tree read-only for every screen on needs-admin', async () => {
    const world = setup();
    await world.uploader.choose('I12', jpeg());
    void world.uploader.send();
    world.uploads[0]?.reject(new ApiError(503, 'needs-admin'));
    await world.settle();
    expect(world.readOnly).toBe(1);
    expect(world.uploader.stage).toBe('failed');
  });

  it('attaches against a fresh revision once, and sends the file again when the kept photo has gone', async () => {
    const world = setup();
    const { uploader, uploads, attaches, attachAnswers, settle } = world;
    await uploader.choose('I12', jpeg());
    void uploader.send();
    uploads[0]?.reject(new ApiError(507, 'storage-full', { photo: PHOTO }));
    await settle();
    attachAnswers.push(() => Promise.reject(new ApiError(409, 'stale-revision', { rev: 9 })));
    attachAnswers.push(() => Promise.reject(new ApiError(404, 'not-found', { field: 'photo' })));
    void uploader.send();
    await settle();
    expect(world.refreshed).toBe(1);
    expect(attaches.map((a) => a.rev)).toEqual([7, 8]);
    // The second refusal said the kept photo is gone: the file goes again.
    expect(uploads).toHaveLength(2);
    expect(uploader.stage).toBe('sending');
  });

  it('refuses another choice of picture after the server refused this one', async () => {
    const { uploader, uploads, settle } = setup();
    await uploader.choose('I12', jpeg());
    void uploader.send();
    uploads[0]?.reject(new ApiError(422, 'photo-damaged', {}));
    await settle();
    expect(uploader.stage).toBe('refused');
    expect(uploader.failure?.code).toBe('photo-damaged');
    await uploader.send();
    expect(uploads).toHaveLength(1);
  });

  it('stops an upload whose bytes are leaving on Mégse, and lets one the server has finish', async () => {
    const { uploader, uploads, committed, settle } = setup();
    await uploader.choose('I12', jpeg());
    void uploader.send();
    uploader.cancel();
    expect(uploads[0]?.aborted).toBe(true);
    expect(uploader.stage).toBe('empty');

    await uploader.choose('I12', jpeg());
    void uploader.send();
    uploads[1]?.progress({ phase: 'processing' });
    uploader.cancel();
    expect(uploads[1]?.aborted).toBe(false);
    uploads[1]?.resolve(ok());
    await settle();
    expect(uploader.stage).toBe('done');
    expect(committed).toHaveLength(1);
  });

  it('lets an upload the server is working on finish: it cannot be dropped halfway', async () => {
    const { uploader, uploads, committed, settle } = setup();
    await uploader.choose('I12', jpeg());
    void uploader.send();
    uploads[0]?.progress({ phase: 'processing' });
    uploader.clear(); // busy: nothing happens
    expect(uploader.stage).toBe('processing');
    uploads[0]?.resolve({ ...ok(), photo: { ...ok().photo, id: OTHER } });
    await settle();
    expect(uploader.photo).toBe(OTHER);
    uploader.clear();
    expect(uploader.stage).toBe('empty');
    expect(committed).toHaveLength(1);
  });
});
