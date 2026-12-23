import { api, copyText, el, fmtUptime, parseMetrics, setKey, state, toast } from '/ui/lib.js';
import { getLang, locales, pageTitle, setLang, t } from '/ui/i18n.js';
import { icon } from '/ui/icons.js';
import {
  bumpConsole,
  closeInspector,
  initConsole,
  pollRunning,
  setConsoleOpen,
  syncConsole,
  toggleConsole,
} from '/ui/console.js';
import { anyActive, backendOnline, patchStatus } from '/ui/status.js';
import { render as overview } from '/ui/views/overview.js';
import { buildClientSnippet, render as connectPage } from '/ui/views/connect.js';
import { render as models } from '/ui/views/models.js';
import { render as backends } from '/ui/views/backends.js';
import { render as routes } from '/ui/views/routes.js';
import { render as knowledge } from '/ui/views/knowledge.js';
import { render as analyticsPage } from '/ui/views/analytics.js';
import { render as settings } from '/ui/views/settings.js';
import { render as tryPage } from '/ui/views/try.js';

const PAGES = {
  '/': { key: 'nav_overview', view: overview },
  '/connect': { key: 'nav_connect', view: connectPage },
  '/models': { key: 'nav_models', view: models },
  '/backends': { key: 'nav_backends', view: backends },
  '/routes': { key: 'nav_routes', view: routes },
  '/knowledge': { key: 'nav_knowledge', view: knowledge },
  '/analytics': { key: 'nav_analytics', view: analyticsPage },
  '/settings': { key: 'nav_settings', view: settings },
  '/try': { key: 'nav_try', view: tryPage },
};

const view = document.getElementById('view');
const banner = document.getElementById('banner');
const version = document.getElementById('version');
const livePill = document.getElementById('live-pill');
const liveText = document.getElementById('live-text');
const liveSub = document.getElementById('live-sub');
const keyTrigger = document.getElementById('key-trigger');
const keyDialog = document.getElementById('key-dialog');
const keyDialogTitle = document.getElementById('key-dialog-title');
const keyHelp = document.getElementById('key-help');
const keyClose = document.getElementById('key-close');
const keyInput = document.getElementById('key');
const keyEye = document.getElementById('key-eye');
const keyApply = document.getElementById('key-apply');
const forgetButton = document.getElementById('forget');
const themeButton = document.getElementById('theme');
const langSelect = document.getElementById('lang');
const sidebarToggle = document.getElementById('sidebar-toggle');
const mobileMenuBtn = document.getElementById('mobile-menu');
const sidebarBackdrop = document.getElementById('sidebar-backdrop');
const navGroupGateway = document.getElementById('nav-group-gateway');
const navGroupTools = document.getElementById('nav-group-tools');
const navConsoleBtn = document.getElementById('nav-console');
const crumbPage = document.getElementById('crumb-page');
const formatChip = document.getElementById('format-chip');
const epChip = document.getElementById('ep-chip');
const connectChip = document.getElementById('connect-chip');
const connectDialog = document.getElementById('connect-dialog');
const connectDialogTitle = document.getElementById('connect-dialog-title');
const connectDialogBody = document.getElementById('connect-dialog-body');
const connectClose = document.getElementById('connect-close');
const inflightChip = document.getElementById('inflight-chip');
const pauseChip = document.getElementById('pause-chip');

// lastJSON and drawnPath are what the page was drawn from. The hub is polled
// every few seconds, and rebuilding the view on a tick that changed nothing
// would throw away a half-typed filter and the focus with it.
let lastJSON = '';
let drawnPath = '';
let lastConfigKey = null;
let keyVisible = false;
// Polling state with a missing or wrong key sends 401 on every tick; the hub's
// auth guard blocks the IP after ten failures, so a correct key entered then is
// refused for a full minute. Pause polling on 401 until the user changes the key.
let authPaused = false;
let lastTotalSeen = null;

// ---- theme & sidebar -----------------------------------------------------

