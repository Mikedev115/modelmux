// Collapsible Bottom Observability Console Drawer.
// Powered by existing modelmux endpoints: /hub/v1/logs, /hub/v1/running,
// /hub/v1/metrics, /hub/v1/inflight/{id}/cancel, and /hub/v1/models/{id}/unload.

import {
  api,
  backendKind,
  copyText,
  el,
  fmtBytes,
  fmtMs,
  fmtNum,
  navigate,
  parseSlogLine,
  state,
  toast,
} from '/ui/lib.js';
import { t } from '/ui/i18n.js';
import { icon, kindIcon } from '/ui/icons.js';
import { isActive, loadSlot } from '/ui/status.js';

const STORE_OPEN = 'modelmux.console.open';
const STORE_TAB = 'modelmux.console.tab';
const STORE_H = 'modelmux.console.h';

const TABS = [
  { id: 'requests', key: 'con_tab_requests', icon: 'activity' },
  { id: 'inflight', key: 'con_tab_inflight', icon: 'bolt' },
  { id: 'logs', key: 'con_tab_logs', icon: 'logs' },
  { id: 'metrics', key: 'con_tab_metrics', icon: 'metrics' },
];

const VALID_TABS = new Set(TABS.map((x) => x.id));

const drawer = document.getElementById('console-drawer');
const resizeHandle = document.getElementById('console-resize');
const toggleBtn = document.getElementById('console-toggle');
const dockPills = document.getElementById('dock-pills');
const dockTicker = document.getElementById('dock-ticker');
const tabsHost = document.getElementById('console-tabs');
const sizeGroup = document.getElementById('console-size-group');
const subbar = document.getElementById('console-subbar');
const mainPane = document.getElementById('console-main');
const inspector = document.getElementById('console-inspector');

const con = {
  open: localStorage.getItem(STORE_OPEN) === '1',
  tab: VALID_TABS.has(localStorage.getItem(STORE_TAB)) ? localStorage.getItem(STORE_TAB) : 'requests',
  height: localStorage.getItem(STORE_H) || 'default',
  paused: false,
  search: '',
  reqFilter: 'all', // all | ok | err
  logLevel: 'all',  // all | info | warn
  rawMode: false,
  promRaw: false,
  showMem: false,
  rawLines: [],
  entries: [],      // parsed entries with stable id
  clearedAt: 0,     // index offset into rawLines after client-side Clear
  lastRawText: '',
  selectedKey: '',
  selectedEntry: null,
  pollTimer: null,
  fetching: false,
};

function statusClass(code) {
  const n = Number(code);
  if (n >= 200 && n < 300) return 'ok';
  if (n === 429 || (n >= 300 && n < 400)) return 'warn';
  if (n >= 400) return 'bad';
  return 'info';
}

function levelClass(level) {
  const l = String(level || '').toUpperCase();
  if (l === 'ERROR') return 'bad';
  if (l === 'WARN' || l === 'WARNING') return 'warn';
  return 'info';
}

function latencyClass(ms) {
  const n = Number(ms);
  if (!Number.isFinite(n)) return '';
  if (n >= 10000) return 'lat-very-slow';
  if (n >= 2000) return 'lat-slow';
  return '';
}

function shareBucket(part, total) {
  if (!total || !part) return 'w0';
  const pct = Math.max(0, Math.min(100, Math.round((part / total) * 10) * 10));
  return 'w' + String(pct);
}

function memTone(part, total) {
  if (!total || !part) return 'ok';
  const ratio = part / total;
  if (ratio >= 0.9) return 'bad';
  if (ratio >= 0.75) return 'warn';
  return 'ok';
}

function memorySnapshot() {
  const models = (state.data && state.data.models) || [];
  const backends = (state.data && state.data.backends) || [];
  const sizeByKey = new Map();
  const sizeById = new Map();
  for (const m of models) {
    if (!m) continue;
    const sz = m.size_bytes || 0;
    sizeByKey.set(m.id + '|' + m.backend, sz);
    if (!sizeById.has(m.id) || sz > sizeById.get(m.id)) sizeById.set(m.id, sz);
  }
  const budgetByBackend = new Map();
  const budgets = [];
  let totalBudgetBytes = 0;
  let totalUsedBytes = 0;
  for (const b of backends) {
    if (b && b.budget_mb > 0) {
      const budgetBytes = b.budget_mb * 1024 * 1024;
      const usedBytes = (b.used_mb || 0) * 1024 * 1024;
      const item = { name: b.name, budgetBytes, usedBytes };
      budgetByBackend.set(b.name, item);
      budgets.push(item);
      totalBudgetBytes += budgetBytes;
      totalUsedBytes += usedBytes;
    }
  }
  const loaded = (state.running || []).filter((r) => r.loaded);
  let loadedBytes = 0;
  for (const r of loaded) {
    const key = r.model + '|' + r.backend;
    loadedBytes += sizeByKey.has(key) ? sizeByKey.get(key) : (sizeById.get(r.model) || 0);
  }
  return {
    loadedBytes,
    sizeByKey,
    sizeById,
    budgetByBackend,
    budgets,
    totalBudgetBytes,
    totalUsedBytes,
  };
}

