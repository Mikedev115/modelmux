<script lang="ts">
  import { dict, type Lang } from "#lib/i18n/index.ts";
  import { GITHUB_URL } from "#lib/nav.ts";

  let { lang, version }: { lang: Lang; version: string } = $props();
  const t = $derived(dict(lang));
</script>

<footer class="site-footer">
  <div class="wrap">
    <p class="footer-line">
      <span>{t.footer.license}</span>
      <span class="footer-dot" aria-hidden="true">·</span>
      <a href={GITHUB_URL} target="_blank" rel="noopener">{t.footer.github}<span class="sr-only"> {t.nav.externalSr}</span></a>
      <span class="footer-dot" aria-hidden="true">·</span>
      <span>{t.footer.security}</span>
      <span class="footer-dot" aria-hidden="true">·</span>
      <span class="footer-version">{t.footer.versionPrefix}{version}</span>
    </p>
  </div>
</footer>
