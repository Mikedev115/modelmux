<script lang="ts">
  import "../app.css";
  import { page } from "$app/state";
  import type { LayoutProps } from "./$types";
  import { dict, LANG_TAG } from "#lib/i18n/index.ts";
  import { langOf } from "#lib/lang.ts";
  import { routeOf } from "#lib/route.ts";
  import { buildHead } from "#lib/head.ts";
  import Header from "#lib/components/Header.svelte";
  import Footer from "#lib/components/Footer.svelte";

  let { data, children }: LayoutProps = $props();
  const pathname = $derived(page.url.pathname);
  const lang = $derived(langOf(pathname));
  const t = $derived(dict(lang));
  const route = $derived(routeOf(pathname) ?? { lang, section: "landing" as const });
  const head = $derived(
    buildHead(lang, route.section === "docs" ? "docs" : "home", route.section === "docs" ? route.slug : undefined),
  );

  // app.html's %lang% is only replaced at prerender time; client-side language
  // switches must update the live attribute too.
  $effect(() => {
    document.documentElement.lang = LANG_TAG[lang];
  });
</script>

<svelte:head>
  <title>{head.title}</title>
  <meta name="description" content={head.description} />
  <link rel="canonical" href={head.canonical} />
  {#each head.alternates as alt (alt.hreflang)}
    <link rel="alternate" hreflang={alt.hreflang} href={alt.href} />
  {/each}
  <meta property="og:type" content="website" />
  <meta property="og:site_name" content="modelmux" />
  <meta property="og:title" content={head.title} />
  <meta property="og:description" content={head.description} />
  <meta property="og:url" content={head.canonical} />
  <meta property="og:locale" content={head.ogLocale} />
  <meta property="og:image" content={head.image} />
  <meta property="og:image:width" content="1200" />
  <meta property="og:image:height" content="630" />
  <meta property="og:image:alt" content={head.imageAlt} />
  <meta name="twitter:card" content="summary_large_image" />
  <meta name="twitter:title" content={head.title} />
  <meta name="twitter:description" content={head.description} />
  <meta name="twitter:image" content={head.image} />
  <meta name="twitter:image:alt" content={head.imageAlt} />
</svelte:head>

<a class="skip-link" href="#main">{t.a11y.skipToContent}</a>
<Header {lang} {route} {pathname} />
<main id="main" class="site-main" tabindex="-1">
  {@render children()}
</main>
<Footer {lang} version={data.version} />
