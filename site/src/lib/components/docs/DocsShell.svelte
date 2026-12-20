<script lang="ts">
  import CopyButton from "#lib/components/CopyButton.svelte";
  import CodeCopy from "#lib/components/docs/CodeCopy.svelte";
  import DocsPager from "#lib/components/docs/DocsPager.svelte";
  import { dict, type Lang } from "#lib/i18n/index.ts";
  import { DOC_KEYS, docHref, type DocSlug } from "#lib/route.ts";
  import { DOCS, GROUPS } from "#lib/docs/manifest.ts";
  import type { RenderedDoc } from "#lib/docs/markdown.ts";

  let { lang, slug, doc }: { lang: Lang; slug: DocSlug; doc: RenderedDoc } = $props();
  const t = $derived(dict(lang));
  const ui = $derived(t.docsUi);
  let article = $state<HTMLElement | undefined>();
</script>

<div class="wrap docs-shell">
  <aside class="docs-side">
    <details class="docs-side-details" open>
      <summary class="docs-side-summary">{t.nav.docs}</summary>
      <nav class="docs-nav" aria-label="Docs">
        {#each GROUPS as group (group.id)}
          <div class="docs-side-group">
            <p class="docs-side-label">{ui[group.labelKey]}</p>
            <ul>
              {#each DOCS.filter((entry) => entry.group === group.id) as entry (entry.slug)}
                <li>
                  <a
                    href={docHref(lang, entry.slug)}
                    aria-current={entry.slug === slug ? "page" : undefined}
                  >{ui.pages[DOC_KEYS[entry.slug]].label}</a>
                </li>
              {/each}
            </ul>
          </div>
        {/each}
      </nav>
    </details>
  </aside>

  <article class="docs-article" bind:this={article}>
    <div class="docs-tools">
      <CopyButton text={doc.source} label={ui.copyPage} copied={ui.copied} />
    </div>
    {@html doc.html}
    <DocsPager {lang} {slug} />
  </article>
  <CodeCopy container={article} content={doc.source} label={ui.copy} copied={ui.copied} />

  <aside class="docs-toc" aria-label={ui.tocLabel}>
    <p class="docs-toc-title">{ui.onThisPage}</p>
    <ul>
      {#each doc.toc as heading (heading.id)}
        <li class:docs-toc-h3={heading.level === 3}>
          <a href={`#${heading.id}`}>{heading.text}</a>
        </li>
      {/each}
    </ul>
  </aside>
</div>
