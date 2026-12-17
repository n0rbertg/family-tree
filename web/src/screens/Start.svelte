<script lang="ts">
  import type { Facts } from '../lib/api';
  import type { AppState } from '../lib/app.svelte';
  import { t } from '../lib/i18n';
  import { hasSlash } from '../lib/edit/form';
  import { failureText, type Failure } from '../lib/messages';
  import { birthYear } from '../lib/start';

  // An administrator and an empty tree: "start with yourself" creates the
  // first person and links it to the account. Loading a file from another
  // program comes with the admin area; whoever wants that skips this step.
  let { app, onimport }: { app: AppState; onimport?: () => void } = $props();

  let surname = $state('');
  let given = $state('');
  let sex = $state<'M' | 'F' | ''>('');
  let year = $state('');
  let adminPassword = $state('');
  let fail = $state<Failure | null>(null);
  let wrong = $state<'name' | 'year' | null>(null);

  // Surname first in Hungarian, given name first in English.
  const nameOrder = $derived(
    app.lang === 'hu' ? (['surname', 'given'] as const) : (['given', 'surname'] as const),
  );
  // The admin window closes 30 minutes after the password was entered.
  const needsPassword = $derived(app.me !== null && !app.me.stepUp.active);
  // The server writes "/" in a name as a space (GEDCOM's surname mark): said
  // while it is typed, as on the edit and add forms.
  const slash = $derived(hasSlash(surname, given));
  const nameHint = $derived(slash ? 'start-name-slash' : undefined);

  async function submit(event: SubmitEvent) {
    event.preventDefault();
    fail = null;
    wrong = null;
    if (surname.trim() === '' && given.trim() === '') {
      wrong = 'name';
      return;
    }
    const born = birthYear(year);
    if (born === null) {
      wrong = 'year';
      return;
    }
    const facts: Facts = { surname: surname.trim(), given: given.trim() };
    if (sex !== '') facts.sex = sex;
    if (born !== 0) facts.birth = { y: born };
    const result = await app.startTree(facts, needsPassword ? adminPassword : null);
    // A closed admin window is not an error to show: the password field appears.
    fail = result?.code === 'step-up-required' ? null : result;
    if (result !== null) adminPassword = '';
  }
</script>

<form onsubmit={submit} novalidate>
  <h1 tabindex="-1">{t(app.lang, 'start.title')}</h1>
  <p class="lead">{t(app.lang, 'start.lead')}</p>

  {#each nameOrder as part (part)}
    <div class="field">
      {#if part === 'surname'}
        <label for="start-surname">{t(app.lang, 'start.surname')}</label>
        <input
          id="start-surname"
          class="input"
          type="text"
          bind:value={surname}
          maxlength="60"
          autocomplete="family-name"
          aria-describedby={nameHint}
        />
      {:else}
        <label for="start-given">{t(app.lang, 'start.given')}</label>
        <input
          id="start-given"
          class="input"
          type="text"
          bind:value={given}
          maxlength="60"
          autocomplete="given-name"
          aria-describedby={nameHint}
        />
      {/if}
    </div>
  {/each}
  {#if slash}
    <p class="quiet hint" id="start-name-slash" role="status" data-hint="slash">
      {t(app.lang, 'edit.name.slash')}
    </p>
  {/if}
  {#if wrong === 'name'}
    <p class="error" role="alert">{t(app.lang, 'start.needName')}</p>
  {/if}

  <fieldset class="field">
    <legend>{t(app.lang, 'start.sex')}</legend>
    <div class="options">
      <label class="option">
        <input type="radio" name="start-sex" value="M" bind:group={sex} />
        <span>{t(app.lang, 'start.sex.male')}</span>
      </label>
      <label class="option">
        <input type="radio" name="start-sex" value="F" bind:group={sex} />
        <span>{t(app.lang, 'start.sex.female')}</span>
      </label>
    </div>
  </fieldset>

  <div class="field">
    <label for="start-year">
      {t(app.lang, 'start.birthYear')}
      <span class="quiet optional">({t(app.lang, 'start.optional')})</span>
    </label>
    <input
      id="start-year"
      class="input input-short"
      type="text"
      inputmode="numeric"
      maxlength="4"
      bind:value={year}
      autocomplete="bday-year"
    />
  </div>
  {#if wrong === 'year'}
    <p class="error" role="alert">{t(app.lang, 'start.badYear')}</p>
  {/if}

  {#if needsPassword}
    <div class="field">
      <label for="start-password">{t(app.lang, 'start.adminPassword')}</label>
      <input
        id="start-password"
        class="input"
        type="password"
        bind:value={adminPassword}
        autocomplete="current-password"
        aria-describedby="start-password-hint"
      />
      <p id="start-password-hint" class="quiet hint">{t(app.lang, 'start.adminPassword.hint')}</p>
    </div>
  {/if}

  {#if fail}
    <p class="error" role="alert">{failureText(app.lang, fail)}</p>
  {/if}

  <div class="actions">
    <button type="submit" class="btn btn-primary" disabled={app.busy}>
      {t(app.lang, 'start.save')}
    </button>
  </div>
</form>

<div class="section">
  <p>{t(app.lang, 'start.import')}</p>
  <div class="actions">
    {#if onimport}
      <button type="button" class="btn" disabled={app.busy} onclick={onimport} data-action="import">
        {t(app.lang, 'start.importButton')}
      </button>
    {/if}
    <button type="button" class="btn" disabled={app.busy} onclick={() => app.skipStart()}>
      {t(app.lang, 'start.later')}
    </button>
  </div>
</div>

<style>
  .optional {
    font-weight: 400;
  }

  .hint {
    margin: 0;
  }
</style>
