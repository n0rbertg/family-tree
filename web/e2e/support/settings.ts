// The addresses of the site under test (e2e/site/standin.mjs), in one place
// for playwright.config.ts, the stand-in (through its environment) and the
// tests. They are real host names of an example site, not localhost: the
// session cookie is `__Host-` and Secure, the application answers only for
// its configured host names, and links are built from the canonical address.
// The browser is told to resolve them to the stand-in on loopback
// (--host-resolver-rules); Node-side clients connect to loopback and name the
// host (e2e/support/client.ts). Nothing is looked up on the network.

/** The site's canonical host name (FT_PUBLIC_URL). */
export const CANONICAL_HOST = 'csaladfa.example.org';
/** The second address: forwards to the canonical one, in English. */
export const ENGLISH_HOST = 'family.example.org';
export const HOSTS: readonly string[] = [CANONICAL_HOST, ENGLISH_HOST];

/** The canonical origin, as the browser sees it. */
export const ORIGIN = `https://${CANONICAL_HOST}`;
export const ENGLISH_ORIGIN = `https://${ENGLISH_HOST}`;

/** Where the stand-in listens for TLS, on loopback. 443 needs root, which the builder is. */
export const TLS_PORT = Number(process.env.E2E_TLS_PORT ?? 443);
/** The stand-in's control listener (plain HTTP, loopback). */
export const CONTROL_PORT = Number(process.env.E2E_CONTROL_PORT ?? 4174);
export const CONTROL_URL = `http://127.0.0.1:${CONTROL_PORT}`;

/** The cookie of a signed-in device (docs/API.md). */
export const SESSION_COOKIE = '__Host-ft_session';

/**
 * The Chromium switch that sends both host names to the stand-in. With a
 * port other than 443 the rule also replaces the port, so that the address
 * bar still says https://csaladfa.example.org/ without one.
 */
export function hostResolverRules(): string {
  const target = TLS_PORT === 443 ? '127.0.0.1' : `127.0.0.1:${TLS_PORT}`;
  return `--host-resolver-rules=${HOSTS.map((host) => `MAP ${host} ${target}`).join(',')}`;
}