const THEME_STORE = 'modelmux.theme';
const SIDEBAR_STORE = 'modelmux.sidebar';

function currentTheme() {
  return document.documentElement.dataset.theme === 'light' ? 'light' : 'dark';
}

function labelTheme() {
  const isDark = currentTheme() === 'dark';
  themeButton.replaceChildren(icon(isDark ? 'sun' : 'moon', 'ico-sm'));
  themeButton.setAttribute('aria-label', isDark ? t('theme_to_light') : t('theme_to_dark'));
  themeButton.title = isDark ? t('theme_to_light') : t('theme_to_dark');
}

function setTheme(mode) {
  document.documentElement.dataset.theme = mode;
  localStorage.setItem(THEME_STORE, mode);
  labelTheme();
}

function isSidebarCollapsed() {
  return document.body.dataset.sidebar === 'collapsed';
}

function labelSidebarToggle() {
  const collapsed = isSidebarCollapsed();
  sidebarToggle.replaceChildren(icon('panelLeft', 'ico-sm'));
  const tip = collapsed ? t('sidebar_expand') : t('sidebar_collapse');
  sidebarToggle.setAttribute('aria-label', tip);
  sidebarToggle.title = tip;
}

function setSidebarCollapsed(collapsed) {
  document.body.dataset.sidebar = collapsed ? 'collapsed' : 'expanded';
  localStorage.setItem(SIDEBAR_STORE, collapsed ? 'collapsed' : 'expanded');
  labelSidebarToggle();
}

function setMobileNav(open) {
  document.body.dataset.mobileNav = open ? 'open' : 'closed';
  sidebarBackdrop.hidden = !open;
}

// ---- key dialog ----------------------------------------------------------

function renderKeyTrigger() {
  const hasKey = Boolean(state.key);
  keyTrigger.classList.toggle('has-key', hasKey);
  keyTrigger.classList.toggle('needs-key', state.keyRequired && !hasKey);
  const label = hasKey ? t('key_set') : t('key_btn');
  keyTrigger.title = label;
  keyTrigger.replaceChildren(
    icon('key', 'ico-sm'),
    el('span', { text: label }),
  );
}

function renderKeyEye() {
  keyInput.type = keyVisible ? 'text' : 'password';
  keyEye.replaceChildren(icon(keyVisible ? 'eyeOff' : 'eye', 'ico-sm'));
}

function openKeyDialog() {
  keyInput.value = state.key;
  keyVisible = false;
  renderKeyEye();
  if (!keyDialog.open) keyDialog.showModal();
  keyInput.focus();
  keyInput.select();
}

// ---- topbar & sidebar chrome ---------------------------------------------

function renderNavBadges() {
  const d = state.data;
  for (const a of document.querySelectorAll('.sidebar-nav a[data-badge]')) {
    const kind = a.dataset.badge;
    const badge = a.querySelector('.nav-badge');
    if (!badge) continue;
    if (!d) {
      badge.hidden = true;
      continue;
    }
    if (kind === 'models') {
      const list = d.models || [];
      const loaded = list.filter((m) => m.loaded).length;
      badge.textContent = loaded ? loaded + '/' + list.length : String(list.length);
      badge.hidden = false;
    } else if (kind === 'backends') {
      const list = d.backends || [];
      const online = list.filter(backendOnline).length;
      badge.textContent = online + '/' + list.length;
      badge.hidden = false;
    } else if (kind === 'routes') {
      const keys = (state.config && state.config.keys) || [];
      const activeKeys = keys.filter((k) => !k.revoked).length;
      if (activeKeys > 0) {
        badge.textContent = String(activeKeys);
        badge.hidden = false;
      } else {
        badge.hidden = true;
      }
    } else if (kind === 'format') {
      const fmt = d.api_format || 'dual';
      badge.textContent = t('fmt_' + fmt + '_short');
      badge.hidden = false;
    }
  }
}

