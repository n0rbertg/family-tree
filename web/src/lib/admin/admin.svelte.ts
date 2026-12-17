// The admin area's own state: the admin window (the admin password entered on
// this device, open for 30 minutes: docs/API.md, "The admin password"), the
// password prompt that any admin action may need, and the one invite link
// that is being shown.
//
// The prompt: an action is run through `run`. When the server answers
// `403 step-up-required`, the window is noted as closed, the prompt appears
// (`asking`), and the action waits. Entering the right password opens the
// window and the action is sent again, once more; "Mégse" gives it up
// (`Cancelled`). The page that started it stays where it was, with
// everything typed, so nothing is lost either way.
//
// The invite link: shown once (the server never gives it again), kept here in
// memory only, and forgotten when the sheet is closed or the page left. It
// never goes into the address, the history, the browser's storage or a log.
import { ApiError, errorCode, type Role, type StepUp } from '../api';
import { failure, type Failure } from '../messages';
import type { Lang } from '../i18n';
import type { AdminApi, IssuedInvite } from './api';

/** "Mégse" in the password prompt: the action that asked for it is given up. */
export class Cancelled extends Error {
  constructor() {
    super('cancelled');
    this.name = 'Cancelled';
  }
}

/** What the admin area needs of the page's state (lib/app.svelte.ts). */
export interface AdminHost {
  readonly me: { account: { id: string }; stepUp: StepUp } | null;
  /** The server said how the admin window is. */
  noteStepUp(stepUp: StepUp): void;
  /** The server said 401: the session has ended. */
  endSession(): void;
}

/** An invite link on the screen: for whom, and the link itself (memory only). */
export interface ShownInvite {
  account: string;
  name: string;
  lang: Lang;
  /** The account's role, which decides how long the link works. */
  role: Role;
  link: string;
  expires: string;
}

export interface AdminEnv {
  api: AdminApi;
  host: AdminHost;
  /** Milliseconds, as Date.now(); the tests pass their own clock. */
  now?: () => number;
}

export class AdminState {
  /** The password prompt is shown: an action waits for the admin window. */
  asking = $state(false);
  /** A password is being checked. */
  checking = $state(false);
  /** The clock of the countdown, moved on by `tick`. */
  clock = $state(0);
  /**
   * After a wrong password (or an attempt during the wait), the moment by
   * this page's clock from which the server looks at a password again; 0
   * when there is no wait. Until then "Tovább" sends nothing.
   */
  retryAt = $state(0);
  /** The invite link on the screen, if any. */
  invite = $state.raw<ShownInvite | null>(null);
  /** What the next page says first ("Mentve."), after a form has led to it. */
  said: string[] = [];

  /** When the window closes by this page's clock; null when not known to be open. */
  #deadline = $state<number | null>(null);
  #waiters: { resolve: () => void; reject: (error: Error) => void }[] = [];
  /** What the last refused password was told (said again during the wait). */
  #refused: Failure | null = null;
  readonly #env: AdminEnv;

  constructor(env: AdminEnv) {
    this.#env = env;
    this.clock = this.#now();
    const stepUp = env.host.me?.stepUp;
    if (stepUp) this.#deadlineFrom(stepUp);
  }

  #now(): number {
    return (this.#env.now ?? Date.now)();
  }

