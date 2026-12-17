// What the page makes of an answer: the API's own JSON, and the answers that
// do not come from the application at all (docs/API.md, "Answers that do not
// come from the application"): nginx's HTML pages and the server's bare
// refusals in plain text.
import { describe, expect, it } from 'vitest';
import { ApiError, NetworkError, createApi, readAnswer } from './api';
import { failure, failureText } from './messages';

const nginxPage = (title: string) =>
  `<html>\r\n<head><title>${title}</title></head>\r\n<body>\r\n<center><h1>${title}</h1></center>\r\n` +
  `<hr><center>nginx</center>\r\n</body>\r\n</html>\r\n`;

const html = (status: number, title: string) =>
  new Response(nginxPage(title), { status, headers: { 'Content-Type': 'text/html' } });

async function refusal(response: Response): Promise<ApiError> {
  try {
    await readAnswer(response);
  } catch (error) {
    if (error instanceof ApiError) return error;
    throw error;
  }
  throw new Error('the answer was taken for a success');
}

describe('an answer of the API', () => {
  it('is its JSON body', async () => {
    const response = Response.json({ initialised: true, lang: 'hu', langs: ['hu', 'en'] });
    expect(await readAnswer(response)).toEqual({
      initialised: true,
      lang: 'hu',
      langs: ['hu', 'en'],
    });
  });

  it('is an error with its code and the fields beside it', async () => {
    const error = await refusal(
      Response.json({ error: { code: 'wrong-password', retryAfter: 4 } }, { status: 403 }),
    );
    expect(error.status).toBe(403);
    expect(error.code).toBe('wrong-password');
    expect(error.number('retryAfter')).toBe(4);
  });

  it('knows the refusal of a device that may not set the first admin password', async () => {
    const error = await refusal(
      Response.json({ error: { code: 'fresh-link-required' } }, { status: 403 }),
    );
    expect(failureText('hu', failure(error.code, error))).toContain('új meghívó');
    expect(failureText('en', failure(error.code, error))).toContain('new invitation');
  });
});

describe('an answer that does not come from the application', () => {
  it.each([
    [413, '413 Request Entity Too Large'],
    [502, '502 Bad Gateway'],
    [503, '503 Service Temporarily Unavailable'],
    [504, '504 Gateway Time-out'],
  ])('nginx\'s HTML %i is "the site cannot be reached"', async (status, title) => {
    const error = await refusal(html(status, title));
    expect(error.status).toBe(status);
    expect(error.code).toBe('unavailable');
    expect(failureText('en', failure(error.code, error))).toBe(
      'The site could not be reached. Check your internet connection and try again.',
    );
  });

  it('nginx\'s HTML 429 on the join route is "too many attempts"', async () => {
    const error = await refusal(html(429, '429 Too Many Requests'));
    expect(error.status).toBe(429);
    expect(error.code).toBe('rate-limited');
    expect(failureText('en', failure(error.code, error))).toBe(
      'There were too many attempts. Wait a little and try again.',
    );
  });

  it.each([
    [403, 'forbidden\n'],
    [421, 'misdirected request\n'],
  ])('the bare %i in plain text is told by its status alone', async (status, text) => {
    const error = await refusal(
      new Response(text, { status, headers: { 'Content-Type': 'text/plain; charset=utf-8' } }),
    );
    expect(error.status).toBe(status);
    expect(error.code).toBe('unavailable');
    expect(error.fields).toEqual({});
  });

  it('is never taken for a success, whatever its status', async () => {
    const page = new Response('<!doctype html><div id="app"></div>', {
      status: 200,
      headers: { 'Content-Type': 'text/html; charset=utf-8' },
    });
    expect((await refusal(page)).code).toBe('unavailable');
    // JSON that is not the API's error shape says nothing either.
    const odd = Response.json({ message: 'no' }, { status: 500 });
    expect((await refusal(odd)).code).toBe('unavailable');
  });

  it('that claims to be JSON and is cut off counts as no answer', async () => {
    const cut = new Response('{"error":{"co', {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    });
    await expect(readAnswer(cut)).rejects.toBeInstanceOf(NetworkError);
  });

  it('reaches the page as an ApiError through every call', async () => {
    const api = createApi(async () => html(429, '429 Too Many Requests'));
    await expect(api.join('x')).rejects.toMatchObject({ status: 429, code: 'rate-limited' });
  });
});