function renderTopbar() {
  const page = PAGES[location.pathname] || PAGES['/'];
  crumbPage.textContent = t(page.key);

  const fmt = (state.data && state.data.api_format) || 'dual';
  const dots = el('span', { class: 'format-dots', 'aria-hidden': 'true' });
  if (fmt === 'dual' || fmt === 'openai') dots.append(el('span', { class: 'format-dot openai' }));
  if (fmt === 'dual' || fmt === 'anthropic') dots.append(el('span', { class: 'format-dot anthropic' }));
  formatChip.title = t('conn_title');
  formatChip.replaceChildren(
    el('span', { class: 'dim', text: t('top_format_label') }),
    dots,
    el('span', { text: t('fmt_' + fmt + '_short') }),
  );

  const ep = fmt === 'anthropic' ? location.host : location.host + '/v1';
  epChip.title = t('top_copy_ep');
  epChip.replaceChildren(
    el('span', { class: 'ep-chip-text', text: ep }),
    icon('copy', 'ico-xs'),
  );

  connectChip.replaceChildren(
    icon('connect', 'ico-xs'),
    el('span', { text: t('top_connect_btn') }),
  );

  const paused = Boolean(state.data && state.data.paused);
  pauseChip.hidden = !paused;
  if (paused) {
    pauseChip.replaceChildren(el('span', { class: 'dot warn' }), el('span', { text: t('top_paused') }));
  }

  let active = 0;
  for (const r of state.running || []) {
    if (r.ids && r.ids.length) active += r.ids.length;
    else if (r.inflight) active += r.inflight;
  }
  inflightChip.hidden = active === 0;
  inflightChip.classList.toggle('active', active > 0);
  if (active > 0) {
    inflightChip.replaceChildren(
      el('span', { class: 'dot ok' }),
      el('span', { text: t('top_inflight', String(active)) }),
    );
  }
}

// ---- language ------------------------------------------------------------

function applyLanguage() {
  document.documentElement.lang = getLang();
  navGroupGateway.textContent = t('nav_group_gateway');
  navGroupTools.textContent = t('nav_group_tools');

  for (const a of document.querySelectorAll('.sidebar-nav a[data-path]')) {
    const label = t(a.dataset.key);
    a.title = label;
    const kids = [
      icon(a.dataset.icon, 'ico-sm'),
      el('span', { class: 'nav-label', text: label }),
    ];
    if (a.dataset.badge) kids.push(el('span', { class: 'nav-badge', hidden: true }));
    a.replaceChildren(...kids);
  }
  navConsoleBtn.title = t('con_toggle_aria');
  navConsoleBtn.replaceChildren(
    icon('panelBottom', 'ico-sm'),
    el('span', { class: 'nav-label', text: t('nav_console') }),
    el('span', { class: 'nav-kbd', text: '^`' }),
  );

  mobileMenuBtn.replaceChildren(icon('menu', 'ico-sm'));
  mobileMenuBtn.setAttribute('aria-label', t('sidebar_menu_aria'));
  keyDialogTitle.textContent = t('key_title');
  keyHelp.textContent = t('key_help');
  keyInput.placeholder = t('key_placeholder');
  keyInput.setAttribute('aria-label', t('key_aria'));
  keyApply.textContent = t('key_apply');
  forgetButton.textContent = t('forget');
  keyClose.replaceChildren(icon('close', 'ico-sm'));
  connectClose.replaceChildren(icon('close', 'ico-sm'));
  langSelect.setAttribute('aria-label', t('lang_aria'));
  renderKeyTrigger();
  renderKeyEye();
  labelTheme();
  labelSidebarToggle();
  updateLivePill();
  renderNavBadges();
  renderTopbar();
  syncConsole(true);
}

function fillLanguages() {
  for (const { code, name } of locales()) {
    langSelect.append(el('option', { value: code, text: name }));
  }
  langSelect.value = getLang();
  langSelect.addEventListener('change', () => {
    setLang(langSelect.value);
    applyLanguage();
    lastJSON = '';
    drawnPath = '';
    draw(false);
  });
}

