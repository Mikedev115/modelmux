import { api, el, setKey, state } from '/ui/lib.js';
import { getLang, locales, pageTitle, setLang, t } from '/ui/i18n.js';
import { render as overview } from '/ui/views/overview.js';
import { render as models } from '/ui/views/models.js';
import { render as backends } from '/ui/views/backends.js';
import { render as routes } from '/ui/views/routes.js';
import { render as tryPage } from '/ui/views/try.js';

const PAGES = {
  '/': { key: 'nav_overview', view: overview },
  '/models': { key: 'nav_models', view: models },
  '/backends': { key: 'nav_backends', view: backends },
  '/routes': { key: 'nav_routes', view: routes },
  '/try': { key: 'nav_try', view: tryPage },
};

const view = document.getElementById('view');
const banner = document.getElementById('banner');
const version = document.getElementById('version');
const keyInput = document.getElementById('key');
const forgetButton = document.getElementById('forget');
const themeButton = document.getElementById('theme');
const langSelect = document.getElementById('lang');

// lastJSON and drawnPath are what the page was drawn from. The hub is polled
// every few seconds, and rebuilding the view on a tick that changed nothing
// would throw away a half-typed filter and the focus with it.
let lastJSON = '';
let drawnPath = '';

// ---- theme ---------------------------------------------------------------

const THEME_STORE = 'modelmux.theme';

function currentTheme() {
  return document.documentElement.dataset.theme || (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light');
}

function labelTheme() {
  const next = currentTheme() === 'dark' ? 'light' : 'dark';
  themeButton.textContent = next === 'dark' ? t('theme_to_dark') : t('theme_to_light');
  themeButton.setAttribute('aria-label', 'switch to ' + next + ' theme');
}

function setTheme(mode) {
  document.documentElement.dataset.theme = mode;
  localStorage.setItem(THEME_STORE, mode);
  labelTheme();
}

// ---- language ------------------------------------------------------------

function applyLanguage() {
  document.documentElement.lang = getLang();
  for (const a of document.querySelectorAll('.tabs a')) a.textContent = t(a.dataset.key);
  keyInput.placeholder = t('key_placeholder');
  keyInput.setAttribute('aria-label', t('key_aria'));
  forgetButton.textContent = t('forget');
  langSelect.setAttribute('aria-label', t('lang_aria'));
  labelTheme();
}

function fillLanguages() {
  for (const { code, name } of locales()) {
    langSelect.append(el('option', { value: code, text: name }));
  }
  langSelect.value = getLang();
  langSelect.addEventListener('change', () => {
    setLang(langSelect.value);
    applyLanguage();
    // The page has to be redrawn, not just have its labels renamed: column
    // headers, titles and the answer line are rendered strings. The data is
    // already in hand, so this is a local redraw and not another poll.
    lastJSON = '';
    drawnPath = '';
    draw();
  });
}

// ---- page ----------------------------------------------------------------

function markTabs() {
  for (const a of document.querySelectorAll('.tabs a')) {
    if (a.dataset.path === location.pathname) a.setAttribute('aria-current', 'page');
    else a.removeAttribute('aria-current');
  }
}

function fillBanner() {
  if (state.keyRequired) {
    banner.hidden = false;
    banner.className = 'banner bad';
    banner.textContent = t('banner_key');
    return;
  }
  if (state.error) {
    banner.hidden = false;
    banner.className = 'banner';
    banner.textContent = state.error;
    return;
  }
  banner.hidden = true;
  banner.textContent = '';
}

async function load() {
  const res = await api('/hub/v1/state');
  if (res.status === 401) {
    state.keyRequired = true;
    state.data = null;
    state.error = null;
    return;
  }
  if (!res.ok) {
    state.error = t('banner_state', String(res.status));
    state.data = null;
    return;
  }
  state.keyRequired = false;
  state.error = null;
  state.data = await res.json();
}

function draw() {
  const page = PAGES[location.pathname] || PAGES['/'];
  document.title = pageTitle(page.key);
  markTabs();
  fillBanner();
  view.replaceChildren();
  page.view(view, state);
  if (state.data) version.textContent = 'v' + state.data.machine.version;
}

// snapshot is what a redraw is decided on. machine.uptime_s changes every
// second, and redrawing for it would replace the view under a caret every few
// seconds; the uptime is patched in place instead.
function snapshot() {
  const d = state.data;
  if (!d) return '';
  return JSON.stringify({
    machine: { version: d.machine.version, hostname: d.machine.hostname, os: d.machine.os, arch: d.machine.arch },
    models: d.models,
    backends: d.backends,
    routes: d.routes,
    conflicts: d.conflicts,
    // admin decides whether the Backends page offers its forms, so entering a
    // key with the scope has to redraw the page it changes.
    admin: Boolean(d.admin),
  });
}

function patchUptime() {
  const node = view.querySelector('[data-uptime]');
  if (!node || !state.data) return;
  const s = state.data.machine.uptime_s;
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  node.textContent = d ? d + 'd ' + h + 'h' : h ? h + 'h ' + m + 'm' : m + 'm';
}

// busyInView reports whether the person is typing into the page right now: a
// redraw would take the caret with it, so it waits for the next tick.
function busyInView() {
  const a = document.activeElement;
  return Boolean(a) && view.contains(a) && ['INPUT', 'TEXTAREA', 'SELECT'].includes(a.tagName);
}

async function tick() {
  if (document.hidden) return;
  try {
    await load();
  } catch (err) {
    state.error = t('banner_unreachable') + err.message;
    state.data = null;
  }
  const json = snapshot();
  const changed = json !== lastJSON || location.pathname !== drawnPath || Boolean(state.error) !== Boolean(banner.dataset.shown);
  if (!changed) {
    patchUptime();
    return;
  }
  if (busyInView()) return;
  lastJSON = json;
  drawnPath = location.pathname;
  banner.dataset.shown = state.error ? '1' : '';
  draw();
}

// ---- wiring --------------------------------------------------------------

const storedTheme = localStorage.getItem(THEME_STORE);
if (storedTheme) document.documentElement.dataset.theme = storedTheme;

fillLanguages();
applyLanguage();

keyInput.value = state.key;
keyInput.addEventListener('change', () => {
  setKey(keyInput.value);
  tick();
});
forgetButton.addEventListener('click', () => {
  keyInput.value = '';
  setKey('');
  tick();
});

themeButton.addEventListener('click', () => {
  setTheme(currentTheme() === 'dark' ? 'light' : 'dark');
});

document.addEventListener('click', (ev) => {
  const a = ev.target.closest('a[data-path]');
  if (!a) return;
  ev.preventDefault();
  history.pushState({}, '', a.getAttribute('href'));
  tick();
});
window.addEventListener('popstate', tick);
// A page that holds a long request (Try) may be redrawn while it is in
// flight, and its nodes are then detached: it asks for a redraw when the
// answer lands so the result is not written into a node nobody can see.
window.addEventListener('modelmux:redraw', draw);
document.addEventListener('visibilitychange', () => {
  if (!document.hidden) tick();
});

tick();
setInterval(tick, 3000);
