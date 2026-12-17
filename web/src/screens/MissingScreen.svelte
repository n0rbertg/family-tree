<script lang="ts">
  // An address the site does not know, or a person who is not (or no
  // longer) in the tree: a friendly page with the way home, never a blank one.
  import { t, type Lang } from '../lib/i18n';
  import { inApp } from '../lib/links';

  interface Props {
    lang: Lang;
    /** A person's address whose person is not in the tree. */
    person: boolean;
    homeHref: string;
    onhome: () => void;
  }

  let { lang, person, homeHref, onhome }: Props = $props();
</script>

<div class="page">
  <h1 tabindex="-1">{t(lang, person ? 'missing.person.title' : 'missing.title')}</h1>
  <p class="lead">{t(lang, person ? 'missing.person.lead' : 'missing.lead')}</p>
  <div class="actions">
    <a class="btn btn-primary" href={homeHref} onclick={inApp(onhome)}>{t(lang, 'missing.home')}</a>
  </div>
</div>

<style>
  .page {
    width: 100%;
    max-width: var(--page-width);
    margin: 0 auto;
    padding: var(--pad-card) var(--space-4);
  }

  h1 {
    font-size: var(--text-title);
  }
</style>