// ---- page status & loading -----------------------------------------------

function markTabs() {
  for (const a of document.querySelectorAll('.sidebar-nav a[data-path]')) {
    if (a.dataset.path === location.pathname) a.setAttribute('aria-current', 'page');
    else a.removeAttribute('aria-current');
  }
}

function updateLivePill() {
  if (state.keyRequired) {
    livePill.className = 'live-pill warn';
    liveText.textContent = t('status_locked');
    liveSub.textContent = '';
    return;
  }
  if (state.error || !state.data) {
    livePill.className = 'live-pill' + (state.error ? ' bad' : '');
    liveText.textContent = state.error ? t('status_offline') : '…';
    liveSub.textContent = '';
    return;
  }
  const host = state.data.machine && state.data.machine.hostname ? state.data.machine.hostname : '';
  const up = state.data.machine ? fmtUptime(state.data.machine.uptime_s) : '';
  liveSub.textContent = host && up ? host + ' · ' + up : (host || up);

  if (state.data.paused) {
    livePill.className = 'live-pill warn';
    liveText.textContent = t('status_paused');
    return;
  }
  livePill.className = 'live-pill ok';
  liveText.textContent = t('status_online');
}

function fillBanner() {
  if (state.keyRequired) {
    banner.hidden = false;
    banner.className = 'banner bad';
    banner.replaceChildren(
      icon('alert', 'ico-sm'),
      el('span', { text: t('banner_key') }),
      el('button', { type: 'button', class: 'pill-btn', text: t('key_btn'), onclick: openKeyDialog }),
    );
    return;
  }
  if (state.error) {
    banner.hidden = false;
    banner.className = 'banner bad';
    banner.replaceChildren(
      icon('alert', 'ico-sm'),
      el('span', { text: state.error }),
    );
    return;
  }
  banner.hidden = true;
  banner.replaceChildren();
}

async function loadMeta() {
  try {
    const mRes = await api('/hub/v1/metrics');
    if (mRes.ok) {
      const parsed = parseMetrics(await mRes.text());
      state.metrics = parsed;
      // When request count advances, refresh console ticker/logs immediately.
      if (lastTotalSeen !== null && parsed.total !== lastTotalSeen) {
        bumpConsole();
      }
      lastTotalSeen = parsed.total;
    }
  } catch (err) {
    // Non-fatal: overview shows dash when metrics cannot be read.
  }

  // Keep in-flight indicator fresh for topbar & dock badge.
  await pollRunning();

  // Pull 7-day analytics rollup for Overview KPI cards & Analytics view.
  try {
    const aRes = await api('/hub/v1/analytics?range=7d');
    if (aRes.ok) state.analytics = await aRes.json();
  } catch (err) {
    // Non-fatal: Overview falls back to dashes until analytics responds.
  }

  // Admin config supplies backend kinds for provider icons across pages.
  if (state.data && state.data.admin && lastConfigKey !== state.key) {
    lastConfigKey = state.key;
    try {
      const cRes = await api('/hub/v1/config');
      if (cRes.ok) state.config = await cRes.json();
    } catch (err) {
      // Backends page handles its own detailed config error reporting.
    }
  } else if (!state.data || !state.data.admin) {
    state.config = null;
    lastConfigKey = null;
  }
}

async function load() {
  if (authPaused) return;
  const sentKey = state.key;
  const res = await api('/hub/v1/state');
  // A key set while this was in flight makes the refusal old news; pausing on
  // it would leave the page locked with a good key in hand.
  if (res.status === 401 && sentKey !== state.key) return;
  if (res.status === 401) {
    state.keyRequired = true;
    state.data = null;
    state.error = null;
    authPaused = true;
    return;
  }
  authPaused = false;
  if (!res.ok) {
    state.error = t('banner_state', String(res.status));
    state.data = null;
    return;
  }
  state.keyRequired = false;
  state.error = null;
  state.data = await res.json();
  await loadMeta();
}

