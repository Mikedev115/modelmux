<script lang="ts">
  import CodeBlock from "#lib/components/CodeBlock.svelte";
  import { dict, type Lang } from "#lib/i18n/index.ts";

  let { lang }: { lang: Lang } = $props();
  const t = $derived(dict(lang));
  const q = $derived(t.landing.quickstart);
</script>

<section class="section" id="quickstart">
  <div class="wrap">
    <div class="section-head">
      <p class="section-eyebrow">{q.eyebrow}</p>
      <h2>{q.title}</h2>
      <p class="section-lead">{q.lead}</p>
    </div>
    <div class="quickstart-steps">
      {#each q.steps as step, i (step.title)}
        <div class="card quickstart-step">
          <div class="quickstart-step-head">
            <span class="quickstart-num">{String(i + 1).padStart(2, "0")}</span>
            <h3>{step.title}</h3>
          </div>
          <p>{step.text}</p>
          <CodeBlock {lang} code={step.code} label={step.codeLabel} />
        </div>
      {/each}
    </div>
  </div>
</section>
