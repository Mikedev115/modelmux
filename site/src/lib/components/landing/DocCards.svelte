<script lang="ts">
  import { dict, type Lang } from "#lib/i18n/index.ts";
  import { docHref, type DocKey, type DocSlug } from "#lib/route.ts";

  let { lang }: { lang: Lang } = $props();
  const t = $derived(dict(lang));
  const d = $derived(t.landing.docsCards);

  const cards: { slug: DocSlug; key: DocKey }[] = [
    { slug: "", key: "overview" },
    { slug: "install", key: "install" },
    { slug: "cli", key: "cli" },
    { slug: "agents", key: "agents" },
    { slug: "security", key: "security" },
  ];
</script>

<section class="section" id="docs">
  <div class="wrap">
    <div class="section-head">
      <p class="section-eyebrow">{d.eyebrow}</p>
      <h2>{d.title}</h2>
      <p class="section-lead">{d.lead}</p>
    </div>
    <div class="doc-cards">
      {#each cards as card (card.key)}
        <a class="card doc-card" href={docHref(lang, card.slug)}>
          <h3>{d.items[card.key].title}</h3>
          <p>{d.items[card.key].description}</p>
          <span class="doc-card-arrow" aria-hidden="true">
            <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">
              <path d="M3 8h10M9 4l4 4-4 4" />
            </svg>
          </span>
        </a>
      {/each}
    </div>
  </div>
</section>
