// What the address says when the page is opened. An invite link is
// `https://<site>/join#<token>`: the token is in the fragment, which browsers
// never send to a server, and main.ts takes it out of the address bar (and
// with that out of the history) before anything else runs. From then on it
// lives in memory only, until the visitor presses the join button.

export interface Arrival {
  /** The address is the join page. */
  join: boolean;
  /** The invite token of the link; '' when the address carries none. */
  token: string;
  /** The address to show instead (no fragment); null when it can stay as it is. */
  clean: string | null;
}

/** The longest token the page will pass on; real ones have 43 characters. */
export const MAX_TOKEN_LENGTH = 200;

export function readArrival(location: { pathname: string; search: string; hash: string }): Arrival {
  const join = location.pathname === '/join' || location.pathname === '/join/';
  if (!join || location.hash === '') return { join, token: '', clean: null };
  // Tokens are URL-safe base64. Whatever a messaging app glued to the end
  // of the link (a full stop, a bracket) is not part of it.
  const token = /^#([A-Za-z0-9_-]+)/.exec(location.hash)?.[1] ?? '';
  return {
    join,
    token: token.length <= MAX_TOKEN_LENGTH ? token : '',
    clean: location.pathname + location.search,
  };
}

/** `tel:` address for a telephone number as people write it ("+36 30 123-4567"); '' if it has no digits. */
export function telHref(phone: string): string {
  const digits = phone.replace(/[^0-9+]/g, '').replace(/(?!^)\+/g, '');
  return /[0-9]/.test(digits) ? `tel:${digits}` : '';
}
