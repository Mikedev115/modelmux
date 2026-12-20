// Shared state and small helpers. Every value that came from the hub is put
// on the page as a text node, never as markup: model ids come from backends
// on other machines.
export const KEY_STORE = 'modelmux.key';

export const state = {
  key: sessionStorage.getItem(KEY_STORE) || '',
  data: null,
  config: null,
  analytics: null,
  running: [],
  metrics: {
    total: null,
    ok: 0,
    errors: 0,
    rejectedTotal: 0,
    inflightTotal: 0,
    models: [],
    raw: '',
  },
  keyRequired: false,
  error: null,
  // Navigation intents let one view hand context to another (e.g. "Try this
  // model" from Models, or "+ Connect backend" from Overview).
  intent: null,
};

export function el(tag, attrs, ...kids) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k === 'class') node.className = v;
    else if (k === 'text') node.textContent = String(v);
    else if (k.startsWith('on') && typeof v === 'function') node.addEventListener(k.slice(2), v);
    else node.setAttribute(k, String(v));
  }
  for (const kid of kids.flat()) {
    if (kid === null || kid === undefined || kid === false) continue;
    node.append(kid instanceof Node ? kid : document.createTextNode(String(kid)));
  }
  return node;
}

// skeleton renders shimmering placeholders that match the card rhythm of each
// page before the first hub snapshot arrives.
export function skeleton(rows, variant) {
  if (variant === 'topology') {
    const col = (n) => el('div', { class: 'skel-col' }, Array.from({ length: n }, () => el('div', { class: 'skel-card' })));
    return el('div', { class: 'skel-topology', 'aria-label': 'loading' },
      col(3),
      el('div', { class: 'skel-hero' }),
      col(2));
  }
  const box = el('div', { class: 'skeleton-box', 'aria-label': 'loading' });
  for (let i = 0; i < rows; i += 1) box.append(el('div', { class: 'skeleton' }));
  return box;
}

export function fmtBytes(n) {
  if (!n) return '—';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let value = n;
  let i = 0;
  while (value >= 1024 && i < units.length - 1) {
    value /= 1024;
    i += 1;
  }
  const shown = i === 0 || value >= 10 ? Math.round(value) : value.toFixed(1);
  return shown + ' ' + units[i];
}

export function fmtUptime(seconds) {
  if (seconds === null || seconds === undefined) return '—';
  const d = Math.floor(seconds / 86400);
  const h = Math.floor((seconds % 86400) / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  if (d) return d + 'd ' + h + 'h';
  if (h) return h + 'h ' + m + 'm';
  return m + 'm';
}

export function fmtMB(mb) {
  if (!mb) return '0';
  return (mb / 1024).toFixed(1) + ' GB';
}

export function fmtNum(n) {
  if (n === null || n === undefined) return '—';
  return Number(n).toLocaleString();
}

export function fmtCompact(n) {
  const v = Number(n || 0);
  if (!Number.isFinite(v)) return '0';
  if (v >= 1e9) return (v / 1e9).toFixed(2) + 'B';
  if (v >= 1e6) return (v / 1e6).toFixed(2) + 'M';
  if (v >= 1e4) return (v / 1e3).toFixed(1) + 'K';
  if (v >= 1e3) return (v / 1e3).toFixed(1) + 'K';
  return String(Math.round(v));
}

export function fmtMs(ms) {
  const n = Number(ms);
  if (!Number.isFinite(n)) return '—';
  if (n >= 10000) return (n / 1000).toFixed(1) + 's';
  if (n >= 1000) return (n / 1000).toFixed(2) + 's';
  return Math.round(n) + 'ms';
}

export function maskSecret(value) {
  if (!value) return '';
  if (value.length <= 8) return '••••••••';
  return value.slice(0, 5) + '••••••••' + value.slice(-4);
}

export async function api(path, init) {
  const headers = new Headers((init && init.headers) || {});
  if (state.key) headers.set('Authorization', 'Bearer ' + state.key);
  return fetch(path, Object.assign({}, init, { headers }));
}

export function setKey(value) {
  state.key = String(value || '').trim();
  if (state.key) sessionStorage.setItem(KEY_STORE, state.key);
  else sessionStorage.removeItem(KEY_STORE);
}

export function backendOf(data, name) {
  return ((data && data.backends) || []).find((b) => b.name === name) || null;
}

export function modelsOn(data, backend) {
  return ((data && data.models) || []).filter((m) => m.backend === backend);
}

// backendKind looks up a backend's declared kind from the cached admin config
// when available, so Overview, Models, Routes and Console can show provider icons.
export function backendKind(name) {
  const entries = (state.config && state.config.backends) || [];
  const found = entries.find((e) => e && e.spec && e.spec.name === name);
  return found ? found.kind : '';
}

function unescapePromLabel(raw) {
  return raw.replace(/\\(\\|"|n)/g, (_, c) => (c === 'n' ? '\n' : c));
}

function parsePromLabels(src) {
  const out = {};
  const re = /([a-zA-Z_][a-zA-Z0-9_]*)="((?:\\.|[^"\\])*)"/g;
  let m;
  while ((m = re.exec(src)) !== null) {
    out[m[1]] = unescapePromLabel(m[2]);
  }
  return out;
}