function draw(animate) {
  const page = PAGES[location.pathname] || PAGES['/'];
  document.title = pageTitle(page.key);
  markTabs();
  fillBanner();
  renderKeyTrigger();
  updateLivePill();
  renderNavBadges();
  renderTopbar();
  view.replaceChildren();
  view.classList.remove('view-enter');
  if (animate) {
    void view.offsetWidth;
    view.classList.add('view-enter');
  }
  page.view(view, state);
  if (state.data && state.data.machine && state.data.machine.version) {
    version.textContent = 'v' + state.data.machine.version;
    version.hidden = false;
  }
  syncConsole(false);
}

// snapshot is what a redraw is decided on. machine.uptime_s changes every
// second, and redrawing for it would replace the view under a caret every few
// seconds; the uptime is patched in place instead.
function snapshot() {
  const d = state.data;
  if (!d) return '';
  return JSON.stringify({
    machine: { version: d.machine.version, hostname: d.machine.hostname, os: d.machine.os, arch: d.machine.arch },
    // A load in progress is patched in place; rebuilding the page for each
    // step would restart every animation and close what is open.
    models: (d.models || []).map((m) => ({ ...m, status: undefined })),
    backends: (d.backends || []).map((b) => ({ ...b, problem: b.problem && b.problem.code })),
    routes: d.routes,
    conflicts: d.conflicts,
    admin: Boolean(d.admin),
    paused: Boolean(d.paused),
    apiFormat: d.api_format || 'dual',
    requests: state.metrics.total,
    tokens: state.analytics && state.analytics.tokens ? state.analytics.tokens.total : 0,
    kinds: ((state.config && state.config.backends) || []).map((b) => b.kind + ':' + (b.spec && b.spec.name)),
  });
}

function patchUptime() {
  const node = view.querySelector('[data-uptime]');
  if (node && state.data) {
    node.textContent = fmtUptime(state.data.machine.uptime_s);
  }
  updateLivePill();
  renderTopbar();
  syncConsole(false);
}

// busyInView reports whether the person is typing into the page right now: a
// redraw would take the caret with it, so it waits for the next tick.
function busyInView() {
  const a = document.activeElement;
  return Boolean(a) && view.contains(a) && ['INPUT', 'TEXTAREA', 'SELECT'].includes(a.tagName);
}

// watchLoads polls the state alone, and faster, while a model is on its way in
// or out: a bar that moves every three seconds looks stuck.
let watchTimer = null;
let watchUntil = 0;

function watchLoads() {
  if (watchTimer || document.hidden) return;
  if (!anyActive(state.data) && Date.now() > watchUntil) return;
  watchTimer = setTimeout(async () => {
    let settled = false;
    try {
      const sentKey = state.key;
      const res = await api('/hub/v1/state');
      if (res.ok && sentKey === state.key && state.data) {
        const loadedIds = (d) => (d.models || []).filter((m) => m.loaded).map((m) => m.id).join('\n');
        const before = loadedIds(state.data);
        state.data = await res.json();
        settled = loadedIds(state.data) !== before;
        patchStatus();
      }
    } catch (err) {
      // The regular poll reports a hub that stopped answering.
    }
    watchTimer = null;
    if (settled) tick(false);
    else watchLoads();
  }, 700);
}

async function tick(forceAnimate) {
  if (document.hidden) return;
  try {
    await load();
  } catch (err) {
    state.error = t('banner_unreachable') + err.message;
    state.data = null;
  }
  const json = snapshot();
  const pathChanged = location.pathname !== drawnPath;
  const changed = json !== lastJSON || pathChanged || Boolean(state.error) !== Boolean(banner.dataset.shown) || state.keyRequired !== Boolean(banner.dataset.keyreq);
  patchStatus();
  watchLoads();
  if (!changed) {
    patchUptime();
    return;
  }
  if (!pathChanged && busyInView()) return;
  lastJSON = json;
  drawnPath = location.pathname;
  banner.dataset.shown = state.error ? '1' : '';
  banner.dataset.keyreq = state.keyRequired ? '1' : '';
  draw(Boolean(forceAnimate || pathChanged));
}

