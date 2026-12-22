<script lang="ts">
  import CodeBlock from "#lib/components/CodeBlock.svelte";
  import { dict, type Lang } from "#lib/i18n/index.ts";
  import { releaseFiles } from "#lib/release.ts";
  import { docHref } from "#lib/route.ts";

  let { lang, version }: { lang: Lang; version: string } = $props();
  const t = $derived(dict(lang).landing.install);
  const files = $derived(releaseFiles(version));

  // Same order as install.systems in the dictionaries.
  const systems = $derived([
    {
      main: files.windowsSetup,
      also: files.windowsExe,
      code: "modelmux init\nmodelmux -config hub.json",
    },
    {
      main: files.linuxDeb,
      also: files.linuxTar,
      code: `curl -LO ${files.linuxDeb}\nsudo apt install ./modelmux_${version}_amd64.deb\nmodelmux init\nmodelmux -config hub.json`,
    },
    {
      main: files.macArm,
      also: files.macIntel,
      code: `curl -Lo modelmux ${files.macArm}\nchmod +x modelmux\n./modelmux init\n./modelmux -config hub.json`,
    },
  ]);
</script>

<section class="section" id="install">
  <div class="wrap">
    <div class="section-head">
      <p class="section-eyebrow">{t.eyebrow} · v{version}</p>
      <h2>{t.title}</h2>
      <p class="section-lead">{t.lead}</p>
    </div>
    <div class="install-grid">
      {#each t.systems as system, i (system.name)}
        <div class="card install-card">
          <h3>{system.name}</h3>
          <p>{system.note}</p>
          <a class="btn btn-primary install-main" href={systems[i].main}>{system.button}</a>
          <div class="install-also">
            <a href={systems[i].also}>{system.also}</a>
            {#if systems[i].main === files.linuxDeb}
              <a href={files.linuxArm}>{t.arm}</a>
            {/if}
          </div>
          <CodeBlock {lang} code={systems[i].code} label={system.codeLabel} />
        </div>
      {/each}
    </div>
    <div class="install-foot">
      <p>{t.unsigned}</p>
      <div class="install-also">
        <a href={docHref(lang, "install")}>{t.guide}</a>
        <a href={files.checksums}>{t.checksums}</a>
        <a href={files.page} target="_blank" rel="noopener">{t.allFiles}</a>
      </div>
    </div>
  </div>
</section>
