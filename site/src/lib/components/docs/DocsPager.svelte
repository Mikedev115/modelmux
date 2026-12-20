<script lang="ts">
  import { dict, type Lang } from "#lib/i18n/index.ts";
  import { DOC_KEYS, docHref, type DocSlug } from "#lib/route.ts";
  import { SLUGS, docEntry } from "#lib/docs/manifest.ts";

  let { lang, slug }: { lang: Lang; slug: DocSlug } = $props();
  const t = $derived(dict(lang));
  const ui = $derived(t.docsUi);
  const index = $derived(SLUGS.indexOf(slug));
  const prev = $derived(index > 0 ? docEntry(SLUGS[index - 1]) : undefined);
  const next = $derived(index >= 0 && index < SLUGS.length - 1 ? docEntry(SLUGS[index + 1]) : undefined);
</script>

<nav class="docs-pager" aria-label={ui.sidebarAria}>
  {#if prev}
    <a class="docs-pager-link docs-pager-prev" href={docHref(lang, prev.slug)}>
      <span class="docs-pager-label">{ui.prev}</span>
      <span class="docs-pager-title">{ui.pages[DOC_KEYS[prev.slug]].label}</span>
    </a>
  {/if}
  {#if next}
    <a class="docs-pager-link docs-pager-next" href={docHref(lang, next.slug)}>
      <span class="docs-pager-label">{ui.next}</span>
      <span class="docs-pager-title">{ui.pages[DOC_KEYS[next.slug]].label}</span>
    </a>
  {/if}
</nav>
