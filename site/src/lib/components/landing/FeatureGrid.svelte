<script lang="ts">
  import { dict, type Lang } from "#lib/i18n/index.ts";

  let { lang }: { lang: Lang } = $props();
  const t = $derived(dict(lang));
  const f = $derived(t.landing.features);
</script>

<section class="section" id="features">
  <div class="wrap">
    <div class="section-head">
      <p class="section-eyebrow">{f.eyebrow}</p>
      <h2>{f.title}</h2>
      <p class="section-lead">{f.lead}</p>
    </div>
    <div class="feature-grid">
      {#each f.items as item (item.title)}
        <article class="card feature-card">
          <span class="tag">{item.tag}</span>
          <h3>{item.title}</h3>
          <p>{item.text}</p>
        </article>
      {/each}
    </div>
  </div>
</section>