  #deadlineFrom(stepUp: StepUp): void {
    this.#deadline =
      stepUp.active && typeof stepUp.remaining === 'number'
        ? this.#now() + stepUp.remaining * 1000
        : null;
  }

  /** Notes what the server said about the window. */
  seen(stepUp: StepUp): void {
    this.#deadlineFrom(stepUp);
    this.clock = this.#now();
    this.#env.host.noteStepUp(stepUp);
  }

  get stepUp(): StepUp {
    return this.#env.host.me?.stepUp ?? { active: false, hasPassword: false };
  }

  /** The admin window is open on this device (as far as this page knows). */
  get open(): boolean {
    if (!this.stepUp.active) return false;
    return this.#deadline === null || this.clock < this.#deadline;
  }

  /** Seconds the window has left; 0 when it is closed. */
  get remaining(): number {
    if (!this.open) return 0;
    if (this.#deadline === null) return this.stepUp.remaining ?? 0;
    return Math.max(0, Math.ceil((this.#deadline - this.clock) / 1000));
  }

  /** Moves the countdown on; a window that has run out is noted as closed. */
  tick(): void {
    this.clock = this.#now();
    if (this.stepUp.active && this.#deadline !== null && this.clock >= this.#deadline) {
      this.#deadline = null;
      this.#env.host.noteStepUp({ ...this.stepUp, active: false });
    }
  }

  /** Asks the server how the window is (when the admin area is opened). */
  async refresh(): Promise<void> {
    try {
      this.seen(await this.#env.api.stepUp());
    } catch (error) {
      this.#signedOutBy(error);
      // The bar says what the page knew before; the next action asks anyway.
    }
  }

  /**
   * Runs an admin action. A closed window brings up the password prompt;
   * after the right password the action is sent again. Throws `Cancelled`
   * when the prompt is given up, and the action's own error otherwise.
   */
  async run<T>(action: () => Promise<T>): Promise<T> {
    for (;;) {
      try {
        return await action();
      } catch (error) {
        if (error instanceof ApiError && error.code === 'step-up-required') {
          this.#closed();
          await this.#ask();
          continue;
        }
        this.#signedOutBy(error);
        throw error;
      }
    }
  }

  /**
   * Opens the prompt without an action (the "Jelszó megadása" button of the
   * window bar). Resolves when the window is open; Cancelled otherwise.
   */
  ask(): Promise<void> {
    return this.#ask();
  }

  #ask(): Promise<void> {
    this.asking = true;
    return new Promise<void>((resolve, reject) => {
      this.#waiters.push({ resolve, reject });
    });
  }

  #closed(): void {
    this.#deadline = null;
    if (this.stepUp.active) this.#env.host.noteStepUp({ ...this.stepUp, active: false });
  }

  #signedOutBy(error: unknown): void {
    if (error instanceof ApiError && error.status === 401) this.#env.host.endSession();
  }

  /** Whole seconds until a password is looked at again; 0 when it may be sent now. */
  waitLeft(now: number = this.#now()): number {
    return Math.max(0, Math.ceil((this.retryAt - now) / 1000));
  }

  /**
   * The prompt's "Tovább": null when the window is open now, else why not.
   * During the wait after a wrong password nothing is sent: the server
   * would not look at it, and the page itself keeps the wait.
   */
  async enter(password: string): Promise<Failure | null> {
    if (this.checking) return null;
    if (this.#refused !== null && this.waitLeft() > 0) return this.#refused;
    this.checking = true;
    try {
      this.seen(await this.#env.api.enter(password));
      this.retryAt = 0;
      this.#refused = null;
      this.asking = false;
      const waiting = this.#waiters;
      this.#waiters = [];
      for (const waiter of waiting) waiter.resolve();
      return null;
    } catch (error) {
      this.#signedOutBy(error);
      const refused = failure(errorCode(error), error);
      const wait = refused.values.retryAfter;
      if (
        (refused.code === 'wrong-password' || refused.code === 'too-many-attempts') &&
        typeof wait === 'number' &&
        wait > 0
      ) {
        this.retryAt = this.#now() + wait * 1000;
        this.#refused = refused;
      }
      return refused;
    } finally {
      this.checking = false;
    }
  }

  /** The prompt's "Mégse": whatever waited for it is given up. */
  cancel(): void {
    this.asking = false;
    const waiting = this.#waiters;
    this.#waiters = [];
    for (const waiter of waiting) waiter.reject(new Cancelled());
  }

  /** "Zárolás": the admin window closes on this device now. */
  async lock(): Promise<Failure | null> {
    try {
      this.seen(await this.#env.api.lock());
      return null;
    } catch (error) {
      this.#signedOutBy(error);
      return failure(errorCode(error), error);
    }
  }

  /** Leaves words for the page a form leads back to. */
  say(lines: string[]): void {
    this.said = lines;
  }

  /** The words left for this page, once. */
  take(): string[] {
    const lines = this.said;
    this.said = [];
    return lines;
  }

  /** Shows an invite link that has just been issued. */
  showInvite(
    account: { id: string; name: string; lang: Lang; role: Role },
    invite: IssuedInvite | undefined,
  ): void {
    if (invite === undefined) return;
    this.invite = {
      account: account.id,
      name: account.name,
      lang: account.lang,
      role: account.role,
      link: invite.link,
      expires: invite.expires,
    };
  }

  /** The sheet is closed or the page left: the link is forgotten. */
  forgetInvite(): void {
    this.invite = null;
  }

  /** Leaving the admin area: nothing waits, and no link stays in memory. */
  dispose(): void {
    this.cancel();
    this.forgetInvite();
  }
}
