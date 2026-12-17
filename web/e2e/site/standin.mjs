// The site as production runs it, for the browser tests: the REAL server
// binary behind a stand-in for the host's nginx.
//
//   browser --TLS--> this process (throw-away certificate) --> 127.0.0.1:<port> --> familytree serve
//
// What it does like deploy/nginx/sites-available/familytree (keep the two in
// step):
//
//   - TLS for both host names, one certificate (made at start, e2e/site/cert.mjs).
//   - The canonical name is proxied to the application with `Host` (no port),
//     `X-Real-IP` and `X-Forwarded-For` overwritten with the address of the
//     connection, `X-Forwarded-Proto: https`, the secret `X-FT-Proxy-Secret`,
//     and WITHOUT whatever the client sent as Authorization, Forwarded,
//     X-Forwarded-Host or X-FT-Proxy-Secret.
//   - `Strict-Transport-Security` is added here (the application must not
//     send its own), and a request body over 1 MB is refused with 413,
//     whether its length was announced or not (the bytes are counted as
//     they arrive; like nginx, the body is read whole before the
//     application sees the request). The 413 is nginx's own HTML page, not
//     the API's JSON.
//   - The second name answers 302 to the canonical one with the same path
//     and query plus `lang=en` (nginx's $ft_en_uri map).
//   - While the application is not running: 502.
//
// Like nginx, the photo upload and the tree import take bodies of up to 32 MB
// (the same 413 above that).
//
// Not copied: HTTP/2, gzip, its bilingual 502 page, access logs. nginx's own request rate limit on
// /api/join (30 a minute, burst 20) is not copied either, but a test can ask
// for its answer: with "joinLimit": N the stand-in lets N requests to
// /api/join through and answers every further one with nginx's HTML 429.
//
// The application itself is started and stopped through a second, plain-HTTP
// listener on loopback (the "control" port), which only the tests talk to:
//
//   GET  /healthz   "ok" once both listeners are up
//   POST /reset     {"fixture": null | "small" | "big", "env": {..}, "joinLimit": null | N}
//                   stops the running application, makes a new empty data
//                   folder (with testdata/fixtures/<fixture>.ged as tree.ged
//                   and its photos in media/ when asked) and starts
//                   `familytree serve` on it; answers once /healthz is 200
//   POST /stop      stops the application (the site then answers 502)
//   POST /restart   stops the application and starts it again on the same
//                   data folder, as a container restart does (the site
//                   answers 502 in between); answers once /healthz is 200
//   POST /cli       {"args": ["admin", "invite"]} runs the binary with the
//                   environment of the running application (as `docker
//                   compose exec familytree /familytree ...` does) and
//                   answers {"code", "stdout", "stderr"}
//   GET  /state     {"running", "dataDir", "appPort", "starts", "cert"}
//   GET  /logs      what the running application wrote to stdout and stderr
//
// Environment (e2e/support/settings.ts gives the defaults to Playwright):
//   E2E_BINARY        the familytree binary            (required)
//   E2E_FIXTURES      testdata/fixtures                (needed for "fixture")
//   E2E_HOSTS         canonical name first             csaladfa.example.org,family.example.org
//   E2E_TLS_PORT      default 443 (the tests run as root inside the builder)
//   E2E_CONTROL_PORT  default 4174
//   E2E_OUT           when set, the application's output of every start is
//                     kept in <E2E_OUT>/server-logs/
import { execFile, spawn } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { appendFileSync, mkdirSync } from 'node:fs';
import { chmod, copyFile, mkdir, mkdtemp, readdir, rm } from 'node:fs/promises';
import { createServer as createHttpServer, request as httpRequest } from 'node:http';
import { createServer as createHttpsServer } from 'node:https';
import { createServer as createTcpServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { throwAwayCertificate } from './cert.mjs';

const hosts = (process.env.E2E_HOSTS ?? 'csaladfa.example.org,family.example.org').split(',');
const [canonical, ...others] = hosts;
const tlsPort = Number(process.env.E2E_TLS_PORT ?? 443);
const controlPort = Number(process.env.E2E_CONTROL_PORT ?? 4174);
const binary = process.env.E2E_BINARY ?? '';
const fixtures = process.env.E2E_FIXTURES ?? '';
const out = process.env.E2E_OUT ?? '';

/** nginx's client_max_body_size outside the upload and import locations. */
const MAX_BODY = 1024 * 1024;
/**
 * nginx's client_max_body_size (32m) of the two locations that take a
 * file: the photo upload and the tree import (deploy/nginx/sites-available/familytree).
 */
const MAX_FILE_BODY = 32 * 1024 * 1024;
const FILE_ROUTES = new Set(['/api/media/upload', '/api/admin/import']);
const HSTS = 'max-age=31536000';
/** Headers that belong to one connection and are never passed on. */
const HOP_BY_HOP = new Set([
  'connection',
  'keep-alive',
  'proxy-connection',
  'te',
  'trailer',
  'transfer-encoding',
  'upgrade',
]);
/** Request headers nginx overwrites or empties (snippets/familytree-proxy.conf). */
const NOT_FROM_THE_CLIENT = new Set([
  'host',
  'x-real-ip',
  'x-forwarded-for',
  'x-forwarded-proto',
  'x-forwarded-host',
  'forwarded',
  'authorization',
  'x-ft-proxy-secret',
]);

const certificate = throwAwayCertificate(hosts);
let work = '';
let starts = 0;
/**
 * The running application, or null.
 * @type {null | { child: import('node:child_process').ChildProcess, port: number, secret: string,
 *   dir: string, env: Record<string, string>, log: string[], exited: Promise<void>,
 *   joinLimit: number | null, joins: number, launched: { dir: string, port: number,
 *   secret: string, base: Record<string, string>, joinLimit: number | null } }}
 */
let app = null;
/** One reset, stop or cli at a time. */
let queue = Promise.resolve();

function freePort() {
  return new Promise((resolve, reject) => {
    const probe = createTcpServer();
    probe.once('error', reject);
    probe.listen(0, '127.0.0.1', () => {
      const { port } = probe.address();
      probe.close(() => resolve(port));
    });
  });
}

function appHealthy(running) {
  return new Promise((resolve) => {
    const request = httpRequest(
      {
        host: '127.0.0.1',
        port: running.port,
        path: '/healthz',
        headers: { Host: canonical, 'X-FT-Proxy-Secret': running.secret },
        timeout: 1000,
      },
      (response) => {
        response.resume();
        resolve(response.statusCode === 200);
      },
    );
    request.on('timeout', () => request.destroy());
    request.on('error', () => resolve(false));
    request.end();
  });
}

async function stopApp() {
  const running = app;
  if (!running) return;
  app = null;
  const giveUp = setTimeout(() => running.child.kill('SIGKILL'), 8000);
  running.child.kill('SIGTERM');
  await running.exited;
  clearTimeout(giveUp);
  await rm(running.dir, { recursive: true, force: true });
}

async function preload(dir, fixture) {
  if (!/^[a-z]+$/.test(fixture)) throw new Error(`fixture: "${fixture}" is not a fixture name`);
  if (fixtures === '') throw new Error('E2E_FIXTURES is not set');
  await copyFile(join(fixtures, `${fixture}.ged`), join(dir, 'tree.ged'));
  await chmod(join(dir, 'tree.ged'), 0o600);
  await mkdir(join(dir, 'media'), { mode: 0o700 });
  for (const name of await readdir(join(fixtures, 'media'))) {
    if (!/^[0-9a-f]{64}\.jpg$/.test(name)) continue;
    await copyFile(join(fixtures, 'media', name), join(dir, 'media', name));
    await chmod(join(dir, 'media', name), 0o600);
  }
}

async function startApp({ fixture = null, env = {}, joinLimit = null }) {
  if (joinLimit !== null && (!Number.isInteger(joinLimit) || joinLimit < 0)) {
    throw new Error('reset: "joinLimit" must be null or a whole number');
  }
  await stopApp();
  if (binary === '') throw new Error('E2E_BINARY is not set');
  const dir = await mkdtemp(join(work, 'data-'));
  await chmod(dir, 0o700);
  if (fixture !== null) await preload(dir, fixture);

  const port = await freePort();
  const secret = randomBytes(32).toString('hex');
  const appEnv = {
    PATH: process.env.PATH ?? '',
    TZ: 'Europe/Budapest',
    FT_PROXY_SECRET: secret,
    FT_HOSTS: hosts.join(','),
    FT_PUBLIC_URL: `https://${canonical}`,
    FT_DATA_DIR: dir,
    FT_LISTEN: `127.0.0.1:${port}`,
    // The scratch folder is on whatever disk the builder has: the tests are
    // not about that disk's free space. A test of the floor sets its own.
    FT_MIN_FREE_MB: '0',
    ...env,
  };
  return launch({ dir, port, secret, base: appEnv, joinLimit });
}

/** Stops the application and starts it again on the same data folder, port and secret. */
async function restartApp() {
  const running = app;
  if (!running) throw new Error('restart: the application is not running (POST /reset first)');
  app = null;
  const giveUp = setTimeout(() => running.child.kill('SIGKILL'), 8000);
  running.child.kill('SIGTERM');
  await running.exited;
  clearTimeout(giveUp);
  return launch(running.launched);
}

/**
 * Starts `familytree serve` on a data folder that is ready; answers once it
 * is healthy. `base` is the environment without the control socket.
 */
async function launch(launched) {
  const { dir, port, secret, base, joinLimit } = launched;
  const appEnv = {
    // The socket `familytree admin ...` reaches the server through: one per
    // start, in a folder the server makes for itself (unless a test set one).
    FT_CONTROL_SOCKET: join(work, `run-${starts + 1}`, 'control.sock'),
    ...base,
  };
  starts += 1;
  const log = [];
  const logFile =
    out === '' ? '' : join(out, 'server-logs', `${String(starts).padStart(3, '0')}.log`);
  if (logFile !== '') mkdirSync(join(out, 'server-logs'), { recursive: true });
  const child = spawn(binary, ['serve'], { env: appEnv, stdio: ['ignore', 'pipe', 'pipe'] });
  const keep = (chunk) => {
    log.push(chunk.toString('utf8'));
    if (logFile !== '') appendFileSync(logFile, chunk);
  };
  child.stdout.on('data', keep);
  child.stderr.on('data', keep);
  let exitCode = null;
  const exited = new Promise((resolve) => {
    child.once('error', (error) => {
      log.push(`standin: cannot run ${binary}: ${error.message}\n`);
      exitCode = -1;
      resolve();
    });
    child.once('exit', (code, signal) => {
      exitCode = code ?? signal;
      resolve();
    });
  });
  const running = {
    child,
    port,
    secret,
    dir,
    env: appEnv,
    log,
    exited,
    joinLimit,
    joins: 0,
    launched,
  };

  const deadline = Date.now() + 15000;
  for (;;) {
    if (exitCode !== null) {
      await rm(dir, { recursive: true, force: true });
      throw new Error(
        `familytree serve exited (${exitCode}) before it was healthy:\n${log.join('')}`,
      );
    }
    if (await appHealthy(running)) break;
    if (Date.now() > deadline) {
      child.kill('SIGKILL');
      await exited;
      await rm(dir, { recursive: true, force: true });
      throw new Error(`familytree serve was not healthy within 15 s:\n${log.join('')}`);
    }
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
  app = running;
  return state();
}

function runCli(args) {
  if (!Array.isArray(args) || args.some((arg) => typeof arg !== 'string')) {
    throw new Error('cli: "args" must be a list of strings');
  }
  const running = app;
  if (!running) throw new Error('cli: the application is not running (POST /reset first)');
  return new Promise((resolve) => {
    execFile(binary, args, { env: running.env, timeout: 30000 }, (error, stdout, stderr) => {
      const code = error === null ? 0 : typeof error.code === 'number' ? error.code : -1;
      resolve({ code, stdout, stderr });
    });
  });
}

function state() {
  return {
    running: app !== null,
    dataDir: app?.dir ?? null,
    appPort: app?.port ?? null,
    starts,
    cert: certificate.cert,
  };
}

// --- the stand-in for nginx ------------------------------------------------------

/** nginx's $ft_en_uri: the same path and query, with lang=en unless a lang is there. */
export function englishUri(uri) {
  if (/^[^?]*\?(?:.*&)?lang=/.test(uri)) return uri;
  if (/^[^?]*\?$/.test(uri)) return `${uri}lang=en`;
  if (/^[^?]*\?/.test(uri)) return `${uri}&lang=en`;
  return `${uri}?lang=en`;
}

function plain(response, status, text, headers = {}) {
  response.writeHead(status, {
    'Content-Type': 'text/plain; charset=utf-8',
    'Strict-Transport-Security': HSTS,
    'Cache-Control': 'no-store',
    ...headers,
  });
  response.end(`${text}\n`);
}

/** An error page of nginx's own: HTML, never the API's JSON. */
function nginxError(response, status, reason, headers = {}) {
  const title = `${status} ${reason}`;
  response.writeHead(status, {
    'Content-Type': 'text/html',
    'Strict-Transport-Security': HSTS,
    ...headers,
  });
  response.end(
    `<html>\r\n<head><title>${title}</title></head>\r\n<body>\r\n` +
      `<center><h1>${title}</h1></center>\r\n<hr><center>nginx</center>\r\n</body>\r\n</html>\r\n`,
  );
}

/**
 * Reads the body of a request as nginx does before it passes the request
 * on: whole, and no further than the limit. The bytes are counted as they
 * arrive, so a body whose length was not announced (chunked) is held to the
 * same limit as one that was. Resolves to null when it is too large.
 */
function readBody(request, limit) {
  return new Promise((resolve, reject) => {
    if (Number(request.headers['content-length'] ?? 0) > limit) {
      resolve(null);
      return;
    }
    const chunks = [];
    let size = 0;
    let over = false;
    request.on('data', (chunk) => {
      if (over) return;
      size += chunk.length;
      if (size > limit) {
        over = true;
        resolve(null);
        return;
      }
      chunks.push(chunk);
    });
    request.on('end', () => {
      if (!over) resolve(Buffer.concat(chunks));
    });
    request.on('error', reject);
    request.on('aborted', () => reject(new Error('the client went away')));
  });
}

async function proxy(request, response) {
  const running = app;
  if (!running) {
    plain(response, 502, 'the application is not running', { 'Retry-After': '30' });
    request.resume();
    return;
  }
  const path = (request.url ?? '/').replace(/\?.*$/, '');
  if (running.joinLimit !== null && path === '/api/join') {
    running.joins += 1;
    if (running.joins > running.joinLimit) {
      // limit_req with limit_req_status 429: refused before the body is read.
      nginxError(response, 429, 'Too Many Requests');
      request.resume();
      return;
    }
  }
  let body;
  try {
    body = await readBody(request, FILE_ROUTES.has(path) ? MAX_FILE_BODY : MAX_BODY);
  } catch {
    response.destroy();
    return;
  }
  if (body === null) {
    // nginx answers and closes the connection, but first reads and throws
    // away what the client still sends, for a while (its lingering close),
    // so that the client gets to read the answer. Node destroys the socket
    // as soon as a `Connection: close` answer is finished, which would cut
    // a client off in the middle of its body (EPIPE), so the stand-in
    // finishes the answer only once the body has ended, or after 2 seconds
    // at most.
    request.resume();
    let answered = false;
    const answer = () => {
      if (answered) return;
      answered = true;
      nginxError(response, 413, 'Request Entity Too Large', { Connection: 'close' });
    };
    if (request.complete) {
      answer();
    } else {
      request.on('end', answer);
      setTimeout(answer, 2000).unref();
    }
    return;
  }
  const remote = (request.socket.remoteAddress ?? '').replace(/^::ffff:/, '');
  const headers = {};
  for (let i = 0; i < request.rawHeaders.length; i += 2) {
    const name = request.rawHeaders[i];
    const lower = name.toLowerCase();
    if (HOP_BY_HOP.has(lower) || NOT_FROM_THE_CLIENT.has(lower) || lower === 'content-length') {
      continue;
    }
    const value = request.rawHeaders[i + 1];
    if (headers[name] === undefined) headers[name] = value;
    else headers[name] = [].concat(headers[name], value);
  }
  headers.Host = canonical;
  headers['X-Real-IP'] = remote;
  headers['X-Forwarded-For'] = remote;
  headers['X-Forwarded-Proto'] = 'https';
  headers['X-FT-Proxy-Secret'] = running.secret;
  // The body was read whole, so the application is told its length, as by
  // nginx with request buffering.
  const hadBody =
    request.headers['content-length'] !== undefined ||
    request.headers['transfer-encoding'] !== undefined;
  if (hadBody) headers['Content-Length'] = String(body.length);

  const upstream = httpRequest(
    { host: '127.0.0.1', port: running.port, method: request.method, path: request.url, headers },
    (answer) => {
      const passed = [];
      for (let i = 0; i < answer.rawHeaders.length; i += 2) {
        const lower = answer.rawHeaders[i].toLowerCase();
        if (HOP_BY_HOP.has(lower) || lower === 'strict-transport-security') continue;
        passed.push(answer.rawHeaders[i], answer.rawHeaders[i + 1]);
      }
      passed.push('Strict-Transport-Security', HSTS);
      response.writeHead(answer.statusCode ?? 502, passed);
      answer.pipe(response);
    },
  );
  upstream.on('error', () => {
    if (response.headersSent) response.destroy();
    else plain(response, 502, 'the application did not answer', { 'Retry-After': '30' });
  });
  response.on('close', () => upstream.destroy());
  upstream.end(hadBody ? body : undefined);
}

function site(request, response) {
  const host = (request.headers.host ?? '').toLowerCase().replace(/:\d+$/, '');
  if (host === canonical) {
    proxy(request, response).catch(() => response.destroy());
  } else if (others.includes(host)) {
    response.writeHead(302, {
      Location: `https://${canonical}${englishUri(request.url ?? '/')}`,
      'Strict-Transport-Security': HSTS,
      'X-Robots-Tag': 'noindex, nofollow',
      'Referrer-Policy': 'no-referrer',
      'Cache-Control': 'no-store',
    });
    response.end();
  } else {
    // nginx's default server refuses unknown names during the handshake.
    request.socket.destroy();
  }
}

// --- the control listener ----------------------------------------------------------

function readJson(request) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    request.on('data', (chunk) => chunks.push(chunk));
    request.on('error', reject);
    request.on('end', () => {
      try {
        const text = Buffer.concat(chunks).toString('utf8');
        resolve(text === '' ? {} : JSON.parse(text));
      } catch (error) {
        reject(error);
      }
    });
  });
}

