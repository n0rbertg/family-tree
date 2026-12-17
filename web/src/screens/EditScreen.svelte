<script lang="ts">
  // "Adatok módosítása": one person's own data at /person/<id>/edit:
  // surname and given name in
  // the order of the language with the name as it will be shown, married
  // name, sex, birth (year, month, day, how exact, place), living or
  // deceased (deceased opens the death's date and place; a deceased person
  // may have no date), note; Mentés and Mégse in a row that stays at the
  // bottom of the window; and, where the rules allow it, deleting the person.
  //
  // Nothing typed is lost unasked:
  //   - every change is kept as a draft of this browser at once (lib/drafts),
  //     so a reload, the browser's Back, a sign-in in between or a failed
  //     save leave it in place; opening the form again brings it back, and a
  //     draft made before somebody else changed the person is offered, not
  //     applied (both are said in words);
  //   - Mégse, "Bezárás" on a phone and Escape ask before they drop changed
  //     text; unchanged, they simply leave;
  //   - a refused save keeps every field as it was and says why, beside the
  //     field when the server named one; "somebody changed the tree
  //     meanwhile" (409) also says what changed for this person, takes the
  //     other person's change into every part the family did not touch, and
  //     the next press of Mentés goes against the new state.
  import { onDestroy, tick, untrack } from 'svelte';
  import AlertIcon from '../components/icons/AlertIcon.svelte';
  import DeleteIcon from '../components/icons/DeleteIcon.svelte';
  import DateFields from '../components/form/DateFields.svelte';
  import FieldError from '../components/form/FieldError.svelte';
  import { errorCode, type Api, type Facts, type PersonDetails } from '../lib/api';
  import type { AppState } from '../lib/app.svelte';
  import type { Changes } from '../lib/change.svelte';
  import { DAGGER } from '../lib/dates';
  import { clearance, revealWithMessage } from '../lib/focus-clear';
  import type { Drafts } from '../lib/drafts';
  import {
    changedByOthers,
    copyForm,
    factsToSend,
    formFromPerson,
    formsEqual,
    hasSlash,
    isFieldName,
    isPersonForm,
    previewName,
    rebase,
    savedAlready,
    staleSentence,
    today,
    validate,
    type FieldErrors,
    type FieldName,
    type PersonForm,
  } from '../lib/edit/form';
  import { format, t, type Lang } from '../lib/i18n';
  import { changeFailureText, isRetryable, type Failure } from '../lib/messages';
  import type { TreeIndex } from '../lib/tree/model';
  import { fullName } from '../lib/tree/names';

  interface Props {
    api: Pick<Api, 'person' | 'editPerson' | 'deletePerson'>;
    app: AppState;
    changes: Changes;
    drafts: Drafts;
    index: TreeIndex;
    personId: string;
    lang: Lang;
    phone: boolean;
    /**
     * The form is done: saved, left unchanged or with its changes dropped
     * on purpose ('left'), or the person was deleted.
     */
    onleave: (why: 'saved' | 'left' | 'deleted') => void;
  }

  let { api, app, changes, drafts, index, personId, lang, phone, onleave }: Props = $props();
  const id = $props.id();
  const FORM = 'edit';

  const person = $derived(index.persons.get(personId));
  const name = $derived(person ? fullName(person, lang) || t(lang, 'tree.unknownName') : '');
  const account = $derived(app.me?.account.id ?? '');
  const now = today();

  type Stage = 'loading' | 'ready' | 'failed' | 'gone';
  let stage = $state<Stage>('loading');
  let details = $state.raw<PersonDetails | null>(null);
  /** The person as the form was read (what "changed" is measured against). */
  let base = $state.raw<PersonForm | null>(null);
  let form = $state<PersonForm>(emptyForm());
  /** Drafts are written only once the form shows what the family typed (not while a draft is on offer). */
  let keeping = $state(false);
  /** A draft was put back into the form as it was left. */
  let restored = $state(false);
  /** A draft made before somebody else changed the person, waiting for a choice. */
  let offer = $state.raw<{ base: PersonForm; fields: PersonForm } | null>(null);
  /** Mentés was pressed once: from then on the messages follow the typing. */
  let tried = $state(false);
  let serverErrors = $state<FieldErrors>({});
  let failure = $state<Failure | null>(null);
  /** 409: what changed for this person meanwhile (null: no such notice). */
  let stale = $state<FieldName[] | null>(null);
  let asking = $state(false);
  let deleting = $state(false);
  let password = $state('');
  let deleteFailure = $state<Failure | null>(null);
  /** "Igen, törlöm" without the admin password: the box says so. */
  let passwordMissing = $state(false);
  let leaving = false;

  function emptyForm(): PersonForm {
    return {
      surname: '',
      given: '',
      marriedName: '',
      sex: 'U',
      birth: { year: '', month: '', day: '', qualifier: 'exact', text: '' },
      birthPlace: '',
      deceased: false,
      death: { year: '', month: '', day: '', qualifier: 'exact', text: '' },
      deathPlace: '',
      note: '',
    };
  }

  const nameOrder = $derived(
    lang === 'hu' ? (['surname', 'given'] as const) : (['given', 'surname'] as const),
  );
  const preview = $derived(previewName(form, lang));
  const changed = $derived(base !== null && !formsEqual(form, base));
  const errors = $derived<FieldErrors>(
    tried ? { ...validate(form, now, lang), ...serverErrors } : serverErrors,
  );
  const errorCount = $derived(Object.keys(errors).length);
  const canDelete = $derived(details?.canDelete === true && !app.readOnly);
  /** The change this form sends (lib/change.svelte.ts, `change`). */
  const KEY = $derived(`edit:${personId}`);
  /**
   * A save whose answer did not come: the next press sends it again as it
   * was, so the fields keep what was sent until then; and while a change is
   * on its way, what it sends is what the fields show.
   */
  const pending = $derived(changes.isOpen(KEY));
  const locked = $derived(pending || changes.busy);
  // A save whose answer may not have come is kept with the draft in this
  // browser (lib/change.svelte.ts, `resume`): after a reload or the next
  // sign-in it is open again, and "Próbálja újra" sends it as it was. It
  // stays only while the draft it was sent from comes back (see load).
  untrack(() =>
    changes.resume<Facts>(KEY, (at, facts) => api.editPerson(personId, at.rev, facts, at.request)),
  );
  const needsPassword = $derived(app.me?.account.role === 'admin' && app.me.stepUp.active !== true);

  async function load(): Promise<void> {
    stage = 'loading';
    let answer: PersonDetails;
    try {
      answer = await api.person(personId);
    } catch (error) {
      const code = errorCode(error);
      if (code === 'not-signed-in') app.endSession();
      if (code === 'not-found') gone();
      else stage = 'failed';
      return;
    }
    const fresh = formFromPerson(answer.person, person?.deceased ?? false);
    details = answer;
    base = fresh;
    const draft = account === '' ? null : drafts.load<PersonForm>(account, FORM, personId);
    if (draft && isPersonForm(draft.fields) && isPersonForm(draft.base)) {
      if (savedAlready(draft.fields, fresh, now)) {
        // What was typed is what is stored now (after the server's own
        // tidying, such as a trailing blank): nothing left to keep, nor to
        // send again (a save without an answer was made).
        drafts.discard(account, FORM, personId);
        changes.forget(KEY);
        start(fresh);
      } else if (formsEqual(draft.base, fresh)) {
        start(draft.fields);
        restored = true;
      } else {
        form = copyForm(fresh);
        offer = { base: draft.base, fields: draft.fields };
      }
    } else {
      if (draft) drafts.discard(account, FORM, personId);
      // Without the text it was sent from, a save kept from before is not
      // shown as waiting: the form opens as the tree has the person.
      changes.forget(KEY);
      start(fresh);
    }
    stage = 'ready';
  }

  function start(fields: PersonForm): void {
    form = copyForm(fields);
    keeping = true;
  }

  void load();

  // Every change is kept at once: a reload, the browser's Back or a sign-in
  // in between finds it again.
  $effect(() => {
    if (!keeping || base === null || account === '') return;
    const fields = $state.snapshot(form) as PersonForm;
    if (leaving) return;
    if (formsEqual(fields, base)) drafts.discard(account, FORM, personId);
    else drafts.save(account, FORM, personId, base, fields);
  });

  // A field the server refused says so until it is changed.
  let refusedValue = '';
  $effect(() => {
    const field = Object.keys(serverErrors)[0] as FieldName | undefined;
    if (field === undefined) return;
    const value = JSON.stringify(partOf($state.snapshot(form) as PersonForm, field));
    if (refusedValue === '') refusedValue = value;
    else if (value !== refusedValue) {
      serverErrors = {};
      refusedValue = '';
    }
  });

  function partOf(fields: PersonForm, field: FieldName): unknown {
    switch (field) {
      case 'name':
        return [fields.given, fields.surname];
      case 'death':
        return [fields.deceased, fields.death];
      case 'deathPlace':
        return [fields.deceased, fields.deathPlace];
      default:
        return fields[field];
    }
  }

  onDestroy(() => {
    leaving = true;
  });

  function useDraft(mine: boolean): void {
    if (offer === null || base === null) return;
    if (mine) start(rebase(offer.fields, offer.base, base));
    else {
      drafts.discard(account, FORM, personId);
      // The text is dropped on purpose: a save of it that got no answer is
      // not sent again either (the tree shows whether it was made).
      changes.forget(KEY);
      start(base);
    }
    offer = null;
    void focusHeading();
  }

  function dropRestored(): void {
    if (base === null) return;
    drafts.discard(account, FORM, personId);
    changes.forget(KEY);
    form = copyForm(base);
    restored = false;
    void focusHeading();
  }

  async function focusHeading(): Promise<void> {
    await tick();
    document.getElementById(`${id}-title`)?.focus();
  }

  /** The first field with a message gets the keyboard (and the eye). */
  async function focusFirstError(): Promise<void> {
    await tick();
    const order: FieldName[] = [
      ...nameOrder,
      'name',
      'marriedName',
      'sex',
      'birth',
      'birthPlace',
      'death',
      'deathPlace',
      'note',
    ];
    const first = order.find((field) => errors[field] !== undefined);
    if (first === undefined) return;
    const holder = document.querySelector<HTMLElement>(
      `[data-form="${id}"] [data-field="${first}"]`,
    );
    const box = holder?.querySelector<HTMLElement>(
      'input:not([type="radio"]), select, textarea, input',
    );
    if (!box) return;
    box.focus();
    // The words of what is wrong are in view with the box.
    revealWithMessage(box, holder?.querySelector('.field-error') ?? null);
  }

  async function submit(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    if (changes.busy || details === null || base === null || offer !== null) return;
    failure = null;
    if (pending) {
      // "Próbálja újra": the save whose answer did not come goes again
      // exactly as it was sent (lib/change.svelte.ts, `retry`), not rebuilt
      // from the fields and the person as read now.
      keepFocusOnSave();
      const again = await changes.retry(KEY);
      if (again === null) return;
      if (again.ok) {
        stale = null;
        finish('saved');
        return;
      }
      await refused(again.failure);
      return;
    }
    tried = true;
    if (Object.keys(validate(form, now, lang)).length > 0) {
      await focusFirstError();
      return;
    }
    const facts = factsToSend(form, base, now);
    if (Object.keys(facts).length === 0) {
      // Nothing to save: the form simply closes.
      finish('left');
      return;
    }
    // The fields are kept as they are sent: a box with the focus (Enter
    // sends the form) hands it to Mentés first.
    keepFocusOnSave();
    // Sent so that pressing again after a lost answer cannot save twice
    // (lib/change.svelte.ts, `change`).
    const outcome = await changes.change(
      KEY,
      details.rev,
      facts,
      (at) => api.editPerson(personId, at.rev, facts, at.request),
      'saved',
      // The name as it is after the save ("Mentve: Kovács Jenő adatai.").
      preview || name,
    );
    if (outcome === null) return;
    if (outcome.ok) {
      stale = null;
      finish('saved');
      return;
    }
    await refused(outcome.failure);
  }

  /** The fields are about to be kept as they are: the focus goes from a box to Mentés. */
  function keepFocusOnSave(): void {
    const active = document.activeElement;
    const fields = document.querySelector(`[data-form="${id}"] .fields`);
    if (active instanceof HTMLElement && fields?.contains(active)) {
      document.querySelector<HTMLElement>(`[data-form="${id}"] [data-action="save"]`)?.focus();
    }
  }

  async function refused(fail: Failure): Promise<void> {
    switch (fail.code) {
      case 'not-signed-in':
        // The app shows its signed-out screen; the draft waits for the next sign-in.
        return;
      case 'stale-revision':
        await reread();
        return;
      case 'invalid-input':
        if (isFieldName(fail.field)) {
          serverErrors = { [fail.field]: { key: 'edit.error.server' } };
          await focusFirstError();
          return;
        }
        break;
      case 'not-found':
        gone();
        return;
    }
    failure = fail;
  }

  /**
   * The person is no longer in the tree (deleted meanwhile): the form says
   * that what was typed cannot be saved; a draft for nobody is not kept.
   */
  function gone(): void {
    stage = 'gone';
    keeping = false;
    if (account !== '') drafts.discard(account, FORM, personId);
    changes.forget(KEY);
  }

  /** After 409: the person as they are now; what the family typed stays on top of it. */
  async function reread(): Promise<void> {
    let answer: PersonDetails;
    try {
      answer = await api.person(personId);
    } catch (error) {
      const code = errorCode(error);
      if (code === 'not-found') gone();
      else failure = { code, values: {} };
      return;
    }
    if (base === null) return;
    // The tree was replaced (an import, a restored state) and this id is
    // somebody else's now: what was typed is not put on that person.
    const before = details?.person.uid;
    if (before !== undefined && answer.person.uid !== undefined && answer.person.uid !== before) {
      gone();
      return;
    }
    const fresh = formFromPerson(answer.person, index.persons.get(personId)?.deceased ?? false);
    stale = changedByOthers(base, fresh, $state.snapshot(form) as PersonForm, now);
    form = rebase($state.snapshot(form) as PersonForm, base, fresh);
    details = answer;
    base = fresh;
    await tick();
    document.getElementById(`${id}-stale`)?.focus();
  }

  function finish(why: 'saved' | 'left' | 'deleted'): void {
    leaving = true;
    keeping = false;
    if (account !== '') drafts.discard(account, FORM, personId);
    // What was typed is dropped on purpose: a save that got no answer is
    // not sent again either (the tree shows whether it was made).
    if (why === 'left') changes.forget(KEY);
    onleave(why);
  }

  /** Mégse, "Bezárás" and Escape: unchanged, the form closes; changed, it asks first. */
  export function requestLeave(): void {
    if (stage === 'ready' && changed) {
      asking = true;
      void tick().then(() => document.getElementById(`${id}-ask`)?.focus());
      return;
    }
    leaving = true;
    // An unchanged form (or one still loading) has no draft worth keeping…
    // except one on offer, which stays for the next time.
    if (offer === null && account !== '' && stage === 'ready') {
      drafts.discard(account, FORM, personId);
      changes.forget(KEY);
    }
    onleave('left');
  }

  function keepEditing(): void {
    asking = false;
    void tick().then(() => document.getElementById(`${id}-cancel`)?.focus());
  }

  function openDelete(): void {
    deleting = true;
    deleteFailure = null;
    void tick().then(() => document.getElementById(`${id}-delete-question`)?.focus());
  }

  function closeDelete(): void {
    deleting = false;
    password = '';
    deleteFailure = null;
    void tick().then(() => document.getElementById(`${id}-delete`)?.focus());
  }

  async function confirmDelete(): Promise<void> {
    if (changes.busy || details === null) return;
    deleteFailure = null;
    passwordMissing = false;
    if (needsPassword) {
      if (password === '') {
        deleteFailure = { code: 'step-up-required', values: {} };
        passwordMissing = true;
        await tick();
        document.getElementById(`${id}-password`)?.focus();
        return;
      }
      const opened = await app.openAdminWindow(password);
      password = '';
      if (opened !== null) {
        deleteFailure = opened;
        return;
      }
    }
    const outcome = await changes.change(
      `delete:${personId}`,
      details.rev,
      null,
      (at) => api.deletePerson(personId, at.rev, at.request),
      'deleted',
      name,
    );
    if (outcome === null) return;
    if (outcome.ok) {
      finish('deleted');
      return;
    }
    const fail = outcome.failure;
    if (fail.code === 'step-up-required') app.noteAdminWindowClosed();
    if (fail.code === 'stale-revision') {
      // Somebody changed the tree meanwhile: the person as they are now, and press again.
      await reread();
    }
    if (fail.code === 'not-found') {
      gone();
      return;
    }
    deleteFailure = fail;
  }

  /**
   * The browser scrolls a focused field into the scrolling part of the form
   * only so far as it sees fit (a tall note box can stay half under the row
   * of Mentés); after it has, the part moves on until the field is wholly
   * in view, its focus ring included.
   */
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

  const describe = (field: FieldName, hint = false): string | undefined =>
    [hint ? `${id}-${field}-hint` : '', errors[field] ? `${id}-${field}-error` : '']
      .filter(Boolean)
      .join(' ') || undefined;
  const invalid = (field: FieldName): 'true' | undefined =>
    errors[field] !== undefined ? 'true' : undefined;
  /** The name boxes: the sentence under the pair, and a message beside either. */
  const describeName = (field: 'surname' | 'given'): string =>
    [
      `${id}-name-hint`,
      hasSlash(form.surname, form.given) ? `${id}-name-slash` : '',
      errors[field] ? `${id}-${field}-error` : '',
      errors.name ? `${id}-name-error` : '',
    ]
      .filter(Boolean)
      .join(' ');

  /** Escape, on a wide screen as on a phone: the same as Mégse. */
  function keydown(event: KeyboardEvent): void {
    if (event.key !== 'Escape' || event.defaultPrevented) return;
    event.preventDefault();
    requestLeave();
  }

  const summary = $derived(
    tried && errorCount > 0
      ? 'errors'
      : failure
        ? 'failure'
        : pending && !changes.busy
          ? 'pending'
          : null,
  );
