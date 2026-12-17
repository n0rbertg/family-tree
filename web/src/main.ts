import { mount } from 'svelte';
import App from './App.svelte';
import './app.css';
import { api } from './lib/api';
import { AppState } from './lib/app.svelte';
import { Changes } from './lib/change.svelte';
import { browserDrafts, keptChanges } from './lib/drafts';
import { readArrival } from './lib/arrival';
import type { Lang } from './lib/i18n';
import { Router, browserNavigation, parseRoute } from './lib/router.svelte';
import { TreeStore, browserTreeEnv } from './lib/tree/store.svelte';
import { browserCanRun } from './lib/support';

// Before anything else: an invite link carries its token in the fragment
// (https://<site>/join#<token>). It is taken out of the address bar at once,
// in place, so that it is in no history entry, no bookmark and no
// screenshot. From here on the token is in memory only.
const arrival = readArrival(window.location);
if (arrival.clean !== null) window.history.replaceState(null, '', arrival.clean);

/** Where the language chosen with the Magyar | English switch is kept on this device. */
const LANG_KEY = 'ft.lang';

function chosenLang(): string | null {
  try {
    return window.localStorage.getItem(LANG_KEY);
  } catch {
    return null; // storage switched off: the choice lasts until the page is closed
  }
}

function rememberLang(lang: Lang): void {
  try {
    window.localStorage.setItem(LANG_KEY, lang);
  } catch {
    // see chosenLang
  }
}

const target = document.getElementById('app');
if (!target) {
  throw new Error('index.html has no #app element');
}
const startFailed = document.getElementById('start-failed');

/** Where a visitor wanted to go before signing in: this tab only, handed out once. */
const RETURN_KEY = 'ft.return';
const returnPath = {
  save(path: string): void {
    try {
      window.sessionStorage.setItem(RETURN_KEY, path);
    } catch {
      // storage switched off: the visitor lands on Kezdőlap
    }
  },
  take(): string | null {
    try {
      const path = window.sessionStorage.getItem(RETURN_KEY);
      window.sessionStorage.removeItem(RETURN_KEY);
      return path;
    } catch {
      return null;
    }
  },
};

const router = new Router(browserNavigation());
const drafts = browserDrafts();

const app = new AppState({
  api,
  arrival,
  search: window.location.search,
  languages: navigator.languages,
  chosenLang: chosenLang(),
  rememberLang,
  replaceAddress: (path) => router.replace(parseRoute(path)),
  pathname: window.location.pathname,
  currentPath: () => window.location.pathname,
  returnPath,
  drafts,
});

const store = new TreeStore(
  browserTreeEnv(
    api,
    () => app.endSession(),
    () => void app.recheck(),
  ),
);

// Every change of the tree goes through here (lib/change.svelte.ts).
const changes = new Changes({
  store,
  onSignedOut: () => app.endSession(),
  onReadOnly: () => app.noteReadOnly(),
  undo: (seq) => api.undo(seq),
  // A change sent from a form is kept beside its draft, for the account
  // signed in, until it has had an answer (lib/drafts.ts).
  kept: () => {
    const account = app.me?.account.id;
    return account === undefined ? null : keptChanges(drafts, account);
  },
});

// A link opened while the join page is already showing changes only the
// fragment: no page is loaded, so the token is taken out here, the same way.
window.addEventListener('hashchange', () => {
  const next = readArrival(window.location);
  if (next.clean !== null) window.history.replaceState(null, '', next.clean);
  app.openInvite(next.token);
});

/**
 * The page could not start, or broke before it showed anything: index.html's
 * own words ("could not start … reload … this browser may be too old") are
 * put back and shown at once, instead of an empty page.
 */
function showStartFailed(): void {
  if (!startFailed || !target) return;
  startFailed.dataset.now = '';
  if (!target.contains(startFailed)) target.replaceChildren(startFailed);
}

// Anything that goes wrong before a screen is drawn, or that leaves the page
// empty afterwards. Errors inside a drawn screen are caught nearer to them
// (the boundary in App.svelte).
const blank = (): boolean => target.childElementCount === 0 || target.contains(startFailed);
window.addEventListener('error', () => {
  if (blank()) showStartFailed();
});
window.addEventListener('unhandledrejection', () => {
  if (blank()) showStartFailed();
});

if (!browserCanRun()) {
  showStartFailed();
} else {
  try {
    startFailed?.remove();
    mount(App, { target, props: { app, router, store, api, changes, drafts } });
  } catch (error) {
    showStartFailed();
    throw error;
  }
}
