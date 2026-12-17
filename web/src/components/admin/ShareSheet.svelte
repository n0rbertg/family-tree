<script lang="ts">
  // The share sheet of a new invite (relatives sign in by a personal link):
  // the link shown once, with what it is good for and how long; "Másolás"
  // (the clipboard, or the text selected when the browser does not allow
  // it), "Megosztás" through the phone's own share menu where there is one,
  // a QR code that a parent's phone can scan from this screen or from paper,
  // and a short message in the account's language to send with the link.
  // "Nyomtatás" prints the sheet alone (admin.css, @media print).
  //
  // The link lives in AdminState.invite only (memory); "Bezárás" forgets it.
  import { onMount } from 'svelte';
  import { format, t, type Lang } from '../../lib/i18n';
  import type { ShownInvite } from '../../lib/admin/admin.svelte';
  import { inviteMessage, lifetimeText } from '../../lib/admin/words';
  import QrCode from './QrCode.svelte';

  interface Props {
    lang: Lang;
    invite: ShownInvite;
    onclose: () => void;
  }

  let { lang, invite, onclose }: Props = $props();

  // The name as the administrator wants to greet the person ("Mama"); the
  // account's name to begin with.
  let greeting = $state('');
  onMount(() => {
    greeting = invite.name;
    heading?.focus();
  });

  const message = $derived(inviteMessage(invite.lang, greeting, invite.link));
  const canShare = typeof navigator.share === 'function';

  let heading: HTMLElement | undefined = $state();
  let linkBox: HTMLTextAreaElement | undefined = $state();
  let messageBox: HTMLTextAreaElement | undefined = $state();
  /** What the last copy did, said beside the buttons. */
  let copied = $state<{ what: 'link' | 'message'; ok: boolean } | null>(null);

  async function copy(what: 'link' | 'message'): Promise<void> {
    const text = what === 'link' ? invite.link : message;
    try {
      await navigator.clipboard.writeText(text);
      copied = { what, ok: true };
    } catch {
      // No clipboard for this page (an old browser, no permission): the
      // text is selected instead, so that the browser's own copy works.
      const box = what === 'link' ? linkBox : messageBox;
      box?.focus();
      box?.select();
      copied = { what, ok: false };
    }
  }

  async function share(): Promise<void> {
    try {
      await navigator.share({ title: t(invite.lang, 'admin.share.print.title'), text: message });
    } catch {
      // Closed without sharing, or not allowed: nothing happened.
    }
  }
</script>

