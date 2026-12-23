import {
  api,
  backendKind,
  copyText,
  el,
  fmtCompact,
  fmtMB,
  fmtNum,
  fmtUptime,
  maskSecret,
  modelsOn,
  navigate,
  skeleton,
  toast,
} from '/ui/lib.js';
import { t } from '/ui/i18n.js';
import { brandTile, icon, inferBrand, svgEl } from '/ui/icons.js';
import { backendOnline } from '/ui/status.js';
import { saveGatewayFormat } from '/ui/views/connect.js';

let keyRevealed = false;
let activeObserver = null;

function isLoopbackHost() {
  const h = (location.hostname || '').toLowerCase();
  return h === 'localhost' || h === '127.0.0.1' || h === '::1' || h === '[::1]';
}

function wireTopology(stage, svg, paused) {
  if (activeObserver) {
    activeObserver.disconnect();
    activeObserver = null;
  }

  function paint() {
    if (!stage.isConnected) {
      if (activeObserver) {
        activeObserver.disconnect();
        activeObserver = null;
      }
      return;
    }
    const rect = stage.getBoundingClientRect();
    if (!rect.width || !rect.height) return;
    if (getComputedStyle(svg).display === 'none') {
      svg.replaceChildren();
      return;
    }

    svg.setAttribute('viewBox', '0 0 ' + Math.round(rect.width) + ' ' + Math.round(rect.height));
    const center = (node) => {
      const r = node.getBoundingClientRect();
      return {
        x: r.left - rect.left + r.width / 2,
        y: r.top - rect.top + r.height / 2,
      };
    };

    const gwIn = stage.querySelector('[data-port="gw-in"]');
    const gwOut = stage.querySelector('[data-port="gw-out"]');
    const ins = [...stage.querySelectorAll('[data-port="in"]')];
    const outs = [...stage.querySelectorAll('[data-port="out"]')];
    const paths = [];

    const addCurve = (a, b, active) => {
      // Proportional control handle: never exceeds 44% of the horizontal gap,
      // preventing Bezier overshoot and kinked S-loops at any viewport width.
      const gap = Math.abs(b.x - a.x);
      const dx = Math.min(gap * 0.44, Math.max(18, gap * 0.42));
      const d = 'M ' + a.x.toFixed(1) + ' ' + a.y.toFixed(1)
        + ' C ' + (a.x + dx).toFixed(1) + ' ' + a.y.toFixed(1) + ', '
        + (b.x - dx).toFixed(1) + ' ' + b.y.toFixed(1) + ', '
        + b.x.toFixed(1) + ' ' + b.y.toFixed(1);
      paths.push(svgEl('path', { d, class: 'wire-path' + (active ? ' active' : '') }));
      if (active) {
        paths.push(svgEl('path', {
          d,
          pathLength: '100',
          class: 'wire-flow' + (paused ? ' paused' : ''),
        }));
      }
    };

    if (gwIn) {
      const target = center(gwIn);
      for (const p of ins) addCurve(center(p), target, p.dataset.active !== '0');
    }
    if (gwOut) {
      const origin = center(gwOut);
      for (const p of outs) addCurve(origin, center(p), p.dataset.active === '1');
    }

    svg.replaceChildren(...paths);
  }

  requestAnimationFrame(paint);
  if (typeof ResizeObserver !== 'undefined') {
    activeObserver = new ResizeObserver(() => requestAnimationFrame(paint));
    activeObserver.observe(stage);
  }
}

