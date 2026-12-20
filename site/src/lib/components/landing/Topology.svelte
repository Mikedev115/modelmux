<script lang="ts">
  import { dict, type Lang } from "#lib/i18n/index.ts";

  let { lang }: { lang: Lang } = $props();
  const t = $derived(dict(lang));
  const tp = $derived(t.landing.topology);
</script>

<section class="section" id="topology">
  <div class="wrap">
    <div class="section-head">
      <p class="section-eyebrow">{tp.eyebrow}</p>
      <h2>{tp.title}</h2>
      <p class="section-lead">{tp.lead}</p>
    </div>
    <div class="card topology">
      <div class="topology-scroll">
        <svg class="topology-svg" viewBox="0 0 900 290" role="img" aria-labelledby="topology-title topology-desc">
          <title id="topology-title">{tp.svgTitle}</title>
          <desc id="topology-desc">{tp.svgDesc}</desc>

          <text x="0" y="26" class="topo-label">{tp.clientsLabel}</text>
          <text x="690" y="16" class="topo-label">{tp.backendsLabel}</text>

          <!-- Wires: clients into the hub, hub out to backends, hub down to cloud. -->
          <path class="topo-wire" d="M210 71 C262 71 278 108 330 108" />
          <path class="topo-wire" d="M210 145 L330 145" />
          <path class="topo-wire" d="M210 219 C262 219 278 182 330 182" />
          <circle class="topo-dot" cx="210" cy="71" r="2.5" />
          <circle class="topo-dot" cx="210" cy="145" r="2.5" />
          <circle class="topo-dot" cx="210" cy="219" r="2.5" />

          <path class="topo-wire" d="M570 108 C620 108 644 52 690 52" />
          <path class="topo-wire" d="M570 132 C620 132 648 114 690 114" />
          <path class="topo-wire" d="M570 158 C620 158 648 176 690 176" />
          <path class="topo-wire" d="M570 182 C620 182 644 238 690 238" />
          <circle class="topo-dot" cx="690" cy="52" r="2.5" />
          <circle class="topo-dot" cx="690" cy="114" r="2.5" />
          <circle class="topo-dot" cx="690" cy="176" r="2.5" />
          <circle class="topo-dot" cx="690" cy="238" r="2.5" />

          <!-- Clients -->
          <g>
            <rect class="topo-box" x="0.75" y="42.75" width="208.5" height="56.5" rx="10" />
            <text x="16" y="68" class="topo-title">{tp.clientAetox}</text>
            <text x="16" y="85" class="topo-sub">{tp.clientAetoxSub}</text>
          </g>
          <g>
            <rect class="topo-box" x="0.75" y="116.75" width="208.5" height="56.5" rx="10" />
            <text x="16" y="142" class="topo-title">{tp.clientOpenai}</text>
            <text x="16" y="159" class="topo-sub">{tp.clientOpenaiSub}</text>
          </g>
          <g>
            <rect class="topo-box" x="0.75" y="190.75" width="208.5" height="56.5" rx="10" />
            <text x="16" y="216" class="topo-title">{tp.clientOllama}</text>
            <text x="16" y="233" class="topo-mono">{tp.clientOllamaSub}</text>
          </g>

          <!-- Hub -->
          <g>
            <rect class="topo-box-hub" x="330.75" y="70.75" width="238.5" height="148.5" rx="16" />
            <text x="450" y="98" text-anchor="middle" class="topo-label">{tp.hubLabel}</text>
            <text x="450" y="134" text-anchor="middle" class="topo-hub-title">{tp.hubTitle}</text>
            <text x="450" y="156" text-anchor="middle" class="topo-hub-sub">{tp.hubAddr}</text>
            <text x="450" y="184" text-anchor="middle" class="topo-mono">{tp.hubRoutes}</text>
          </g>

          <!-- Cloud backup: reached only when a route's on[] allows it -->
          <path class="topo-wire-cloud" d="M450 220 V236" />
          <g>
            <rect class="topo-box-cloud" x="300.75" y="236.75" width="298.5" height="42.5" rx="10" />
            <text x="450" y="255" text-anchor="middle" class="topo-cloud-title">{tp.cloudName}</text>
            <text x="450" y="271" text-anchor="middle" class="topo-sub">{tp.cloudNote}</text>
          </g>

          <!-- Backends -->
          <g>
            <rect class="topo-box" x="690.75" y="27.75" width="208.5" height="48.5" rx="10" />
            <text x="706" y="48" class="topo-title">{tp.backendOllama}</text>
            <text x="706" y="64" class="topo-mono">{tp.backendOllamaSub}</text>
          </g>
          <g>
            <rect class="topo-box" x="690.75" y="89.75" width="208.5" height="48.5" rx="10" />
            <text x="706" y="110" class="topo-title">{tp.backendLlama}</text>
            <text x="706" y="126" class="topo-mono">{tp.backendLlamaSub}</text>
          </g>
          <g>
            <rect class="topo-box" x="690.75" y="151.75" width="208.5" height="48.5" rx="10" />
            <text x="706" y="172" class="topo-title">{tp.backendNode}</text>
            <text x="706" y="188" class="topo-mono">{tp.backendNodeSub}</text>
          </g>
          <g>
            <rect class="topo-box" x="690.75" y="213.75" width="208.5" height="48.5" rx="10" />
            <text x="706" y="234" class="topo-title">{tp.backendCompat}</text>
            <text x="706" y="250" class="topo-mono">{tp.backendCompatSub}</text>
          </g>
        </svg>
      </div>
    </div>
  </div>
</section>