function modelSizeBytes(mem, model, backend) {
  const key = model + '|' + backend;
  if (mem.sizeByKey.has(key)) return mem.sizeByKey.get(key);
  return mem.sizeById.get(model) || 0;
}

function activeInflightCount() {
  let n = 0;
  for (const r of state.running || []) {
    if (r.ids && r.ids.length) n += r.ids.length;
    else if (r.inflight) n += r.inflight;
  }
  return n;
}

function visibleEntries() {
  const start = Math.min(con.clearedAt, con.entries.length);
  return con.entries.slice(start);
}

function requestEntries() {
  const list = visibleEntries();
  const fallbacks = new Set();
  for (const e of list) {
    if (e.msg === 'route fell back' && e.map.model) {
      fallbacks.add(e.map.model + '|' + (e.map.backend || ''));
    }
  }
  const out = [];
  for (const e of list) {
    if (e.msg !== 'request') continue;
    const isFb = Boolean(
      (e.map.served_as && e.map.model && e.map.served_as !== e.map.model) ||
      fallbacks.has((e.map.model || '') + '|' + (e.map.backend || '')),
    );
    out.push(Object.assign({}, e, { isFallback: isFb }));
  }
  return out;
}

// ---- Persistence & Open/Close/Resize -------------------------------------

function syncDrawerAttributes() {
  drawer.dataset.open = con.open ? 'true' : 'false';
  drawer.dataset.h = con.height;
  toggleBtn.setAttribute('aria-expanded', con.open ? 'true' : 'false');
  const navBtn = document.getElementById('nav-console');
  if (navBtn) navBtn.setAttribute('aria-pressed', con.open ? 'true' : 'false');
}

export function isConsoleOpen() {
  return con.open;
}

export function setConsoleOpen(open, tabName, filterOverride) {
  con.open = Boolean(open);
  localStorage.setItem(STORE_OPEN, con.open ? '1' : '0');
  if (tabName && VALID_TABS.has(tabName)) {
    con.tab = tabName;
    localStorage.setItem(STORE_TAB, con.tab);
  }
  if (filterOverride && con.tab === 'requests') {
    con.reqFilter = filterOverride;
  }
  syncDrawerAttributes();
  renderAll();
  if (con.open) {
    pollNow();
  }
}

export function toggleConsole() {
  setConsoleOpen(!con.open);
}

export function closeInspector() {
  if (!con.selectedEntry) return false;
  con.selectedKey = '';
  con.selectedEntry = null;
  renderInspector();
  for (const tr of mainPane.querySelectorAll('tr.selected')) tr.classList.remove('selected');
  return true;
}

function setHeightPreset(h) {
  con.height = h;
  localStorage.setItem(STORE_H, h);
  drawer.dataset.h = h;
  renderSizeGroup();
}

function wireDragResize() {
  let dragging = false;
  resizeHandle.addEventListener('pointerdown', (ev) => {
    if (!con.open) return;
    dragging = true;
    drawer.dataset.resizing = '1';
    resizeHandle.setPointerCapture(ev.pointerId);
    ev.preventDefault();
  });
  resizeHandle.addEventListener('pointermove', (ev) => {
    if (!dragging) return;
    const rawH = window.innerHeight - ev.clientY;
    const clamped = Math.max(180, Math.min(640, rawH));
    const snapped = Math.round(clamped / 20) * 20;
    const next = String(snapped);
    if (next !== con.height) {
      con.height = next;
      drawer.dataset.h = next;
    }
  });
  const endDrag = (ev) => {
    if (!dragging) return;
    dragging = false;
    delete drawer.dataset.resizing;
    localStorage.setItem(STORE_H, con.height);
    renderSizeGroup();
    try {
      resizeHandle.releasePointerCapture(ev.pointerId);
    } catch (err) {
      // Ignore if pointer capture already released.
    }
  };
  resizeHandle.addEventListener('pointerup', endDrag);
  resizeHandle.addEventListener('pointercancel', endDrag);
}

// ---- Data Fetching -------------------------------------------------------

function ingestLogs(text) {
  if (text === con.lastRawText) return false;
  con.lastRawText = text;
  const lines = String(text || '').split('\n').filter((l) => l.trim() !== '');
  // If the ring wrapped or hub restarted with fewer lines, reset clear cursor.
  if (lines.length < con.clearedAt) con.clearedAt = 0;
  con.rawLines = lines;
  con.entries = lines.map((line, idx) => {
    const parsed = parseSlogLine(line);
    parsed.idx = idx;
    parsed.key = idx + ':' + line.slice(0, 64);
    return parsed;
  });
  return true;
}

export async function pollLogs() {
  if (state.keyRequired || con.paused || document.hidden) return false;
  try {
    const res = await api('/hub/v1/logs?limit=500');
    if (!res.ok) return false;
    const text = await res.text();
    return ingestLogs(text);
  } catch (err) {
    return false;
  }
}

export async function pollRunning() {
  if (state.keyRequired || document.hidden) return false;
  try {
    const res = await api('/hub/v1/running');
    if (!res.ok) return false;
    const body = await res.json();
    const next = (body && body.running) || [];
    const prevJSON = JSON.stringify(state.running || []);
    const nextJSON = JSON.stringify(next);
    state.running = next;
    return prevJSON !== nextJSON;
  } catch (err) {
    return false;
  }
}

