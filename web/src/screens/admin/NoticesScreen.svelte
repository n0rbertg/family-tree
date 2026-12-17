<script lang="ts">
  // "Értesítések": first the site's warnings (GET /api/admin/status, each
  // code as one plain sentence with what to do), then the notices, newest
  // first, each as a sentence: a new device, a sign-in refused at the device
  // limit, an admin password set, wrong admin passwords, changes the log has
  // no record of. Reading needs the admin role only; marking as read needs
  // the admin password (a device merely signed in to an administrator's
  // account must not make a warning disappear).
  import { onMount, tick } from 'svelte';
  import { format, t } from '../../lib/i18n';
  import { inApp } from '../../lib/links';
  import type { Failure } from '../../lib/messages';
  import type { Notice } from '../../lib/admin/api';
  import { Loaded, adminContext, attempt } from '../../lib/admin/context.svelte';
  import { agoText, alertText, noticeText } from '../../lib/admin/words';
  import Problem from '../../components/admin/Problem.svelte';
  import AlertIcon from '../../components/icons/AlertIcon.svelte';
  import CheckIcon from '../../components/icons/CheckIcon.svelte';
  import OpenIcon from '../../components/icons/OpenIcon.svelte';

  const ctx = adminContext();
  const lang = $derived(ctx.lang);
  const notices = new Loaded(ctx.state, () => ctx.api.notices());
  const status = new Loaded(ctx.state, () => ctx.api.status());
  onMount(() => {
    void notices.load();
    void status.load();
  });

  let busy = $state(false);
  let fail = $state<Failure | null>(null);
  const now = new Date();

  async function markRead(which: { ids: number[] } | { all: true }): Promise<void> {
    if (busy || notices.value === null) return;
    busy = true;
    fail = null;
    const outcome = await attempt(ctx.state, () => ctx.api.markRead(which));
    busy = false;
    if (!outcome.done) {
      fail = outcome.failure;
      await keepFocus(null);
      return;
    }
    const time = new Date().toISOString();
    const marked = (notice: Notice) => 'all' in which || which.ids.includes(notice.id);
    notices.set({
      unread: outcome.value.unread,
      notices: notices.value.notices.map((notice) =>
        notice.read === undefined && marked(notice) ? { ...notice, read: time } : notice,
      ),
    });
    await keepFocus('ids' in which ? (which.ids[0] ?? null) : null);
  }

  /**
   * The pressed button was switched off while the answer was on its way, and
   * a notice marked as read loses its button: the focus goes on to the next
   * unread notice's "Olvasottnak jelölöm" (one after the other with the
   * keyboard), else to the heading of the list, under which the line that
   * counts the unread ones, or what went wrong, is read out by itself (both
   * are live regions; focused, they would be read a second time). Focus
   * that is somewhere is left alone.
   */
  async function keepFocus(after: number | null): Promise<void> {
    await tick();
    const active = document.activeElement;
    if (active !== null && active !== document.body && active.isConnected) return;
    const part = document.querySelector('[data-part="notices"]');
    const buttons = [...(part?.querySelectorAll<HTMLElement>('[data-action="read"]') ?? [])];
    const ids = notices.value?.notices.map((notice) => notice.id) ?? [];
    const next =
      after === null
        ? undefined
        : buttons.find((button) => {
            const id = Number(button.closest('[data-id]')?.getAttribute('data-id'));
            return ids.indexOf(id) > ids.indexOf(after);
          });
    (next ?? part?.querySelector<HTMLElement>('h2'))?.focus();
  }
</script>

<h1 tabindex="-1">{t(lang, 'admin.section.notices')}</h1>
<p class="adm-lead">{t(lang, 'admin.notices.lead')}</p>

<section class="adm-section" aria-labelledby="alerts-title" data-part="alerts">
  <h2 id="alerts-title">{t(lang, 'admin.alerts.title')}</h2>
  {#if status.failure || status.cancelled}
    <Problem
      {lang}
      lead={t(lang, 'admin.alerts.failed')}
      failure={status.failure}
      cancelled={status.cancelled}
      onretry={() => void status.load()}
    />
  {:else if status.value === null}
    <p role="status" class="adm-soft">{t(lang, 'common.loading')}</p>
  {:else if status.value.alerts.length === 0}
    <p data-alerts="none">{t(lang, 'admin.alerts.none')}</p>
  {:else}
    <ul class="adm-list">
      {#each status.value.alerts as code (code)}
        <li class="d-message" data-kind="error" data-alert={code}>
          <span class="d-message-text"><AlertIcon /><span>{alertText(code, lang)}</span></span>
        </li>
      {/each}
    </ul>
  {/if}
</section>

<section class="adm-section" aria-labelledby="notices-title" data-part="notices">
  <h2 id="notices-title" tabindex="-1">{t(lang, 'admin.notices.list')}</h2>
  {#if fail}<Problem {lang} failure={fail} />{/if}
  {#if notices.failure || notices.cancelled}
    <Problem
      {lang}
      lead={t(lang, 'admin.notices.failed')}
      failure={notices.failure}
      cancelled={notices.cancelled}
      onretry={() => void notices.load()}
    />
  {:else if notices.value === null}
    <p role="status" class="adm-soft">{t(lang, 'common.loading')}</p>
  {:else if notices.value.notices.length === 0}
    <p>{t(lang, 'admin.notices.none')}</p>
  {:else}
    <p data-unread={notices.value.unread} role="status">
      {notices.value.unread > 0
        ? format(lang, 'admin.home.unread', { n: notices.value.unread })
        : t(lang, 'admin.home.noUnread')}
    </p>
    {#if notices.value.unread > 0}
      <div class="adm-actions">
        <button
          type="button"
          class="d-btn"
          disabled={busy}
          onclick={() => void markRead({ all: true })}
          data-action="read-all"
        >
          <CheckIcon /><span>{t(lang, 'admin.notices.readAll')}</span>
        </button>
      </div>
    {/if}
    <ul class="adm-list">
      {#each notices.value.notices as notice (notice.id)}
        {@const unread = notice.read === undefined}
        <li class="adm-card" data-notice={notice.kind} data-unread={unread} data-id={notice.id}>
          {#if unread}<strong class="adm-tag">{t(lang, 'admin.notice.new')}</strong>{/if}
          <p id="notice-{notice.id}">{noticeText(notice, lang)}</p>
          <p class="adm-soft">
            {unread
              ? agoText(notice.time, lang, now)
              : `${agoText(notice.time, lang, now)} · ${t(lang, 'admin.notice.wasRead')}`}
          </p>
          <div class="adm-actions">
            {#if unread}
              <button
                type="button"
                class="d-btn"
                disabled={busy}
                aria-describedby="notice-{notice.id}"
                onclick={() => void markRead({ ids: [notice.id] })}
                data-action="read"
              >
                <CheckIcon /><span>{t(lang, 'admin.notice.read')}</span>
              </button>
            {/if}
            {#if notice.account}
              <a
                class="d-btn"
                href={ctx.href({ kind: 'account', id: notice.account })}
                onclick={inApp(() => ctx.go({ kind: 'account', id: notice.account! }))}
                aria-describedby="notice-{notice.id}"
              >
                <OpenIcon /><span>{t(lang, 'admin.notice.openAccount')}</span>
              </a>
            {/if}
          </div>
        </li>
      {/each}
    </ul>
  {/if}
</section>
