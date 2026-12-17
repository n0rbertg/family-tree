<script lang="ts">
  // "Új fiók és meghívó": whom the invite is for (name, role, language and
  // text size preset for the invite, e.g. parents: Magyar + A+), and who they
  // are in the tree. Saved, the page gives way to the share sheet of the new
  // invite (/admin/accounts/<id>/invite), whose link is shown only there and
  // only once.
  //
  // A press whose answer was lost (the connection broke, the site restarted)
  // may have made the account all the same. Pressing again must not make a
  // second one, so the page first looks: the accounts there were before the
  // press are known, and a new one of this name made by this administrator is
  // the one the press made. Found, its page opens and says that the link was
  // lost and "Új meghívó" gives a new one; not found, the press is sent again.
  import type { Role, TextSize } from '../../lib/api';
  import { t, type Lang, type MessageKey } from '../../lib/i18n';
  import { inApp } from '../../lib/links';
  import type { Failure } from '../../lib/messages';
  import { adminContext, attempt } from '../../lib/admin/context.svelte';
  import type { AdminAccount } from '../../lib/admin/api';
  import { adminFailureText } from '../../lib/admin/words';
  import AccountFields from '../../components/admin/AccountFields.svelte';
  import RoleChoice from '../../components/admin/RoleChoice.svelte';

  const ctx = adminContext();
  const lang = $derived(ctx.lang);

  let name = $state('');
  let role = $state<Role>('editor');
  let accountLang = $state<Lang>('hu');
  let textSize = $state<TextSize>('normal');
  let person = $state<string | null>(null);
  let busy = $state(false);
  let fail = $state<Failure | null>(null);
  let errors = $state<Partial<Record<'name' | 'person', string>>>({});
  /** What a lost answer leaves the page to say (made or not, or not known). */
  let lostNote = $state<MessageKey | null>(null);

  /** A press whose answer was lost: the name sent, and the accounts there were before it. */
  interface Lost {
    name: string;
    before: ReadonlySet<string> | null;
    at: number;
  }
  let lost: Lost | null = null;

  /** Codes after which the press may have gone through all the same. */
  const answerLost = (code: string): boolean =>
    code === 'network' || code === 'unavailable' || code === 'internal';

  /** The accounts there are now; null when they cannot be read (or the password prompt was given up). */
  async function accountsNow(): Promise<AdminAccount[] | null> {
    const outcome = await attempt(ctx.state, () => ctx.api.accounts());
    return outcome.done ? outcome.value.accounts : null;
  }

  /** The account a lost press made, if it made one; null when the accounts cannot be read. */
  async function madeBy(press: Lost): Promise<AdminAccount | 'none' | null> {
    const accounts = await accountsNow();
    if (accounts === null) return null;
    const made = accounts.find(
      (account) =>
        account.name === press.name &&
        account.createdBy === ctx.me.account.id &&
        (press.before === null
          ? Date.parse(account.created) >= press.at - 10 * 60 * 1000
          : !press.before.has(account.id)),
    );
    return made ?? 'none';
  }

  /** The lost press made it: its page, which says the link was lost. */
  function openMade(account: AdminAccount): void {
    lost = null;
    ctx.state.say([t(lang, 'admin.new.lost')]);
    ctx.go({ kind: 'account', id: account.id }, 'replace');
  }

  async function submit(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    if (busy) return;
    fail = null;
    errors = {};
    const typed = name.trim();
    if (typed === '') {
      errors = { name: t(lang, 'admin.error.input.name') };
      document.getElementById('account-name')?.focus();
      return;
    }
    busy = true;
    lostNote = null;
    const again = lost !== null && lost.name === typed ? lost : null;
    // An earlier press of this name may have made it: looked at first.
    if (again !== null) {
      const made = await madeBy(again);
      if (made === null) {
        busy = false;
        lostNote = 'admin.new.unknown';
        return;
      }
      if (made !== 'none') {
        busy = false;
        openMade(made);
        return;
      }
    }
    const before =
      again !== null
        ? again.before
        : await accountsNow().then((accounts) =>
            accounts === null ? null : new Set(accounts.map((account) => account.id)),
          );
    const sentAt = Date.now();
    const outcome = await attempt(ctx.state, () =>
      ctx.api.createAccount({
        name: typed,
        role,
        lang: accountLang,
        textSize,
        ...(person === null ? {} : { person }),
      }),
    );
    if (!outcome.done && outcome.failure !== null && answerLost(outcome.failure.code)) {
      const press: Lost = { name: typed, before, at: sentAt };
      lost = press;
      const made = await madeBy(press);
      busy = false;
      if (made !== null && made !== 'none') {
        openMade(made);
        return;
      }
      lostNote = made === null ? 'admin.new.unknown' : 'admin.new.notMade';
      return;
    }
    busy = false;
    if (outcome.done) {
      lost = null;
      const { account, invite } = outcome.value;
      ctx.state.showInvite(account, invite);
      ctx.go({ kind: 'accountInvite', id: account.id }, 'replace');
      return;
    }
    const failure = outcome.failure;
    if (failure === null) return;
    if (failure.code === 'person-taken' || failure.field === 'person') {
      errors = { person: adminFailureText(lang, failure) };
    } else if (failure.field === 'name') {
      errors = { name: adminFailureText(lang, failure) };
      document.getElementById('account-name')?.focus();
    } else {
      fail = failure;
    }
  }
</script>

<h1 tabindex="-1">{t(lang, 'admin.new.title')}</h1>
<p class="adm-lead">{t(lang, 'admin.new.lead')}</p>

<form class="adm-form" onsubmit={submit} novalidate data-form="new-account">
  <AccountFields
    {lang}
    index={ctx.index}
    bind:name
    bind:accountLang
    bind:textSize
    bind:person
    disabled={busy}
    {errors}
  />
  <RoleChoice {lang} bind:role disabled={busy} />
  {#if fail}
    <p class="adm-error" role="alert">{adminFailureText(lang, fail)}</p>
  {:else if lostNote}
    <p class="adm-error" role="alert" data-lost-answer>{t(lang, lostNote)}</p>
  {/if}
  <div class="adm-actions">
    <button type="submit" class="d-btn d-btn-primary" disabled={busy} data-action="save">
      {t(lang, busy ? 'admin.saving' : 'admin.new.save')}
    </button>
    <a
      class="d-btn d-btn-quiet"
      href={ctx.href({ kind: 'accounts' })}
      onclick={inApp(() => ctx.go({ kind: 'accounts' }))}
    >
      {t(lang, 'common.cancel')}
    </a>
  </div>
</form>