export async function pollNow() {
  if (con.fetching || state.keyRequired) return;
  con.fetching = true;
  try {
    let changed = false;
    if (con.open) {
      if (con.tab === 'requests' || con.tab === 'logs') {
        changed = (await pollLogs()) || changed;
      } else if (con.tab === 'inflight') {
        changed = (await pollRunning()) || changed;
      } else if (con.tab === 'metrics') {
        changed = (await pollRunning()) || changed;
      }
    } else {
      // Lightweight ticker sync when collapsed only if we have no lines yet.
      if (!con.entries.length) {
        changed = (await pollLogs()) || changed;
      }
    }
    if (changed) {
      renderDock();
      renderTabs();
      if (con.open) renderBody();
    }
  } finally {
    con.fetching = false;
  }
}

// ---- Rendering: Top Bar, Dock, Tabs, Size Controls -----------------------

function renderToggle() {
  toggleBtn.replaceChildren(
    icon('chevronUp', 'ico-xs chev-ico'),
    el('span', { text: t('con_title') }),
  );
  toggleBtn.title = t('con_toggle_aria');
  toggleBtn.setAttribute('aria-label', t('con_toggle_aria'));
}

function renderDock() {
  const total = state.metrics.total;
  const errs = state.metrics.errors || 0;
  const active = activeInflightCount();

  const reqPill = el('button', {
    type: 'button',
    class: 'dock-pill',
    text: t('con_dock_req', total === null ? '—' : fmtNum(total)),
    onclick: () => setConsoleOpen(true, 'requests', 'all'),
  });
  const activePill = el('button', {
    type: 'button',
    class: 'dock-pill' + (active > 0 ? ' ok' : ''),
    onclick: () => setConsoleOpen(true, 'inflight'),
  },
    active > 0 ? el('span', { class: 'dot ok' }) : null,
    el('span', { text: t('con_dock_active', String(active)) }));
  const errPill = el('button', {
    type: 'button',
    class: 'dock-pill' + (errs > 0 ? ' bad' : ''),
    text: t('con_dock_err', fmtNum(errs)),
    onclick: () => setConsoleOpen(true, 'requests', errs > 0 ? 'err' : 'all'),
  });

  dockPills.replaceChildren(reqPill, activePill, errPill);

  // Latest request or log ticker on the right when collapsed.
  const reqs = requestEntries();
  const lastReq = reqs[reqs.length - 1];
  if (lastReq) {
    const status = lastReq.map.status || '—';
    dockTicker.replaceChildren(
      el('span', { class: 'st-badge ' + statusClass(status), text: status }),
      el('span', { text: (lastReq.map.model || '—') + (lastReq.map.ms ? ' · ' + fmtMs(lastReq.map.ms) : '') }),
    );
  } else if (con.entries.length) {
    const last = con.entries[con.entries.length - 1];
    dockTicker.replaceChildren(
      el('span', { class: 'st-badge ' + levelClass(last.level), text: last.level }),
      el('span', { text: last.msg }),
    );
  } else {
    dockTicker.replaceChildren();
  }
}

function renderTabs() {
  const active = activeInflightCount();
  const reqs = requestEntries();
  const errs = reqs.filter((r) => Number(r.map.status || 0) >= 400).length;

  const nodes = TABS.map((tab) => {
    let badge = null;
    if (tab.id === 'inflight' && active > 0) {
      badge = el('span', { class: 'tab-count live', text: String(active) });
    } else if (tab.id === 'requests' && errs > 0) {
      badge = el('span', { class: 'tab-count err', text: String(errs) });
    } else if (tab.id === 'requests' && reqs.length > 0) {
      badge = el('span', { class: 'tab-count', text: String(reqs.length) });
    }

    return el('button', {
      type: 'button',
      role: 'tab',
      class: 'console-tab',
      'aria-selected': con.tab === tab.id ? 'true' : 'false',
      onclick: () => {
        if (con.tab === tab.id) return;
        con.tab = tab.id;
        con.selectedEntry = null;
        con.selectedKey = '';
        localStorage.setItem(STORE_TAB, con.tab);
        renderTabs();
        renderSubbar();
        renderBody();
        renderInspector();
        pollNow();
      },
    },
      icon(tab.icon, 'ico-xs'),
      el('span', { text: t(tab.key) }),
      badge);
  });

  tabsHost.replaceChildren(...nodes);
}

function renderSizeGroup() {
  const isMax = con.height === 'max';
  const maxBtn = el('button', {
    type: 'button',
    class: 'icon-btn sm subtle',
    title: isMax ? t('con_size_default') : t('con_size_max'),
    'aria-label': isMax ? t('con_size_default') : t('con_size_max'),
    onclick: () => setHeightPreset(isMax ? 'default' : 'max'),
  }, icon(isMax ? 'minimize' : 'maximize', 'ico-xs'));

  const collapseBtn = el('button', {
    type: 'button',
    class: 'icon-btn sm subtle',
    title: t('con_toggle_aria'),
    'aria-label': t('con_toggle_aria'),
    onclick: () => setConsoleOpen(false),
  }, icon('chevronDown', 'ico-xs'));

  sizeGroup.replaceChildren(maxBtn, collapseBtn);
}

// ---- Rendering: Sub-Toolbar (Filters & Controls per Tab) -----------------

