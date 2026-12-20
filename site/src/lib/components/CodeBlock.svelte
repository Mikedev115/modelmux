<script lang="ts">
  import CopyButton from "#lib/components/CopyButton.svelte";
  import { dict, type Lang } from "#lib/i18n/index.ts";

  let { lang, code, label }: { lang: Lang; code: string; label: string } = $props();
  const t = $derived(dict(lang));
</script>

<div class="code-block">
  <div class="code-block-head">
    <span class="code-label">{label}</span>
    <CopyButton text={code} label={t.docsUi.copy} copied={t.docsUi.copied} />
  </div>
  <pre><code>{code}</code></pre>
</div>
