<script lang="ts">
  // The fields of an account that the new-account form and "Adatok
  // módosítása" share: name, language, text size, and who the account is in
  // the tree. Labels above the fields, whole-box radio buttons, a message
  // beside the field the server refused (as on every form of the site).
  import FieldFail from './FieldFail.svelte';
  import type { TextSize } from '../../lib/api';
  import { LANGS, t, type Lang } from '../../lib/i18n';
  import type { TreeIndex } from '../../lib/tree/model';
  import PersonPicker from './PersonPicker.svelte';

  interface Props {
    lang: Lang;
    index: TreeIndex;
    name: string;
    accountLang: Lang;
    textSize: TextSize;
    person: string | null;
    disabled?: boolean;
    /** Messages of refused fields, by field (name, person). */
    errors?: Partial<Record<'name' | 'person', string>>;
  }

  let {
    lang,
    index,
    name = $bindable(),
    accountLang = $bindable(),
    textSize = $bindable(),
    person = $bindable(),
    disabled = false,
    errors = {},
  }: Props = $props();
</script>

<div class="d-field" data-field="name">
  <label for="account-name">{t(lang, 'admin.field.name')}</label>
  <p class="adm-hint" id="account-name-hint">{t(lang, 'admin.field.name.hint')}</p>
  <input
    id="account-name"
    class="d-input"
    autocomplete="off"
    autocapitalize="words"
    spellcheck="false"
    maxlength="60"
    {disabled}
    bind:value={name}
    aria-describedby={errors.name ? 'account-name-hint account-name-error' : 'account-name-hint'}
    aria-invalid={errors.name ? 'true' : undefined}
  />
  {#if errors.name}
    <FieldFail id="account-name-error" text={errors.name} />
  {/if}
</div>

<fieldset class="d-field" data-field="lang" {disabled}>
  <legend>{t(lang, 'admin.field.lang')}</legend>
  <p class="adm-hint">{t(lang, 'admin.field.lang.hint')}</p>
  <div class="d-options">
    {#each LANGS as option (option)}
      <label class="d-option" lang={option}>
        <input type="radio" name="account-lang" value={option} bind:group={accountLang} />
        <span>{t(option, option === 'hu' ? 'lang.hu' : 'lang.en')}</span>
      </label>
    {/each}
  </div>
</fieldset>

<fieldset class="d-field" data-field="textSize" {disabled}>
  <legend>{t(lang, 'admin.field.textSize')}</legend>
  <p class="adm-hint">{t(lang, 'admin.field.textSize.hint')}</p>
  <div class="d-options">
    <label class="d-option">
      <input type="radio" name="account-size" value="normal" bind:group={textSize} />
      <span>{t(lang, 'admin.size.normal')}</span>
    </label>
    <label class="d-option">
      <input type="radio" name="account-size" value="large" bind:group={textSize} />
      <span>{t(lang, 'admin.size.large')}</span>
    </label>
  </div>
</fieldset>

<PersonPicker {lang} {index} bind:value={person} {disabled} error={errors.person ?? null} />