function buildSearchInput() {
  const input = el('input', {
    type: 'search',
    placeholder: t('con_search_ph'),
    'aria-label': t('con_search_ph'),
  });
  input.value = con.search;
  input.addEventListener('input', () => {
    con.search = input.value;
    renderBody();
  });
  return el('div', { class: 'console-search' }, icon('search', 'ico-xs'), input);
}

function buildLiveToggle() {
  return el('button', {
    type: 'button',
    class: 'console-live-btn ' + (con.paused ? 'paused' : 'running'),
    onclick: () => {
      con.paused = !con.paused;
      renderSubbar();
      if (!con.paused) pollNow();
    },
  },
    el('span', { class: 'dot' }),
    el('span', { text: con.paused ? t('con_paused') : t('con_live') }));
}

function exportLogs() {
  const lines = visibleEntries().map((e) => e.raw);
  const blob = new Blob([lines.join('\n') + (lines.length ? '\n' : '')], { type: 'text/plain;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = 'modelmux-logs.log';
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function renderSubbar() {
  if (!con.open) return;

  if (con.tab === 'requests') {
    const seg = el('div', { class: 'seg-pills', role: 'group' },
      ...[['all', 'con_filter_all'], ['ok', 'con_filter_ok'], ['err', 'con_filter_err']].map(([id, key]) =>
        el('button', {
          type: 'button',
          'aria-pressed': con.reqFilter === id ? 'true' : 'false',
          text: t(key),
          onclick: () => {
            con.reqFilter = id;
            renderSubbar();
            renderBody();
          },
        })));

    const clearBtn = el('button', {
      type: 'button',
      class: 'sm ghost',
      onclick: () => {
        con.clearedAt = con.entries.length;
        con.selectedEntry = null;
        con.selectedKey = '';
        renderTabs();
        renderBody();
        renderInspector();
      },
    }, icon('trash', 'ico-xs'), el('span', { text: t('con_clear') }));

    subbar.replaceChildren(
      el('div', { class: 'console-subbar-left' }, buildSearchInput(), seg),
      el('div', { class: 'console-subbar-right' }, buildLiveToggle(), clearBtn),
    );
    return;
  }

  if (con.tab === 'logs') {
    const seg = el('div', { class: 'seg-pills', role: 'group' },
      ...[['all', 'con_filter_all'], ['info', 'con_filter_info'], ['warn', 'con_filter_warn']].map(([id, key]) =>
        el('button', {
          type: 'button',
          'aria-pressed': con.logLevel === id ? 'true' : 'false',
          text: t(key),
          onclick: () => {
            con.logLevel = id;
            renderSubbar();
            renderBody();
          },
        })));

    const modeBtn = el('button', {
      type: 'button',
      class: 'sm ghost',
      text: con.rawMode ? t('con_structured') : t('con_raw'),
      onclick: () => {
        con.rawMode = !con.rawMode;
        if (con.rawMode) closeInspector();
        renderSubbar();
        renderBody();
      },
    });

    const exportBtn = el('button', {
      type: 'button',
      class: 'sm ghost',
      onclick: exportLogs,
    }, icon('download', 'ico-xs'), el('span', { text: t('con_export') }));

    const clearBtn = el('button', {
      type: 'button',
      class: 'sm ghost',
      onclick: () => {
        con.clearedAt = con.entries.length;
        con.selectedEntry = null;
        con.selectedKey = '';
        renderBody();
        renderInspector();
      },
    }, icon('trash', 'ico-xs'), el('span', { text: t('con_clear') }));

    subbar.replaceChildren(
      el('div', { class: 'console-subbar-left' }, buildSearchInput(), seg),
      el('div', { class: 'console-subbar-right' }, buildLiveToggle(), modeBtn, exportBtn, clearBtn),
    );
    return;
  }

  if (con.tab === 'inflight') {
    const loadedCount = (state.running || []).filter((r) => r.loaded).length;
    const mem = memorySnapshot();
    const memLabel = mem.totalBudgetBytes > 0
      ? t('con_mem_btn_budget', fmtBytes(mem.totalUsedBytes || mem.loadedBytes), fmtBytes(mem.totalBudgetBytes))
      : t('con_mem_btn', fmtBytes(mem.loadedBytes));
    const memBtn = el('button', {
      type: 'button',
      class: 'chip mem-toggle-btn',
      'aria-pressed': con.showMem ? 'true' : 'false',
      onclick: () => {
        con.showMem = !con.showMem;
        renderSubbar();
        renderBody();
      },
    },
      icon('monitor', 'ico-xs'),
      el('span', { text: memLabel }));
    subbar.replaceChildren(
      el('div', { class: 'console-subbar-left' },
        el('span', { class: 'chip' + (activeInflightCount() > 0 ? ' ok' : ''), text: t('con_dock_active', String(activeInflightCount())) }),
        el('span', { class: 'chip', text: t('ov_loaded') + ': ' + loadedCount }),
        memBtn),
      el('div', { class: 'console-subbar-right' }, buildLiveToggle()),
    );
    return;
  }

  if (con.tab === 'metrics') {
    const rawToggle = el('button', {
      type: 'button',
      class: 'sm ghost',
      text: con.promRaw ? t('con_structured') : t('con_raw_prom'),
      onclick: () => {
        con.promRaw = !con.promRaw;
        renderSubbar();
        renderBody();
      },
    });
    const copyBtn = el('button', {
      type: 'button',
      class: 'sm ghost',
      onclick: async () => {
        const ok = await copyText(state.metrics.raw || '');
        toast(ok ? t('con_copied_metrics') : t('copy_hint'), ok ? 'ok' : '');
      },
    }, icon('copy', 'ico-xs'), el('span', { text: t('ov_gw_copy') }));

    subbar.replaceChildren(
      el('div', { class: 'console-subbar-left' },
        el('span', { class: 'mono dim', text: '/hub/v1/metrics' })),
      el('div', { class: 'console-subbar-right' }, rawToggle, copyBtn),
    );
  }
}

// ---- Rendering: Body Views -----------------------------------------------

function selectEntry(entry, rowNode) {
  con.selectedKey = entry.key;
  con.selectedEntry = entry;
  for (const tr of mainPane.querySelectorAll('tr.selected')) tr.classList.remove('selected');
  if (rowNode) rowNode.classList.add('selected');
  renderInspector();
}

function renderRequestsTab() {
  const q = con.search.trim().toLowerCase();
  const list = requestEntries().reverse().filter((e) => {
    const st = Number(e.map.status || 0);
    if (con.reqFilter === 'ok' && !(st >= 200 && st < 300)) return false;
    if (con.reqFilter === 'err' && st < 400) return false;
    if (q && !e.raw.toLowerCase().includes(q)) return false;
    return true;
  });

  if (!list.length) {
    mainPane.replaceChildren(el('div', { class: 'console-empty', text: t('con_empty_req') }));
    return;
  }

  const hasTime = list.some((e) => Boolean(e.time));
  const tbody = el('tbody');
  for (const e of list) {
    const m = e.map;
    const status = m.status || '—';
    const backend = m.backend || '—';
    const kind = backendKind(backend);
    const modelCell = el('span', { class: 'backend-cell' },
      el('span', { text: m.model || '—' }),
      e.isFallback ? el('span', { class: 'chip remote', text: t('con_fallback_tag') }) : null);

    const tr = el('tr', { class: e.key === con.selectedKey ? 'selected' : '' },
      hasTime ? el('td', { class: 'dim', text: e.time.slice(11, 19) || e.time }) : null,
      el('td', {}, el('span', { class: 'st-badge ' + statusClass(status), text: status })),
      el('td', {}, modelCell),
      el('td', {},
        el('span', { class: 'backend-cell' },
          backend !== '—' ? kindIcon(kind, false) : null,
          el('span', { text: backend }))),
      el('td', { class: latencyClass(m.ms), text: m.ms !== undefined ? fmtMs(m.ms) : '—' }),
      el('td', { class: 'dim', text: m.req_bytes ? fmtBytes(Number(m.req_bytes)) : '—' }),
      el('td', { class: 'dim', text: m.kind || 'chat' }),
      el('td', { class: 'dim', text: m.key || 'open' }));

    tr.addEventListener('click', () => selectEntry(e, tr));
    tbody.append(tr);
  }

  mainPane.replaceChildren(el('table', { class: 'log-table' },
    el('thead', {}, el('tr', {},
      hasTime ? el('th', { text: t('con_col_time') }) : null,
      el('th', { text: t('con_col_status') }),
      el('th', { text: t('con_col_model') }),
      el('th', { text: t('con_col_backend') }),
      el('th', { text: t('con_col_latency') }),
      el('th', { text: t('con_col_size') }),
      el('th', { text: t('con_col_kind') }),
      el('th', { text: t('con_col_key') }))),
    tbody));
}

function renderLogsTab() {
  const q = con.search.trim().toLowerCase();
  const list = visibleEntries().reverse().filter((e) => {
    if (con.logLevel === 'info' && e.level !== 'INFO') return false;
    if (con.logLevel === 'warn' && e.level !== 'WARN' && e.level !== 'WARNING' && e.level !== 'ERROR') return false;
    if (q && !e.raw.toLowerCase().includes(q)) return false;
    return true;
  });

  if (!list.length) {
    mainPane.replaceChildren(el('div', { class: 'console-empty', text: t('con_empty_logs') }));
    return;
  }

  if (con.rawMode) {
    const text = list.slice().reverse().map((e) => e.raw).join('\n');
    mainPane.replaceChildren(el('pre', { class: 'log-raw-pre', text }));
    mainPane.scrollTop = mainPane.scrollHeight;
    return;
  }

  const hasTime = list.some((e) => Boolean(e.time));
  const tbody = el('tbody');
  for (const e of list) {
    const kvNodes = e.attrs.map(([k, v]) => el('span', { class: 'log-kv' },
      el('span', { class: 'log-kv-k', text: k + '=' }),
      el('span', { class: 'log-kv-v', text: v })));
    const tr = el('tr', { class: e.key === con.selectedKey ? 'selected' : '' },
      hasTime ? el('td', { class: 'dim', text: e.time.slice(11, 19) || e.time }) : null,
      el('td', {}, el('span', { class: 'st-badge ' + levelClass(e.level), text: e.level })),
      el('td', { class: 'log-msg-cell', text: e.msg }),
      el('td', { class: 'log-attrs-cell' }, ...kvNodes));
    tr.addEventListener('click', () => selectEntry(e, tr));
    tbody.append(tr);
  }

  mainPane.replaceChildren(el('table', { class: 'log-table' },
    el('thead', {}, el('tr', {},
      hasTime ? el('th', { text: t('con_col_time') }) : null,
      el('th', { text: t('con_col_level') }),
      el('th', { text: t('con_col_msg') }),
      el('th', { text: t('con_col_attrs') }))),
    tbody));
}

function renderInflightTab() {
  const admin = Boolean(state.data && state.data.admin === true);
  const running = state.running || [];
  const mem = memorySnapshot();

  // Optional expandable Hardware Memory panel
  let memPanel = null;
  if (con.showMem) {
    const grid = el('div', { class: 'mem-grid' });
    if (mem.budgets.length) {
      for (const b of mem.budgets) {
        const pct = Math.min(100, Math.round((b.usedBytes / b.budgetBytes) * 100));
        grid.append(el('div', { class: 'mem-card' },
          el('div', { class: 'mem-card-head' },
            el('strong', { text: b.name }),
            el('span', { class: 'mono dim', text: t('con_mem_budget_used', fmtBytes(b.usedBytes), fmtBytes(b.budgetBytes), String(pct)) })),
          el('span', { class: 'mini-bar-track' },
            el('span', { class: 'mini-bar-fill ' + memTone(b.usedBytes, b.budgetBytes) + ' ' + shareBucket(b.usedBytes, b.budgetBytes) }))));
      }
    } else {
      grid.append(el('div', { class: 'mem-card' },
        el('div', { class: 'mem-card-head' },
          el('strong', { text: t('con_mem_total_loaded') }),
          el('span', { class: 'mono dim', text: fmtBytes(mem.loadedBytes) })),
        el('span', { class: 'mini-bar-track' },
          el('span', { class: 'mini-bar-fill ok ' + (mem.loadedBytes > 0 ? 'w100' : 'w0') }))));
    }
    memPanel = el('div', { class: 'mem-panel' },
      el('div', { class: 'console-section-head' },
        el('span', { text: t('con_mem_title') }),
        el('span', { class: 'mono', text: fmtBytes(mem.totalUsedBytes || mem.loadedBytes) })),
      grid,
      !mem.budgets.length ? el('p', { class: 'mem-note', text: t('con_mem_no_budget') }) : null);
  }

  // Section 1: Active In-Flight Requests
  const activeRows = [];
  for (const r of running) {
    for (const id of r.ids || []) {
      activeRows.push({ id, model: r.model, backend: r.backend, inflight: r.inflight, limit: r.limit });
    }
  }

  const sec1 = el('div', { class: 'console-section' },
    el('div', { class: 'console-section-head' },
      el('span', { text: t('con_sec_active') }),
      el('span', { class: 'mono', text: String(activeRows.length) })));

  if (!activeRows.length) {
    sec1.append(el('div', { class: 'console-empty', text: t('con_empty_inflight') }));
  } else {
    const tbody = el('tbody');
    for (const row of activeRows) {
      const cancelBtn = admin ? el('button', { type: 'button', class: 'sm danger' },
        icon('stop', 'ico-xs'),
        el('span', { text: t('con_cancel_req') })) : el('span', { class: 'dim', text: '—' });

      if (admin) {
        cancelBtn.addEventListener('click', async () => {
          cancelBtn.disabled = true;
          cancelBtn.replaceChildren(el('span', { class: 'spin' }), el('span', { text: t('con_cancelling') }));
          try {
            const res = await api('/hub/v1/inflight/' + encodeURIComponent(row.id) + '/cancel', { method: 'POST' });
            const body = await res.json().catch(() => null);
            if (!res.ok) {
              const msg = (body && body.error && body.error.message) || String(res.status);
              toast(t('con_cancel_fail') + msg, 'bad');
              return;
            }
            toast(t('con_cancelled', row.id), 'ok');
            await pollRunning();
            renderDock();
            renderTabs();
            renderBody();
          } catch (err) {
            toast(t('con_cancel_fail') + err.message, 'bad');
          }
        });
      }

      const slots = row.limit ? row.inflight + ' / ' + row.limit : String(row.inflight);
      tbody.append(el('tr', {},
        el('td', { text: row.id }),
        el('td', { text: row.model }),
        el('td', { class: 'dim', text: row.backend }),
        el('td', { class: 'dim', text: slots }),
        el('td', {}, cancelBtn)));
    }
    sec1.append(el('table', { class: 'log-table' },
      el('thead', {}, el('tr', {},
        el('th', { text: t('con_col_req_id') }),
        el('th', { text: t('con_col_model') }),
        el('th', { text: t('con_col_backend') }),
        el('th', { text: t('con_col_slots') }),
        el('th', { text: t('con_col_action') }))),
      tbody));
  }

  // Section 2: Loaded Models in Memory
  const loaded = running.filter((r) => r.loaded);
  const sec2 = el('div', { class: 'console-section' },
    el('div', { class: 'console-section-head' },
      el('span', { text: t('con_sec_loaded') }),
      el('span', { class: 'mono', text: String(loaded.length) })));

  const moving = ((state.data && state.data.models) || []).filter(isActive);
  for (const m of moving) {
    sec2.append(el('div', { class: 'console-load' }, el('span', { class: 'mono', text: m.id }), loadSlot(m.id)));
  }
  if (!loaded.length && !moving.length) {
    sec2.append(el('div', { class: 'console-empty', text: t('con_empty_loaded') }));
  } else if (loaded.length) {
    const tbody = el('tbody');
    for (const r of loaded) {
      const unloadBtn = admin ? el('button', { type: 'button', class: 'sm ghost' },
        icon('power', 'ico-xs'),
        el('span', { text: t('detail_unload') })) : el('span', { class: 'dim', text: '—' });

      if (admin) {
        unloadBtn.addEventListener('click', async () => {
          unloadBtn.disabled = true;
          unloadBtn.replaceChildren(el('span', { class: 'spin' }), el('span', { text: t('detail_unloading') }));
          try {
            const res = await api('/hub/v1/models/' + encodeURIComponent(r.model) + '/unload', { method: 'POST' });
            const body = await res.json().catch(() => null);
            if (!res.ok) {
              const msg = (body && body.error && body.error.message) || String(res.status);
              toast(t('detail_unload_fail') + msg, 'bad');
              return;
            }
            toast(t('detail_unloaded', r.model), 'ok');
            window.dispatchEvent(new Event('modelmux:refresh'));
            await pollRunning();
            renderBody();
          } catch (err) {
            toast(t('detail_unload_fail') + err.message, 'bad');
          }
        });
      }

      const slots = r.limit ? r.inflight + ' / ' + r.limit : String(r.inflight);
      const sz = modelSizeBytes(mem, r.model, r.backend);
      const bInfo = mem.budgetByBackend.get(r.backend);
      const denom = bInfo ? bInfo.budgetBytes : mem.loadedBytes;
      const barTone = bInfo ? memTone(sz, denom) : 'ok';
      const memCell = el('span', { class: 'mem-cell' },
        el('span', { class: 'mini-bar-track', 'aria-hidden': 'true' },
          el('span', { class: 'mini-bar-fill ' + barTone + ' ' + shareBucket(sz, denom) })),
        el('span', { class: 'mono dim', text: fmtBytes(sz) }));
      tbody.append(el('tr', {},
        el('td', {}, el('span', { class: 'backend-cell' }, el('span', { class: 'dot ok' }), el('span', { text: r.model }))),
        el('td', { class: 'dim', text: r.backend }),
        el('td', {}, memCell),
        el('td', { class: 'dim', text: slots }),
        el('td', {}, unloadBtn)));
    }
    sec2.append(el('table', { class: 'log-table' },
      el('thead', {}, el('tr', {},
        el('th', { text: t('con_col_model') }),
        el('th', { text: t('con_col_backend') }),
        el('th', { text: t('con_col_memory') }),
        el('th', { text: t('con_col_slots') }),
        el('th', { text: t('con_col_action') }))),
      tbody));
  }

  mainPane.replaceChildren(memPanel || '', sec1, sec2);
}

function renderMetricsTab() {
  const m = state.metrics;
  if (con.promRaw) {
    mainPane.replaceChildren(el('pre', { class: 'log-raw-pre', text: m.raw || '# no metrics available' }));
    return;
  }

  const total = m.total || 0;
  const rate = total > 0 ? Math.round(((m.ok || 0) / total) * 100) + '%' : '—';
  const kpis = el('div', { class: 'kpi-strip' },
    el('div', { class: 'kpi-card' },
      el('div', { class: 'kpi-label', text: t('con_kpi_total') }),
      el('div', { class: 'kpi-val', text: fmtNum(total) })),
    el('div', { class: 'kpi-card' },
      el('div', { class: 'kpi-label', text: t('con_kpi_success') }),
      el('div', { class: 'kpi-val' + (total > 0 && !m.errors ? ' ok' : ''), text: rate })),
    el('div', { class: 'kpi-card' },
      el('div', { class: 'kpi-label', text: t('con_kpi_errors') }),
      el('div', { class: 'kpi-val' + (m.errors > 0 ? ' bad' : ''), text: fmtNum(m.errors || 0) })),
    el('div', { class: 'kpi-card' },
      el('div', { class: 'kpi-label', text: t('con_kpi_rejected') }),
      el('div', { class: 'kpi-val' + (m.rejectedTotal > 0 ? ' warn' : ''), text: fmtNum(m.rejectedTotal || 0) })),
    el('div', { class: 'kpi-card' },
      el('div', { class: 'kpi-label', text: t('con_kpi_inflight') }),
      el('div', { class: 'kpi-val' + (m.inflightTotal > 0 ? ' ok' : ''), text: fmtNum(m.inflightTotal || 0) })));

  const wrap = el('div', { class: 'console-section' }, kpis);

  if (!m.models || !m.models.length) {
    wrap.append(el('div', { class: 'console-empty', text: t('con_empty_metrics') }));
    mainPane.replaceChildren(wrap);
    return;
  }

  const maxTotal = Math.max(1, ...m.models.map((row) => row.total));
  const tbody = el('tbody');
  for (const row of m.models) {
    tbody.append(el('tr', {},
      el('td', { text: row.model }),
      el('td', { text: fmtNum(row.total) }),
      el('td', { class: row.ok ? 'dim' : 'dim', text: fmtNum(row.ok) }),
      el('td', { class: row.errors ? 'lat-very-slow' : 'dim', text: fmtNum(row.errors) }),
      el('td', { class: row.rejected ? 'lat-slow' : 'dim', text: fmtNum(row.rejected) }),
      el('td', {},
        el('span', { class: 'mini-bar-track' },
          el('span', { class: 'mini-bar-fill ' + shareBucket(row.total, maxTotal) })))));
  }

  wrap.append(el('table', { class: 'log-table' },
    el('thead', {}, el('tr', {},
      el('th', { text: t('con_col_model') }),
      el('th', { text: t('con_m_col_total') }),
      el('th', { text: t('con_m_col_ok') }),
      el('th', { text: t('con_m_col_err') }),
      el('th', { text: t('con_m_col_rej') }),
      el('th', { text: t('con_m_col_share') }))),
    tbody));

  mainPane.replaceChildren(wrap);
}

function renderBody() {
  if (!con.open) return;
  if (state.keyRequired) {
    mainPane.replaceChildren(el('div', { class: 'console-empty', text: t('con_wait_auth') }));
    return;
  }
  if (con.tab === 'requests') renderRequestsTab();
  else if (con.tab === 'logs') renderLogsTab();
  else if (con.tab === 'inflight') renderInflightTab();
  else if (con.tab === 'metrics') renderMetricsTab();
}

function renderInspector() {
  const e = con.selectedEntry;
  if (!con.open || !e || (con.tab !== 'requests' && con.tab !== 'logs')) {
    inspector.hidden = true;
    inspector.replaceChildren();
    return;
  }

  inspector.hidden = false;
  const isReq = e.msg === 'request';
  const closeBtn = el('button', {
    type: 'button',
    class: 'icon-btn sm subtle',
    'aria-label': t('close'),
    onclick: closeInspector,
  }, icon('close', 'ico-xs'));

  const kvRows = [];
  if (e.time) {
    kvRows.push(el('dt', { text: 'time' }), el('dd', { text: e.time }));
  }
  kvRows.push(el('dt', { text: 'level' }), el('dd', {},
    el('span', { class: 'st-badge ' + levelClass(e.level), text: e.level })));
  kvRows.push(el('dt', { text: 'msg' }), el('dd', { text: e.msg }));
  for (const [k, v] of e.attrs) {
    if (k === 'status') {
      kvRows.push(el('dt', { text: k }), el('dd', {},
        el('span', { class: 'st-badge ' + statusClass(v), text: v })));
    } else if (k === 'ms') {
      kvRows.push(el('dt', { text: k }), el('dd', { text: fmtMs(v) + ' (' + v + ' ms)' }));
    } else if (k === 'req_bytes') {
      kvRows.push(el('dt', { text: k }), el('dd', { text: fmtBytes(Number(v)) + ' (' + v + ' B)' }));
    } else {
      kvRows.push(el('dt', { text: k }), el('dd', { text: v }));
    }
  }

  const copyBtn = el('button', {
    type: 'button',
    class: 'sm ghost',
    onclick: async () => {
      const ok = await copyText(e.raw);
      toast(ok ? t('copied') : t('copy_hint'), ok ? 'ok' : '');
    },
  }, icon('copy', 'ico-xs'), el('span', { text: t('con_insp_copy') }));

  const actions = [copyBtn];
  if (e.map.model) {
    actions.push(el('button', {
      type: 'button',
      class: 'sm primary',
      onclick: () => navigate('/try', { type: 'try-model', model: e.map.model }),
    }, icon('play', 'ico-xs'), el('span', { text: t('con_insp_try') })));
  }

  inspector.replaceChildren(
    el('div', { class: 'insp-head' },
      el('strong', { text: isReq ? t('con_insp_title') : t('con_insp_log_title') }),
      closeBtn),
    el('div', { class: 'insp-body' },
      el('dl', { class: 'kv' }, ...kvRows),
      el('div', {},
        el('div', { class: 'console-section-head', text: t('con_insp_raw') }),
        el('pre', { class: 'insp-raw', text: e.raw }))),
    el('div', { class: 'insp-foot' }, ...actions));
}

function renderAll() {
  renderToggle();
  renderDock();
  renderTabs();
  renderSizeGroup();
  renderSubbar();
  renderBody();
  renderInspector();
}

// ---- Initialization & Lifecycle ------------------------------------------

export function initConsole() {
  toggleBtn.addEventListener('click', toggleConsole);
  wireDragResize();
  syncDrawerAttributes();
  renderAll();
  pollNow();
  if (!con.pollTimer) {
    con.pollTimer = setInterval(() => {
      if (con.open) pollNow();
    }, 2500);
  }
}

export function syncConsole(languageChanged) {
  renderToggle();
  renderDock();
  renderTabs();
  if (languageChanged) {
    renderSizeGroup();
    renderSubbar();
    renderInspector();
  }
  if (con.open) {
    renderBody();
  }
}

export function bumpConsole() {
  pollLogs().then((changed) => {
    if (changed) {
      renderDock();
      renderTabs();
      if (con.open) renderBody();
    }
  });
  pollRunning().then((changed) => {
    if (changed) {
      renderDock();
      renderTabs();
      if (con.open && con.tab === 'inflight') renderBody();
    }
  });
}
