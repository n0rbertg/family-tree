<script lang="ts">
  // The admin home: one big worded entry per task (lib/admin/pages.ts,
  // SECTIONS), the unread notices beside "Értesítések", and a word when the
  // site warns about something.
  import { onMount } from 'svelte';
  import { errorCode } from '../../lib/api';
  import { format, t } from '../../lib/i18n';
  import { inApp } from '../../lib/links';
  import { adminContext } from '../../lib/admin/context.svelte';
  import { SECTIONS } from '../../lib/admin/pages';
  import OpenIcon from '../../components/icons/OpenIcon.svelte';

  const ctx = adminContext();
  const lang = $derived(ctx.lang);

  // Notices and the status are read with the admin role alone: no password
  // is asked for just to see the home.
  let unread = $state<number | null>(ctx.me.unreadNotices ?? null);
  let alerts = $state(0);
  let needsAdmin = $state(false);
  onMount(() => {
    ctx.api.notices().then(
      (answer) => (unread = answer.unread),
      (error: unknown) => void errorCode(error),
    );
    ctx.api.status().then(
      (answer) => {
        alerts = answer.alerts.length;
        needsAdmin = answer.alerts.includes('needs-admin');
      },
      (error: unknown) => void errorCode(error),
    );
  });

  const built = SECTIONS.filter((section) => section.page !== null);
</script>

<h1 tabindex="-1">{t(lang, 'admin.title')}</h1>
<p class="adm-lead">{t(lang, 'admin.home.lead')}</p>
{#if needsAdmin}
  <div class="d-message" data-kind="error" role="status" data-needs-admin>
    <span class="d-message-text">{t(lang, 'admin.alert.needs-admin')}</span>
    <a
      class="d-btn d-btn-primary"
      href={ctx.href({ kind: 'repair' })}
      onclick={inApp(() => ctx.go({ kind: 'repair' }))}
    >
      <OpenIcon /><span>{t(lang, 'admin.repair.open')}</span>
    </a>
  </div>
{/if}
{#if alerts > 0}
  <p class="d-message" data-kind="error" role="status" data-alerts={alerts}>
    <span class="d-message-text">{t(lang, 'admin.home.alerts')}</span>
  </p>
{/if}

<ul class="adm-list" data-sections>
  {#each built as section (section.key)}
    <li class="entry" data-section={section.key}>
      <a
        class="d-btn d-btn-wide"
        href={ctx.href(section.page!)}
        onclick={inApp(() => ctx.go(section.page!))}
        aria-describedby="section-{section.key}"
      >
        <OpenIcon /><span>{t(lang, section.title)}</span>
      </a>
      <p id="section-{section.key}" class="adm-soft">
        {#if section.lead}{t(lang, section.lead)}{/if}
        {#if section.key === 'notices' && unread !== null}
          <strong class="count" data-unread={unread}>
            {unread > 0
              ? format(lang, 'admin.home.unread', { n: unread })
              : t(lang, 'admin.home.noUnread')}
          </strong>
        {/if}
      </p>
    </li>
  {/each}
</ul>

<style>
  .entry {
    display: grid;
    gap: var(--space-1);
  }

  .count {
    display: block;
    color: var(--color-text);
  }
</style>
