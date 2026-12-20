import {
  api,
  backendKind,
  el,
  fmtCompact,
  fmtMs,
  fmtNum,
  skeleton,
} from '/ui/lib.js';
import { t } from '/ui/i18n.js';
import { brandTile, inferBrand, svgEl } from '/ui/icons.js';

let activeRange = '7d';
let loadedRange = '';
let loading = false;
let cachedData = null;

async function fetchAnalytics(range, state) {
  loading = true;
  loadedRange = range;
  try {
    const res = await api('/hub/v1/analytics?range=' + encodeURIComponent(range));
    if (res.ok) {
      cachedData = await res.json();
      if (range === '7d') state.analytics = cachedData;
    }
  } catch (err) {
    // Next poll or tab switch retries.
  } finally {
    loading = false;
  }
  window.dispatchEvent(new Event('modelmux:redraw'));
}

function buildTokenChart(series) {
  const rows = series || [];
  const hasData = rows.some((r) => (r.input_tokens || 0) + (r.output_tokens || 0) > 0);
  if (!hasData) {
    return el('p', { class: 'dim', text: t('an_chart_empty') });
  }

  const maxVal = Math.max(1, ...rows.map((r) => (r.input_tokens || 0) + (r.output_tokens || 0))) * 1.15;
  const W = 540;
  const H = 200;
  const padL = 46;
  const padR = 12;
  const padT = 14;
  const padB = 28;
  const chartW = W - padL - padR;
  const chartH = H - padT - padB;
  const step = chartW / Math.max(1, rows.length);
  const barW = Math.min(42, step * 0.56);

  const kids = [];
  for (let i = 0; i <= 3; i += 1) {
    const y = padT + (chartH / 3) * i;
    const val = Math.round(maxVal - (maxVal / 3) * i);
    kids.push(svgEl('line', {
      x1: padL,
      y1: y.toFixed(1),
      x2: W - padR,
      y2: y.toFixed(1),
      stroke: 'var(--line)',
      'stroke-dasharray': '3 3',
    }));
    const lbl = svgEl('text', {
      x: padL - 8,
      y: (y + 4).toFixed(1),
      'text-anchor': 'end',
      fill: 'var(--dim)',
      'font-size': '11',
    });
    lbl.textContent = fmtCompact(val);
    kids.push(lbl);
  }

  rows.forEach((r, idx) => {
    const x = padL + idx * step + (step - barW) / 2;
    const hIn = ((r.input_tokens || 0) / maxVal) * chartH;
    const hOut = ((r.output_tokens || 0) / maxVal) * chartH;
    const yIn = padT + chartH - hIn;
    const yOut = yIn - hOut;
    if (hIn > 0) {
      kids.push(svgEl('rect', {
        x: x.toFixed(1),
        y: yIn.toFixed(1),
        width: barW.toFixed(1),
        height: Math.max(2, hIn).toFixed(1),
        rx: '3',
        fill: 'var(--accent)',
      }));
    }
    if (hOut > 0) {
      kids.push(svgEl('rect', {
        x: x.toFixed(1),
        y: yOut.toFixed(1),
        width: barW.toFixed(1),
        height: Math.max(2, hOut).toFixed(1),
        rx: '3',
        fill: 'var(--purple)',
      }));
    }
    const tick = svgEl('text', {
      x: (x + barW / 2).toFixed(1),
      y: H - 8,
      'text-anchor': 'middle',
      fill: 'var(--dim)',
      'font-size': '11',
    });
    tick.textContent = r.label || '';
    kids.push(tick);
  });

  return svgEl('svg', { viewBox: '0 0 ' + W + ' ' + H, class: 'an-chart-svg' }, ...kids);
}

