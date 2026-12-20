<script lang="ts">
  import DocsShell from "#lib/components/docs/DocsShell.svelte";
  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();
</script>

<DocsShell lang="en" slug={data.slug} doc={data.doc} />
