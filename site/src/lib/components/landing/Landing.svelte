<script lang="ts">
  import { dict, type Lang } from "#lib/i18n/index.ts";
  import Hero from "#lib/components/landing/Hero.svelte";
  import FeatureGrid from "#lib/components/landing/FeatureGrid.svelte";
  import Topology from "#lib/components/landing/Topology.svelte";
  import Quickstart from "#lib/components/landing/Quickstart.svelte";
  import Limits from "#lib/components/landing/Limits.svelte";
  import DocCards from "#lib/components/landing/DocCards.svelte";

  let { lang }: { lang: Lang } = $props();
  const t = $derived(dict(lang));
</script>

<div class="landing">
  <Hero {lang} />
  <FeatureGrid {lang} />
  <Topology {lang} />
  <Quickstart {lang} />
  <Limits {lang} />
  <DocCards {lang} />
  <div class="landing-footer">
    <div class="wrap landing-footer-inner">
      <p class="landing-footer-title">{t.landing.footer.title}</p>
      <p class="landing-footer-text">{t.landing.footer.text}</p>
    </div>
  </div>
</div>
