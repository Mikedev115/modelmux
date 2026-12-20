<script lang="ts">
  import { onDestroy } from "svelte";

  let { text, label, copied }: { text: string; label: string; copied: string } = $props();

  let done = $state(false);
  let fallback = $state(false);
  let box = $state<HTMLTextAreaElement | undefined>();
  let timer: ReturnType<typeof setTimeout> | undefined;

  onDestroy(() => {
    if (timer) clearTimeout(timer);
  });

  async function copy(): Promise<void> {
    fallback = false;
    try {
      if (!navigator.clipboard?.writeText) throw new Error("clipboard unavailable");
      await navigator.clipboard.writeText(text);
      done = true;
      if (timer) clearTimeout(timer);
      timer = setTimeout(() => (done = false), 1600);
    } catch {
      // Clipboard refused (insecure origin, permissions, automation): show the
      // text in a selectable box instead of failing in silence.
      done = false;
      fallback = true;
      requestAnimationFrame(() => {
        box?.focus();
        box?.select();
      });
    }
  }
</script>

<span class="copy-wrap">
  <button type="button" class="copy-btn" onclick={copy} aria-live="polite">{done ? copied : label}</button>
  {#if fallback}
    <span class="copy-fallback">
      <textarea bind:this={box} readonly rows="3" aria-label={label} value={text}></textarea>
    </span>
  {/if}
</span>
