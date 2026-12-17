<script lang="ts">
  // Megtekintő / Szerkesztő / Adminisztrátor, each explained in one
  // sentence under its name, as whole-box radio buttons.
  import type { Role } from '../../lib/api';
  import { t, type Lang } from '../../lib/i18n';
  import { ROLES, roleLead, roleName } from '../../lib/admin/words';

  interface Props {
    lang: Lang;
    role: Role;
    disabled?: boolean;
  }

  let { lang, role = $bindable(), disabled = false }: Props = $props();
</script>

<fieldset class="d-field adm-choice" data-field="role" {disabled}>
  <legend>{t(lang, 'admin.role.legend')}</legend>
  {#each ROLES as option (option)}
    <label class="d-option" data-role-option={option}>
      <input type="radio" name="account-role" value={option} bind:group={role} />
      <span class="adm-choice-text">
        <span>{roleName(option, lang)}</span>
        <span>{roleLead(option, lang)}</span>
      </span>
    </label>
  {/each}
</fieldset>
