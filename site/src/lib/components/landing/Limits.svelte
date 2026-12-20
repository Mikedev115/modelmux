<script lang="ts">
  import { dict, type Lang } from "#lib/i18n/index.ts";

  let { lang }: { lang: Lang } = $props();
  const t = $derived(dict(lang));
  const l = $derived(t.landing.limits);
</script>

<section class="section limits" id="limits">
  <div class="wrap">
    <div class="section-head">
      <p class="section-eyebrow">{l.eyebrow}</p>
      <h2>{l.title}</h2>
      <p class="section-lead">{l.lede}</p>
    </div>
    <ul class="limits-list">
      {#each l.items as item (item.title)}
        <li>
          <h3>{item.title}</h3>
          <p>{item.text}</p>
        </li>
      {/each}
    </ul>
  </div>
</section>
