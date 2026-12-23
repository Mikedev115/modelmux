<script lang="ts">
  import Landing from "#lib/components/landing/Landing.svelte";
  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();
</script>

<Landing lang="en" version={data.version} />
