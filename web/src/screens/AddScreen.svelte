<script lang="ts">
  // "Rokon hozzáadása": one short screen at its own address.
  //
  //   /person/<id>/add            "Kit szeretne hozzáadni?": Apa, Anya,
  //                               Házastárs, Gyermek, Testvér, as big
  //                               buttons; what cannot be added for this
  //                               person is said in a sentence instead.
  //   /person/<id>/add/<relation> the form: a sentence that says what will
  //                               happen ("Kovács Zoltán édesapját adja
  //                               hozzá"), surname and given name in the order
  //                               of the language with the name as it will be
  //                               shown, sex, birth, living or deceased; for a
  //                               child "Ki a másik szülő?", for a spouse of a
  //                               single parent "Ő … szülője is?".
  //
  // "Életben van?" starts at "Elhunyt" when the years already in the tree
  // say that the new relative cannot be alive (lib/add/lifetime), with a
  // sentence that says so. Until the family answers it themselves, the
  // answer follows what is filled in (a birth year typed, the other parent
  // chosen); once they have answered, it is theirs and is never changed.
  //
  // While the name is typed, up to three people of the tree who could be the
  // same person are offered ("Már szerepel a családfán – ő az?"); choosing
  // one links that person instead of creating a new one, after a sentence
  // that says so. Nothing typed is lost unasked: every change is a draft of
  // this browser at once (lib/drafts), Mégse asks before it drops text, and
  // a refused save keeps everything and says why.
  //
  // A press whose answer did not come is kept with the draft (lib/change,
  // `resume`): after a reload, in a new tab or after the next sign-in the
  // form comes back locked with "Próbálja újra", which sends the same
  // request again, and the server answers it from the first sending. And
  // whenever the person already has a relative in this relation with the
  // name typed (lib/add/twins), the form says so and asks before it adds
  // one more: "Nem veszem fel még egyszer" or "Mégis felveszem".
  import { onDestroy, tick, untrack } from 'svelte';
  import Avatar from '../components/Avatar.svelte';
  import DateFields from '../components/form/DateFields.svelte';
  import FieldError from '../components/form/FieldError.svelte';
  import AlertIcon from '../components/icons/AlertIcon.svelte';
  import PersonAddIcon from '../components/icons/PersonAddIcon.svelte';
  import Years from '../components/Years.svelte';
  import { findDuplicates } from '../lib/add/duplicates';
  import {
    addRequest,
    copyDraft,
    deathTyped,
    draftFromRequest,
    emptyFields,
    isAddBody,
    newFacts,
    openQuestions,
    readAddDraft,
    sameDraft,
    typedBirthForLiving,
    typedYear,
    validateNew,
    type AddDraft,
    type AddRequest,
  } from '../lib/add/form';
  import { livingDefault, newRelativeLatestBirth } from '../lib/add/lifetime';
  import {
    blockedFor,
    childQuestion,
    offers,
    otherParentFromKey,
    otherParentKey,
    parentsOf,
    PICK,
    pickedParent,
    prefilledSurname,
    presetSex,
    shownParentFamily,
    singleParentFamilies,
    type Relation,
  } from '../lib/add/relations';
  import { sameNameRelatives } from '../lib/add/twins';
  import { aboutPerson, listNames, nameIn } from '../lib/add/words';
  import type { Api } from '../lib/api';
  import type { AppState } from '../lib/app.svelte';
  import type { Changes } from '../lib/change.svelte';
  import { DAGGER } from '../lib/dates';
  import type { Drafts } from '../lib/drafts';
  import {
    hasSlash,
    isFieldName,
    previewName,
    today,
    type FieldErrors,
    type FieldName,
  } from '../lib/edit/form';
  import { clearance, revealWithMessage } from '../lib/focus-clear';
  import { format, t, type Lang, type MessageKey } from '../lib/i18n';
  import { inApp } from '../lib/links';
  import { addFailureText, isRetryable, type Failure } from '../lib/messages';
  import type { Person, TreeIndex } from '../lib/tree/model';
  import { fullName } from '../lib/tree/names';

  interface Props {
    api: Pick<Api, 'addRelative'>;
    app: AppState;
    changes: Changes;
    drafts: Drafts;
    index: TreeIndex;
    personId: string;
    /** null: the first step, "Kit szeretne hozzáadni?". */
    relation: Relation | null;
    lang: Lang;
    phone: boolean;
    photoHref: (photoId: string) => string;
    /** The address of the form for a relation (and of the first step, null). */
    addHref: (relation: Relation | null) => string;
    /** A relation was chosen on the first step. */
    onchoose: (relation: Relation | null) => void;
    /**
     * The form is done: saved (with the id of the person added or linked),
     * or left unchanged or with its text dropped on purpose.
     */
    onleave: (why: 'saved' | 'left', added?: string) => void;
  }

  let {
    api,
    app,
    changes,
    drafts,
    index,
    personId,
    relation,
    lang,
    phone,
    photoHref,
    addHref,
    onchoose,
    onleave,
  }: Props = $props();
  const id = $props.id();
  const now = today();

  /**
   * The person the form was opened for. When the tree is replaced (an
   * import, a restored state) the same id may stand for somebody else: the
   * form then says that its person is gone, and adds nobody to the other.
   */
  const openedFor = untrack(() => index.persons.get(personId)?.uid);
  const person = $derived.by(() => {
    const found = index.persons.get(personId);
    return found !== undefined && openedFor !== undefined && found.uid !== openedFor
      ? undefined
      : found;
  });
  const name = $derived(person ? nameIn(person, lang) : '');
  const account = $derived(app.me?.account.id ?? '');
  const FORM = untrack(() => `add-${relation ?? 'choose'}`);
  /** The change this form sends (lib/change.svelte.ts, `change`). */
  const KEY = untrack(() => `add:${personId}:${relation ?? ''}`);

  const offered = $derived(offers(index, personId));
  const allowed = $derived(
    relation !== null &&
      person !== undefined &&
      // An earlier press whose answer did not come may have added the
      // relative already, and the copy of the tree may show it: the form
      // stays, and pressing again is answered from that press.
      (changes.isOpen(KEY) ||
        offered.some((offer) => offer.relation === relation && offer.unavailable === null)),
  );
  /**
   * An earlier press got no answer: the next one sends it again as it was,
   * so what the form sends stays as it was sent until then; and while a
   * change is on its way, what it sends is what the form shows.
   */
  const pending = $derived(changes.isOpen(KEY));
  const locked = $derived(pending || changes.busy);
  const parents = $derived(parentsOf(index, personId));
  /** The sentences for what cannot be added, once each. */
  const reasons = $derived.by((): string[] => {
    const said: string[] = [];
    for (const offer of offered) {
      if (offer.unavailable === null) continue;
      const [a, b] = parents.map((parent) => nameIn(parent, lang));
      const key: MessageKey = `add.unavailable.${offer.unavailable}`;
      const sentence = format(lang, key, { a: a ?? '', b: b ?? '' });
      if (!said.includes(sentence)) said.push(sentence);
    }
    return said;
  });

  const child = $derived(relation === 'child' ? childQuestion(index, personId) : null);
  const single = $derived(relation === 'spouse' ? singleParentFamilies(index, personId) : []);

  function initialDraft(): AddDraft {
    const rel = relation ?? 'spouse';
    const question = rel === 'child' ? childQuestion(index, personId) : null;
    const preset = question?.preset ?? null;
    const latest = newRelativeLatestBirth(index, personId, rel, { other: preset });
    return {
      fields: emptyFields(
        prefilledSurname(index, personId, rel, preset).surname,
        presetSex(rel),
        livingDefault(latest, null, now.y).deceased,
      ),
      other: otherParentKey(preset),
      joins: '',
      surnameTyped: false,
      livingChosen: false,
    };
  }

  /**
   * A press of this form whose answer may not have come, kept in this
   * browser: open again on the page, so that the form is locked and
   * "Próbálja újra" sends it as it was (also after a reload, in a new tab
   * or after the next sign-in).
   */
  const resumed = untrack(() =>
    relation === null
      ? null
      : changes.resume<AddRequest>(
          KEY,
          (at, body) => api.addRelative(personId, { ...body, rev: at.rev, request: at.request }),
          isAddBody(relation),
        ),
  );

  /** The form as it opened (what "changed" is measured against, and the draft's base). */
  const initial = untrack(() => initialDraft());
  let draft = $state<AddDraft>(copyDraft(initial));
  let keeping = $state(false);
  let restored = $state(false);
  /**
   * An existing person chosen on a suggestion card: they are linked instead
   * (also the one an open press was linking).
   */
  let linking = $state.raw<Person | null>(
    untrack(() => {
      const existing = resumed?.body.existing;
      return typeof existing === 'string' ? (index.persons.get(existing) ?? null) : null;
    }),
  );
  /** Suggestions answered with "Nem, ő valaki más". */
  let dismissed = $state.raw<ReadonlySet<string>>(new Set());
  /** "(módosítás)" beside the one other parent was pressed. */
  let otherOpen = $state(false);
  let tried = $state(false);
  let serverErrors = $state<FieldErrors>({});
  let failure = $state<Failure | null>(null);
  /** 409 stale-revision: the tree was fetched again; the next press goes against it. */
  let stale = $state(false);
  let asking = $state(false);
  let leaving = false;

  const other = $derived(child ? otherParentFromKey(child, draft.other, index) : null);
  const prefill = $derived(
    relation === null ? null : prefilledSurname(index, personId, relation, other),
  );
  // Until the surname is typed over, it follows the other parent chosen.
  $effect(() => {
    if (prefill === null || draft.surnameTyped) return;
    if (untrack(() => draft.fields.surname) !== prefill.surname) {
      draft.fields.surname = prefill.surname;
    }
  });

  const blocked = $derived(
    relation === null
      ? new Set<string>()
      : blockedFor(index, personId, relation, {
          other,
          spouseFamily: draft.joins === '' || draft.joins === 'no' ? null : draft.joins,
        }),
  );
  const suggestions = $derived(
    relation === null || linking !== null
      ? []
      : findDuplicates(
          index,
          relation,
          {
            surname: draft.fields.surname,
            given: draft.fields.given,
            birthYear: typedYear(draft.fields),
          },
          blocked,
          dismissed,
        ),
  );
  const questions = $derived(
    relation === null
      ? { other: false, joins: false }
      : openQuestions(relation, draft, child, single),
  );
  const changed = $derived(!sameDraft(draft, initial) || linking !== null);

  /**
   * Relatives of this relation who already bear the name typed: one more
   * of the same name may be the same person added twice (lib/add/twins).
   */
  const twins = $derived(
    relation === null || linking !== null || person === undefined
      ? []
      : sameNameRelatives(index, personId, relation, draft.fields),
  );
  /** "Mégis felveszem: ő egy másik személy" was pressed for these. */
  let twinsAccepted = $state.raw<ReadonlySet<string>>(new Set());
  const twinsAsked = $derived(twins.filter((twin) => !twinsAccepted.has(twin.id)));
  const check = (): FieldErrors =>
    validateNew(draft.fields, now, lang, prefill?.surname ?? '', draft.surnameTyped);
  const errors = $derived<FieldErrors>(
    tried && linking === null ? { ...check(), ...serverErrors } : serverErrors,
  );
  const otherError = $derived(tried && questions.other);
  const joinsError = $derived(tried && questions.joins);
  const errorCount = $derived(
    Object.keys(errors).length + (otherError ? 1 : 0) + (joinsError ? 1 : 0),
  );
  const nameOrder = $derived(
    lang === 'hu' ? (['surname', 'given'] as const) : (['given', 'surname'] as const),
  );
  const preview = $derived(previewName(draft.fields, lang));
  /** A "/" typed in a name: the server keeps it as a space, and the form says so. */
  const slash = $derived(hasSlash(draft.fields.surname, draft.fields.given));

  /** The father or mother added also becomes the parent of the person's brothers and sisters. */
  const siblings = $derived.by((): Person[] => {
    if (relation !== 'father' && relation !== 'mother') return [];
    const family = shownParentFamily(index, personId);
    return (family?.children ?? []).flatMap((childId) => {
      const found = childId === personId ? undefined : index.persons.get(childId);
      return found ? [found] : [];
    });
  });

  // A draft of this form for this person comes back as it was left. A
  // press kept from before shows what it sends: the form is filled from
  // its body (the draft may be missing, or older), and is locked.
  function load(): void {
    if (relation === null || account === '') {
      keeping = true;
      return;
    }
    const kept = drafts.load<unknown>(account, FORM, personId);
    const keptDraft = kept ? readAddDraft(kept.fields) : null;
    if (resumed !== null) {
      draft = draftFromRequest(resumed.body, copyDraft(keptDraft ?? initial));
    } else if (keptDraft !== null && !sameDraft(keptDraft, initial)) {
      const fields = keptDraft;
      // An answer that no longer fits the tree is asked again.
      if (
        child &&
        fields.other !== PICK &&
        otherParentFromKey(child, fields.other, index) === null
      ) {
        fields.other = initial.other;
      }
      if (
        relation === 'spouse' &&
        fields.joins !== 'no' &&
        !single.some((family) => family.familyId === fields.joins)
      ) {
        fields.joins = '';
      }
      draft = fields;
      restored = true;
    } else if (kept) {
      drafts.discard(account, FORM, personId);
    }
    keeping = true;
  }
  untrack(load);

  $effect(() => {
    if (!keeping || relation === null || account === '') return;
    const now = $state.snapshot(draft) as AddDraft;
    if (leaving) return;
    // Its person is gone (or the id is somebody else's now): no draft for them.
    if (person === undefined) {
      drafts.discard(account, FORM, personId);
      return;
    }
    if (sameDraft(now, initial)) drafts.discard(account, FORM, personId);
    else drafts.save(account, FORM, personId, initial, now);
  });

  // "Életben van?" while the family has not answered it: a birth year typed
  // decides, else the years of the tree around the new relative, as far as
  // the answers given so far say who they are related to. Not while what
  // was sent is kept as it is.
  const living = $derived(
    relation === null
      ? null
      : livingDefault(
          newRelativeLatestBirth(index, personId, relation, { other, joins: draft.joins }),
          typedBirthForLiving(draft.fields),
          now.y,
        ),
  );
  // A death date typed makes "Elhunyt" the family's answer, as a press would.
  $effect(() => {
    if (!keeping || draft.livingChosen || pending) return;
    if (deathTyped(draft.fields)) draft.livingChosen = true;
  });
  $effect(() => {
    if (!keeping || living === null || draft.livingChosen || pending) return;
    if (untrack(() => draft.fields.deceased) !== living.deceased) {
      draft.fields.deceased = living.deceased;
    }
  });
  /** The sentence under "Életben van?" when the form chose "Elhunyt" by itself. */
  const livingHint = $derived<MessageKey | null>(
    living === null || draft.livingChosen || !draft.fields.deceased || living.reason === 'none'
      ? null
      : living.reason === 'typed'
        ? 'add.living.guessBorn'
        : 'add.living.guess',
  );

  // A field the server refused says so until it is changed.
  let refusedValue = '';
  $effect(() => {
    const field = Object.keys(serverErrors)[0];
    if (field === undefined) return;
    const value = JSON.stringify($state.snapshot(draft.fields));
    if (refusedValue === '') refusedValue = value;
    else if (value !== refusedValue) {
      serverErrors = {};
      refusedValue = '';
    }
  });

  onDestroy(() => {
    leaving = true;
  });

  function dropRestored(): void {
    if (account !== '') drafts.discard(account, FORM, personId);
    // Starting again leaves nothing to be sent again (the notice is not
    // offered while a press is open; this is for safety).
    changes.forget(KEY);
    draft = copyDraft(initial);
    restored = false;
    void focus(`${id}-title`);
  }

  async function focus(elementId: string): Promise<void> {
    await tick();
    document.getElementById(elementId)?.focus();
  }

  function useExisting(candidate: Person): void {
    linking = candidate;
    failure = null;
    void focus(`${id}-link`);
  }

  function notThem(candidate: Person): void {
    dismissed = new Set([...dismissed, candidate.id]);
    void focus(`${id}-${draft.fields.given === '' ? 'surname' : 'given'}`);
  }

  function addNewInstead(): void {
    linking = null;
    failure = null;
    void focus(`${id}-given`);
  }

  async function focusFirstError(): Promise<void> {
    await tick();
    const order: string[] = [
      ...(otherError ? ['other'] : []),
      ...nameOrder,
      'name',
      'sex',
      'birth',
      'death',
      ...(joinsError ? ['joins'] : []),
    ];
    const first = order.find(
      (field) => field === 'other' || field === 'joins' || errors[field as FieldName] !== undefined,
    );
    if (first === undefined) return;
    const holder = document.querySelector<HTMLElement>(
      `[data-form="${id}"] [data-field="${first}"]`,
    );
    const box = holder?.querySelector<HTMLElement>(
      'input:not([type="radio"]), select, textarea, input',
    );
    if (!box) return;
    box.focus();
    // The words of what is wrong are in view with the box (see EditScreen).
    revealWithMessage(box, holder?.querySelector('.field-error') ?? null);
  }

  async function submit(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    if (relation === null || !allowed || changes.busy) return;
    failure = null;
    if (pending) {
      await retry();
      return;
    }
    tried = true;
    const fieldErrors = linking === null ? check() : {};
    if (Object.keys(fieldErrors).length > 0 || questions.other || questions.joins) {
      await focusFirstError();
      return;
    }
    // A relative of the same name is there already: nothing is sent (a new
    // one, nor a press sent again) until the family has said which it is.
    if (twinsAsked.length > 0) {
      await focus(`${id}-twin`);
      return;
    }
    const chosen = linking;
    const who = chosen === null ? { facts: newFacts(draft.fields, now) } : { existing: chosen.id };
    const answers = { other, joins: draft.joins };
    const shown = chosen === null ? preview : fullName(chosen, lang);
    keepFocusOnSave();
    // Sent so that pressing again after a lost answer cannot add the
    // relative twice (lib/change.svelte.ts, `change`).
    const outcome = await changes.change(
      KEY,
      index.rev,
      addRequest(0, relation, who, answers),
      (at) =>
        api.addRelative(personId, {
          ...addRequest(at.rev, relation, who, answers),
          request: at.request,
        }),
      chosen === null ? 'added' : 'linked',
      shown || t(lang, 'tree.unknownName'),
      personId,
    );
    if (outcome === null) return;
    if (outcome.ok) {
      finish('saved', outcome.change.person);
      return;
    }
    await refused(outcome.failure);
  }

  /**
   * "Próbálja újra" after a press whose answer did not come: that press is
   * sent again exactly as it was (lib/change.svelte.ts, `retry`), not
   * rebuilt from the form and the tree, which may have changed since (the
   * first sending may have been made). The fields are locked meanwhile and
   * were checked when it was first sent. A relative of the same name is
   * asked about first, as the server may no longer know the request.
   */
  async function retry(): Promise<void> {
    if (twinsAsked.length > 0) {
      await focus(`${id}-twin`);
      return;
    }
    keepFocusOnSave();
    const outcome = await changes.retry(KEY);
    if (outcome === null) return;
    if (outcome.ok) {
      finish('saved', outcome.change.person);
      return;
    }
    await refused(outcome.failure);
  }

  /** What is sent is kept as it is: a box with the focus (Enter sends the form) hands it to Mentés first. */
  function keepFocusOnSave(): void {
    const active = document.activeElement;
    const lock = document.querySelector(`[data-form="${id}"] .lock`);
    if (active instanceof HTMLElement && lock?.contains(active)) {
      document.querySelector<HTMLElement>(`[data-form="${id}"] [data-action="save"]`)?.focus();
    }
  }

  async function refused(fail: Failure): Promise<void> {
    switch (fail.code) {
      case 'not-found':
        // The person was deleted meanwhile: the form says so in their place.
        if (account !== '' && relation !== null) drafts.discard(account, FORM, personId);
        break;
      case 'not-signed-in':
        // The app shows its signed-out screen; the draft waits for the next sign-in.
        return;
      case 'stale-revision':
        // The tree is current again (lib/change): what the form offers is
        // worked out anew, and the next press goes against it.
        stale = true;
        await focus(`${id}-stale`);
        return;
      case 'choose-family':
        otherOpen = true;
        draft.other = '';
        tried = true;
        await focusFirstError();
        return;
      case 'invalid-input':
        if (isFieldName(fail.field)) {
          serverErrors = { [fail.field]: { key: 'edit.error.server' } };
          await focusFirstError();
          return;
        }
        break;
    }
    failure = fail;
  }

  function finish(why: 'saved' | 'left', added?: string): void {
    leaving = true;
    keeping = false;
    if (account !== '' && relation !== null) drafts.discard(account, FORM, personId);
    // What was typed is dropped on purpose: an add that got no answer is
    // not sent again either (the tree shows whether it was made).
    if (why === 'left') changes.forget(KEY);
    onleave(why, added);
  }

  /** Mégse, "Bezárás" and Escape: unchanged, the form closes; changed, it asks first. */
  export function requestLeave(): void {
    if (relation !== null && allowed && changed) {
      asking = true;
      void focus(`${id}-ask`);
      return;
    }
    finish('left');
  }

  /**
   * "Nem veszem fel még egyszer": the relative of that name is the one
   * meant. The form closes with its text dropped (a press without an answer
   * is not sent again either), and the tree shows that relative.
   */
  function keepTwin(twin: Person): void {
    leaving = true;
    keeping = false;
    if (account !== '' && relation !== null) drafts.discard(account, FORM, personId);
    changes.forget(KEY);
    onleave('saved', twin.id);
  }

  /** "Mégis felveszem: ő egy másik személy": the next press of Mentés adds a new one. */
  function acceptTwins(): void {
    twinsAccepted = new Set([...twinsAccepted, ...twinsAsked.map((twin) => twin.id)]);
    void tick().then(() =>
      document.querySelector<HTMLElement>(`[data-form="${id}"] [data-action="save"]`)?.focus(),
    );
  }

  function keepEditing(): void {
    asking = false;
    void focus(`${id}-cancel`);
  }

  /** The focused field is kept wholly in view above the row of Mentés (see EditScreen). */
  let frame = 0;
  function keepInView(event: FocusEvent): void {
    const target = event.target;
    const body = event.currentTarget;
    if (!(target instanceof HTMLElement) || !(body instanceof HTMLElement)) return;
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(() => {
      if (document.activeElement !== target) return;
      const area = body.getBoundingClientRect();
      const shift = clearance(target.getBoundingClientRect(), [area.top], [area.bottom]);
      if (shift !== 0) body.scrollBy({ top: shift, behavior: 'instant' });
    });
  }
  onDestroy(() => cancelAnimationFrame(frame));

  /**
   * Escape, on a wide screen as on a phone: the same as Mégse. A held Enter
   * counts once: its repeats press nothing (the focus may have moved on to
   * Mentés meanwhile, as after "Mégis felveszem").
   */
  function keydown(event: KeyboardEvent): void {
    if (event.key === 'Enter' && event.repeat) {
      event.preventDefault();
      return;
    }
    if (event.key !== 'Escape' || event.defaultPrevented) return;
    event.preventDefault();
    requestLeave();
  }

  // "Már szerepel a családfán – ő az?" is said once the typing stops, and
  // only when the number of suggestions changes: the cards themselves are
  // not read out on every key.
  let dupStatus = $state('');
  let dupSaid = '';
  $effect(() => {
    const n = suggestions.length;
    const twin = twinsAsked.length > 0 ? twinSentence : '';
    const timer = window.setTimeout(() => {
      const said = `${n}|${twin}`;
      if (said === dupSaid) return;
      dupSaid = said;
      dupStatus =
        twin !== ''
          ? twin
          : n === 0
            ? ''
            : n === 1
              ? t(lang, 'add.dup.status.one')
              : format(lang, 'add.dup.status', { n });
    }, 500);
    return () => window.clearTimeout(timer);
  });

  // "Valaki más, aki már szerepel a családfán": the other parent of a new
  // child looked for by name among those who could be (not the person's
  // own ancestors or descendants, nor a partner already offered).
  let otherSearch = $state('');
  const otherMode = $derived(draft.other.startsWith('person:') ? PICK : draft.other);
  const picked = $derived(pickedParent(index, draft.other));
  const otherBlocked = $derived(
    relation === 'child' ? blockedFor(index, personId, 'spouse') : new Set<string>(),
  );
  const otherFound = $derived(
    otherMode === PICK && picked === null
      ? findDuplicates(index, 'spouse', { surname: '', given: otherSearch }, otherBlocked)
      : [],
  );
  const otherSearched = $derived(otherSearch.replace(/\s/g, '').length >= 2);

  function chooseOther(key: string): void {
    draft.other = key;
    if (key === PICK) void focus(`${id}-other-find`);
  }

  function pickOther(candidate: Person): void {
    draft.other = `person:${candidate.id}`;
    void focus(`${id}-other-picked`);
  }

  function repick(): void {
    draft.other = PICK;
    void focus(`${id}-other-find`);
  }

  const describe = (field: FieldName, extra = ''): string | undefined =>
    [extra, errors[field] ? `${id}-${field}-error` : ''].filter(Boolean).join(' ') || undefined;
  const invalid = (field: FieldName): 'true' | undefined =>
    errors[field] !== undefined ? 'true' : undefined;
  const leadKey = $derived<MessageKey>(
    relation === null ? 'add.choose.lead' : `add.lead.${relation}`,
  );
  const otherShown = $derived(
    child !== null &&
      (child.kind === 'choose' || otherOpen || draft.other === '' || otherMode === PICK),
  );
  const summary = $derived(
    tried && errorCount > 0
      ? 'errors'
      : failure
        ? 'failure'
        : pending && allowed && !changes.busy
          ? 'pending'
          : null,
  );
  /** "Kovács Zoltán gyermekei között már szerepel Kovács Bendegúz." */
  const twinSentence = $derived(
    relation === null || twinsAsked.length === 0
      ? ''
      : format(lang, `add.twin.${relation}`, { name, existing: listNames(twinsAsked, lang) }),
  );
  /** After a press without an answer, or with text kept from before: it may be that one. */
  const twinMaybe = $derived(restored || pending || resumed !== null || failure !== null);
  const onlyPartner = $derived(
    child?.kind === 'single'
      ? (child.choices.find((c) => c.partner !== null)?.partner ?? null)
      : null,
  );
