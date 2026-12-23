<script lang="ts">
  import CopyButton from "#lib/components/CopyButton.svelte";
  import { dict, type Lang } from "#lib/i18n/index.ts";
  import { GITHUB_URL } from "#lib/nav.ts";
  import { docHref } from "#lib/route.ts";

  let { lang, version }: { lang: Lang; version: string } = $props();
  const t = $derived(dict(lang));
  const h = $derived(t.landing.hero);
</script>

<section class="hero">
  <div class="wrap hero-inner">
    <p class="hero-eyebrow">{h.eyebrow}</p>
    <h1>{h.h1}</h1>
    <p class="hero-sub">{h.sub}</p>
    <div class="hero-cmd">
      <span class="hero-cmd-label">{h.commandLabel}</span>
      <code>{h.command}</code>
      <CopyButton text={h.command} label={t.docsUi.copy} copied={t.docsUi.copied} />
    </div>
    <div class="hero-actions">
      <a class="btn btn-primary" href="#install">{h.ctaDownload}<span class="hero-version">v{version}</span></a>
      <a class="btn btn-ghost" href={docHref(lang, "")}>{h.ctaStart}</a>
      <a class="btn btn-ghost" href={GITHUB_URL} target="_blank" rel="noopener">
        {h.ctaGithub}<span class="sr-only"> {t.nav.externalSr}</span>
      </a>
    </div>
  </div>
</section>
