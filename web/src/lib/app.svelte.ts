// The state of the page: who is signed in, what the invite
// link said, which screen that makes. The screens (src/screens) show it and
// call the actions; nothing else talks to the API.
//
// Screens, in the order a first administrator meets them:
//
//   loading    asking the server who this is
//   offline    the server could not be asked
//   welcome    nobody is signed in and there is no invite: a friendly page
//              that names nobody and says nothing about what is behind it
//   join       an invite link was opened: one big button, and only its press
//              redeems the invite (a link preview or a scanner that merely
//              loads the page uses nothing up)
//   problem    the invite did not work: expired, too many devices, disabled
//              account, unknown link
//   password   an administrator without an admin password sets it, on a
//              device that may (one that has just signed in with the
//              invitation issued for it); on any other device the home
//              screen says that this takes a new invitation
//   start      an administrator with an empty tree: "start with yourself"
//   home       signed in
import {
  ApiError,
  errorCode,
  type Api,
  type Contact,
  type Facts,
  type Me,
  type StepUp,
  type TextSize,
} from './api';
import { pickLang, type Lang } from './i18n';
import { failure, type Failure } from './messages';
import type { Arrival } from './arrival';

export type Screen =
  'loading' | 'offline' | 'welcome' | 'join' | 'problem' | 'password' | 'start' | 'home';

/** Why an invite did not sign its holder in. */
export type InviteProblem =
  | { kind: 'expired' | 'device-limit'; name: string; contact: Contact | null }
  | { kind: 'disabled' | 'unknown' };

/** What the state needs from the browser; the tests give it stand-ins. */
export interface Surroundings {
  api: Api;
  /** What the address said when the page was opened (the token is already out of the address bar). */
  arrival: Arrival;
  /** The query string of the address (`?lang=en`). */
  search: string;
  /** navigator.languages. */
  languages: readonly string[];
  /** The language chosen on this device earlier, if it could be read. */
  chosenLang: string | null;
  /** Keeps the chosen language for the next visit of this device. */
  rememberLang(lang: Lang): void;
  /** Puts another path in the address bar in place of the current one (no new history entry). */
  replaceAddress(path: string): void;
  /**
   * The path of the address the page was opened with (`/person/I5`). A
   * visitor who is not signed in yet keeps it for after the sign-in.
   */
  pathname?: string;
  /**
   * The path the address bar shows now. A session that ends while the page
   * is open keeps it for after the next sign-in, like `pathname` at the start.
   */
  currentPath?: () => string;
  /**
   * Where a visitor wanted to go before signing in, kept for this tab
   * (sessionStorage): `save` notes it, `take` hands it out once.
   */
  returnPath?: { save(path: string): void; take(): string | null };
  /**
   * The unsaved text of forms in this browser (lib/drafts.ts): an account
   * that signs in removes every other account's, signing out on purpose
   * removes the account's own.
   */
  drafts?: { keepOnly(account: string): void; forget(account: string): void };
}

/**
 * Why another account's invite, opened on this signed-in device, did not
 * change it over: the device stays signed in as it was.
 */
export type OtherInviteRefusal = 'device-limit' | 'expired' | 'refused';

/**
 * Addresses worth coming back to after signing in: a person, the tree of a
 * person, a person's form (whose draft is waiting there), a person's photo
 * or "Fénykép hozzáadása", search, About.
 */
function worthReturning(path: string): boolean {
  return /^\/(tree|person)\/[^/]+$|^\/person\/[^/]+\/(edit|relations|photo|add(\/[a-z]+)?|photos\/[0-9a-f]{64})$|^\/(search|about)$/.test(
    path,
  );
}

export class AppState {
  /** The language of the page: the account's once somebody is signed in. */
  lang = $state<Lang>('hu');
  /** Who is signed in on this device; null for nobody. */
  me = $state<Me | null>(null);
  /** An action is waiting for the server. */
  busy = $state(false);
  /** Whether the join page's last press failed, and how (the token is kept: it can be pressed again). */
  joinFailure = $state<Failure | null>(null);
  /** Why the invite did not work, once the server has said so. */
  problem = $state<InviteProblem | null>(null);
  /** false: the site has no account yet. null: not asked. */
  initialised = $state<boolean | null>(null);
  /** A signed-in device opened an invite link: the link's holder may be somebody else. */
  otherInvite = $state(false);
  /** The "sign in with this invitation" press changed nothing: the device stays as it was. */
  sameAccount = $state(false);
  /**
   * The "sign in with this invitation" press was refused: the invite is
   * another account's, and that account cannot take this device now (it is
   * on five devices already, the invite has run out, or it does not work).
   */
  otherRefused = $state<OtherInviteRefusal | null>(null);
  /**
   * Why the server could not be asked who this is (the 'offline' screen):
   * 'unavailable' while the site restarts (502/503 from the proxy), else
   * 'network' or another code.
   */
  bootFailure = $state<string | null>(null);