</script>

<!-- Escape anywhere in the form is Mégse (keydown bubbles up from the fields). -->
<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<form
  class="add"
  data-form={id}
  data-add={relation ?? 'choose'}
  data-phone={phone}
  data-linking={linking?.id}
  novalidate
  onsubmit={submit}
  onkeydown={keydown}
>
  <div class="body" onfocusin={keepInView}>
    <header class="head">
      <h1 id="{id}-title" class="title" tabindex="-1">{t(lang, 'add.title')}</h1>
      {#if name !== ''}<p class="lead" data-lead>{format(lang, leadKey, { name })}</p>{/if}
    </header>

    {#if person === undefined}
      <p class="d-message" data-kind="error" role="alert" data-gone>
        <span class="d-message-text">
          <AlertIcon /><span>{t(lang, 'change.error.notFound')}</span>
        </span>
      </p>
    {:else if app.readOnly}
      <p class="d-message" data-kind="error" role="status">
        <span class="d-message-text"><AlertIcon /><span>{t(lang, 'edit.readOnly')}</span></span>
      </p>
    {:else if relation === null}
      <section class="chooser" aria-labelledby="{id}-question">
        <h2 id="{id}-question" class="question">{t(lang, 'add.choose.question')}</h2>
        <ul class="relations">
          {#each offered as offer (offer.relation)}
            {#if offer.unavailable === null}
              <li>
                <a
                  class="d-btn d-btn-wide"
                  href={addHref(offer.relation)}
                  data-relation={offer.relation}
                  onclick={inApp(() => onchoose(offer.relation))}
                >
                  <PersonAddIcon /><span>{t(lang, `add.relation.${offer.relation}`)}</span>
                </a>
              </li>
            {/if}
          {/each}
        </ul>
        {#each reasons as reason (reason)}
          <p class="soft" data-unavailable>{reason}</p>
        {/each}
      </section>
    {:else if !allowed}
      <section class="chooser">
        {#each reasons as reason (reason)}
          <p class="d-message" data-kind="error" data-unavailable>
            <span class="d-message-text"><AlertIcon /><span>{reason}</span></span>
          </p>
        {/each}
        <p>
          <a class="d-btn" href={addHref(null)} onclick={inApp(() => onchoose(null))}>
            <PersonAddIcon /><span>{t(lang, 'add.choose.question')}</span>
          </a>
        </p>
      </section>
    {:else}
      <!-- Not while a press is open: what it sends stays until it is answered
           (Mégse drops both). -->
      {#if restored && !pending}
        <section class="notice" data-draft="restored" role="status">
          <p>{t(lang, 'edit.draft.restored')}</p>
          <div class="choice">
            <button type="button" class="d-btn d-btn-quiet" onclick={dropRestored}>
              {t(lang, 'add.draft.drop')}
            </button>
          </div>
        </section>
      {/if}

      {#if stale}
        <div class="d-message stale" data-kind="error" id="{id}-stale" tabindex="-1" role="alert">
          <span class="d-message-text"><AlertIcon /><span>{t(lang, 'edit.stale')}</span></span>
        </div>
      {/if}

      <!-- While a change is on its way, and after one whose answer did not
           come, what the form sends is kept as it is (lib/change.svelte.ts). -->
      <fieldset class="lock" disabled={locked}>
        {#if child}
          {#if otherShown}
            <fieldset
              class="group other"
              data-field="other"
              aria-describedby={otherError ? `${id}-other-error` : undefined}
            >
              <legend class="question">{t(lang, 'add.other.legend')}</legend>
              <!-- Above the choices, beside the first one, which gets the focus. -->
              <FieldError
                id="{id}-other-error"
                {lang}
                message={otherError
                  ? { key: otherMode === PICK ? 'add.other.needPick' : 'add.other.need' }
                  : undefined}
              />
              <div class="d-options stacked">
                {#each child.choices as choice (otherParentKey(choice.value))}
                  {@const key = otherParentKey(choice.value)}
                  <label class="d-option">
                    <input
                      type="radio"
                      name="{id}-other"
                      value={key}
                      checked={otherMode === key}
                      onchange={() => chooseOther(key)}
                    />
                    {#if choice.partner}
                      <span class="partner">
                        <span class="partner-name">
                          {fullName(choice.partner, lang) || t(lang, 'tree.unknownName')}
                        </span>
                        <span class="soft"><Years person={choice.partner} {lang} /></span>
                      </span>
                    {:else}
                      <span>{t(lang, 'add.other.unknown')}</span>
                    {/if}
                  </label>
                {/each}
                <label class="d-option">
                  <input
                    type="radio"
                    name="{id}-other"
                    value={PICK}
                    checked={otherMode === PICK}
                    onchange={() => chooseOther(PICK)}
                  />
                  <span>{t(lang, 'add.other.tree')}</span>
                </label>
              </div>
              {#if otherMode === PICK}
                {#if picked}
                  <div class="other-line" data-other-picked={picked.id}>
                    <p id="{id}-other-picked" tabindex="-1">
                      {format(lang, 'add.other.is', { name: nameIn(picked, lang) })}
                    </p>
                    <button type="button" class="d-btn d-btn-quiet" onclick={repick}>
                      {t(lang, 'add.other.change')}
                    </button>
                  </div>
                {:else}
                  <div class="d-field" data-other-find>
                    <label for="{id}-other-find">{t(lang, 'add.other.find')}</label>
                    <p class="soft hint" id="{id}-other-find-hint">
                      {t(lang, 'add.other.findHint')}
                    </p>
                    <input
                      id="{id}-other-find"
                      class="d-input"
                      autocomplete="off"
                      autocapitalize="words"
                      spellcheck="false"
                      aria-describedby={otherError
                        ? `${id}-other-find-hint ${id}-other-error`
                        : `${id}-other-find-hint`}
                      aria-invalid={otherError ? 'true' : undefined}
                      bind:value={otherSearch}
                    />
                  </div>
                  {#if otherFound.length > 0}
                    <ul class="found">
                      {#each otherFound as found (found.person.id)}
                        {@const about = aboutPerson(index, found.person, lang)}
                        <li class="suggestion" data-other-candidate={found.person.id}>
                          <div class="who">
                            <Avatar person={found.person} {lang} size="peek" {photoHref} />
                            <p id="{id}-other-{found.person.id}">
                              <strong class="suggestion-name">
                                {fullName(found.person, lang) || t(lang, 'tree.unknownName')}
                              </strong>
                              <span class="years"><Years person={found.person} {lang} /></span>
                              {#if about}<span class="soft">{about}</span>{/if}
                            </p>
                          </div>
                          <div class="choice">
                            <button
                              type="button"
                              class="d-btn"
                              aria-describedby="{id}-other-{found.person.id}"
                              onclick={() => pickOther(found.person)}
                            >
                              {t(lang, 'add.other.found')}
                            </button>
                          </div>
                        </li>
                      {/each}
                    </ul>
                  {:else if otherSearched}
                    <p class="soft" data-other-none>{t(lang, 'add.other.noMatch')}</p>
                  {/if}
                {/if}
              {/if}
            </fieldset>
          {:else}
            <div class="other-line" data-field="other" data-other={draft.other}>
              <p>
                {#if child.kind === 'none'}
                  {t(lang, 'add.other.none')}
                {:else if onlyPartner && draft.other !== 'unknown'}
                  {format(lang, 'add.other.is', { name: nameIn(onlyPartner, lang) })}
                {:else}
                  {t(lang, 'add.other.isUnknown')}
                {/if}
              </p>
              {#if child.kind !== 'choose'}
                <button
                  type="button"
                  class="d-btn d-btn-quiet"
                  onclick={() => {
                    otherOpen = true;
                    void tick().then(() =>
                      document
                        .querySelector<HTMLElement>(
                          `[data-form="${id}"] [data-field="other"] input:checked`,
                        )
                        ?.focus(),
                    );
                  }}
                >
                  {t(lang, 'add.other.change')}
                </button>
              {/if}
            </div>
          {/if}
        {/if}

        {#if linking}
          <section class="notice link" aria-labelledby="{id}-link" data-link={linking.id}>
            <div class="who">
              <Avatar person={linking} {lang} size="peek" {photoHref} />
              <p id="{id}-link" class="question" tabindex="-1">
                {format(lang, `add.link.${relation}`, {
                  existing: nameIn(linking, lang),
                  name,
                })}
              </p>
            </div>
            <p>{t(lang, 'add.link.lead')}</p>
            <div class="choice">
              <button type="button" class="d-btn d-btn-quiet" onclick={addNewInstead}>
                {t(lang, 'add.link.back')}
              </button>
            </div>
          </section>
        {:else}
          <fieldset class="fields">
            <div class="names">
              {#each nameOrder as part (part)}
                <div class="d-field" data-field={part}>
                  <label for="{id}-{part}">
                    {t(lang, part === 'surname' ? 'edit.surname' : 'edit.given')}
                  </label>
                  {#if part === 'surname'}
                    <input
                      id="{id}-surname"
                      class="d-input"
                      autocomplete="off"
                      autocapitalize="words"
                      spellcheck="false"
                      aria-invalid={invalid('surname') ?? invalid('name')}
                      aria-describedby={[
                        describe(
                          'surname',
                          prefill?.from && !draft.surnameTyped ? `${id}-prefill` : '',
                        ),
                        errors.name ? `${id}-name-error` : '',
                        `${id}-name-hint`,
                        slash ? `${id}-name-slash` : '',
                      ]
                        .filter(Boolean)
                        .join(' ')}
                      bind:value={draft.fields.surname}
                      oninput={() => (draft.surnameTyped = true)}
                    />
                    {#if prefill?.from && !draft.surnameTyped && draft.fields.surname !== ''}
                      <p class="soft hint" id="{id}-prefill">
                        {format(lang, 'add.prefill', { name: nameIn(prefill.from, lang) })}
                      </p>
                    {/if}
                  {:else}
                    <input
                      id="{id}-given"
                      class="d-input"
                      autocomplete="off"
                      autocapitalize="words"
                      spellcheck="false"
                      aria-invalid={invalid('given') ?? invalid('name')}
                      aria-describedby={[
                        describe('given'),
                        errors.name ? `${id}-name-error` : '',
                        `${id}-name-hint`,
                        slash ? `${id}-name-slash` : '',
                      ]
                        .filter(Boolean)
                        .join(' ')}
                      bind:value={draft.fields.given}
                    />
                  {/if}
                  <FieldError id="{id}-{part}-error" {lang} message={errors[part]} />
                </div>
              {/each}
            </div>
            <div class="preview-row" data-field="name">
              <p class="soft hint" id="{id}-name-hint">{t(lang, 'edit.name.hint')}</p>
              {#if slash}
                <p class="soft hint" id="{id}-name-slash" role="status" data-hint="slash">
                  {t(lang, 'edit.name.slash')}
                </p>
              {/if}
              <p class="preview">
                <span class="soft">{t(lang, 'edit.preview')}</span>
                <strong class="preview-name">{preview}</strong>
              </p>
              <FieldError id="{id}-name-error" {lang} message={errors.name} />
            </div>

            {#if suggestions.length > 0}
              <section class="suggestions" aria-labelledby="{id}-dup">
                <h2 id="{id}-dup" class="question">{t(lang, 'add.dup.title')}</h2>
                <ul>
                  {#each suggestions as suggestion (suggestion.person.id)}
                    {@const about = aboutPerson(index, suggestion.person, lang)}
                    <li class="suggestion" data-suggestion={suggestion.person.id}>
                      <div class="who">
                        <Avatar person={suggestion.person} {lang} size="peek" {photoHref} />
                        <p id="{id}-dup-{suggestion.person.id}">
                          <strong class="suggestion-name">
                            {fullName(suggestion.person, lang) || t(lang, 'tree.unknownName')}
                          </strong>
                          <span class="years"><Years person={suggestion.person} {lang} /></span>
                          {#if about}<span class="soft">{about}</span>{/if}
                        </p>
                      </div>
                      <div class="choice">
                        <button
                          type="button"
                          class="d-btn"
                          aria-describedby="{id}-dup-{suggestion.person.id}"
                          onclick={() => useExisting(suggestion.person)}
                        >
                          {t(lang, 'add.dup.yes')}
                        </button>
                        <button
                          type="button"
                          class="d-btn d-btn-quiet"
                          aria-describedby="{id}-dup-{suggestion.person.id}"
                          onclick={() => notThem(suggestion.person)}
                        >
                          {t(lang, 'add.dup.no')}
                        </button>
                      </div>
                    </li>
                  {/each}
                </ul>
              </section>
            {/if}

            <fieldset class="group" data-field="sex" aria-describedby={describe('sex')}>
              <legend>{t(lang, 'edit.sex')}</legend>
              <div class="d-options">
                <label class="d-option">
                  <input type="radio" name="{id}-sex" value="M" bind:group={draft.fields.sex} />
                  <span>{t(lang, 'edit.sex.male')}</span>
                </label>
                <label class="d-option">
                  <input type="radio" name="{id}-sex" value="F" bind:group={draft.fields.sex} />
                  <span>{t(lang, 'edit.sex.female')}</span>
                </label>
                <label class="d-option">
                  <input type="radio" name="{id}-sex" value="U" bind:group={draft.fields.sex} />
                  <span>{t(lang, 'edit.sex.unknown')}</span>
                </label>
              </div>
              <FieldError id="{id}-sex-error" {lang} message={errors.sex} />
            </fieldset>

            <DateFields
              {lang}
              name="birth"
              legend={t(lang, 'edit.born')}
              hint={t(lang, 'edit.date.hint')}
              bind:value={draft.fields.birth}
              error={errors.birth}
              {now}
            />

            <!-- A press on either answer (a click, Space or an arrow key all
                 click the radio) makes the answer the family's own. -->
            <fieldset
              class="group"
              data-field="living"
              data-living-chosen={draft.livingChosen}
              aria-describedby={livingHint === null ? undefined : `${id}-living-hint`}
            >
              <legend>{t(lang, 'edit.living')}</legend>
              <div class="d-options">
                <label class="d-option">
                  <input
                    type="radio"
                    name="{id}-living"
                    value={false}
                    bind:group={draft.fields.deceased}
                    onclick={() => (draft.livingChosen = true)}
                  />
                  <span>{t(lang, 'edit.living.yes')}</span>
                </label>
                <label class="d-option">
                  <input
                    type="radio"
                    name="{id}-living"
                    value={true}
                    bind:group={draft.fields.deceased}
                    onclick={() => (draft.livingChosen = true)}
                  />
                  <span>{t(lang, 'edit.living.no')}</span>
                </label>
              </div>
              <!-- Below the answers, so that nothing moves under the pointer
                   when it goes away. -->
              {#if livingHint !== null}
                <p class="soft hint" id="{id}-living-hint" data-hint="living">
                  {t(lang, livingHint)}
                </p>
              {/if}
            </fieldset>

            {#if draft.fields.deceased}
              <DateFields
                {lang}
                name="death"
                legend={t(lang, 'edit.died')}
                hint={t(lang, 'edit.death.hint')}
                bind:value={draft.fields.death}
                error={errors.death}
                mark={DAGGER}
                {now}
              />
            {/if}
          </fieldset>
        {/if}

        {#if single.length > 0}
          <fieldset
            class="group"
            data-field="joins"
            aria-describedby={joinsError ? `${id}-joins-error` : undefined}
          >
            <legend class="question">
              {single.length === 1
                ? format(lang, 'add.joins.legend', {
                    children: listNames(single[0]?.children ?? [], lang),
                  })
                : t(lang, 'add.joins.legendMany')}
            </legend>
            <!-- Above the choices, beside the first one, which gets the focus. -->
            <FieldError
              id="{id}-joins-error"
              {lang}
              message={joinsError ? { key: 'add.joins.need' } : undefined}
            />
            <div class="d-options stacked">
              {#each single as family (family.familyId)}
                <label class="d-option">
                  <input
                    type="radio"
                    name="{id}-joins"
                    value={family.familyId}
                    bind:group={draft.joins}
                  />
                  <span>
                    {single.length === 1
                      ? t(lang, 'add.joins.yes')
                      : format(lang, 'add.joins.yesOf', {
                          children: listNames(family.children, lang),
                        })}
                  </span>
                </label>
              {/each}
              <label class="d-option">
                <input type="radio" name="{id}-joins" value="no" bind:group={draft.joins} />
                <span>{t(lang, single.length === 1 ? 'add.joins.no' : 'add.joins.noneOf')}</span>
              </label>
            </div>
          </fieldset>
        {/if}
      </fieldset>

      <!-- Outside the lock: it is answered also while what was sent is kept. -->
      {#each twinsAsked.slice(0, 1) as twin (twin.id)}
        <section class="notice twin" aria-labelledby="{id}-twin" data-twin={twin.id}>
          <p id="{id}-twin" class="question" tabindex="-1">{twinSentence}</p>
          <p>{t(lang, twinMaybe ? 'add.twin.maybe' : 'add.twin.same')}</p>
          <div class="choice">
            <button
              type="button"
              class="d-btn d-btn-primary"
              data-action="twin-keep"
              onclick={() => keepTwin(twin)}
            >
              {t(lang, 'add.twin.keep')}
            </button>
            <button type="button" class="d-btn" data-action="twin-add" onclick={acceptTwins}>
              {t(lang, 'add.twin.add')}
            </button>
          </div>
        </section>
      {/each}

      {#if siblings.length > 0}
        <p class="soft" data-note="siblings">
          {format(lang, siblings.length === 1 ? 'add.parent.siblings.one' : 'add.parent.siblings', {
            names: listNames(siblings, lang),
          })}
        </p>
      {:else if relation === 'sibling'}
        <p class="soft" data-note="sibling">
          {parents.length > 0
            ? format(
                lang,
                parents.length === 1 ? 'add.sibling.parents.one' : 'add.sibling.parents',
                {
                  parents: listNames(parents, lang),
                },
              )
            : t(lang, 'add.sibling.noParents')}
        </p>
      {/if}
    {/if}
    <p class="visually-hidden" role="status" data-dup-status>{dupStatus}</p>
  </div>

  <!-- What went wrong is said just above the row of Mentés; in a short
       window both scroll with the page (see the styles). -->
  {#if summary !== null}
    <div class="foot-message">
      {#if summary === 'errors'}
        <p class="d-message summary" data-kind="error" role="alert">
          <span class="d-message-text"><AlertIcon /><span>{t(lang, 'edit.errors')}</span></span>
        </p>
      {:else}
        <div class="d-message summary" data-kind="error" role="alert">
          <span class="d-message-text" data-failure={failure?.code ?? 'pending'}>
            <AlertIcon /><span>
              {failure ? addFailureText(lang, failure) : t(lang, 'change.pending')}
            </span>
          </span>
          {#if pending}<span class="locked" data-locked>{t(lang, 'change.locked')}</span>{/if}
        </div>
      {/if}
    </div>
  {/if}
  <div class="end" data-cover="bottom" data-after-message={summary !== null}>
    {#if asking}
      <div class="ask" data-confirm="discard">
        <p id="{id}-ask" class="question" tabindex="-1">{t(lang, 'edit.discard.question')}</p>
        <div class="choice">
          <button type="button" class="d-btn d-btn-danger" onclick={() => finish('left')}>
            {t(lang, 'edit.discard.yes')}
          </button>
          <button type="button" class="d-btn d-btn-quiet" onclick={keepEditing}>
            {t(lang, 'edit.discard.no')}
          </button>
        </div>
      </div>
    {:else}
      <div class="choice">
        {#if relation !== null && allowed && !app.readOnly && person !== undefined}
          <button
            type="submit"
            class="d-btn d-btn-primary save"
            aria-disabled={changes.busy ? 'true' : undefined}
            data-action="save"
          >
            {#if changes.busy}
              {t(lang, linking ? 'add.linking' : 'edit.saving')}
            {:else if pending || (failure && isRetryable(failure.code))}
              {t(lang, 'common.retry')}
            {:else}
              {t(lang, linking ? 'add.link.save' : 'edit.save')}
            {/if}
          </button>
        {/if}
        <button
          type="button"
          id="{id}-cancel"
          class="d-btn d-btn-quiet"
          data-action="cancel"
          onclick={requestLeave}
        >
          {t(lang, 'edit.cancel')}
        </button>
      </div>
    {/if}
  </div>
</form>

<style>
  /* The same frame as "Adatok módosítása" (EditScreen): the fields scroll
     inside, the row of Mentés stays below them. */
  .add {
    display: flex;
    flex: 1 1 auto;
    flex-direction: column;
    width: 100%;
    min-height: 0;
  }

  .body {
    display: grid;
    flex: 1 1 auto;
    align-content: start;
    gap: var(--space-5);
    min-height: 0;
    overflow-y: auto;
    padding: var(--pad-card);
  }
  /* With its boxes switched off (a save on its way or waiting to be sent
     again) the browser lets Tab stop on the scrolling part itself, so that
     it can still be read with the arrow keys: its focus ring is drawn
     inside it, where nothing cuts it off. */
  .body:focus-visible {
    outline-offset: calc(-1 * (var(--focus-ring-width) + var(--focus-ring-offset)));
  }

  .add p {
    margin: 0;
  }

  .title {
    margin: 0;
    font-family: var(--font-heading);
    font-size: var(--text-title);
    font-weight: var(--font-weight-heading);
    line-height: var(--leading-tight);
  }

  .lead {
    font-size: var(--text-lead);
  }

  .soft {
    color: var(--color-text-soft);
  }

  .question {
    margin: 0;
    padding: 0;
    font-size: var(--text-body);
    font-weight: var(--font-weight-strong);
  }

  .question:focus,
  .stale:focus {
    outline: none;
  }

  .chooser {
    display: grid;
    gap: var(--space-4);
  }

  /* Five big buttons, one under the other, 13.5 px apart at A. */
  .relations {
    display: grid;
    gap: var(--space-3);
    max-width: 24rem;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .fields {
    display: grid;
    gap: var(--space-5);
    min-width: 0;
    margin: 0;
    padding: 0;
    border: 0;
  }

  .group {
    display: grid;
    gap: var(--space-2);
    min-width: 0;
    margin: 0;
    padding: 0;
    border: 0;
  }

  .group > legend {
    margin: 0 0 var(--space-1);
    padding: 0;
    font-weight: var(--font-weight-strong);
  }

  /* One answer to a line: the answers are long (names, years). */
  .stacked {
    flex-direction: column;
    align-items: flex-start;
  }

  .partner {
    display: inline-flex;
    flex-wrap: wrap;
    gap: 0 var(--space-2);
  }

  .partner-name,
  .suggestion-name {
    font-family: var(--font-tree);
    font-weight: var(--tree-name-weight);
  }

  .other-line {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-3);
    font-weight: var(--font-weight-strong);
  }

  .names {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 14rem), 1fr));
    /* Each name keeps its own height: a hint under one box must not
       stretch the other box beside it (the two boxes stay level). */
    align-items: start;
    gap: var(--space-4);
  }

  .hint {
    line-height: var(--leading-tight);
  }

  .preview-row {
    display: grid;
    gap: var(--space-2);
    margin-top: calc(-1 * var(--space-3));
  }

  .preview {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0 var(--space-2);
  }

  .preview-name {
    font-family: var(--font-tree);
    font-size: var(--text-heading);
    font-weight: var(--font-weight-heading);
    overflow-wrap: anywhere;
  }

  /* Only there to keep what is sent as it is (`disabled`): no box of its own. */
  .lock {
    display: contents;
  }

  .locked {
    flex: 1 1 100%;
  }

  /* "Már szerepel a családfán – ő az?": a straw card with a green frame. */
  .suggestions,
  .notice,
  .ask {
    display: grid;
    gap: var(--space-3);
    padding: var(--space-4);
    border: var(--border-width) solid var(--color-action);
    border-radius: var(--radius-panel);
    background: var(--color-surface-strong);
  }

  .suggestions ul {
    display: grid;
    gap: var(--space-5);
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .suggestion {
    display: grid;
    gap: var(--space-3);
  }

  .who {
    display: flex;
    align-items: center;
    gap: var(--space-3);
  }

  .who p {
    display: grid;
    min-width: 0;
    line-height: var(--leading-tight);
  }

  .years {
    white-space: nowrap;
  }

  .choice {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-3);
  }

  /* What went wrong, just above the row of Mentés (part of the same strip). */
  .foot-message {
    flex: 0 0 auto;
    padding: var(--space-3) var(--pad-card) 0;
    border-top: var(--border-width-rule) solid var(--color-border);
    background: var(--color-surface);
    box-shadow: var(--shadow-raised);
  }

  .end[data-after-message='true'] {
    border-top: 0;
    box-shadow: none;
  }

  .found {
    display: grid;
    gap: var(--space-4);
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .end {
    display: grid;
    flex: 0 0 auto;
    z-index: 1;
    gap: var(--space-3);
    padding: var(--space-3) var(--pad-card);
    border-top: var(--border-width-rule) solid var(--color-border);
    background: var(--color-surface);
    box-shadow: var(--shadow-raised);
  }

  /* Wide enough for "Mentés folyamatban…", never wider than the row. */
  .save {
    min-width: min(12rem, 100%);
  }

  .ask {
    border-color: var(--color-danger);
    background: var(--color-surface);
  }

  /* A short window (a phone with its keyboard open, a PC zoomed to 200 %
     or more): the page scrolls as a whole, as the bars do (they stop
     being fixed under 500 px of height), and the row of Mentés and Mégse scrolls with it, after the last
     field. Nothing sticks over the form there: the box being typed in and
     the words of what is wrong with it always have the whole window
     (WCAG 1.4.10 and 2.4.11). Mentés is the last stop of Tab, and Enter in
     a box sends the form. */
  @media (max-height: 500px) {
    .body {
      overflow: visible;
    }

    .foot-message,
    .end {
      box-shadow: none;
    }

    .foot-message {
      padding-bottom: var(--space-3);
    }

    .end[data-after-message='true'] {
      border-top: var(--border-width-rule) solid var(--color-border);
    }
  }
</style>
