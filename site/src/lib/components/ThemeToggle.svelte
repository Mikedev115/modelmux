<script lang="ts">
  import { dict, type Lang } from "#lib/i18n/index.ts";
  import { syncTheme, themeState, toggleTheme } from "#lib/theme.svelte.ts";

  let { lang }: { lang: Lang } = $props();
  const t = $derived(dict(lang));
  const isDark = $derived(themeState.mode === "dark");
  const label = $derived(isDark ? t.theme.toLight : t.theme.toDark);

  // After hydration, pick up whatever theme the inline script applied.
  $effect(() => {
    syncTheme();
  });
</script>

<button type="button" class="pill theme-toggle" onclick={toggleTheme} aria-label={label} title={label}>
  {#if isDark}
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <circle cx="12" cy="12" r="4" />
      <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M4.93 19.07l1.41-1.41M17.66 6.34l1.41-1.41" />
    </svg>
  {:else}
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z" />
    </svg>
  {/if}
</button>
