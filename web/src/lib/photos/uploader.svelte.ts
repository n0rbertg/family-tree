// "Fénykép hozzáadása" (preview with Rotate and Save, worded progress, retry
// keeps the file, one upload at a time). One of these
// lives as long as the signed-in page, so that the chosen file, its turns and
// an upload under way stay when the screen is left and opened again, and so
// that there is never more than one upload at a time: a second press of
// Mentés while one is on its way does nothing.
//
//   empty       nothing chosen
//   checking    the first bytes of the chosen file are being read
//   refused     the page or the server refused the picture itself: another
//               one must be chosen (the failure says why)
//   ready       chosen and checked: preview, Forgatás, Mentés
//   converting  a HEIC (or AVIF, BMP, TIFF) the browser can show is being
//               turned into a JPEG for the server, or a picture larger than
//               the server takes (a 108 MP phone photo, a file over 32 MB)
//               is being made smaller
//   sending     its bytes are leaving the browser (sent / total)
//   processing  every byte has left; the server is at work
//   attaching   the server kept the photo but could not attach it the first
//               time: only the attachment is sent again, not the file
//   waiting     the server was busy: sent again by itself in `wait` seconds
//   failed      it did not work; `failure` says why, the file is kept
//   done        the photo is the person's; `photo` is its id
//
// A success goes through the change layer (lib/change.svelte.ts) with the
// answer's `change`: the page's copy of the tree takes the new main photo
// (so every avatar of the person changes at once: the id is new, so is its
// address) and the "Mentve · Visszavonás" bar offers the undo the server
// keeps for the uploader (docs/API.md: the attachment is one change of the
// tree, undoable like any other).
import type { Change } from '../api';
import { turn, type Rotation } from './rotation';
import { checkFile, readStart, UPLOAD_TYPES, type PictureKind, type UploadKind } from './sniff';
import { UploadAborted, type Sending, type Transport } from './upload';
import { photoFailure, refusalFailure, remedy, waitOf, type PhotoFailure } from './words';

export type Stage =
  | 'empty'
  | 'checking'
  | 'refused'
  | 'ready'
  | 'converting'
  | 'sending'
  | 'processing'
  | 'attaching'
  | 'waiting'
  | 'failed'
  | 'done';

export interface UploaderEnv {
  transport: Transport;
  /** `POST /api/people/{id}/photos`: attaches a photo the server keeps already. */
  attach(person: string, rev: number, photo: string): Promise<Change>;
  /** The revision of the page's copy of the tree. */
  rev(): number;
  /** Fetches the tree again (after 409 stale-revision). */
  refresh(): Promise<void>;
  /** A change that went through: into the page's copy and onto the "Mentve" bar. */
  commit(change: Change, person: string): Promise<void>;
  /** 503 needs-admin: the tree is read-only for every screen. */
  readOnly(): void;
  setTimeout(run: () => void, ms: number): unknown;
  clearTimeout(handle: unknown): void;
}

/** The stages in which something is on its way and nothing else may start. */
const BUSY: readonly Stage[] = ['checking', 'converting', 'sending', 'processing', 'attaching'];

export class Uploader {
  stage = $state<Stage>('empty');
  /** Whose photo it is. */
  person = $state<string | null>(null);
  /** The chosen file (kept for "Próbálja újra" until it is done or dropped). */
  file = $state.raw<Blob | null>(null);
  /** What the first bytes said. */
  kind = $state<PictureKind | null>(null);
  /** Must be turned into a JPEG before it goes (the screen does it, it has the decoded picture). */
  convert = $state(false);
  rotation = $state<Rotation>(0);
  /** Bytes sent of the body, while `sending`. */
  sent = $state(0);
  total = $state(0);
  failure = $state<PhotoFailure | null>(null);
  /** Seconds until it is sent again by itself (`waiting`). */
  wait = $state(0);
  /** The photo the server stored: attached (`done`), or to be attached on the next press. */
  photo = $state<string | null>(null);
  /** The undo handle of the attachment that went through (0: the person had it already). */
  seq = $state(0);

  /** What is sent: the file, or the JPEG the page made of it. */
  #body: Blob | null = null;
  #type: (typeof UPLOAD_TYPES)[UploadKind] = 'image/jpeg';
  #sending: Sending | null = null;
  #timer: unknown = null;
  /** Sent again by itself this many times in a row. */
  #tries = 0;
  /** Counts the choices: an answer for a file that was dropped meanwhile changes nothing. */
  #round = 0;
  /**
   * The picture is larger than the server takes and goes only as the
   * smaller JPEG the page makes of it: what to say when that cannot be made.
   */
  #shrink: PhotoFailure | null = null;
  /** What is sent is the JPEG the page made, not the chosen file. */
  #converted = false;
  /** How the screen makes a JPEG of the picture (given with Mentés). */
  #toJpeg: (() => Promise<Blob | null>) | null = null;
  readonly #env: UploaderEnv;