<section class="sheet" aria-labelledby="share-title" data-share>
  <h2 id="share-title" tabindex="-1" bind:this={heading}>{t(lang, 'admin.share.title')}</h2>
  <!-- Everything that goes on paper is in the invited person's language; the
       screen stays in the administrator's. -->
  <p class="print-only print-title" lang={invite.lang}>
    {t(invite.lang, 'admin.share.print.title')}
  </p>
  <p class="for" data-noprint>{format(lang, 'admin.invite.for', { name: invite.name })}</p>
  <p class="for print-only" lang={invite.lang}>
    {format(invite.lang, 'admin.invite.for', { name: invite.name })}
  </p>
  <p class="once" data-noprint>{t(lang, 'admin.share.once')}</p>
  <p data-noprint>{lifetimeText(invite.expires, invite.role, lang)}</p>

  <div class="d-field link">
    <label for="share-link">
      <span data-noprint>{t(lang, 'admin.share.link')}</span>
      <span class="print-only" lang={invite.lang}>{t(invite.lang, 'admin.share.link')}</span>
    </label>
    <textarea
      id="share-link"
      class="d-input"
      rows="3"
      readonly
      spellcheck="false"
      autocomplete="off"
      bind:this={linkBox}
      value={invite.link}></textarea>
  </div>
  <div class="adm-actions" data-noprint>
    <button
      type="button"
      class="d-btn d-btn-primary"
      onclick={() => void copy('link')}
      data-action="copy"
    >
      {t(lang, 'admin.share.copy')}
    </button>
    {#if canShare}
      <button type="button" class="d-btn" onclick={() => void share()} data-action="share">
        {t(lang, 'admin.share.share')}
      </button>
    {/if}
    <button type="button" class="d-btn" onclick={() => window.print()} data-action="print">
      {t(lang, 'admin.share.print')}
    </button>
  </div>
  {#if copied?.what === 'link'}
    <p role="status" data-noprint>
      {t(lang, copied.ok ? 'admin.share.copied' : 'admin.share.copyFailed')}
    </p>
  {/if}

  <div class="qr-part">
    <h3 data-noprint>{t(lang, 'admin.share.qr')}</h3>
    <p class="adm-soft" data-noprint>{t(lang, 'admin.share.qr.lead')}</p>
    <QrCode text={invite.link} label={t(lang, 'admin.share.qr.label')} />
    <p class="print-only" lang={invite.lang}>{t(invite.lang, 'admin.share.print.howto')}</p>
  </div>

  <div class="message-part" data-noprint>
    <h3>{t(lang, 'admin.share.message')}</h3>
    <div class="d-field">
      <label for="share-greeting">{t(lang, 'admin.share.greeting')}</label>
      <p class="adm-hint" id="share-greeting-hint">{t(lang, 'admin.share.greeting.hint')}</p>
      <input
        id="share-greeting"
        class="d-input"
        autocomplete="off"
        aria-describedby="share-greeting-hint"
        bind:value={greeting}
      />
    </div>
    <div class="d-field">
      <label for="share-message">{t(lang, 'admin.share.messageLabel')}</label>
      <textarea
        id="share-message"
        class="d-input"
        rows="9"
        readonly
        lang={invite.lang}
        bind:this={messageBox}
        value={message}></textarea>
    </div>
    <div class="adm-actions">
      <button
        type="button"
        class="d-btn"
        onclick={() => void copy('message')}
        data-action="copy-message"
      >
        {t(lang, 'admin.share.copyMessage')}
      </button>
      {#if canShare}
        <button type="button" class="d-btn" onclick={() => void share()}>
          {t(lang, 'admin.share.share')}
        </button>
      {/if}
    </div>
    {#if copied?.what === 'message'}
      <p role="status">{t(lang, copied.ok ? 'admin.share.copied' : 'admin.share.copyFailed')}</p>
    {/if}
  </div>

  <div class="adm-actions close" data-noprint>
    <button type="button" class="d-btn" onclick={onclose} data-action="close-share">
      {t(lang, 'admin.share.close')}
    </button>
  </div>
</section>

<style>
  .sheet {
    display: grid;
    gap: var(--space-3);
    min-width: 0;
    padding: var(--space-4);
    border: var(--border-width) solid var(--color-action);
    border-radius: var(--radius-panel);
    background: var(--color-surface);
    box-shadow: var(--shadow-panel);
  }

  .sheet p,
  .sheet h3 {
    margin: 0;
  }

  .for {
    font-family: var(--font-heading);
    font-size: var(--text-subheading);
    font-weight: var(--font-weight-strong);
  }

  .once {
    font-weight: var(--font-weight-strong);
  }

  textarea {
    resize: vertical;
    overflow-wrap: anywhere;
    word-break: break-all;
    font-family: var(--font-body);
  }

  #share-message {
    word-break: normal;
  }

  .qr-part,
  .message-part {
    display: grid;
    gap: var(--space-3);
    padding-top: var(--space-3);
    border-top: var(--border-width-rule) solid var(--color-border);
  }

  .print-only {
    display: none;
  }

  /* On paper: the title, whom it is for, the link, the QR code and one line
     of how to use it. Nothing else of the page. */
  @media print {
    .sheet {
      border: 0;
      box-shadow: none;
      padding: 0;
    }

    .print-only {
      display: block;
    }

    [data-noprint],
    h2 {
      display: none;
    }

    .print-title {
      font-family: var(--font-heading);
      font-size: var(--text-title);
    }

    .qr-part {
      border: 0;
    }

    textarea {
      border: 0;
      resize: none;
    }
  }
</style>
