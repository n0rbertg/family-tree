import { describe, expect, it } from 'vitest';
import { ApiError, NetworkError } from '../api';
import { LANGS, format, t } from '../i18n';
import {
  AUTO_TRIES,
  failureKey,
  percent,
  photoFailure,
  progressWords,
  remedy,
  waitOf,
  type PhotoFailure,
} from './words';

const photo = '3f9a'.padEnd(64, '0');

describe('photoFailure', () => {
  it('keeps what the page needs of a refusal: kind, the kept photo, the wait, the field', () => {
    expect(photoFailure(new ApiError(415, 'photo-format', { kind: 'heif' }))).toEqual({
      code: 'photo-format',
      status: 415,
      kind: 'heif',
    });
    expect(photoFailure(new ApiError(503, 'needs-admin', { photo }))).toEqual({
      code: 'needs-admin',
      status: 503,
      photo,
    });
    expect(photoFailure(new ApiError(429, 'photo-busy', { retryAfter: 5 }))).toEqual({
      code: 'photo-busy',
      status: 429,
      retryAfter: 5,
    });
    expect(photoFailure(new ApiError(404, 'not-found', { field: 'photo' }))).toEqual({
      code: 'not-found',
      status: 404,
      field: 'photo',
    });
    // Something that is not a photo id is not taken for one.
    expect(photoFailure(new ApiError(503, 'needs-admin', { photo: '../x' }))).toEqual({
      code: 'needs-admin',
      status: 503,
    });
  });

  it('tells a lost connection from a fault of the page', () => {
    expect(photoFailure(new NetworkError())).toEqual({ code: 'network' });
    const error = console.error;
    console.error = () => {};
    try {
      expect(photoFailure(new TypeError('x'))).toEqual({ code: 'internal' });
    } finally {
      console.error = error;
    }
  });
});

describe('every photo error in words', () => {
  const cases: [PhotoFailure, string, string][] = [
    [{ code: 'photo-empty' }, 'photo.error.empty', 'choose'],
    [{ code: 'photo-too-large' }, 'photo.error.tooLarge', 'choose'],
    // nginx's own HTML 413: no code of the API, only the status.
    [{ code: 'unavailable', status: 413 }, 'photo.error.tooLarge', 'choose'],
    [{ code: 'photo-format', kind: 'heif' }, 'photo.error.heif', 'choose'],
    [{ code: 'photo-format', kind: 'avif' }, 'photo.error.avif', 'choose'],
    [{ code: 'photo-format', kind: 'pdf' }, 'photo.error.pdf', 'choose'],
    [{ code: 'photo-format', kind: 'something-new' }, 'photo.error.unknown', 'choose'],
    [{ code: 'photo-unsupported' }, 'photo.error.unsupported', 'choose'],
    [{ code: 'photo-too-many-pixels' }, 'photo.error.tooManyPixels', 'choose'],
    [{ code: 'photo-damaged' }, 'photo.error.damaged', 'choose'],
    [{ code: 'photo-timeout' }, 'photo.error.timeout', 'retry'],
    [{ code: 'photo-out-of-memory' }, 'photo.error.timeout', 'retry'],
    [{ code: 'photo-failed' }, 'photo.error.failed', 'retry'],
    [{ code: 'internal' }, 'photo.error.failed', 'retry'],
    [{ code: 'photo-busy', retryAfter: 5 }, 'photo.error.busy', 'auto'],
    [{ code: 'rate-limited', retryAfter: 20 }, 'photo.error.rate', 'auto'],
    [{ code: 'rate-limited', retryAfter: 600 }, 'photo.error.rate', 'retry'],
    [{ code: 'photo-unattached' }, 'photo.error.unattached', 'wait'],
    [{ code: 'storage-full' }, 'photo.error.storageFull', 'retry'],
    [{ code: 'storage-full', photo }, 'photo.error.notAttached', 'retry'],
    [{ code: 'needs-admin' }, 'photo.error.readOnly', 'wait'],
    [{ code: 'needs-admin', photo }, 'photo.error.readOnlyKept', 'retry'],
    [{ code: 'forbidden' }, 'photo.error.forbidden', 'wait'],
    [{ code: 'not-found' }, 'photo.error.personGone', 'wait'],
    [{ code: 'not-signed-in' }, 'photo.error.signedOut', 'signin'],
    [{ code: 'network' }, 'photo.error.network', 'retry'],
    [{ code: 'unavailable', status: 502 }, 'photo.error.restarting', 'retry'],
    [{ code: 'unavailable', status: 504 }, 'photo.error.restarting', 'retry'],
    [{ code: 'unavailable', status: 500 }, 'photo.error.network', 'retry'],
    [{ code: 'body-incomplete' }, 'photo.error.network', 'retry'],
  ];

  it.each(cases)('%j: its own sentence and the one thing that helps', (failure, key, what) => {
    expect(failureKey(failure)).toBe(key);
    expect(remedy(failure)).toBe(what);
  });

  it('says every sentence in both languages, a wait in seconds where there is one', () => {
    for (const [failure] of cases) {
      for (const lang of LANGS) {
        const text = format(lang, failureKey(failure), { n: waitOf(failure) });
        expect(text, `${lang} ${failure.code}`).not.toMatch(/\{|\}|photo-|[a-z]+-[a-z]+-/);
        expect(text.length).toBeGreaterThan(30);
      }
    }
    expect(
      format('hu', failureKey({ code: 'rate-limited', retryAfter: 600 }), { n: 600 }),
    ).toContain('600 másodpercet');
  });

  it('has the iPhone HEIC say what to do on the iPhone', () => {
    expect(t('hu', 'photo.error.heif')).toContain('iPhone');
    expect(t('hu', 'photo.error.heif')).toContain('Legkompatibilisebb');
  });

  it('sends again by itself only a few times, and only for a short wait', () => {
    const busy = { code: 'photo-busy', retryAfter: 5 };
    expect(remedy(busy, AUTO_TRIES - 1)).toBe('auto');
    expect(remedy(busy, AUTO_TRIES)).toBe('retry');
    expect(waitOf({ code: 'photo-busy' })).toBe(5); // nginx's 429 names no wait
    expect(waitOf({ code: 'photo-busy', retryAfter: 0.2 })).toBe(1);
  });
});

describe('worded progress', () => {
  it('counts whole percent of what the browser reports, never ahead of it', () => {
    expect(percent(0, 1000)).toBe(0);
    expect(percent(405, 1000)).toBe(40);
    expect(percent(999, 1000)).toBe(99);
    expect(percent(1000, 1000)).toBe(100);
    expect(percent(1200, 1000)).toBe(100);
    expect(percent(10, 0)).toBe(0);
  });

  it('says what is happening at each stage', () => {
    const say = (progress: Parameters<typeof progressWords>[0]) => {
      const words = progressWords(progress);
      return format('hu', words.key, words.values);
    };
    expect(say({ stage: 'checking' })).toBe('A kép ellenőrzése…');
    expect(say({ stage: 'sending', sent: 400, total: 1000 })).toBe('Feltöltés… 40%');
    expect(say({ stage: 'processing' })).toBe('A kép feldolgozása…');
    expect(say({ stage: 'attaching' })).toBe('A fénykép hozzáadása…');
    expect(say({ stage: 'converting' })).toBe('A kép átalakítása…');
  });
});
