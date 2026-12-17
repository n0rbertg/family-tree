// A Node-side client of the site under test: what a browser would send,
// without a browser. It connects to the stand-in on loopback, names the
// canonical host (TLS server name and Host header) and trusts exactly the
// stand-in's throw-away certificate. It keeps the session cookie like a
// browser profile does, so one client is one "device".
//
// Used to prepare a test quickly (accounts, invites, sign-ins of other
// devices) and to look at the server's answers directly.
import { request as httpsRequest } from 'node:https';
import { CANONICAL_HOST, SESSION_COOKIE, TLS_PORT } from './settings';

export interface ApiAnswer<T = unknown> {
  status: number;
  headers: Record<string, string | string[] | undefined>;
  /** The parsed JSON body, or the text when the answer is not JSON. */
  body: T;
}

/** A refusal of the API: `{"error":{"code":…}}`. */
export interface ApiErrorBody {
  error: { code: string; [field: string]: unknown };
}

export interface ClientOptions {
  /** The stand-in's certificate (PEM), from its control listener. */
  cert: string;
  /** What the device calls itself; the server makes the device label from it. */
  userAgent?: string;
  /** Host name to ask for; the canonical one unless a test wants the other. */
  host?: string;
}

const DEFAULT_USER_AGENT =
  'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/159.0.0.0 Safari/537.36';

export class SiteClient {
  /** The value of the session cookie, or '' when this device is not signed in. */
  session = '';
  /** When the session cookie runs out, as the server said (seconds since 1970); 0 if unknown. */
  sessionExpires = 0;

  constructor(private readonly options: ClientOptions) {}

  get<T = unknown>(path: string, headers: Record<string, string> = {}): Promise<ApiAnswer<T>> {
    return this.send<T>('GET', path, undefined, headers);
  }

  /** A POST as the application's page sends it: JSON, with the API's own header. */
  post<T = unknown>(
    path: string,
    body: unknown = {},
    headers: Record<string, string> = {},
  ): Promise<ApiAnswer<T>> {
    return this.send<T>('POST', path, JSON.stringify(body), {
      'Content-Type': 'application/json',
      'X-FT-Request': '1',
      ...headers,
    });
  }

  /** Like get/post, but anything other than a 200 fails the test with the answer in the message. */
  async ok<T>(method: 'GET' | 'POST', path: string, body: unknown = {}): Promise<T> {
    const answer = method === 'GET' ? await this.get<T>(path) : await this.post<T>(path, body);
    if (answer.status !== 200) {
      throw new Error(`${method} ${path}: ${answer.status} ${JSON.stringify(answer.body)}`);
    }
    return answer.body;
  }

  send<T>(
    method: string,
    path: string,
    body: string | undefined,
    headers: Record<string, string>,
  ): Promise<ApiAnswer<T>> {
    const host = this.options.host ?? CANONICAL_HOST;
    const all: Record<string, string> = {
      Host: host,
      'User-Agent': this.options.userAgent ?? DEFAULT_USER_AGENT,
      'Accept-Language': 'hu-HU,hu;q=0.9',
      ...headers,
    };
    if (this.session !== '') all.Cookie = `${SESSION_COOKIE}=${this.session}`;
    // A test that sets Transfer-Encoding sends the body without announcing its length.
    if (body !== undefined && all['Transfer-Encoding'] === undefined) {
      all['Content-Length'] = String(Buffer.byteLength(body));
    }
    return new Promise((resolve, reject) => {
      const request = httpsRequest(
        {
          host: '127.0.0.1',
          port: TLS_PORT,
          servername: host,
          ca: this.options.cert,
          method,
          path,
          headers: all,
          agent: false,
        },
        (response) => {
          const chunks: Buffer[] = [];
          response.on('data', (chunk: Buffer) => chunks.push(chunk));
          response.on('error', reject);
          response.on('end', () => {
            this.keepCookie(response.headers['set-cookie'] ?? []);
            const text = Buffer.concat(chunks).toString('utf8');
            let parsed: unknown = text;
            if (String(response.headers['content-type'] ?? '').startsWith('application/json')) {
              parsed = JSON.parse(text);
            }
            resolve({
              status: response.statusCode ?? 0,
              headers: response.headers,
              body: parsed as T,
            });
          });
        },
      );
      request.on('error', reject);
      request.end(body);
    });
  }

  private keepCookie(lines: string[]): void {
    for (const line of lines) {
      const [pair = '', ...attributes] = line.split(';').map((part) => part.trim());
      const at = pair.indexOf('=');
      if (at < 0 || pair.slice(0, at) !== SESSION_COOKIE) continue;
      this.session = pair.slice(at + 1);
      this.sessionExpires = 0;
      for (const attribute of attributes) {
        const [name = '', value = ''] = attribute.split('=');
        if (name.toLowerCase() === 'max-age') {
          const seconds = Number(value);
          if (seconds <= 0) this.session = '';
          else this.sessionExpires = Math.floor(Date.now() / 1000) + seconds;
        } else if (name.toLowerCase() === 'expires' && this.sessionExpires === 0) {
          const when = Date.parse(value);
          if (!Number.isNaN(when)) {
            if (when <= Date.now()) this.session = '';
            else this.sessionExpires = Math.floor(when / 1000);
          }
        }
      }
      if (this.session === '') this.sessionExpires = 0;
    }
  }
}
