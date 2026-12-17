<script lang="ts">
  // One account (/admin/accounts/<id>): who it is, its role, its invite and
  // the devices signed in, in words; and what can be done with it. What is
  // hard to take back (ending an invite, signing devices out, disabling,
  // removing another administrator's password) asks first, saying what will
  // happen. An account cannot be deleted (the API has no such route: the
  // journal keeps naming who made each change); disabling is the way.
  import { onMount, tick } from 'svelte';
  import { ApiError } from '../../lib/api';
  import { format, t } from '../../lib/i18n';
  import { inApp } from '../../lib/links';
  import type { Failure } from '../../lib/messages';
  import type { AdminAccount, AdminDevice } from '../../lib/admin/api';
  import { Loaded, adminContext, attempt } from '../../lib/admin/context.svelte';
  import {
    accountStateText,
    agoText,
    counted,
    inviteText,
    inviteWorks,
    lastSeenText,
    roleLead,
    roleName,
  } from '../../lib/admin/words';
  import Confirm from '../../components/admin/Confirm.svelte';
  import Done from '../../components/admin/Done.svelte';
  import Problem from '../../components/admin/Problem.svelte';
  import DeleteIcon from '../../components/icons/DeleteIcon.svelte';
  import EditIcon from '../../components/icons/EditIcon.svelte';
  import LinkIcon from '../../components/icons/LinkIcon.svelte';
  import CheckIcon from '../../components/icons/CheckIcon.svelte';

  let { id }: { id: string } = $props();

  const ctx = adminContext();
  const lang = $derived(ctx.lang);
  const loaded = new Loaded(ctx.state, () => ctx.api.account(id));
  onMount(() => void loaded.load());

  const account = $derived(loaded.value?.account ?? null);
  const devices = $derived(loaded.value?.devices ?? []);
  const self = $derived(id === ctx.me.account.id);
  const now = new Date();

  type Asking =
    | { kind: 'endInvite' }
    | { kind: 'device'; device: AdminDevice }
    | { kind: 'all' }
    | { kind: 'disable' }
    | { kind: 'clear' };
  let asking = $state<Asking | null>(null);
  let busy = $state(false);
  // "Mentve." of the form this page was reached from.
  let done = $state<string[]>(ctx.state.take());
  let fail = $state<Failure | null>(null);

  /** Devices that "minden eszközön" signs out: on one's own account, all but this one. */
  const others = $derived(self ? devices.filter((device) => !device.current) : devices);

  function ask(next: Asking): void {
    asking = next;
    done = [];
    fail = null;
  }

  function put(next: AdminAccount): void {
    if (loaded.value) loaded.set({ ...loaded.value, account: next });
  }

  async function act<T>(run: () => Promise<T>, then: (value: T) => void | Promise<void>) {
    if (busy) return;
    busy = true;
    fail = null;
    const outcome = await attempt(ctx.state, run);
    busy = false;
    asking = null;
    if (outcome.done) await then(outcome.value);
    else fail = outcome.failure;
    await keepFocus();
  }

  /**
   * The button that was pressed is gone by now (its question closed, a
   * signed-out device left the list) or was switched off while the answer
   * was on its way: the focus goes to the account's name, the heading just
   * above the sentence that says what came of it, so that a keyboard or
   * screen reader user goes on from there, not from the top of the page.
   * Not onto the sentence itself: it is a live region and is read out as it
   * appears, and focusing it would have it read a second time. Focus that
   * is somewhere is left alone.
   */
  async function keepFocus(): Promise<void> {
    await tick();
    const active = document.activeElement;
    if (active !== null && active !== document.body && active.isConnected) return;
    document.querySelector<HTMLElement>('.adm-content h1')?.focus();
  }

  function endInvite(): Promise<void> {
    return act(
      () => ctx.api.endInvite(id),
      (answer) => {
        put(answer.account);
        done = [t(lang, 'admin.invite.endedNow')];
      },
    );
  }

  function signOut(device: AdminDevice): Promise<void> {
    return act(
      () => ctx.api.signOutDevice(id, device.id),
      async (answer) => {
        await loaded.load();
        done = [
          t(lang, 'admin.device.signedOut'),
          ...(answer.inviteEnded ? [t(lang, 'admin.device.inviteEnded')] : []),
        ];
      },
    );
  }

  function signOutAll(): Promise<void> {
    const targets = others;
    return act(
      async () => {
        let ended = false;
        for (const device of targets) {
          try {
            ended = (await ctx.api.signOutDevice(id, device.id)).inviteEnded || ended;
          } catch (error) {
            // A device that signed itself out meanwhile is already gone.
            if (!(error instanceof ApiError && error.code === 'not-found')) {
              throw error;
            }
          }
        }
        return ended;
      },
      async (ended) => {
        await loaded.load();
        done = [
          format(lang, 'admin.devices.signedOutAll', {
            devices: counted(lang, 'device', targets.length),
          }),
          ...(ended ? [t(lang, 'admin.device.inviteEnded')] : []),
        ];
      },
    );
  }

  function disable(): Promise<void> {
    return act(
      () => ctx.api.disable(id),
      async (answer) => {
        put(answer.account);
        await loaded.load();
        done = [t(lang, 'admin.disable.done')];
      },
    );
  }

  function enable(): Promise<void> {
    return act(
      () => ctx.api.enable(id),
      (answer) => {
        put(answer.account);
        done = [t(lang, 'admin.enable.done')];
      },
    );
  }

  function clearPassword(): Promise<void> {
    return act(
      () => ctx.api.clearPassword(id),
      (answer) => {
        ctx.state.showInvite(answer.account, answer.invite);
        ctx.go({ kind: 'accountInvite', id });
      },
    );
  }

  const sizeName = (size: 'normal' | 'large'): string =>
    t(lang, size === 'large' ? 'admin.size.large' : 'admin.size.normal');