</script>

<!-- Escape anywhere in the form is Mégse (keydown bubbles up from the fields). -->
<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<form
  class="edit"
  data-form={id}
  data-edit={personId}
  data-stage={stage}
  data-phone={phone}
  novalidate
  onsubmit={submit}
  onkeydown={keydown}
>
  <div class="body" onfocusin={keepInView}>
    <header class="head">
      <h1 id="{id}-title" class="title" tabindex="-1">{t(lang, 'edit.title')}</h1>
      {#if name !== ''}<p class="lead">{format(lang, 'edit.of', { name })}</p>{/if}
    </header>

    {#if stage === 'loading'}
      <p class="soft" role="status">{t(lang, 'edit.loading')}</p>
    {:else if stage === 'failed'}
      <div class="d-message" data-kind="error" role="alert">
        <span class="d-message-text"><AlertIcon /><span>{t(lang, 'edit.loadFailed')}</span></span>
        <button type="button" class="d-btn d-btn-primary" onclick={load}>
          {t(lang, 'common.retry')}
        </button>
      </div>
    {:else if stage === 'gone'}
      <p class="d-message" data-kind="error" role="alert">
        <span class="d-message-text">
          <AlertIcon /><span>{t(lang, 'change.error.notFound')}</span>
        </span>
      </p>
    {:else}
      {#if offer}
        <section class="notice" data-draft="older" aria-labelledby="{id}-offer">
          <p id="{id}-offer">{t(lang, 'edit.draft.older')}</p>
          <div class="choice">
            <button type="button" class="d-btn" onclick={() => useDraft(true)}>
              {t(lang, 'edit.draft.useMine')}
            </button>
            <button type="button" class="d-btn d-btn-quiet" onclick={() => useDraft(false)}>
              {t(lang, 'edit.draft.useNew')}
            </button>
          </div>
        </section>
      {:else if restored}
        <section class="notice" data-draft="restored" role="status">
          <p>{t(lang, 'edit.draft.restored')}</p>
          <div class="choice">
            <button type="button" class="d-btn d-btn-quiet" onclick={dropRestored}>
              {t(lang, 'edit.draft.drop')}
            </button>
          </div>
        </section>
      {/if}

      {#if stale !== null}
        <div class="d-message stale" data-kind="error" id="{id}-stale" tabindex="-1" role="alert">
          <span class="d-message-text"><AlertIcon /><span>{t(lang, 'edit.stale')}</span></span>
          <span class="what-changed">{staleSentence(stale, lang)}</span>
        </div>
      {/if}

      <fieldset class="fields" disabled={offer !== null || locked}>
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
                  aria-describedby={describeName('surname')}
                  bind:value={form.surname}
                />
              {:else}
                <input
                  id="{id}-given"
                  class="d-input"
                  autocomplete="off"
                  autocapitalize="words"
                  spellcheck="false"
                  aria-invalid={invalid('given') ?? invalid('name')}
                  aria-describedby={describeName('given')}
                  bind:value={form.given}
                />
              {/if}
              <FieldError id="{id}-{part}-error" {lang} message={errors[part]} />
            </div>
          {/each}
        </div>
        <div class="preview-row" data-field="name">
          <p class="soft hint" id="{id}-name-hint">{t(lang, 'edit.name.hint')}</p>
          {#if hasSlash(form.surname, form.given)}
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

        <div class="d-field" data-field="marriedName">
          <label for="{id}-married">{t(lang, 'edit.marriedName')}</label>
          <p class="soft hint" id="{id}-marriedName-hint">{t(lang, 'edit.marriedName.hint')}</p>
          <input
            id="{id}-married"
            class="d-input"
            autocomplete="off"
            autocapitalize="words"
            spellcheck="false"
            aria-invalid={invalid('marriedName')}
            aria-describedby={[
              describe('marriedName', true),
              hasSlash(form.marriedName) ? `${id}-married-slash` : '',
            ]
              .filter(Boolean)
              .join(' ')}
            bind:value={form.marriedName}
          />
          {#if hasSlash(form.marriedName)}
            <p class="soft hint" id="{id}-married-slash" role="status" data-hint="slash">
              {t(lang, 'edit.name.slash')}
            </p>
          {/if}
          <FieldError id="{id}-marriedName-error" {lang} message={errors.marriedName} />
        </div>

        <fieldset class="group" data-field="sex" aria-describedby={describe('sex')}>
          <legend>{t(lang, 'edit.sex')}</legend>
          <div class="d-options">
            <label class="d-option">
              <input type="radio" name="{id}-sex" value="M" bind:group={form.sex} />
              <span>{t(lang, 'edit.sex.male')}</span>
            </label>
            <label class="d-option">
              <input type="radio" name="{id}-sex" value="F" bind:group={form.sex} />
              <span>{t(lang, 'edit.sex.female')}</span>
            </label>
            <label class="d-option">
              <input type="radio" name="{id}-sex" value="U" bind:group={form.sex} />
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
          bind:value={form.birth}
          error={errors.birth}
          {now}
        />
        <div class="d-field" data-field="birthPlace">
          <label for="{id}-birthPlace">{t(lang, 'edit.birthPlace')}</label>
          <input
            id="{id}-birthPlace"
            class="d-input"
            autocomplete="off"
            autocapitalize="words"
            spellcheck="false"
            aria-invalid={invalid('birthPlace')}
            aria-describedby={describe('birthPlace')}
            bind:value={form.birthPlace}
          />
          <FieldError id="{id}-birthPlace-error" {lang} message={errors.birthPlace} />
        </div>

        <fieldset class="group" data-field="living">
          <legend>{t(lang, 'edit.living')}</legend>
          <div class="d-options">
            <label class="d-option">
              <input type="radio" name="{id}-living" value={false} bind:group={form.deceased} />
              <span>{t(lang, 'edit.living.yes')}</span>
            </label>
            <label class="d-option">
              <input type="radio" name="{id}-living" value={true} bind:group={form.deceased} />
              <span>{t(lang, 'edit.living.no')}</span>
            </label>
          </div>
        </fieldset>

        {#if form.deceased}
          <DateFields
            {lang}
            name="death"
            legend={t(lang, 'edit.died')}
            hint={t(lang, 'edit.death.hint')}
            bind:value={form.death}
            error={errors.death}
            mark={DAGGER}
            {now}
          />
          <div class="d-field" data-field="deathPlace">
            <label for="{id}-deathPlace">{t(lang, 'edit.deathPlace')}</label>
            <input
              id="{id}-deathPlace"
              class="d-input"
              autocomplete="off"
              autocapitalize="words"
              spellcheck="false"
              aria-invalid={invalid('deathPlace')}
              aria-describedby={describe('deathPlace')}
              bind:value={form.deathPlace}
            />
            <FieldError id="{id}-deathPlace-error" {lang} message={errors.deathPlace} />
          </div>
        {/if}

        <div class="d-field" data-field="note">
          <label for="{id}-note">{t(lang, 'edit.note')}</label>
          <textarea
            id="{id}-note"
            class="d-input note"
            rows="4"
            aria-invalid={invalid('note')}
            aria-describedby={describe('note')}
            bind:value={form.note}></textarea>
          <FieldError id="{id}-note-error" {lang} message={errors.note} />
        </div>
      </fieldset>

      {#if canDelete}
        <section class="danger" aria-labelledby={deleting ? `${id}-delete-question` : undefined}>
          {#if !deleting}
            <button
              type="button"
              id="{id}-delete"
              class="d-btn d-btn-danger"
              onclick={openDelete}
              disabled={offer !== null}
            >
              <DeleteIcon /><span>{t(lang, 'delete.button')}</span>
            </button>
          {:else}
            <div class="confirm" data-confirm="delete">
              <p id="{id}-delete-question" class="question" tabindex="-1">
                {format(lang, 'delete.question', { name })}
              </p>
              <p>{t(lang, 'delete.lead')}</p>
              {#if needsPassword}
                <div class="d-field">
                  <label for="{id}-password">{t(lang, 'delete.password')}</label>
                  <p class="soft hint" id="{id}-password-hint">{t(lang, 'delete.password.hint')}</p>
                  <input
                    id="{id}-password"
                    class="d-input"
                    type="password"
                    autocomplete="current-password"
                    aria-invalid={passwordMissing ? 'true' : undefined}
                    aria-describedby={deleteFailure
                      ? `${id}-password-hint ${id}-delete-error`
                      : `${id}-password-hint`}
                    bind:value={password}
                    oninput={() => (passwordMissing = false)}
                  />
                </div>
              {/if}
              {#if deleteFailure}
                <p class="d-message" data-kind="error" role="alert" id="{id}-delete-error">
                  <span class="d-message-text">
                    <AlertIcon /><span>{changeFailureText(lang, deleteFailure)}</span>
                  </span>
                </p>
              {/if}
              <div class="choice">
                <button
                  type="button"
                  class="d-btn d-btn-danger"
                  aria-disabled={changes.busy ? 'true' : undefined}
                  onclick={confirmDelete}
                >
                  <DeleteIcon /><span>{t(lang, 'delete.confirm')}</span>
                </button>
                <button type="button" class="d-btn d-btn-quiet" onclick={closeDelete}>
                  {t(lang, 'delete.keep')}
                </button>
              </div>
            </div>
          {/if}
        </section>
      {/if}
    {/if}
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
        <!-- After a save whose answer did not come, the fields stay as they
             were sent until it is sent again (lib/change.svelte.ts). -->
        <div class="d-message summary" data-kind="error" role="alert">
          <span class="d-message-text" data-failure={failure?.code ?? 'pending'}>
            <AlertIcon /><span>
              {failure ? changeFailureText(lang, failure) : t(lang, 'change.pending')}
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
      {#if stage === 'ready' && app.readOnly}
        <!-- No Mentés while the tree is read-only: it says why instead; what
             was typed stays (and is kept as a draft) for later. -->
        <p class="read-only" data-read-only>{t(lang, 'edit.readOnly')}</p>
      {/if}
      <div class="choice">
        {#if stage === 'ready' && !app.readOnly}
          <button
            type="submit"
            class="d-btn d-btn-primary save"
            aria-disabled={changes.busy || offer !== null ? 'true' : undefined}
            data-action="save"
          >
            {t(
              lang,
              changes.busy
                ? 'edit.saving'
                : pending || (failure && isRetryable(failure.code))
                  ? 'common.retry'
                  : 'edit.save',
            )}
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
  /* The fields scroll inside; the row of Mentés stays below them, so that
     nothing passes under it (a field half hidden under a bar is a target
     that cannot be hit). */
  .edit {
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

  .edit p {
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

  /* Surname first, as the name is written in Hungarian. */
  .names {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 14rem), 1fr));
    /* Each name keeps its own height: a hint under one box must not
       stretch the other box beside it (the two boxes stay level). */
    align-items: start;
    gap: var(--space-4);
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

  .note {
    min-height: 8rem;
    resize: vertical;
  }

  .notice,
  .confirm,
  .ask {
    display: grid;
    gap: var(--space-3);
    padding: var(--space-4);
    border: var(--border-width) solid var(--color-action);
    border-radius: var(--radius-panel);
    background: var(--color-surface-strong);
  }

  .confirm {
    border-color: var(--color-danger);
    background: var(--color-surface);
  }

  .question {
    font-weight: var(--font-weight-strong);
  }

  .question:focus,
  .stale:focus {
    outline: none;
  }

  .what-changed,
  .locked {
    flex: 1 1 100%;
  }

  .choice {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-3);
  }

  .danger {
    display: grid;
    justify-items: start;
    padding-top: var(--space-4);
    border-top: var(--border-width-rule) solid var(--color-border);
  }

  .danger .confirm {
    justify-self: stretch;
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

  /* Mentés stays in reach, at the bottom of the window. */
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

  .read-only {
    font-weight: var(--font-weight-strong);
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

  .ask {
    border-color: var(--color-danger);
    background: var(--color-surface);
  }
</style>