  #boot = $state<'loading' | 'ready' | 'failed'>('loading');
  /** The text size chosen on this page, until the account has it too. */
  #textSize = $state<TextSize | null>(null);
  /** The invite token of the link that was opened. In memory only. */
  #token = $state('');
  /** The administrator chose to skip "start with yourself" for now. */
  #startLater = $state(false);
  /** The address bar shows /join: once signed in, it changes to the site's own. */
  #joinAddress: boolean;
  readonly #env: Surroundings;

  constructor(env: Surroundings) {
    this.#env = env;
    this.#token = env.arrival.token;
    this.#joinAddress = env.arrival.join;
    this.lang = pickLang({
      chosen: env.chosenLang,
      search: env.search,
      languages: env.languages,
    });
  }

  get screen(): Screen {
    if (this.#boot === 'loading') return 'loading';
    if (this.#boot === 'failed') return 'offline';
    const me = this.me;
    if (me !== null) {
      const admin = me.account.role === 'admin';
      if (admin && !me.stepUp.hasPassword) return this.needsFreshLink ? 'home' : 'password';
      if (admin && me.tree.state === 'empty' && !this.#startLater) return 'start';
      return 'home';
    }
    if (this.problem !== null) return 'problem';
    if (this.#token !== '') return 'join';
    return 'welcome';
  }

  /**
   * An administrator without an admin password, on a device that may not
   * set it: that takes a new invitation (and a password set within a day of
   * opening it). Until then the account has the rights of an editor.
   */
  get needsFreshLink(): boolean {
    const me = this.me;
    return (
      me !== null &&
      me.account.role === 'admin' &&
      !me.stepUp.hasPassword &&
      me.stepUp.canSetPassword !== true
    );
  }

  /** The account may change the tree (an editor or an administrator); a viewer sees no editing controls. */
  get canEdit(): boolean {
    return this.me !== null && this.me.account.role !== 'viewer';
  }

  /** The tree is read-only until an administrator has repaired it ("needs-admin"). */
  get readOnly(): boolean {
    return this.me?.tree.state === 'needs-admin';
  }

  /** A change was refused with 503 needs-admin: every screen shows the tree read-only from now on. */
  noteReadOnly(): void {
    if (this.me !== null && this.me.tree.state !== 'needs-admin') {
      this.me = { ...this.me, tree: { ...this.me.tree, state: 'needs-admin' } };
    }
  }

  /**
   * Opens the admin window with the admin password, for an administrator's
   * action that needs it (deleting a person). null when it is open.
   */
  async openAdminWindow(password: string): Promise<Failure | null> {
    try {
      const stepUp = await this.#env.api.stepUp(password);
      if (this.me !== null) this.me = { ...this.me, stepUp };
      return null;
    } catch (error) {
      return this.#failed(error);
    }
  }

  /** The server said the admin window is closed (403 step-up-required): the password is asked for again. */
  noteAdminWindowClosed(): void {
    if (this.me !== null && this.me.stepUp.active) {
      this.me = { ...this.me, stepUp: { ...this.me.stepUp, active: false } };
    }
  }

  /**
   * The tree was replaced or changed as a whole by an administrator (an
   * import, a restore, a revert, a repair): its revision, and its state
   * when the answer said it (a repaired tree is no longer read-only).
   */
  noteTree(rev: number, state?: 'ready' | 'empty' | 'needs-admin'): void {
    if (this.me === null) return;
    const tree = this.me.tree;
    const next = { state: state ?? tree.state, rev: Math.max(rev, tree.rev) };
    if (next.state !== tree.state || next.rev !== tree.rev) this.me = { ...this.me, tree: next };
  }

  /**
   * Asks the server again how the tree and the account are, while the page
   * stays open (the tab is shown again, every few minutes: lib/tree/
   * store.svelte.ts): another administrator may have repaired the tree or
   * left it read-only ("needs-admin") meanwhile, or changed this account's
   * role. The banner and the editing controls follow, both ways, without a
   * reload. Language and text size stay as this page has them.
   */
  async recheck(): Promise<void> {
    if (this.me === null) return;
    let fresh: Me;
    try {
      fresh = await this.#env.api.me();
    } catch (error) {
      if (error instanceof ApiError && error.status === 401) this.#sessionEnded();
      else errorCode(error);
      return;
    }
    const now = this.me;
    if (now === null || now.account.id !== fresh.account.id) return;
    const rev = Math.max(fresh.tree.rev, now.tree.rev);
    const role = fresh.account.role;
    if (fresh.tree.state === now.tree.state && rev === now.tree.rev && role === now.account.role) {
      return;
    }
    this.me = {
      ...now,
      account: { ...now.account, role },
      tree: { state: fresh.tree.state, rev },
    };
  }

  /** The server said how the admin window is on this device (the admin area, lib/admin). */
  noteStepUp(stepUp: StepUp): void {
    if (this.me !== null) this.me = { ...this.me, stepUp };
  }

  /** The text size of the account; the normal one before sign-in. */
  get textSize(): TextSize {
    return this.#textSize ?? this.me?.account.textSize ?? 'normal';
  }

  /**
   * Asks the server who this device is. A device that is signed in goes
   * straight on, whatever link it opened: an old invite message opened
   * again just opens the site and uses nothing up.
   */
  async boot(): Promise<void> {
    this.#boot = 'loading';
    this.bootFailure = null;
    try {
      this.#signedIn(await this.#env.api.me());
      this.otherInvite = this.#token !== '';
    } catch (error) {
      if (!(error instanceof ApiError) || error.status !== 401) {
        this.bootFailure = errorCode(error);
        this.#boot = 'failed';
        return;
      }
      this.me = null;
      const path = this.#env.pathname ?? '/';
      if (worthReturning(path)) this.#env.returnPath?.save(path);
    }
    if (this.me === null && this.#token === '') {
      try {
        this.initialised = (await this.#env.api.publicInfo()).initialised;
      } catch (error) {
        // The page says the same without it.
        errorCode(error);
      }
    }
    this.#boot = 'ready';
  }

  /**
   * An invite link was opened while the page was already there: on the join
   * page, pasting or tapping a link changes only the fragment and loads
   * nothing. The new link takes the place of whatever the page showed.
   */
  openInvite(token: string): void {
    if (token === '' || this.busy) return;
    this.#token = token;
    this.#joinAddress = true;
    this.problem = null;
    this.joinFailure = null;
    this.sameAccount = false;
    this.otherRefused = null;
    this.otherInvite = this.me !== null;
  }

  /** The press of the join button. */
  async join(): Promise<void> {
    if (this.busy || this.#token === '') return;
    this.busy = true;
    this.joinFailure = null;
    try {
      const answer = await this.#env.api.join(this.#token);
      // Whatever the answer, the token has done its work.
      this.#token = '';
      switch (answer.outcome) {
        case 'ok':
          this.#signedIn(answer.me);
          break;
        case 'expired':
        case 'device-limit':
          this.problem = {
            kind: answer.outcome,
            name: answer.name,
            contact: answer.contact ?? null,
          };
          break;
        default:
          this.problem = { kind: answer.outcome === 'disabled' ? 'disabled' : 'unknown' };
      }
    } catch (error) {
      this.joinFailure = failure(errorCode(error), error);
    } finally {
      this.busy = false;
    }
  }

  /**
   * On a signed-in device that opened an invite link: redeem it after all.
   * The server keeps the device as it is unless the invite is a working one
   * of another account (the device changes over to that account), or the
   * new invitation of this device's own administrator without a password
   * (the device signs in afresh with it and may then set the password).
   * Either way the device has a new session, which is how the page tells.
   */
  async useOtherInvite(): Promise<Failure | null> {
    if (this.busy || this.#token === '' || this.me === null) return null;
    this.busy = true;
    const before = this.me;
    try {
      const answer = await this.#env.api.join(this.#token);
      this.#token = '';
      this.otherInvite = false;
      this.otherRefused = null;
      if (answer.outcome === 'ok') {
        this.#signedIn(answer.me);
        this.sameAccount =
          answer.me.account.id === before.account.id && answer.me.device.id === before.device.id;
      } else {
        // Another account's invite that cannot take this device now. The
        // device stays signed in as it was, and the page says why the
        // invite did nothing (not "this is your own invitation").
        this.sameAccount = false;
        this.otherRefused =
          answer.outcome === 'device-limit' || answer.outcome === 'expired'
            ? answer.outcome
            : 'refused';
      }
      return null;
    } catch (error) {
      return this.#failed(error);
    } finally {
      this.busy = false;
    }
  }

  /** The Magyar | English switch: for this device, and for the account when signed in. */
  async chooseLang(lang: Lang): Promise<void> {
    this.lang = lang;
    this.#env.rememberLang(lang);
    if (this.me === null || this.me.account.lang === lang) return;
    try {
      this.#signedIn(await this.#env.api.setPreferences({ lang }));
    } catch (error) {
      // The page is in the chosen language either way; the account keeps
      // its old one until the next try.
      this.#failed(error);
    }
  }

  /** The A | A+ switch: at once on the page, and for the account. */
  async chooseTextSize(size: TextSize): Promise<void> {
    if (this.me === null) return;
    const before = this.textSize;
    this.#textSize = size;
    // Pressed again on the size already shown: nothing to tell the server.
    if (before === size && this.me.account.textSize === size) return;
    try {
      this.#signedIn(await this.#env.api.setPreferences({ textSize: size }));
    } catch (error) {
      // The page keeps the size chosen; the account its old one until the next try.
      this.#failed(error);
    }
  }

  /** The session ended while the page was open (an answer said 401). */
  endSession(): void {
    this.#sessionEnded();
  }

  /** A first administrator sets the admin password. */
  async setPassword(password: string): Promise<Failure | null> {
    return this.#action(async () => {
      try {
        const stepUp = await this.#env.api.setFirstPassword(password);
        if (this.me !== null) this.me = { ...this.me, stepUp };
      } catch (error) {
        if (error instanceof ApiError && error.code === 'fresh-link-required' && this.me !== null) {
          // The day after the invitation was opened ran out while the form
          // was open: the home screen says what to do.
          this.me = { ...this.me, stepUp: { active: false, hasPassword: false } };
        }
        throw error;
      }
    });
  }

  /**
   * "Start with yourself": the first person of the tree, linked to this
   * account. Needs the admin window; `password` opens it when it is closed.
   */
  async startTree(facts: Facts, password: string | null): Promise<Failure | null> {
    return this.#action(async () => {
      if (password !== null) {
        const stepUp = await this.#env.api.stepUp(password);
        if (this.me !== null) this.me = { ...this.me, stepUp };
      }
      try {
        await this.#env.api.startTree(facts);
      } catch (error) {
        if (!(error instanceof ApiError)) throw error;
        if (error.code === 'step-up-required' && this.me !== null) {
          // The window closed while the form was open: ask for the password.
          this.me = { ...this.me, stepUp: { ...this.me.stepUp, active: false } };
        }
        if (error.code !== 'tree-not-empty') throw error;
        // Somebody else was faster: there is a tree now, which is all that
        // was wanted.
      }
      this.#signedIn(await this.#env.api.me());
    });
  }

  /** Leaves "start with yourself" for later (until the page is opened again). */
  skipStart(): void {
    this.#startLater = true;
  }

  /** Back to "start with yourself" from the home screen. */
  openStart(): void {
    this.#startLater = false;
  }

  async signOut(): Promise<Failure | null> {
    return this.#action(async () => {
      const account = this.me?.account.id;
      await this.#env.api.signOut();
      // Signing out on purpose: nothing half-typed is left for whoever
      // uses this browser next.
      if (account !== undefined) this.#env.drafts?.forget(account);
      this.#signedOut();
    });
  }

  #signedIn(me: Me): void {
    // Another account on a shared computer never meets this one's drafts.
    if (this.me?.account.id !== me.account.id) this.#env.drafts?.keepOnly(me.account.id);
    this.me = me;
    this.problem = null;
    this.joinFailure = null;
    this.initialised = true;
    this.lang = me.account.lang;
    this.#env.rememberLang(me.account.lang);
    if (this.#textSize === me.account.textSize) this.#textSize = null;
    // The join page's address has done its work too: the page goes where
    // the visitor wanted to go before signing in, or to Kezdőlap.
    if (this.#joinAddress) {
      const back = this.#env.returnPath?.take() ?? null;
      this.#env.replaceAddress(back !== null && worthReturning(back) ? back : '/');
    }
    this.#joinAddress = false;
  }

  #signedOut(): void {
    this.me = null;
    this.#token = '';
    this.otherInvite = false;
    this.sameAccount = false;
    this.otherRefused = null;
    this.#startLater = false;
    this.#textSize = null;
  }

  async #action(run: () => Promise<void>): Promise<Failure | null> {
    if (this.busy) return null;
    this.busy = true;
    try {
      await run();
      return null;
    } catch (error) {
      return this.#failed(error);
    } finally {
      this.busy = false;
    }
  }

  /**
   * The session ended by itself (signed out on another device, ended by an
   * administrator): the address shown is kept for after the next sign-in,
   * so that a new invite leads back to the person who was being looked at.
   */
  #sessionEnded(): void {
    if (this.me !== null) {
      const path = this.#env.currentPath?.() ?? '';
      if (worthReturning(path)) this.#env.returnPath?.save(path);
    }
    this.#signedOut();
  }

  /** What went wrong, for the screen; a session that has ended ends here. */
  #failed(error: unknown): Failure | null {
    if (error instanceof ApiError && error.status === 401) {
      this.#sessionEnded();
      return null;
    }
    return failure(errorCode(error), error);
  }
}
