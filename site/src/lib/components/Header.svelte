<script lang="ts">
  import { BASE_PATH } from "#lib/base.ts";
  import { dict, LANG_CODE, langPath, type Lang } from "#lib/i18n/index.ts";
  import { navFor } from "#lib/nav.ts";
  import type { Route } from "#lib/route.ts";
  import ThemeToggle from "#lib/components/ThemeToggle.svelte";

  let { lang, route, pathname }: { lang: Lang; route: Route; pathname: string } = $props();
  const t = $derived(dict(lang));
  const nav = $derived(navFor(lang, route.section, pathname));
  const homeHref = $derived(`${BASE_PATH}${langPath(lang)}`);
</script>

<header class="site-header">
  <div class="wrap header-inner">
    <a class="brand" href={homeHref} aria-label={t.nav.brandAria}>
      <span class="brand-mark" aria-hidden="true">
        <svg viewBox="0 0 32 32">
          <rect x="1" y="1" width="30" height="30" rx="8" fill="var(--surface)" stroke="var(--line-strong)" stroke-width="1.5" />
          <path d="M8.5 22.5V10.5L16 17.5L23.5 10.5V22.5" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" />
          <circle cx="16" cy="22.5" r="1.6" fill="currentColor" />
        </svg>
      </span>
      <span class="brand-name">modelmux</span>
    </a>

    <nav class="site-nav" aria-label={t.nav.primaryAria}>
      {#each nav.primary as item (item.href)}
        <a
          href={item.href}
          aria-current={item.current ? "page" : undefined}
          target={item.external ? "_blank" : undefined}
          rel={item.external ? "noopener" : undefined}
        >{item.label}</a>
      {/each}
    </nav>

    <div class="site-controls">
      <a class="pill site-github" href={nav.controls.github} target="_blank" rel="noopener">
        {t.nav.github}<span class="sr-only"> {t.nav.externalSr}</span>
      </a>
      <a
        class="pill lang-switch"
        href={nav.controls.otherHref}
        hreflang={nav.controls.other}
        lang={nav.controls.other}
        title={t.nav.langSwitchTitle}
        aria-label={t.nav.langSwitchTitle}
      >{LANG_CODE[nav.controls.other]}</a>
      <ThemeToggle {lang} />
    </div>
  </div>
</header>