  constructor(env: UploaderEnv) {
    this.#env = env;
  }

  /** Something is on its way: Mentés, Forgatás and another choice do nothing now. */
  get busy(): boolean {
    return BUSY.includes(this.stage);
  }

  /** Bound to `person` and not yet done with: what the screen of that person shows. */
  heldFor(person: string): boolean {
    return this.person === person && this.stage !== 'empty';
  }

  /**
   * Failed, and holding what "Próbálja újra" needs: a photo the server
   * keeps already, or the chosen file. Another person's screen does not
   * drop it without asking.
   */
  get unfinished(): boolean {
    if (this.stage !== 'failed' || this.failure === null) return false;
    return this.photo !== null || (this.file !== null && remedy(this.failure) === 'retry');
  }

  /** A file was chosen (or dropped) for `person`: it is checked from its first bytes. */
  async choose(person: string, file: Blob): Promise<void> {
    if (this.busy || this.stage === 'waiting') return;
    this.#reset();
    const round = this.#round;
    this.person = person;
    this.file = file;
    this.#body = file;
    this.stage = 'checking';
    let start: Uint8Array;
    try {
      start = await readStart(file);
    } catch {
      // The file went away meanwhile (a removed USB stick, a cloud file
      // that could not be fetched): as good as damaged.
      if (round !== this.#round) return;
      this.#refuse({ code: 'photo-damaged' });
      return;
    }
    if (round !== this.#round) return;
    const checked = checkFile(file.size, start);
    if (!checked.ok) {
      this.#refuse(refusalFailure(checked.refusal));
      return;
    }
    this.kind = checked.kind;
    this.convert = checked.convert;
    this.#shrink = checked.shrink === null ? null : refusalFailure(checked.shrink);
    if (!checked.convert) this.#type = UPLOAD_TYPES[checked.kind as UploadKind];
    this.stage = 'ready';
  }

  /**
   * The screen could not show the picture: a kind the server does not
   * take and this browser cannot read either is refused with its own words
   * (a HEIC outside Safari); one the server takes goes as it is, and the
   * server decides.
   */
  unreadable(): void {
    if (this.stage !== 'ready' && this.stage !== 'converting') return;
    if (this.convert) this.#refuse(this.#cannotConvert());
  }

  /** Why a picture that had to be turned into a JPEG cannot go. */
  #cannotConvert(): PhotoFailure {
    return this.#shrink ?? { code: 'photo-format', kind: this.kind ?? 'unknown' };
  }

  /** "Forgatás": a quarter turn clockwise, shown in the preview and sent with the photo. */
  rotate(): void {
    if (this.stage === 'ready' || this.stage === 'failed') this.rotation = turn(this.rotation);
  }

  /**
   * Mentés (and "Próbálja újra"): sends the photo, or only its attachment
   * when the server keeps it already. `toJpeg` makes the JPEG of a picture
   * the server does not take (the screen draws it from its preview).
   */
  async send(toJpeg?: () => Promise<Blob | null>): Promise<void> {
    if (this.stage !== 'ready' && this.stage !== 'failed' && this.stage !== 'waiting') return;
    if (this.person === null || this.#body === null) return;
    this.#stopTimer();
    if (this.stage !== 'waiting') this.#tries = 0;
    const round = this.#round;
    if (toJpeg) this.#toJpeg = toJpeg;
    if (this.convert && !(await this.#convert(round))) return;
    this.failure = null;
    if (this.photo !== null) {
      await this.#attach(round, this.person, this.photo, true);
    } else {
      await this.#upload(round, this.person);
    }
  }

  /**
   * Mégse: the chosen file is dropped. An upload whose bytes are still
   * leaving is stopped (the server keeps nothing of it); once every byte
   * has left the server may be adding it already, so it is let finish.
   */
  cancel(): void {
    if (this.stage === 'processing' || this.stage === 'attaching') return;
    this.#sending?.abort();
    this.#reset();
  }

  /** Done with: the screen starts empty next time. */
  clear(): void {
    if (this.busy) return;
    this.#reset();
  }

  /** Makes the JPEG that goes in place of the chosen file; false when it cannot be made. */
  async #convert(round: number): Promise<boolean> {
    this.stage = 'converting';
    const toJpeg = this.#toJpeg;
    const jpeg = toJpeg ? await toJpeg().catch(() => null) : null;
    if (round !== this.#round) return false;
    if (jpeg === null) {
      this.#refuse(this.#cannotConvert());
      return false;
    }
    this.#body = jpeg;
    this.#type = 'image/jpeg';
    this.convert = false;
    this.#converted = true;
    return true;
  }

  async #upload(round: number, person: string): Promise<void> {
    const body = this.#body;
    if (body === null) return;
    this.stage = 'sending';
    this.sent = 0;
    this.total = body.size;
    const sending = this.#env.transport.send(
      { body, type: this.#type, person, rotate: this.rotation },
      (progress) => {
        if (round !== this.#round) return;
        if (progress.phase === 'processing') {
          this.stage = 'processing';
        } else if (this.stage === 'sending') {
          this.sent = progress.sent;
          this.total = progress.total;
        }
      },
    );
    this.#sending = sending;
    try {
      const answer = await sending.answer;
      if (round !== this.#round) return;
      this.#sending = null;
      this.photo = answer.photo.id;
      await this.#done(person, answer.change);
    } catch (error) {
      if (round !== this.#round || error instanceof UploadAborted) return;
      this.#sending = null;
      const failure = photoFailure(error);
      if (
        failure.code === 'photo-too-many-pixels' &&
        failure.photo === undefined &&
        !this.#converted &&
        this.#toJpeg !== null
      ) {
        // More pixels than the server can decode (a progressive scan, say):
        // the page makes it smaller, as for a picture it knew to be too big.
        this.#shrink = failure;
        this.convert = true;
        if (await this.#convert(round)) await this.#upload(round, person);
        return;
      }
      this.#failed(failure);
    }
  }

  async #attach(round: number, person: string, photo: string, again: boolean): Promise<void> {
    this.stage = 'attaching';
    try {
      const change = await this.#env.attach(person, this.#env.rev(), photo);
      if (round !== this.#round) return;
      await this.#done(person, change);
    } catch (error) {
      if (round !== this.#round) return;
      const failure = photoFailure(error);
      if (failure.code === 'already-linked') {
        // The person has it already (an earlier press went through).
        await this.#env.refresh();
        if (round === this.#round) await this.#done(person, undefined);
        return;
      }
      if (again && failure.code === 'stale-revision') {
        // Attaching overwrites nothing anybody was looking at: against the
        // fresh revision, once.
        await this.#env.refresh();
        if (round === this.#round) await this.#attach(round, person, photo, false);
        return;
      }
      if (failure.code === 'not-found' && failure.field === 'photo' && this.#body !== null) {
        // The server no longer keeps it (unattached photos go after a
        // day): the file goes again, which the page still has.
        this.photo = null;
        await this.#upload(round, person);
        return;
      }
      this.#failed({ ...failure, photo });
    }
  }

  async #done(person: string, change: Change | undefined): Promise<void> {
    this.seq = change?.seq ?? 0;
    this.failure = null;
    this.stage = 'done';
    // The file is not needed any more.
    this.file = null;
    this.#body = null;
    if (change !== undefined) await this.#env.commit(change, person);
  }

  #refuse(failure: PhotoFailure): void {
    this.failure = failure;
    this.stage = 'refused';
    this.#body = null;
  }

  #failed(failure: PhotoFailure): void {
    if (failure.photo !== undefined) this.photo = failure.photo;
    if (failure.code === 'needs-admin') this.#env.readOnly();
    const what = remedy(failure, this.#tries);
    if (what === 'choose') {
      this.#refuse(failure);
      return;
    }
    this.failure = failure;
    if (what === 'auto') {
      this.#tries += 1;
      this.stage = 'waiting';
      this.wait = waitOf(failure);
      this.#tick();
      return;
    }
    this.stage = 'failed';
  }

  /** One second of the wait; at its end the photo is sent again. */
  #tick(): void {
    this.#timer = this.#env.setTimeout(() => {
      this.#timer = null;
      if (this.stage !== 'waiting') return;
      this.wait -= 1;
      if (this.wait > 0) this.#tick();
      else void this.send();
    }, 1000);
  }

  #stopTimer(): void {
    if (this.#timer !== null) this.#env.clearTimeout(this.#timer);
    this.#timer = null;
  }

  #reset(): void {
    this.#stopTimer();
    this.#round += 1;
    this.#sending = null;
    this.#body = null;
    this.#type = 'image/jpeg';
    this.#tries = 0;
    this.#shrink = null;
    this.#converted = false;
    this.#toJpeg = null;
    this.stage = 'empty';
    this.person = null;
    this.file = null;
    this.kind = null;
    this.convert = false;
    this.rotation = 0;
    this.sent = 0;
    this.total = 0;
    this.failure = null;
    this.wait = 0;
    this.photo = null;
    this.seq = 0;
  }
}