function control(request, response) {
  const send = (status, body) => {
    const text = typeof body === 'string' ? body : JSON.stringify(body);
    response.writeHead(status, {
      'Content-Type': typeof body === 'string' ? 'text/plain; charset=utf-8' : 'application/json',
    });
    response.end(text);
  };
  const route = `${request.method} ${request.url}`;
  if (route === 'GET /healthz') return send(200, 'ok\n');
  if (route === 'GET /state') return send(200, state());
  if (route === 'GET /logs') return send(200, app ? app.log.join('') : '');
  const actions = {
    'POST /reset': (body) => startApp(body),
    'POST /stop': async () => {
      await stopApp();
      return state();
    },
    'POST /restart': () => restartApp(),
    'POST /cli': (body) => runCli(body.args),
  };
  const action = actions[route];
  if (!action) return send(404, { error: `no such control route: ${route}` });
  queue = queue
    .then(async () => send(200, await action(await readJson(request))))
    .catch((error) => send(500, { error: String(error?.message ?? error) }));
  return undefined;
}

// --- start and stop ------------------------------------------------------------------

function listen(server, port, name) {
  return new Promise((resolve, reject) => {
    server.once('error', (error) =>
      reject(new Error(`${name}: cannot listen on ${port}: ${error.message}`)),
    );
    server.listen(port, '127.0.0.1', resolve);
  });
}

async function main() {
  work = await mkdtemp(join(tmpdir(), 'ft-e2e-'));
  const tls = createHttpsServer({ key: certificate.key, cert: certificate.cert }, site);
  const ctl = createHttpServer(control);
  await listen(tls, tlsPort, 'stand-in');
  await listen(ctl, controlPort, 'control');
  console.log(
    `stand-in: https://${canonical}/ (and ${others.join(', ')}) on 127.0.0.1:${tlsPort}; ` +
      `control on http://127.0.0.1:${controlPort}/; binary ${binary || '(none)'}`,
  );
  let stopping = false;
  const stop = () => {
    if (stopping) return;
    stopping = true;
    queue
      .then(() => stopApp())
      .catch(() => {})
      .then(() => rm(work, { recursive: true, force: true }))
      .catch(() => {})
      .then(() => process.exit(0));
  };
  process.on('SIGTERM', stop);
  process.on('SIGINT', stop);
}

if (import.meta.url === `file://${process.argv[1]}`) {
  main().catch((error) => {
    console.error(String(error?.message ?? error));
    process.exit(1);
  });
}