// parseMetrics decodes /hub/v1/metrics Prometheus text into KPI totals and a
// per-model breakdown while preserving the raw exposition text.
export function parseMetrics(text) {
  const raw = String(text || '');
  const byModel = new Map();
  let total = 0;
  let ok = 0;
  let errors = 0;
  let rejectedTotal = 0;
  let inflightTotal = 0;

  const ensure = (model) => {
    let row = byModel.get(model);
    if (!row) {
      row = { model, total: 0, ok: 0, errors: 0, rejected: 0, inflight: 0 };
      byModel.set(model, row);
    }
    return row;
  };

  for (const rawLine of raw.split('\n')) {
    const line = rawLine.trim();
    if (!line || line.startsWith('#')) continue;
    const braceStart = line.indexOf('{');
    const braceEnd = line.lastIndexOf('}');
    if (braceStart < 0 || braceEnd < braceStart) continue;
    const name = line.slice(0, braceStart);
    const labels = parsePromLabels(line.slice(braceStart + 1, braceEnd));
    const val = Number(line.slice(braceEnd + 1).trim());
    if (!Number.isFinite(val)) continue;
    const model = labels.model || '(unknown)';

    if (name === 'modelmux_requests_total') {
      const status = Number(labels.status || 0);
      const row = ensure(model);
      row.total += val;
      total += val;
      if (status >= 200 && status < 400) {
        row.ok += val;
        ok += val;
      } else if (status >= 400) {
        row.errors += val;
        errors += val;
      }
    } else if (name === 'modelmux_concurrency_rejected_total') {
      const row = ensure(model);
      row.rejected += val;
      rejectedTotal += val;
    } else if (name === 'modelmux_concurrency_inflight') {
      const row = ensure(model);
      row.inflight = val;
      inflightTotal += val;
    }
  }

  const models = [...byModel.values()].sort((a, b) => b.total - a.total || a.model.localeCompare(b.model));
  return { total, ok, errors, rejectedTotal, inflightTotal, models, raw };
}

// parseMetricsTotal sums modelmux_requests_total lines from /hub/v1/metrics.
export function parseMetricsTotal(text) {
  return parseMetrics(text).total;
}

// parseSlogLine parses one Go slog.NewTextHandler line (key=value and
// key="quoted value" pairs) into structured fields without failing on spaces
// inside quotes or brackets.
export function parseSlogLine(line) {
  const raw = String(line || '').trim();
  const attrs = [];
  const map = {};
  let i = 0;
  const n = raw.length;

  while (i < n) {
    while (i < n && raw[i] === ' ') i += 1;
    if (i >= n) break;
    const eq = raw.indexOf('=', i);
    if (eq < 0) break;
    const key = raw.slice(i, eq).trim();
    i = eq + 1;
    let val = '';
    if (i < n && raw[i] === '"') {
      i += 1;
      let buf = '';
      while (i < n && raw[i] !== '"') {
        if (raw[i] === '\\' && i + 1 < n) {
          i += 1;
          const esc = raw[i];
          if (esc === 'n') buf += '\n';
          else if (esc === 't') buf += '\t';
          else if (esc === 'r') buf += '\r';
          else buf += esc;
          i += 1;
          continue;
        }
        buf += raw[i];
        i += 1;
      }
      if (i < n && raw[i] === '"') i += 1;
      val = buf;
    } else if (i < n && raw[i] === '[') {
      const start = i;
      let depth = 0;
      while (i < n) {
        if (raw[i] === '[') depth += 1;
        else if (raw[i] === ']') {
          depth -= 1;
          if (depth === 0) {
            i += 1;
            break;
          }
        }
        i += 1;
      }
      val = raw.slice(start, i);
    } else {
      const start = i;
      while (i < n && raw[i] !== ' ') i += 1;
      val = raw.slice(start, i);
    }
    if (key) {
      map[key] = val;
      if (key !== 'level' && key !== 'msg' && key !== 'time') {
        attrs.push([key, val]);
      }
    }
  }

  return {
    level: (map.level || 'INFO').toUpperCase(),
    msg: map.msg || raw,
    time: map.time || '',
    attrs,
    map,
    raw,
  };
}

// navigate moves between SPA pages cleanly and optionally passes a one-shot
// intent object to the destination view.
export function navigate(path, intent) {
  state.intent = intent || null;
  if (location.pathname !== path) {
    history.pushState({}, '', path);
  }
  window.dispatchEvent(new Event('modelmux:navigate'));
}

export function consumeIntent(type) {
  if (!state.intent || (type && state.intent.type !== type)) return null;
  const out = state.intent;
  state.intent = null;
  return out;
}

// toast shows a subtle non-blocking confirmation pill at the bottom-right.
let toastTimer = null;
export function toast(message, kind) {
  const host = document.getElementById('toast');
  if (!host) return;
  host.textContent = String(message || '');
  host.className = 'toast show' + (kind ? ' ' + kind : '');
  host.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    host.classList.remove('show');
    toastTimer = setTimeout(() => {
      host.hidden = true;
    }, 220);
  }, 2200);
}

export async function copyText(text, fallbackNode) {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch (err) {
    if (fallbackNode) {
      const range = document.createRange();
      range.selectNodeContents(fallbackNode);
      const pick = window.getSelection();
      pick.removeAllRanges();
      pick.addRange(range);
    }
    return false;
  }
}