// ---- wiring --------------------------------------------------------------

const storedTheme = localStorage.getItem(THEME_STORE);
document.documentElement.dataset.theme = storedTheme === 'light' ? 'light' : 'dark';
document.body.dataset.sidebar = localStorage.getItem(SIDEBAR_STORE) === 'collapsed' ? 'collapsed' : 'expanded';

fillLanguages();
applyLanguage();
initConsole();

sidebarToggle.addEventListener('click', () => {
  setSidebarCollapsed(!isSidebarCollapsed());
});
mobileMenuBtn.addEventListener('click', () => {
  setMobileNav(document.body.dataset.mobileNav !== 'open');
});
sidebarBackdrop.addEventListener('click', () => setMobileNav(false));
navConsoleBtn.addEventListener('click', () => {
  setMobileNav(false);
  toggleConsole();
});

function openConnectDialog(initialClient) {
  const models = (state.data && state.data.models) || [];
  let client = initialClient || ((state.data && state.data.api_format === 'openai') ? 'cursor' : 'claude');
  let model = models[0] ? models[0].id : 'qwen3:32b';
  connectDialogTitle.textContent = t('conn_modal_title');

  const tabs = [
    ['claude', t('conn_tab_claude')],
    ['cursor', t('conn_tab_cursor')],
    ['ollama', t('conn_tab_ollama')],
    ['curl', t('conn_tab_curl')],
  ];
  const tabBar = el('div', { class: 'snippet-tabs', role: 'group' });
  const btns = [];
  const pre = el('pre', { class: 'snippet-pre' });
  const paint = () => {
    for (const item of btns) item.btn.setAttribute('aria-pressed', item.id === client ? 'true' : 'false');
    pre.textContent = buildClientSnippet(client, location.origin, model, state.key);
  };
  for (const [id, label] of tabs) {
    const btn = el('button', {
      type: 'button',
      'aria-pressed': client === id ? 'true' : 'false',
      text: label,
      onclick: () => {
        client = id;
        paint();
      },
    });
    btns.push({ id, btn });
    tabBar.append(btn);
  }
  const copyBtn = el('button', { type: 'button', class: 'primary sm' }, icon('copy', 'ico-xs'), el('span', { text: t('ov_gw_copy') }));
  copyBtn.addEventListener('click', async () => {
    const ok = await copyText(pre.textContent, pre);
    toast(ok ? t('copied') : t('copy_hint'), ok ? 'ok' : '');
  });
  const fullLink = el('button', {
    type: 'button',
    class: 'ghost sm',
    text: t('conn_open_full'),
    onclick: () => {
      connectDialog.close();
      history.pushState({}, '', '/connect');
      draw(true);
      tick(false);
    },
  });
  paint();
  connectDialogBody.replaceChildren(
    el('p', { class: 'form-note', text: t('conn_modal_sub') }),
    el('div', { class: 'connect-bar' }, tabBar, copyBtn),
    pre,
    el('div', { class: 'form-actions' }, fullLink),
  );
  if (!connectDialog.open) connectDialog.showModal();
}

formatChip.addEventListener('click', () => {
  if (location.pathname === '/connect') return;
  history.pushState({}, '', '/connect');
  draw(true);
  tick(false);
});
connectChip.addEventListener('click', () => openConnectDialog(''));
connectClose.addEventListener('click', () => connectDialog.close());
connectDialog.addEventListener('click', (ev) => {
  if (ev.target === connectDialog) connectDialog.close();
});