export function render(root, state) {
  const d = state.data;

  if (!d) {
    root.append(
      el('div', { class: 'topo-header' },
        el('div', { class: 'topo-kicker' }, el('span', { text: t('ov_kicker') }))),
    );
    if (state.keyRequired) {
      root.append(
        el('div', { class: 'empty-state' },
          icon('key'),
          el('p', { text: t('ov_wait_key') }),
          el('button', {
            type: 'button',
            class: 'primary',
            text: t('key_btn'),
            onclick: () => window.dispatchEvent(new Event('modelmux:open-key')),
          })),
      );
      return;
    }
    root.append(skeleton(4, 'topology'));
    return;
  }

  const origin = location.origin;
  const fmt = d.api_format || 'dual';
  const endpoint = fmt === 'anthropic' ? origin : origin + '/v1';
  const models = d.models || [];
  const loadedCount = models.filter((m) => m.loaded).length;
  const backends = d.backends || [];
  const activeBackends = backends.filter(backendOnline).length;
  const routes = d.routes || [];
  const paused = Boolean(d.paused);
  const admin = d.admin === true;
  const an = state.analytics;
  const topModel = an && an.top_models && an.top_models[0] ? an.top_models[0] : null;
  const tokens = (an && an.tokens) || { input: 0, output: 0, total: 0 };

  const openConnect = (client) => {
    window.dispatchEvent(new CustomEvent('modelmux:open-connect', { detail: { client } }));
  };

  // ---- Top KPI Summary Strip (Keys, Tokens, Top Model, Unified Pool) ------
  const topModelVal = topModel
    ? el('div', { class: 'kpi-value' },
      brandTile(inferBrand(topModel.model, backendKind(topModel.backend), false), 'sm'),
      el('span', { class: 'kpi-value-text', text: topModel.model, title: topModel.model }))
    : el('div', { class: 'kpi-value dim', text: '—' });

  root.append(
    el('div', { class: 'kpi-strip' },
      el('button', { type: 'button', class: 'kpi-card clickable', onclick: () => navigate('/analytics') },
        el('div', { class: 'kpi-label', text: t('ov_kpi_keys') }),
        el('div', { class: 'kpi-value', text: fmtNum(an ? an.active_keys_used : 0) }),
        el('div', { class: 'kpi-sub', text: t('ov_kpi_keys_sub', String(an ? an.keys_configured : 0)) })),
      el('button', { type: 'button', class: 'kpi-card clickable', onclick: () => navigate('/analytics') },
        el('div', { class: 'kpi-label', text: t('ov_kpi_tokens') }),
        el('div', { class: 'kpi-value', text: fmtCompact(tokens.total) }),
        el('div', { class: 'kpi-sub', text: t('ov_kpi_tokens_sub', fmtCompact(tokens.input), fmtCompact(tokens.output)) })),
      el('button', { type: 'button', class: 'kpi-card clickable', onclick: () => navigate('/analytics') },
        el('div', { class: 'kpi-label', text: t('ov_kpi_top_model') }),
        topModelVal,
        el('div', { class: 'kpi-sub', text: topModel ? t('ov_kpi_top_sub', fmtNum(topModel.requests)) : t('ov_kpi_top_none') })),
      el('button', { type: 'button', class: 'kpi-card clickable', onclick: () => navigate('/backends') },
        el('div', { class: 'kpi-label', text: t('ov_kpi_pool') }),
        el('div', { class: 'kpi-value', text: activeBackends + '/' + backends.length }),
        el('div', { class: 'kpi-sub', text: t('ov_kpi_pool_sub', String(models.length)) }))),
  );

  // ---- Header + Live API Export Format Switcher ---------------------------
  const fmtSeg = el('div', { class: 'format-seg', role: 'group', 'aria-label': t('ov_format_switch') });
  for (const mode of ['dual', 'openai', 'anthropic']) {
    fmtSeg.append(el('button', {
      type: 'button',
      'aria-pressed': fmt === mode ? 'true' : 'false',
      disabled: !admin,
      title: admin ? t('fmt_' + mode) : t('b_no_scope'),
      text: t('fmt_' + mode + '_short'),
      onclick: async () => {
        if (!admin || fmt === mode) return;
        await saveGatewayFormat(mode, state);
      },
    }));
  }

  root.append(
    el('div', { class: 'ov-top-bar' },
      el('div', { class: 'topo-kicker' }, el('span', { text: t('ov_kicker') })),
      el('div', { class: 'chips' },
        el('span', { class: 'dim', text: t('ov_format_switch') + ':' }),
        fmtSeg)),
  );

  // ---- Left column: Inbound API clients (Anthropic, OpenAI, Ollama) -------
  const clientCard = (brand, title, badge, statusText, clientKey, active) => el('button', {
    type: 'button',
    class: 'node-card interactive',
    onclick: () => openConnect(clientKey),
  },
    brandTile(brand),
    el('div', { class: 'node-body' },
      el('div', { class: 'node-title', text: title }),
      el('div', { class: 'node-meta' },
        el('span', { class: 'node-badge', text: badge }),
        el('span', { text: statusText }))),
    el('span', {
      class: 'port port-right' + (active ? ' active' : ''),
      'data-port': 'in',
      'data-active': active ? '1' : '0',
      'aria-hidden': 'true',
    }));

  const leftCol = el('section', { class: 'topo-col topo-col-in' },
    el('div', { class: 'topo-col-head' },
      el('span', { text: t('ov_inbound_title') }),
      el('span', { class: 'topo-col-tag', text: t('ov_inbound_tag') })),
    clientCard('anthropic', t('ov_client_anthropic_title'), t('ov_client_anthropic_badge'), t('ov_client_anthropic_state'), 'claude', fmt !== 'openai'),
    clientCard('openai', t('ov_client_openai_title'), t('ov_client_openai_badge'), t('ov_client_openai_state'), 'cursor', fmt !== 'anthropic'),
    clientCard('ollama', t('ov_client_ollama_title'), t('ov_client_ollama_badge'), t('ov_client_ollama_state'), 'ollama', true),
    el('button', { type: 'button', class: 'dash-card center', onclick: () => navigate('/connect') },
      icon('link', 'ico-sm'),
      el('span', { text: t('ov_connect_guide') })));

  // ---- Center column: modelmux Unified Gateway Hero Card ------------------
  const toggleBtn = el('button', {
    type: 'button',
    class: 'switch',
    role: 'switch',
    'aria-checked': paused ? 'false' : 'true',
    'aria-label': t('ov_gw_pause_aria'),
    disabled: !admin,
    title: admin ? t('ov_gw_pause_aria') : t('b_no_scope'),
  }, el('span', { class: 'switch-thumb' }));

  toggleBtn.addEventListener('click', async () => {
    if (!admin) return;
    const nextPause = !Boolean(state.data && state.data.paused);
    toggleBtn.disabled = true;
    try {
      const res = await api(nextPause ? '/hub/v1/pause' : '/hub/v1/resume', { method: 'POST' });
      const body = await res.json().catch(() => null);
      if (!res.ok) {
        const msg = (body && body.error && body.error.message) || String(res.status);
        toast(t('ov_gw_pause_err') + msg, 'bad');
        return;
      }
      if (state.data) state.data.paused = nextPause;
      toast(nextPause ? t('ov_gw_paused_msg', String((body && body.unloaded) || 0)) : t('ov_gw_resumed_msg'), 'ok');
      window.dispatchEvent(new Event('modelmux:refresh'));
    } catch (err) {
      toast(t('ov_gw_pause_err') + err.message, 'bad');
    } finally {
      toggleBtn.disabled = false;
    }
  });

  const epVal = el('span', { class: 'gw-well-val', text: endpoint, title: endpoint });
  const epCopy = el('button', { type: 'button', text: t('ov_gw_copy') });
  epCopy.addEventListener('click', async () => {
    const ok = await copyText(endpoint, epVal);
    epCopy.replaceChildren(icon('check', 'ico-sm'), el('span', { text: ok ? t('copied') : t('copy_hint') }));
    toast(ok ? t('copied') : t('copy_hint'), ok ? 'ok' : '');
    setTimeout(() => {
      epCopy.textContent = t('ov_gw_copy');
    }, 1600);
  });

  let keyWell;
  if (state.key) {
    const kVal = el('span', { class: 'gw-well-val', text: keyRevealed ? state.key : maskSecret(state.key) });
    const kReveal = el('button', { type: 'button', class: 'ghost', text: keyRevealed ? t('ov_gw_hide') : t('ov_gw_show') });
    const kCopy = el('button', { type: 'button', text: t('ov_gw_copy') });
    const kChange = el('button', {
      type: 'button',
      text: t('ov_gw_change'),
      onclick: () => window.dispatchEvent(new Event('modelmux:open-key')),
    });
    kReveal.addEventListener('click', () => {
      keyRevealed = !keyRevealed;
      kVal.textContent = keyRevealed ? state.key : maskSecret(state.key);
      kReveal.textContent = keyRevealed ? t('ov_gw_hide') : t('ov_gw_show');
    });
    kCopy.addEventListener('click', async () => {
      const ok = await copyText(state.key, kVal);
      kCopy.replaceChildren(icon('check', 'ico-sm'), el('span', { text: ok ? t('copied') : t('copy_hint') }));
      toast(ok ? t('copied') : t('copy_hint'), ok ? 'ok' : '');
      setTimeout(() => {
        kCopy.textContent = t('ov_gw_copy');
      }, 1600);
    });
    keyWell = el('div', { class: 'gw-well' }, kVal, el('div', { class: 'gw-well-actions' }, kReveal, kCopy, kChange));
  } else {
    keyWell = el('div', { class: 'gw-well' },
      el('span', { class: 'gw-well-val dim', text: t('ov_gw_key_open') }),
      el('div', { class: 'gw-well-actions' },
        el('button', {
          type: 'button',
          text: t('ov_gw_change'),
          onclick: () => window.dispatchEvent(new Event('modelmux:open-key')),
        })));
  }

  const uptimeNode = el('span', { 'data-uptime': '1', text: fmtUptime(d.machine.uptime_s) });
  const subText = el('div', { class: 'gw-sub' },
    t('ov_gw_sub', d.machine.hostname + ' · ' + d.machine.os + '/' + d.machine.arch),
    ' · ',
    uptimeNode);

  const gwCard = el('article', { class: 'gw-card' },
    el('span', { class: 'port port-left active', 'data-port': 'gw-in', 'aria-hidden': 'true' }),
    el('span', { class: 'port port-right active', 'data-port': 'gw-out', 'aria-hidden': 'true' }),
    el('div', { class: 'gw-inner' },
      el('div', { class: 'gw-head' },
        el('div', { class: 'gw-brand' },
          el('span', { class: 'brand-mark lg' }, icon('brand')),
          el('div', {},
            el('div', { class: 'gw-title', text: t('ov_gw_title') }),
            subText)),
        toggleBtn),
      el('div', { class: 'hub-note-pill', text: t('ov_hub_banner', String(backends.length)) }),
      el('div', { class: 'gw-block' },
        el('div', { class: 'gw-block-label' },
          el('span', { text: t('ov_gw_endpoint') + ' · ' + t('fmt_' + fmt) }),
          el('span', { class: 'gw-block-hint', text: isLoopbackHost() ? t('ov_gw_local_only') : t('ov_gw_network') })),
        el('div', { class: 'gw-well' }, epVal, el('div', { class: 'gw-well-actions' }, epCopy))),
      el('div', { class: 'gw-block' },
        el('div', { class: 'gw-block-label' },
          el('span', { text: t('ov_gw_key') })),
        keyWell),
      el('div', { class: 'gw-tiles' },
        el('button', { type: 'button', class: 'gw-tile', onclick: () => navigate('/models') },
          el('span', { class: 'gw-tile-k', text: t('ov_gw_models_tile') }),
          el('span', { class: 'gw-tile-v' },
            el('span', { text: t('ov_gw_models_val', String(models.length), String(loadedCount)) }),
            el('span', { class: 'gw-tile-link', text: t('ov_gw_manage') }))),
        el('button', { type: 'button', class: 'gw-tile', onclick: () => navigate('/routes') },
          el('span', { class: 'gw-tile-k', text: t('ov_gw_routes_tile') }),
          el('span', { class: 'gw-tile-v' },
            el('span', { text: routes.length ? t('ov_gw_routes_val', String(routes.length)) : t('ov_gw_routes_direct') }),
            el('span', { class: 'gw-tile-link', text: t('ov_gw_manage') }))))),
    el('div', { class: 'gw-stats' },
      el('div', { class: 'gw-stat' },
        el('div', { class: 'gw-stat-val', text: activeBackends + '/' + backends.length }),
        el('div', { class: 'gw-stat-lbl', text: t('ov_stat_nodes') })),
      el('div', { class: 'gw-stat' },
        el('div', { class: 'gw-stat-val', text: fmtNum(state.metrics.total) }),
        el('div', { class: 'gw-stat-lbl', text: t('ov_stat_requests') })),
      el('div', { class: 'gw-stat' },
        el('div', { class: 'gw-stat-val', text: loadedCount + '/' + models.length }),
        el('div', { class: 'gw-stat-lbl', text: t('ov_stat_models') }))));

  const centerCol = el('section', { class: 'topo-col topo-col-gw' }, gwCard);

  // ---- Right column: ALL Connected Providers Pooled Together --------------
  const rightCol = el('section', { class: 'topo-col topo-col-out' },
    el('div', { class: 'topo-col-head' },
      el('span', { text: t('ov_providers_title') }),
      el('span', { class: 'topo-col-tag', text: activeBackends + ' / ' + backends.length })));

  if (!backends.length) {
    rightCol.append(el('div', { class: 'node-card' },
      el('span', { class: 'node-ico' }, icon('backends')),
      el('div', { class: 'node-body' },
        el('div', { class: 'node-title dim', text: t('ov_provider_none') }))));
  } else {
    backends.forEach((b, idx) => {
      const bModels = modelsOn(d, b.name);
      const isOnline = backendOnline(b);
      const kind = backendKind(b.name);
      const brand = inferBrand(b.name, kind, b.remote);
      const sampleModel = bModels[0] ? bModels[0].id : (isOnline ? t('ov_provider_empty') : t('b_status_offline'));
      const card = el('div', {
        class: 'provider-card',
        tabindex: '0',
        role: 'button',
        onclick: () => navigate('/backends'),
      },
        el('span', {
          class: 'port port-left' + (isOnline ? ' active' : ''),
          'data-port': 'out',
          'data-active': isOnline ? '1' : '0',
          'aria-hidden': 'true',
        }),
        el('div', { class: 'provider-top' },
          brandTile(brand),
          el('div', { class: 'node-body' },
            el('div', { class: 'bar-head' },
              el('span', { class: 'node-title', text: b.name }),
              el('span', { class: 'dot' + (isOnline ? ' ok' : ' bad') })),
            el('div', { class: 'node-meta' },
              el('span', {
                class: 'node-badge' + (idx === 0 ? ' primary' : ''),
                text: idx === 0 ? t('ov_provider_primary', '1') : t('ov_provider_rank', String(idx + 1)),
              }),
              el('span', { text: t('ov_provider_models', String(bModels.length)) })))),
        el('div', { class: 'provider-foot' },
          el('span', { class: 'provider-pill', text: sampleModel, title: sampleModel }),
          el('span', {
            class: 'node-badge' + (b.remote ? ' remote' : ''),
            text: kind ? t('b_kind_' + kind) : (b.remote ? t('b_remote') : t('b_local')),
          })));

      card.addEventListener('keydown', (ev) => {
        if (ev.key === 'Enter' || ev.key === ' ') {
          ev.preventDefault();
          navigate('/backends');
        }
      });
      rightCol.append(card);
    });
  }

  rightCol.append(el('button', {
    type: 'button',
    class: 'dash-card',
    onclick: () => navigate('/backends', { type: 'add-backend' }),
  },
    el('span', { class: 'node-ico' }, icon('plus', 'ico-sm')),
    el('div', { class: 'node-body' },
      el('div', { class: 'node-title', text: t('ov_provider_connect') }),
      el('div', { class: 'dash-sub', text: t('ov_provider_connect_sub') }))));

  const wires = svgEl('svg', { class: 'topo-wires', 'aria-hidden': 'true' });
  const stage = el('div', { class: 'topo-stage' }, wires, leftCol, centerCol, rightCol);
  root.append(stage);

  wireTopology(stage, wires, paused);

  // ---- Extra sections below topology (Conflicts & Memory Budgets) --------
  const extra = el('div', { class: 'ov-extra' });
  let hasExtra = false;

  if ((d.conflicts || []).length) {
    hasExtra = true;
    extra.append(el('h2', { text: t('ov_conflicts') }));
    for (const c of d.conflicts) {
      extra.append(el('p', { class: 'banner alert spaced' },
        icon('alert', 'ico-sm'),
        el('strong', { class: 'mono', text: c.id }),
        ' ' + t('ov_conflict_tail', c.kept, c.dropped, c.kept)));
    }
  }

  const budgeted = backends.filter((b) => b.budget_mb);
  if (budgeted.length) {
    hasExtra = true;
    extra.append(el('h2', { text: t('ov_memory') }));
    const bGrid = el('div', { class: 'budget-grid' });
    for (const b of budgeted) {
      bGrid.append(el('div', { class: 'card' },
        el('div', { class: 'bar-head' },
          el('strong', { text: b.name }),
          el('span', { class: 'mono dim', text: fmtMB(b.used_mb || 0) + ' / ' + fmtMB(b.budget_mb) })),
        el('meter', { class: 'bar', min: '0', max: String(b.budget_mb), value: String(b.used_mb || 0) })));
    }
    extra.append(bGrid);
  }

  if (hasExtra) root.append(extra);
}