export function render(root, state) {
  if (!loading && (loadedRange !== activeRange || !cachedData)) {
    fetchAnalytics(activeRange, state);
  }
  const an = cachedData || state.analytics;

  const ranges = [
    ['24h', t('an_range_24h')],
    ['7d', t('an_range_7d')],
    ['30d', t('an_range_30d')],
    ['all', t('an_range_all')],
  ];
  const seg = el('div', { class: 'seg-pills', role: 'group' });
  for (const [key, label] of ranges) {
    seg.append(el('button', {
      type: 'button',
      'aria-pressed': activeRange === key ? 'true' : 'false',
      text: label,
      onclick: () => {
        activeRange = key;
        cachedData = null;
        fetchAnalytics(key, state);
      },
    }));
  }

  root.append(
    el('div', { class: 'page-head' },
      el('div', { class: 'page-head-text' },
        el('h1', { text: t('an_title') }),
        el('p', { class: 'lede', text: t('an_lede') })),
      el('div', { class: 'page-head-actions' },
        an ? el('span', { class: 'chip' + (an.persistent ? ' ok' : ''), text: an.persistent ? t('an_persistent') : t('an_memory_only') }) : null,
        seg)),
  );

  if (!an) {
    root.append(skeleton(6));
    return;
  }

  const tokens = an.tokens || { input: 0, output: 0, total: 0 };
  const keysTotal = Math.max(an.keys_configured || 0, an.active_keys_used || 0);

  // ---- 4 Hero KPI Cards ---------------------------------------------------
  root.append(
    el('div', { class: 'kpi-strip' },
      el('div', { class: 'kpi-card' },
        el('div', { class: 'kpi-label', text: t('an_kpi_keys') }),
        el('div', { class: 'kpi-value', text: fmtNum(an.active_keys_used || 0) }),
        el('div', { class: 'kpi-sub', text: t('an_kpi_keys_of', String(an.active_keys_used || 0), String(keysTotal)) })),
      el('div', { class: 'kpi-card' },
        el('div', { class: 'kpi-label', text: t('an_kpi_in') }),
        el('div', { class: 'kpi-value in', text: fmtCompact(tokens.input) }),
        el('div', { class: 'kpi-sub mono', text: fmtNum(tokens.input) + ' tok' })),
      el('div', { class: 'kpi-card' },
        el('div', { class: 'kpi-label', text: t('an_kpi_out') }),
        el('div', { class: 'kpi-value out', text: fmtCompact(tokens.output) }),
        el('div', { class: 'kpi-sub mono', text: fmtNum(tokens.output) + ' tok' })),
      el('div', { class: 'kpi-card' },
        el('div', { class: 'kpi-label', text: t('an_kpi_total') }),
        el('div', { class: 'kpi-value', text: fmtCompact(tokens.total) }),
        el('div', { class: 'kpi-sub', text: t('an_kpi_reqs', fmtNum(an.total_requests || 0), fmtNum(an.rejected_requests || 0)) }))),
  );

  // ---- Chart + Top Models Leaderboard ------------------------------------
  const chartCard = el('div', { class: 'card' },
    el('div', { class: 'bar-head' },
      el('h3', { text: t('an_chart_title') }),
      el('div', { class: 'an-chart-legend' },
        el('span', {}, el('span', { class: 'legend-dot in' }), 'Input'),
        el('span', {}, el('span', { class: 'legend-dot out' }), 'Output'))),
    buildTokenChart(an.series));

  const topModels = an.top_models || [];
  const topList = el('div', { class: 'leader-list' });
  if (!topModels.length) {
    topList.append(el('p', { class: 'dim', text: t('an_top_empty') }));
  } else {
    topModels.slice(0, 6).forEach((m, idx) => {
      const kind = backendKind(m.backend);
      const brand = inferBrand(m.model, kind, false);
      const fill = el('div', { class: 'leader-fill' });
      fill.style.width = Math.max(4, Math.min(100, Math.round(m.share_pct || 0))) + '%';
      topList.append(
        el('div', { class: 'leader-item' },
          el('div', { class: 'leader-head' },
            el('div', { class: 'leader-ident' },
              el('span', { class: 'leader-rank', text: '#' + (idx + 1) }),
              brandTile(brand, 'sm'),
              el('span', { class: 'leader-name', text: m.model, title: m.model })),
            el('span', { class: 'mono dim', text: fmtNum(m.requests) + ' · ' + fmtCompact(m.total_tokens) + ' tok · ' + fmtMs(m.avg_ms) })),
          el('div', { class: 'leader-bar' }, fill)),
      );
    });
  }

  const topCard = el('div', { class: 'card' },
    el('div', { class: 'bar-head' },
      el('h3', { text: t('an_top_title') }),
      el('span', { class: 'chip', text: String(topModels.length) })),
    topList);

  root.append(el('div', { class: 'an-grid' }, chartCard, topCard));

  // ---- Per-Key Usage Table ------------------------------------------------
  const keyRows = an.keys || [];
  const tbody = el('tbody');
  if (!keyRows.length) {
    tbody.append(el('tr', {}, el('td', { colspan: '6', class: 'dim', text: t('an_keys_empty') })));
  } else {
    for (const k of keyRows) {
      const limText = k.daily_limit
        ? fmtNum(k.daily_used || 0) + ' / ' + fmtNum(k.daily_limit)
        : (k.rpm_limit ? fmtNum(k.rpm_limit) + ' RPM' : t('models_limit_none'));
      tbody.append(
        el('tr', {},
          el('td', {},
            el('div', { text: k.name }),
            k.token_env ? el('div', { class: 'mono dim', text: k.token_env }) : null),
          el('td', {}, el('span', { class: 'proto-pill ' + (k.top_protocol || 'openai'), text: k.top_protocol || 'openai' })),
          el('td', { class: 'mono', text: fmtNum(k.requests) }),
          el('td', { class: 'mono', text: fmtCompact(k.input_tokens) + ' / ' + fmtCompact(k.output_tokens) + ' / ' + fmtCompact(k.total_tokens) }),
          el('td', { class: 'mono dim', text: limText }),
          el('td', { class: 'mono' + (k.rejected ? ' bad' : ' dim'), text: fmtNum(k.rejected || 0) })),
      );
    }
  }

  root.append(
    el('h2', { text: t('an_keys_title') }),
    el('div', { class: 'tablewrap' },
      el('table', {},
        el('thead', {}, el('tr', {},
          el('th', { text: t('an_col_key') }),
          el('th', { text: t('an_col_proto') }),
          el('th', { text: t('an_col_reqs') }),
          el('th', { text: t('an_col_tokens') }),
          el('th', { text: t('an_col_limit') }),
          el('th', { text: t('an_col_rejected') }))),
        tbody)),
  );
}