epChip.addEventListener('click', async () => {
  const fmt = (state.data && state.data.api_format) || 'dual';
  const url = fmt === 'anthropic' ? location.origin : location.origin + '/v1';
  const ok = await copyText(url);
  toast(ok ? t('copied') + ' · ' + url : t('copy_hint'), ok ? 'ok' : '');
});
inflightChip.addEventListener('click', () => {
  setConsoleOpen(true, 'inflight');
});

keyTrigger.addEventListener('click', () => {
  setMobileNav(false);
  openKeyDialog();
});
keyClose.addEventListener('click', () => keyDialog.close());
keyDialog.addEventListener('click', (ev) => {
  if (ev.target === keyDialog) keyDialog.close();
});
keyEye.addEventListener('click', () => {
  keyVisible = !keyVisible;
  renderKeyEye();
});
function submitKey() {
  setKey(keyInput.value);
  lastConfigKey = null;
  keyDialog.close();
  renderKeyTrigger();
  toast(state.key ? t('key_set') : t('forget'));
  authPaused = false;
  tick(false);
  bumpConsole();
}
keyApply.addEventListener('click', submitKey);
keyInput.addEventListener('keydown', (ev) => {
  if (ev.key === 'Enter') {
    ev.preventDefault();
    submitKey();
  }
});
forgetButton.addEventListener('click', () => {
  keyInput.value = '';
  setKey('');
  lastConfigKey = null;
  keyDialog.close();
  renderKeyTrigger();
  toast(t('forget'));
  authPaused = false;
  tick(false);
});

themeButton.addEventListener('click', () => {
  setTheme(currentTheme() === 'dark' ? 'light' : 'dark');
});

document.addEventListener('click', (ev) => {
  const a = ev.target.closest('a[data-path]');
  if (!a) return;
  ev.preventDefault();
  setMobileNav(false);
  const href = a.getAttribute('href');
  if (href === location.pathname) return;
  history.pushState({}, '', href);
  draw(true);
  tick(false);
});

// Global console & shell keyboard shortcuts.
document.addEventListener('keydown', (ev) => {
  if ((ev.ctrlKey || ev.metaKey) && ev.key === '`') {
    ev.preventDefault();
    toggleConsole();
    return;
  }
  const tag = (document.activeElement && document.activeElement.tagName) || '';
  const editing = ['INPUT', 'TEXTAREA', 'SELECT'].includes(tag);
  if ((ev.ctrlKey || ev.metaKey) && !ev.shiftKey && ev.key.toLowerCase() === 'b' && !editing) {
    ev.preventDefault();
    setSidebarCollapsed(!isSidebarCollapsed());
    return;
  }
  if (ev.key === 'Escape') {
    if (document.body.dataset.mobileNav === 'open') {
      setMobileNav(false);
    } else {
      closeInspector();
    }
  }
});

window.addEventListener('popstate', () => {
  draw(true);
  tick(false);
});
window.addEventListener('modelmux:navigate', () => {
  setMobileNav(false);
  lastJSON = '';
  drawnPath = location.pathname;
  draw(true);
  tick(false);
});
window.addEventListener('modelmux:open-key', openKeyDialog);
window.addEventListener('modelmux:open-connect', (ev) => {
  openConnectDialog(ev && ev.detail && ev.detail.client);
});
window.addEventListener('modelmux:redraw', () => draw(false));
window.addEventListener('modelmux:refresh', () => {
  lastConfigKey = null;
  tick(false);
  bumpConsole();
});
window.addEventListener('modelmux:console-bump', bumpConsole);
window.addEventListener('modelmux:watch', () => {
  watchUntil = Date.now() + 5000;
  watchLoads();
});
document.addEventListener('visibilitychange', () => {
  if (!document.hidden) {
    tick(false);
    bumpConsole();
  }
});

// Paint the initial page frame immediately (shows shimmering skeletons rather
// than a blank canvas while the first state request is in flight).
drawnPath = location.pathname;
draw(true);
tick(false);
setInterval(() => tick(false), 3000);