</script>

{#if loaded.failure || loaded.cancelled}
  <h1 tabindex="-1">{t(lang, 'admin.section.accounts')}</h1>
  <Problem
    {lang}
    lead={t(lang, 'admin.account.failed')}
    failure={loaded.failure}
    cancelled={loaded.cancelled}
    onretry={() => void loaded.load()}
  />
{:else if account === null}
  <h1 tabindex="-1">{t(lang, 'admin.section.accounts')}</h1>
  <p role="status" class="adm-soft">{t(lang, 'common.loading')}</p>
{:else}
  <h1 tabindex="-1" class="name" data-account={account.id}>{account.name}</h1>
  <ul class="adm-facts" data-facts>
    <li data-role={account.role}>
      {format(lang, 'admin.account.role', { role: roleName(account.role, lang) })}
      <span class="adm-soft">– {roleLead(account.role, lang)}</span>
    </li>
    {#if account.disabled}
      <li><strong class="adm-tag" data-disabled>{t(lang, 'admin.account.disabled')}</strong></li>
    {/if}
    <li>
      {#if account.personMissing}
        {t(lang, 'admin.account.personMissing')}
      {:else if account.person !== null}
        {format(lang, 'admin.account.person', {
          name: ctx.personName(account.person) ?? account.person,
        })}
      {:else}
        {t(lang, 'admin.account.noPerson')}
      {/if}
    </li>
    <li>
      {format(lang, 'admin.account.langSize', {
        lang: t(account.lang, account.lang === 'hu' ? 'lang.hu' : 'lang.en'),
        size: sizeName(account.textSize),
      })}
    </li>
    {#if !account.disabled}<li>{accountStateText(account, lang)}</li>{/if}
    <li>{lastSeenText(account, lang, now)}</li>
    {#if account.role === 'admin' && !account.hasPassword}
      <li>{t(lang, 'admin.account.noAdminPassword')}</li>
    {/if}
    {#if self}<li><strong>{t(lang, 'admin.account.you')}</strong></li>{/if}
  </ul>

  {#each done as line (line)}<Done text={line} />{/each}
  {#if fail}
    <Problem {lang} failure={fail} />
  {/if}

  <div class="adm-actions">
    <a
      class="d-btn"
      href={ctx.href({ kind: 'accountEdit', id })}
      onclick={inApp(() => ctx.go({ kind: 'accountEdit', id }))}
      data-action="edit-account"
    >
      <EditIcon /><span>{t(lang, 'admin.edit.open')}</span>
    </a>
    <a
      class="d-btn"
      href={ctx.href({ kind: 'accountRole', id })}
      onclick={inApp(() => ctx.go({ kind: 'accountRole', id }))}
      data-action="change-role"
    >
      <EditIcon /><span>{t(lang, 'admin.role.title')}</span>
    </a>
  </div>

  <section class="adm-section" aria-labelledby="invite-title" data-part="invite">
    <h2 id="invite-title">{t(lang, 'admin.invite.title')}</h2>
    <p data-invite={account.invite?.state ?? 'none'}>
      {inviteText(account.invite, account.role, lang, now)}
    </p>
    {#if asking?.kind === 'endInvite'}
      <Confirm
        {lang}
        question={t(lang, 'admin.invite.end.question')}
        confirm={t(lang, 'admin.invite.end.confirm')}
        {busy}
        onconfirm={() => void endInvite()}
        oncancel={() => (asking = null)}
        trigger="end-invite"
      />
    {:else}
      <div class="adm-actions">
        {#if !account.disabled}
          <a
            class="d-btn"
            href={ctx.href({ kind: 'accountInvite', id })}
            onclick={inApp(() => ctx.go({ kind: 'accountInvite', id }))}
            data-action="new-invite"
          >
            <LinkIcon /><span>{t(lang, 'admin.invite.new')}</span>
          </a>
        {/if}
        {#if inviteWorks(account.invite)}
          <button
            type="button"
            class="d-btn d-btn-danger"
            onclick={() => ask({ kind: 'endInvite' })}
            data-action="end-invite"
          >
            <DeleteIcon /><span>{t(lang, 'admin.invite.end')}</span>
          </button>
        {/if}
      </div>
    {/if}
  </section>

  <section class="adm-section" aria-labelledby="devices-title" data-part="devices">
    <h2 id="devices-title">{t(lang, 'admin.devices.title')}</h2>
    {#if devices.length === 0}
      <p>{t(lang, 'admin.devices.none')}</p>
    {:else}
      <p>{t(lang, 'admin.devices.lead')}</p>
      <ul class="adm-list">
        {#each devices as device (device.id)}
          <li class="adm-card" data-device={device.id} data-current={device.current === true}>
            <h3>{device.label}</h3>
            <ul class="adm-facts">
              <li>
                {format(lang, 'admin.device.first', { when: agoText(device.created, lang, now) })}
              </li>
              <li>
                {format(lang, 'admin.device.last', { when: agoText(device.lastSeen, lang, now) })}
              </li>
              {#if device.current}<li><strong>{t(lang, 'admin.device.current')}</strong></li>{/if}
            </ul>
            {#if asking?.kind === 'device' && asking.device.id === device.id}
              <Confirm
                {lang}
                question={format(lang, 'admin.device.signOut.question', { device: device.label })}
                lines={device.current ? [t(lang, 'admin.device.signOut.self')] : []}
                confirm={t(lang, 'admin.device.signOut.confirm')}
                {busy}
                onconfirm={() => void signOut(device)}
                oncancel={() => (asking = null)}
                trigger="sign-out-device"
              />
            {:else}
              <div class="adm-actions">
                <button
                  type="button"
                  class="d-btn d-btn-danger"
                  onclick={() => ask({ kind: 'device', device })}
                  data-action="sign-out-device"
                >
                  <DeleteIcon /><span>
                    {t(lang, 'admin.device.signOut')}<span class="visually-hidden">
                      : {device.label}
                    </span>
                  </span>
                </button>
              </div>
            {/if}
          </li>
        {/each}
      </ul>
      {#if others.length > 1 || (!self && others.length > 0)}
        {#if asking?.kind === 'all'}
          <Confirm
            {lang}
            question={self
              ? t(lang, 'admin.devices.signOutOthers.question')
              : format(lang, 'admin.devices.signOutAll.question', { name: account.name })}
            confirm={t(lang, 'admin.devices.signOutAll.confirm')}
            {busy}
            onconfirm={() => void signOutAll()}
            oncancel={() => (asking = null)}
            trigger="sign-out-all"
          />
        {:else}
          <div class="adm-actions">
            <button
              type="button"
              class="d-btn d-btn-danger"
              onclick={() => ask({ kind: 'all' })}
              data-action="sign-out-all"
            >
              <DeleteIcon /><span>
                {t(lang, self ? 'admin.devices.signOutOthers' : 'admin.devices.signOutAll')}
              </span>
            </button>
          </div>
        {/if}
      {/if}
    {/if}
  </section>

  {#if account.role === 'admin' && account.hasPassword && !self && !account.disabled}
    <section class="adm-section" aria-labelledby="clear-title" data-part="clear">
      <h2 id="clear-title">{t(lang, 'admin.clear.title')}</h2>
      <p>{format(lang, 'admin.clear.lead', { name: account.name })}</p>
      {#if asking?.kind === 'clear'}
        <Confirm
          {lang}
          question={t(lang, 'admin.clear.question')}
          confirm={t(lang, 'admin.clear.confirm')}
          {busy}
          onconfirm={() => void clearPassword()}
          oncancel={() => (asking = null)}
          trigger="clear-password"
        />
      {:else}
        <div class="adm-actions">
          <button
            type="button"
            class="d-btn d-btn-danger"
            onclick={() => ask({ kind: 'clear' })}
            data-action="clear-password"
          >
            <DeleteIcon /><span>{t(lang, 'admin.clear.button')}</span>
          </button>
        </div>
      {/if}
    </section>
  {/if}

  <section class="adm-section" aria-labelledby="disable-title" data-part="disable">
    <h2 id="disable-title">{t(lang, 'admin.disable.title')}</h2>
    {#if account.disabled}
      <p>{t(lang, 'admin.enable.lead')}</p>
      <div class="adm-actions">
        <button
          type="button"
          class="d-btn"
          disabled={busy}
          onclick={() => void enable()}
          data-action="enable"
        >
          <CheckIcon /><span>{t(lang, 'admin.enable.button')}</span>
        </button>
      </div>
    {:else}
      <p>{format(lang, 'admin.disable.lead', { name: account.name })}</p>
      {#if asking?.kind === 'disable'}
        <Confirm
          {lang}
          question={t(lang, 'admin.disable.question')}
          lines={self ? [t(lang, 'admin.disable.self')] : []}
          confirm={t(lang, 'admin.disable.confirm')}
          {busy}
          onconfirm={() => void disable()}
          oncancel={() => (asking = null)}
          trigger="disable"
        />
      {:else}
        <div class="adm-actions">
          <button
            type="button"
            class="d-btn d-btn-danger"
            onclick={() => ask({ kind: 'disable' })}
            data-action="disable"
          >
            <DeleteIcon /><span>{t(lang, 'admin.disable.button')}</span>
          </button>
        </div>
      {/if}
    {/if}
    <p class="adm-soft">{t(lang, 'admin.account.noDelete')}</p>
  </section>
{/if}

<style>
  .name {
    font-family: var(--font-tree);
  }
</style>
