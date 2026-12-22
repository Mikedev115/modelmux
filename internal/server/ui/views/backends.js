import {
  api,
  consumeIntent,
  el,
  fmtMB,
  modelsOn,
  skeleton,
  state as hub,
  toast,
} from '/ui/lib.js';
import { t } from '/ui/i18n.js';
import { brandTile, icon, inferBrand } from '/ui/icons.js';

const KINDS = ['ollama', 'llamacpp', 'node', 'anthropic', 'google', 'openai'];

// Every JSON field of every backend spec this view writes, checked by
// settings_coverage_test.go against Go config struct tags.
const SPEC_FIELDS = {
  ollama: ['name', 'base_url', 'prefix', 'remote', 'concurrency_limit'],
  llamacpp: ['name', 'binary', 'idle_timeout', 'start_timeout', 'budget_mb', 'concurrency_limit', 'prefix', 'models'],
  llama_model: [
    'id', 'path', 'port', 'ctx', 'ngl', 'ram_mb', 'args', 'kind', 'env',
    'check_path', 'concurrency_limit', 'aliases', 'hidden', 'use_model_name',
    'filters', 'capabilities', 'idle_timeout', 'start_timeout', 'protect', 'metadata',
  ],
  filters: ['strip_params', 'set_params'],
  node: ['name', 'base_url', 'key_env', 'prefix'],
  anthropic: ['name', 'base_url', 'key_env', 'prefix', 'version', 'max_tokens', 'models'],
  google: ['name', 'base_url', 'key_env', 'prefix', 'max_tokens', 'models'],
  openai: ['name', 'base_url', 'key_env', 'prefix', 'remote', 'models', 'capabilities'],
};

const SHELVES = [
  { id: 'cloud', icon: 'globe' },
  { id: 'router', icon: 'shuffle' },
  { id: 'local', icon: 'monitor' },
  { id: 'custom', icon: 'plugZap' },
];

const PROTO_FILTERS = ['all', 'openai', 'anthropic', 'google', 'local'];

const cfg = { status: 'idle', data: null, message: '', loading: false, triedKey: '' };

const modal = {
  open: false,
  mode: 'catalog', // 'catalog' | 'form'
  shelf: 'cloud',
  query: '',
  protoFilter: 'all',
  fromCatalog: false,
  editing: false,
  original: null,
  presetId: '',
  brand: '',
  kind: 'openai',
  name: '',
  base_url: '',
  prefix: '',
  remote: true,
  key_env: '',
  version: '',
  max_tokens: '',
  binary: '',
  idle_timeout: '',
  start_timeout: '',
  budget_mb: '',
  concurrency_limit: '',
  capabilities: '',
  models: [],
  rows: [],
  addingModel: false,
  modelInput: '',
  templatesOpen: false,
  fetching: false,
  fetchError: '',
  fetchOpen: false,
  fetched: [],
  fetchQuery: '',
  fetchChecked: new Set(),
  envStatus: { name: '', found: false, checked: false },
  status: '',
  bad: false,
  deleting: '',
  pendingAdd: false,
};

let notice = { text: '', bad: false };
let testState = { key: '', text: '', bad: false };
let deleteButtons = [];
let envCheckTimer = null;

// ---- small helpers -------------------------------------------------------

function kindLabel(kind) {
  return t('b_kind_' + kind);
}

function defaults() {
  return (cfg.data && cfg.data.defaults) || {};
}

function presetsList() {
  return defaults().presets || [];
}

function setStatus(node, text, bad) {
  node.textContent = text || '';
  node.hidden = !text;
  node.classList.toggle('bad', Boolean(bad));
  node.classList.toggle('ok', Boolean(text && !bad));
}

async function readJSON(res) {
  try {
    return await res.json();
  } catch (err) {
    return null;
  }
}

const REFUSALS = { last_backend: 'b_last_backend', no_such_backend: 'b_no_such_backend' };

function reason(data, status) {
  if (data && data.error) {
    if (typeof data.error === 'string') return data.error;
    if (data.error.code && REFUSALS[data.error.code]) return t(REFUSALS[data.error.code]);
    if (data.error.message) return data.error.message;
  }
  return t('b_fail_status', String(status));
}

function listOf(text) {
  return String(text || '')
    .split(/[\n,]/)
    .map((s) => s.trim())
    .filter((s) => s !== '');
}

function intField(raw, label) {
  const s = String(raw === undefined || raw === null ? '' : raw).trim();
  if (s === '') return { value: undefined };
  if (!/^-?\d+$/.test(s)) return { error: t('b_need_number', label) };
  return { value: Number(s) };
}

function numberText(n) {
  return n === undefined || n === null || n === 0 ? '' : String(n);
}

function mapLines(map) {
  return Object.entries(map || {})
    .map(([key, value]) => key + '=' + String(value))
    .join('\n');
}

function rawMapLines(map) {
  return Object.entries(map || {})
    .map(([key, value]) => key + '=' + JSON.stringify(value))
    .join('\n');
}

function parsePairs(raw, label) {
  const map = {};
  const lines = String(raw || '').split('\n');
  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i].trim();
    if (!line) continue;
    const eq = line.indexOf('=');
    if (eq <= 0) return { error: t('b_bad_map', label, String(i + 1)) };
    const key = line.slice(0, eq).trim();
    if (!key) return { error: t('b_bad_map', label, String(i + 1)) };
    map[key] = line.slice(eq + 1).trim();
  }
  return { value: map };
}

function parseRawMap(raw, label) {
  const map = {};
  const lines = String(raw || '').split('\n');
  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i].trim();
    if (!line) continue;
    const eq = line.indexOf('=');
    if (eq <= 0) return { error: t('b_bad_map', label, String(i + 1)) };
    const key = line.slice(0, eq).trim();
    const rawValue = line.slice(eq + 1).trim();
    if (!key || !rawValue) return { error: t('b_bad_map', label, String(i + 1)) };
    try {
      map[key] = JSON.parse(rawValue);
    } catch (err) {
      return { error: t('b_bad_json', label, String(i + 1)) };
    }
  }
  return { value: map };
}

function selectInput(value, options, set, attrs) {
  const box = el('select', attrs || {});
  for (const [val, label] of options) box.append(el('option', { value: val, text: label }));
  box.value = value || options[0][0];
  box.addEventListener('change', () => set(box.value));
  return box;
}

function inputLine(value, set, attrs) {
  const box = el('input', Object.assign({ type: 'text', value: value || '', autocomplete: 'off', spellcheck: 'false' }, attrs || {}));
  box.addEventListener('input', () => set(box.value));
  return box;
}

function textArea(value, set, attrs) {
  const box = el('textarea', Object.assign({ rows: '3', spellcheck: 'false' }, attrs || {}));
  box.value = value || '';
  box.addEventListener('input', () => set(box.value));
  return box;
}

function field(label, input, hint, wide) {
  return el('label', { class: 'field' + (wide ? ' wide' : '') },
    el('span', { text: label }),
    input,
    hint ? el('small', { class: 'field-hint', text: hint }) : null);
}

function knownKind(kind) {
  return KINDS.includes(kind) ? kind : 'openai';
}

function cloneJSON(value) {
  return JSON.parse(JSON.stringify(value));
}

function redraw() {
  window.dispatchEvent(new Event('modelmux:redraw'));
}

// ---- configuration -------------------------------------------------------

function ensureConfig() {
  if (cfg.loading) return;
  if (cfg.status !== 'idle' && cfg.triedKey === hub.key) return;
  loadConfig(false);
}

async function loadConfig(quiet) {
  cfg.loading = true;
  cfg.triedKey = hub.key;
  try {
    const res = await api('/hub/v1/config');
    if (res.status === 409) {
      cfg.status = 'blocked';
      cfg.data = null;
      cfg.message = t('b_no_config');
    } else if (res.status === 403) {
      cfg.status = 'forbidden';
      cfg.data = null;
      cfg.message = t('b_no_scope');
    } else if (res.status === 401) {
      cfg.status = 'error';
      cfg.data = null;
      cfg.message = '';
    } else if (!res.ok) {
      cfg.status = 'error';
      cfg.data = null;
      cfg.message = t('b_load_fail', String(res.status));
    } else {
      cfg.status = 'ready';
      cfg.data = await res.json();
      hub.config = cfg.data;
      cfg.message = '';
      if (modal.pendingAdd) {
        modal.pendingAdd = false;
        openCatalog();
      }
    }
  } catch (err) {
    cfg.status = 'error';
    cfg.data = null;
    cfg.message = t('b_load_fail', err.message);
  } finally {
    cfg.loading = false;
  }
  if (!quiet) redraw();
}

async function refreshAll() {
  try {
    const res = await api('/hub/v1/state');
    if (res.ok) hub.data = await res.json();
  } catch (err) {
    // Poll catches up.
  }
  await loadConfig(true);
  redraw();
}

// ---- env check (matches Aetox EndpointDraft CustomEndpointEnvKey) --------

function scheduleEnvCheck(varName, onUpdate) {
  if (envCheckTimer) clearTimeout(envCheckTimer);
  const trimmed = String(varName || '').trim();
  if (!trimmed) {
    modal.envStatus = { name: '', found: false, checked: false };
    if (onUpdate) onUpdate();
    return;
  }
  envCheckTimer = setTimeout(async () => {
    try {
      const res = await api('/hub/v1/env-check?name=' + encodeURIComponent(trimmed));
      if (!res.ok) return;
      const data = await res.json();
      if (modal.key_env.trim() !== trimmed) return;
      modal.envStatus = { name: data.name || trimmed, found: data.found === true, checked: true };
      if (onUpdate) onUpdate();
    } catch (err) {
      // Non-fatal.
    }
  }, 180);
}

// ---- modal state management ----------------------------------------------

function resetForm(kind) {
  modal.editing = false;
  modal.original = null;
  modal.presetId = '';
  modal.brand = '';
  modal.kind = knownKind(kind);
  modal.name = '';
  modal.base_url = '';
  modal.prefix = '';
  modal.remote = kind !== 'ollama' && kind !== 'llamacpp';
  modal.key_env = '';
  modal.version = '';
  modal.max_tokens = '';
  modal.binary = '';
  modal.idle_timeout = '';
  modal.start_timeout = '';
  modal.budget_mb = '';
  modal.concurrency_limit = '';
  modal.capabilities = '';
  modal.models = [];
  modal.rows = [];
  modal.addingModel = false;
  modal.modelInput = '';
  modal.templatesOpen = false;
  modal.fetching = false;
  modal.fetchError = '';
  modal.fetchOpen = false;
  modal.fetched = [];
  modal.fetchQuery = '';
  modal.fetchChecked = new Set();
  modal.envStatus = { name: '', found: false, checked: false };
  modal.status = '';
  modal.bad = false;
}

function closeModal() {
  modal.open = false;
  modal.deleting = '';
  resetForm('openai');
}

function openCatalog() {
  resetForm('openai');
  modal.open = true;
  modal.mode = 'catalog';
  modal.shelf = 'cloud';
  modal.query = '';
  modal.protoFilter = 'all';
  modal.fromCatalog = false;
  notice = { text: '', bad: false };
  redraw();
}

function openCustomDraft(fromCatalog) {
  resetForm('openai');
  modal.open = true;
  modal.mode = 'form';
  modal.fromCatalog = Boolean(fromCatalog);
  modal.remote = true;
  redraw();
}

function openPreset(preset, fromCatalog) {
  resetForm(preset.kind);
  modal.open = true;
  modal.mode = 'form';
  modal.fromCatalog = Boolean(fromCatalog);
  modal.presetId = preset.id || '';
  modal.brand = preset.brand || preset.kind;
  modal.name = preset.name || '';
  modal.base_url = preset.base_url || '';
  modal.key_env = preset.key_env || '';
  modal.remote = preset.remote === true;
  modal.models = Array.isArray(preset.models) ? [...preset.models] : [];
  if (preset.kind === 'llamacpp') {
    modal.binary = defaults().llamacpp_binary || '';
    modal.rows = [];
  }
  redraw();
}

function openEdit(kind, spec) {
  resetForm(kind);
  modal.open = true;
  modal.mode = 'form';
  modal.fromCatalog = false;
  modal.editing = true;
  modal.original = cloneJSON(spec);
  modal.brand = inferBrand(spec.name, kind, spec.remote);
  modal.name = spec.name || '';
  modal.base_url = spec.base_url || '';
  modal.prefix = spec.prefix || '';
  modal.remote = spec.remote === true;
  modal.key_env = spec.key_env || '';
  modal.version = spec.version || '';
  modal.max_tokens = numberText(spec.max_tokens);
  modal.binary = spec.binary || '';
  modal.idle_timeout = spec.idle_timeout || '';
  modal.start_timeout = spec.start_timeout || '';
  modal.budget_mb = numberText(spec.budget_mb);
  modal.concurrency_limit = numberText(spec.concurrency_limit);
  modal.capabilities = (spec.capabilities || []).join('\n');
  if (kind === 'llamacpp') {
    modal.rows = (spec.models || []).map((m) => ({
      orig: cloneJSON(m),
      id: m.id || '',
      path: m.path || '',
      port: numberText(m.port),
      ctx: numberText(m.ctx),
      ngl: numberText(m.ngl),
      ram_mb: numberText(m.ram_mb),
      args: (m.args || []).join('\n'),
      kind: m.kind || '',
      env: mapLines(m.env),
      check_path: m.check_path || '',
      concurrency_limit: m.concurrency_limit === undefined || m.concurrency_limit === null ? '' : String(m.concurrency_limit),
      aliases: (m.aliases || []).join('\n'),
      hidden: m.hidden === true,
      use_model_name: m.use_model_name || '',
      strip_params: ((m.filters && m.filters.strip_params) || []).join('\n'),
      set_params: rawMapLines(m.filters && m.filters.set_params),
      capabilities: (m.capabilities || []).join('\n'),
      idle_timeout: m.idle_timeout || '',
      start_timeout: m.start_timeout || '',
      protect: m.protect === true,
      metadata: mapLines(m.metadata),
    }));
  } else {
    modal.models = Array.isArray(spec.models) ? [...spec.models] : [];
  }
  notice = { text: '', bad: false };
  redraw();
}

// ---- spec builder --------------------------------------------------------

function specFor(kind, forceEmptyModels) {
  const name = modal.name.trim();
  if (!name) return { error: t('b_need_name') };
  const editing = modal.editing === true && Boolean(modal.original);
  const spec = editing ? cloneJSON(modal.original) : {};
  spec.name = name;
  spec.prefix = modal.prefix.trim();

  if (kind === 'ollama') {
    const limit = intField(modal.concurrency_limit, t('b_concurrency_limit'));
    if (limit.error) return { error: limit.error };
    spec.base_url = modal.base_url.trim();
    spec.remote = modal.remote === true;
    if (limit.value !== undefined) spec.concurrency_limit = limit.value;
    else delete spec.concurrency_limit;
    return { spec };
  }
  if (kind === 'node') {
    spec.base_url = modal.base_url.trim();
    spec.key_env = modal.key_env.trim();
    return { spec };
  }
  if (kind === 'openai') {
    spec.base_url = modal.base_url.trim();
    spec.key_env = modal.key_env.trim();
    spec.remote = modal.remote === true;
    if (!forceEmptyModels && modal.models.length) spec.models = [...modal.models];
    else delete spec.models;
    const capabilities = listOf(modal.capabilities);
    if (capabilities.length) spec.capabilities = capabilities;
    else delete spec.capabilities;
    return { spec };
  }
  if (kind === 'anthropic' || kind === 'google') {
    const tokens = intField(modal.max_tokens, t('b_max_tokens'));
    if (tokens.error) return { error: tokens.error };
    spec.base_url = modal.base_url.trim();
    spec.key_env = modal.key_env.trim();
    if (kind === 'anthropic') spec.version = modal.version.trim();
    if (tokens.value !== undefined) spec.max_tokens = tokens.value;
    else delete spec.max_tokens;
    spec.models = [...modal.models];
    return { spec };
  }

  // llamacpp
  const budget = intField(modal.budget_mb, t('b_budget_mb'));
  if (budget.error) return { error: budget.error };
  const limit = intField(modal.concurrency_limit, t('b_concurrency_limit'));
  if (limit.error) return { error: limit.error };
  spec.binary = modal.binary.trim();
  spec.idle_timeout = modal.idle_timeout.trim();
  spec.start_timeout = modal.start_timeout.trim();
  if (budget.value !== undefined) spec.budget_mb = budget.value;
  else delete spec.budget_mb;
  if (limit.value !== undefined) spec.concurrency_limit = limit.value;
  else delete spec.concurrency_limit;

  spec.models = [];
  for (const row of modal.rows) {
    const filled = [
      'id', 'path', 'port', 'ctx', 'ngl', 'ram_mb', 'args', 'kind', 'env',
      'check_path', 'concurrency_limit', 'aliases', 'use_model_name',
      'strip_params', 'set_params', 'capabilities', 'idle_timeout',
      'start_timeout', 'metadata',
    ].some((k) => String(row[k] || '').trim() !== '') || row.hidden === true || row.protect === true;
    if (!filled) continue;
    const model = row.orig ? cloneJSON(row.orig) : {};
    model.id = String(row.id || '').trim();
    model.path = String(row.path || '').trim();
    for (const key of ['port', 'ctx', 'ngl', 'ram_mb']) {
      const n = intField(row[key], t('b_' + key));
      if (n.error) return { error: n.error + ' · ' + t('b_row', String(spec.models.length + 1)) };
      if (n.value !== undefined) model[key] = n.value;
      else delete model[key];
    }
    const mLimit = intField(row.concurrency_limit, t('b_concurrency_limit'));
    if (mLimit.error) return { error: mLimit.error + ' · ' + t('b_row', String(spec.models.length + 1)) };
    if (mLimit.value !== undefined) model.concurrency_limit = mLimit.value;
    else delete model.concurrency_limit;

    const args = listOf(row.args);
    if (args.length) model.args = args;
    else delete model.args;

    const kindValue = String(row.kind || '').trim();
    if (kindValue) model.kind = kindValue;
    else delete model.kind;

    const env = parsePairs(row.env, t('b_env'));
    if (env.error) return { error: env.error + ' · ' + t('b_row', String(spec.models.length + 1)) };
    if (Object.keys(env.value).length) model.env = env.value;
    else delete model.env;

    const checkPath = String(row.check_path || '').trim();
    if (checkPath) model.check_path = checkPath;
    else delete model.check_path;

    const aliases = listOf(row.aliases);
    if (aliases.length) model.aliases = aliases;
    else delete model.aliases;

    if (row.hidden === true) model.hidden = true;
    else delete model.hidden;

    const useName = String(row.use_model_name || '').trim();
    if (useName) model.use_model_name = useName;
    else delete model.use_model_name;

    const strip = listOf(row.strip_params);
    const set = parseRawMap(row.set_params, t('b_set_params'));
    if (set.error) return { error: set.error + ' · ' + t('b_row', String(spec.models.length + 1)) };
    if (strip.length || Object.keys(set.value).length) {
      const filters = {};
      if (strip.length) filters.strip_params = strip;
      if (Object.keys(set.value).length) filters.set_params = set.value;
      model.filters = filters;
    } else {
      delete model.filters;
    }

    const capabilities = listOf(row.capabilities);
    if (capabilities.length) model.capabilities = capabilities;
    else delete model.capabilities;

    const idle = String(row.idle_timeout || '').trim();
    if (idle) model.idle_timeout = idle;
    else delete model.idle_timeout;
    const start = String(row.start_timeout || '').trim();
    if (start) model.start_timeout = start;
    else delete model.start_timeout;

    if (row.protect === true) model.protect = true;
    else delete model.protect;

    const metadata = parsePairs(row.metadata, t('b_metadata'));
    if (metadata.error) return { error: metadata.error + ' · ' + t('b_row', String(spec.models.length + 1)) };
    if (Object.keys(metadata.value).length) model.metadata = metadata.value;
    else delete model.metadata;

    spec.models.push(model);
  }
  return { spec };
}

// ---- actions -------------------------------------------------------------

async function probe(kind, spec, node) {
  let res = null;
  let data = null;
  try {
    res = await api('/hub/v1/backends/test', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ kind, spec }),
    });
    data = await readJSON(res);
  } catch (err) {
    const out = { text: t('b_local_fail') + err.message, bad: true, data: null };
    if (node) setStatus(node, out.text, true);
    return out;
  }

  let out;
  if (data && data.ok === true) {
    if (data.checked === 'config') {
      out = { text: t('b_test_config', String(data.count || 0)), bad: false, data };
    } else {
      const ids = (data.models || []).slice(0, 3).join(', ');
      const count = String(data.count === undefined ? (data.models || []).length : data.count);
      const ms = String(data.latency_ms === undefined ? 0 : data.latency_ms);
      out = { text: t('b_test_ok', ms, count) + (ids ? ' · ' + ids : ''), bad: false, data };
    }
  } else if (data) {
    out = { text: t('b_test_fail') + reason(data, res.status), bad: true, data };
  } else {
    out = { text: t('b_test_fail') + t('b_fail_status', String(res.status)), bad: true, data: null };
  }
  if (node) setStatus(node, out.text, out.bad);
  return out;
}

async function saveSpec(kind, spec, onDone, onError) {
  try {
    const res = await api('/hub/v1/backends', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ kind, spec }),
    });
    const data = await readJSON(res);
    if (!res.ok) {
      if (onError) onError(reason(data, res.status));
      return false;
    }
    if (onDone) onDone(spec.name);
    return true;
  } catch (err) {
    if (onError) onError(t('b_local_fail') + err.message);
    return false;
  }
}

async function dropEntry(kind, name) {
  modal.deleting = '';
  try {
    const res = await api('/hub/v1/backends/' + encodeURIComponent(kind) + '/' + encodeURIComponent(name), { method: 'DELETE' });
    const data = await readJSON(res);
    if (!res.ok) {
      notice = { text: reason(data, res.status), bad: true };
      toast(notice.text, 'bad');
      redraw();
      return;
    }
  } catch (err) {
    notice = { text: t('b_local_fail') + err.message, bad: true };
    toast(notice.text, 'bad');
    redraw();
    return;
  }
  if (modal.open && modal.editing && modal.name === name) closeModal();
  if (testState.key === kind + '/' + name) testState = { key: '', text: '', bad: false };
  notice = { text: t('b_deleted', name), bad: false };
  toast(t('b_deleted', name), 'ok');
  await refreshAll();
}

function paintDelete() {
  for (const item of deleteButtons) {
    const armed = modal.deleting === item.key;
    item.node.replaceChildren(icon('trash', 'ico-sm'), el('span', { text: armed ? t('b_delete_confirm') : t('b_delete') }));
    item.node.className = armed ? 'danger sm' : 'ghost sm';
    item.node.setAttribute('aria-pressed', armed ? 'true' : 'false');
  }
}

// ---- llama.cpp model rows builder ----------------------------------------

function llamaModelRow(row, index, repaint) {
  const set = (key) => (v) => { row[key] = v; };
  const check = (key, attrs) => {
    const box = el('input', Object.assign({ type: 'checkbox' }, attrs || {}));
    box.checked = row[key] === true;
    box.addEventListener('change', () => { row[key] = box.checked; });
    return box;
  };
  const head = el('div', { class: 'bar-head' },
    el('strong', { text: t('b_row', String(index + 1)) }),
    el('button', {
      type: 'button',
      class: 'ghost sm',
      text: t('b_remove_row'),
      onclick: () => {
        modal.rows.splice(index, 1);
        repaint();
      },
    }));
  const grid = el('div', { class: 'form-grid' },
    field(t('b_model_id'), inputLine(row.id, set('id'), { 'data-field': 'id' })),
    field(t('b_path'), inputLine(row.path, set('path'), { 'data-field': 'path' })),
    field(t('b_port'), inputLine(row.port, set('port'), { inputmode: 'numeric', 'data-field': 'port' })),
    field(t('b_ctx'), inputLine(row.ctx, set('ctx'), { inputmode: 'numeric', 'data-field': 'ctx' })),
    field(t('b_ngl'), inputLine(row.ngl, set('ngl'), { inputmode: 'numeric', 'data-field': 'ngl' })),
    field(t('b_ram_mb'), inputLine(row.ram_mb, set('ram_mb'), { inputmode: 'numeric', 'data-field': 'ram_mb' })),
    field(t('b_model_kind'), selectInput(row.kind, [
      ['', t('b_model_kind_default')],
      ['chat', t('b_model_kind_chat')],
      ['embedding', t('b_model_kind_embedding')],
      ['rerank', t('b_model_kind_rerank')],
    ], set('kind'), { 'data-field': 'kind' })),
    field(t('b_concurrency_limit'), inputLine(row.concurrency_limit, set('concurrency_limit'), { inputmode: 'numeric', 'data-field': 'concurrency_limit' })),
    field(t('b_check_path'), inputLine(row.check_path, set('check_path'), { placeholder: '/health', 'data-field': 'check_path' })),
    field(t('b_use_model_name'), inputLine(row.use_model_name, set('use_model_name'), { 'data-field': 'use_model_name' })),
    field(t('b_idle_timeout'), inputLine(row.idle_timeout, set('idle_timeout'), { placeholder: t('b_idle_ph'), 'data-field': 'idle_timeout' })),
    field(t('b_start_timeout'), inputLine(row.start_timeout, set('start_timeout'), { placeholder: t('b_start_ph'), 'data-field': 'start_timeout' })));
  const checks = el('div', { class: 'model-checks' },
    el('label', { class: 'field check' }, check('hidden', { 'data-field': 'hidden' }), el('span', { text: t('b_hidden') })),
    el('label', { class: 'field check' }, check('protect', { 'data-field': 'protect' }), el('span', { text: t('b_protect') })));
  const extra = el('div', { class: 'form-grid model-extra' },
    field(t('b_args'), textArea(row.args, set('args'), { rows: '2', 'data-field': 'args' })),
    field(t('b_env'), textArea(row.env, set('env'), { rows: '2', 'data-field': 'env' })),
    field(t('b_aliases'), textArea(row.aliases, set('aliases'), { rows: '2', 'data-field': 'aliases' })),
    field(t('b_capabilities'), textArea(row.capabilities, set('capabilities'), { rows: '2', 'data-field': 'capabilities' })),
    el('div', { class: 'model-filters', 'data-field': 'filters' },
      field(t('b_strip_params'), textArea(row.strip_params, set('strip_params'), { rows: '2', 'data-field': 'strip_params' })),
      field(t('b_set_params'), textArea(row.set_params, set('set_params'), { rows: '2', 'data-field': 'set_params' }))),
    field(t('b_metadata'), textArea(row.metadata, set('metadata'), { rows: '2', 'data-field': 'metadata' })));
  return el('div', { class: 'model-row' }, head, grid, checks, extra);
}

// ---- Aetox-style Add Provider Modal (ProviderAddDialog + EndpointDraft) --

function protoTagOf(p) {
  if (p.kind === 'anthropic') return 'anthropic';
  if (p.kind === 'google') return 'google';
  if (p.kind === 'ollama' || p.kind === 'llamacpp' || p.kind === 'node') return 'local';
  return 'openai';
}

function buildAddModal(configuredByName) {
  const dlg = el('dialog', { class: 'modal padd-modal', 'aria-labelledby': 'padd-title' });
  dlg.addEventListener('cancel', (ev) => {
    ev.preventDefault();
    closeModal();
    redraw();
  });
  dlg.addEventListener('click', (ev) => {
    if (ev.target === dlg) {
      closeModal();
      redraw();
    }
  });

  function renderDialogContent() {
    if (modal.mode === 'catalog') {
      renderCatalogView(dlg, configuredByName, renderDialogContent);
    } else {
      renderEndpointForm(dlg, renderDialogContent);
    }
  }

  renderDialogContent();
  return dlg;
}

function renderCatalogView(dlg, configuredByName, repaint) {
  const presets = presetsList();

  const addableCount = (shelfId) => {
    if (shelfId === 'custom') return 0;
    return presets.filter((p) => p.category === shelfId && !configuredByName.has(p.name)).length;
  };

  const head = el('div', { class: 'padd-head' },
    el('span', { class: 'padd-title', id: 'padd-title', text: t('b_add_provider') }),
    el('button', {
      type: 'button',
      class: 'icon-btn',
      'aria-label': t('close'),
      onclick: () => {
        closeModal();
        redraw();
      },
    }, icon('close', 'ico-sm')));

  const shelvesNav = el('nav', { class: 'padd-shelves' });
  for (const s of SHELVES) {
    const n = addableCount(s.id);
    const active = !modal.query.trim() && modal.shelf === s.id;
    shelvesNav.append(el('button', {
      type: 'button',
      class: 'padd-shelf' + (active ? ' on' : ''),
      onclick: () => {
        if (s.id === 'custom') {
          openCustomDraft(true);
          return;
        }
        modal.query = '';
        modal.protoFilter = 'all';
        modal.shelf = s.id;
        repaint();
      },
    },
      icon(s.icon, 'ico-sm'),
      el('span', { class: 'padd-shelf-name', text: t('b_shelf_' + s.id) }),
      n > 0 ? el('span', { class: 'padd-n', text: String(n) }) : null));
  }

  const searchInput = el('input', {
    class: 'padd-search',
    type: 'search',
    value: modal.query,
    placeholder: t('b_search_providers', String(presets.length)),
  });
  const cardsWrap = el('div', { class: 'padd-cards' });
  const filterRow = el('div', { class: 'padd-filters' });
  const shelfSay = el('div', { class: 'padd-say' });
  const countBar = el('div', { class: 'padd-count' });

  function paintCards() {
    const q = modal.query.trim().toLowerCase();
    const baseList = q
      ? presets.filter((p) => (p.label || p.name).toLowerCase().includes(q) || p.name.toLowerCase().includes(q) || (p.kind || '').toLowerCase().includes(q))
      : presets.filter((p) => p.category === modal.shelf);

    shelfSay.hidden = Boolean(q);
    shelfSay.textContent = t('b_shelf_say_' + modal.shelf);

    // Protocol filter pills with live counts (mirrors Aetox ToolJobFilter)
    const counts = { all: baseList.length };
    for (const pf of PROTO_FILTERS) {
      if (pf !== 'all') counts[pf] = baseList.filter((p) => protoTagOf(p) === pf).length;
    }
    filterRow.replaceChildren();
    for (const pf of PROTO_FILTERS) {
      filterRow.append(el('button', {
        type: 'button',
        class: 'padd-fchip' + (modal.protoFilter === pf ? ' on' : ''),
        onclick: () => {
          modal.protoFilter = pf;
          paintCards();
        },
      },
        el('span', { text: t('b_pfilter_' + pf) }),
        el('span', { class: 'padd-fn', text: String(counts[pf] || 0) })));
    }

    const shown = baseList.filter((p) => modal.protoFilter === 'all' || protoTagOf(p) === modal.protoFilter);

    countBar.hidden = !(q || modal.protoFilter !== 'all');
    countBar.replaceChildren(
      el('span', { text: t('b_filter_count', String(shown.length), String(baseList.length)) }),
      el('button', {
        type: 'button',
        class: 'padd-clear',
        text: t('b_filter_clear'),
        onclick: () => {
          modal.query = '';
          modal.protoFilter = 'all';
          searchInput.value = '';
          paintCards();
        },
      }));

    cardsWrap.replaceChildren();
    if (!shown.length) {
      cardsWrap.append(el('div', { class: 'padd-say', text: t('b_no_provider_match') }));
      return;
    }

    for (const p of shown) {
      const existing = configuredByName.get(p.name);
      const action = existing
        ? el('button', {
          type: 'button',
          class: 'padd-have padd-open',
          text: t('b_provider_added'),
          onclick: () => openEdit(existing.kind, existing.spec),
        })
        : el('button', {
          type: 'button',
          class: 'padd-add',
          onclick: () => openPreset(p, true),
        }, icon('plus', 'ico-xs'), el('span', { text: t('b_add_short') }));

      cardsWrap.append(el('div', { class: 'padd-card' },
        brandTile(p.brand || p.kind, 'sm'),
        el('div', { class: 'padd-who' },
          el('span', { class: 'padd-name', text: p.label || p.name }),
          el('div', { class: 'padd-tags' },
            el('span', { class: 'padd-tag', text: kindLabel(p.kind) }),
            p.remote ? el('span', { class: 'padd-tag', text: t('b_remote') }) : el('span', { class: 'padd-tag', text: t('b_local') }))),
        action));
    }
  }

  searchInput.addEventListener('input', () => {
    modal.query = searchInput.value;
    paintCards();
  });

  paintCards();

  // Bottom dashed Custom Endpoint button on every shelf (exact Aetox UX!)
  const customCta = el('button', {
    type: 'button',
    class: 'padd-custom',
    onclick: () => openCustomDraft(true),
  },
    icon('plugZap', 'ico-sm'),
    el('span', { class: 'padd-custom-say', text: t('b_custom_not_listed') }),
    el('span', { class: 'padd-custom-go', text: t('b_custom_endpoint') }),
    icon('plus', 'ico-xs'));

  const mainPane = el('div', { class: 'padd-main' },
    searchInput,
    shelfSay,
    filterRow,
    countBar,
    cardsWrap,
    customCta);

  dlg.replaceChildren(head, el('div', { class: 'padd-body' }, shelvesNav, mainPane));
}

function renderEndpointForm(dlg, repaint) {
  const d = defaults();

  const headerIcon = modal.brand ? brandTile(modal.brand, 'sm') : el('span', { class: 'ep-ico' }, icon('plugZap'));
  const titleText = modal.editing
    ? t('b_edit_title', modal.name)
    : (modal.presetId ? t('b_setup_provider', modal.name || modal.presetId) : t('b_custom_title'));

  const head = el('div', { class: 'padd-head' },
    modal.fromCatalog && !modal.editing ? el('button', {
      type: 'button',
      class: 'icon-btn',
      'aria-label': t('b_back'),
      onclick: () => {
        modal.mode = 'catalog';
        repaint();
      },
    }, icon('arrowLeft', 'ico-sm')) : null,
    headerIcon,
    el('div', { class: 'ep-head-txt' },
      el('div', { class: 'padd-title', id: 'padd-title', text: titleText }),
      el('div', { class: 'ep-desc', text: t('b_custom_desc') })),
    el('span', { class: 'ep-state', text: modal.editing ? t('b_state_editing') : t('b_state_unsaved') }),
    el('button', {
      type: 'button',
      class: 'icon-btn',
      'aria-label': t('close'),
      onclick: () => {
        closeModal();
        redraw();
      },
    }, icon('close', 'ico-sm')));

  // Status banner
  const status = el('p', { class: 'status', role: 'status' });
  status.hidden = !modal.status;
  if (modal.status) setStatus(status, modal.status, modal.bad);

  // Wire format / kind selector (exposes every kind data-field marker for settings_coverage_test)
  const protoRow = el('div', { class: 'ep-proto-pills', role: 'group', 'aria-label': t('b_kind') });
  const addProtoBtn = (k, attrs) => {
    protoRow.append(el('button', Object.assign({
      type: 'button',
      class: 'ep-proto-btn',
      disabled: modal.editing,
      'aria-pressed': modal.kind === k ? 'true' : 'false',
      onclick: () => {
        if (modal.editing || modal.kind === k) return;
        modal.kind = k;
        modal.remote = k !== 'ollama' && k !== 'llamacpp';
        modal.fetchOpen = false;
        modal.fetchError = '';
        repaint();
      },
    }, attrs), brandTile(k, 'sm'), el('span', { text: kindLabel(k) })));
  };
  addProtoBtn('ollama', { 'data-field': 'ollama' });
  addProtoBtn('llamacpp', { 'data-field': 'llamacpp' });
  addProtoBtn('node', { 'data-field': 'nodes' });
  addProtoBtn('anthropic', { 'data-field': 'anthropic' });
  addProtoBtn('google', { 'data-field': 'google' });
  addProtoBtn('openai', { 'data-field': 'openai' });

  // Identity 2-column grid (ID + Prefix)
  const nameInput = inputLine(modal.name, (v) => { modal.name = v; }, {
    class: 'mono',
    placeholder: t('b_name_ph'),
    disabled: modal.editing,
    title: modal.editing ? t('b_name_locked') : null,
    'data-field': 'name',
  });
  const prefixInput = inputLine(modal.prefix, (v) => { modal.prefix = v; }, {
    class: 'mono',
    placeholder: t('b_prefix_ph'),
    'data-field': 'prefix',
  });

  // Dynamic kind fields
  const dynamicArea = el('div', { class: 'ep-sections' });

  // Base URL (for non-llamacpp)
  if (modal.kind !== 'llamacpp') {
    let urlPh = d.custom_base_url_openai || t('b_base_url_openai_ph');
    if (modal.kind === 'anthropic') urlPh = d.custom_base_url_anthropic || t('b_base_url_anthropic_ph');
    else if (modal.kind === 'google') urlPh = t('b_base_url_google_ph');
    else if (modal.kind === 'ollama') urlPh = d.ollama_base_url || t('b_base_url_node_ph');
    else if (modal.kind === 'node') urlPh = t('b_base_url_node_ph');

    const urlInput = inputLine(modal.base_url, (v) => { modal.base_url = v; }, {
      class: 'mono',
      placeholder: urlPh,
      'data-field': 'base_url',
    });
    dynamicArea.append(field(t('b_base_url'), urlInput, t('b_base_url_hint'), true));
  }

  // Remote & extra fields per kind
  if (modal.kind === 'ollama' || modal.kind === 'openai') {
    const remoteBox = el('input', { type: 'checkbox', 'data-field': 'remote' });
    remoteBox.checked = modal.remote === true;
    remoteBox.addEventListener('change', () => { modal.remote = remoteBox.checked; });
    const opts = el('div', { class: 'form-grid' },
      el('label', { class: 'field check' }, remoteBox, el('span', { text: t('b_remote') })));
    if (modal.kind === 'ollama') {
      opts.append(field(t('b_concurrency_limit'), inputLine(modal.concurrency_limit, (v) => { modal.concurrency_limit = v; }, {
        inputmode: 'numeric',
        placeholder: t('b_concurrency_ph'),
        'data-field': 'concurrency_limit',
      })));
    } else {
      opts.append(field(t('b_capabilities'), textArea(modal.capabilities, (v) => { modal.capabilities = v; }, { rows: '2', placeholder: 'chat', 'data-field': 'capabilities' })));
    }
    dynamicArea.append(opts);
  }

  // API Key / Key Env section with live env-var check (exact Aetox EndpointDraft flow)
  if (modal.kind === 'openai' || modal.kind === 'anthropic' || modal.kind === 'google' || modal.kind === 'node') {
    const envHint = el('div', { class: 'ep-env-hint' });
    const paintEnvHint = () => {
      if (!modal.key_env.trim()) {
        envHint.className = 'ep-env-hint dim';
        envHint.replaceChildren(el('span', { text: t('b_env_hint_empty') }));
        return;
      }
      if (!modal.envStatus.checked || modal.envStatus.name !== modal.key_env.trim()) {
        envHint.className = 'ep-env-hint dim';
        envHint.replaceChildren(el('span', { text: t('b_env_checking') }));
        return;
      }
      if (modal.envStatus.found) {
        envHint.className = 'ep-env-hint ok';
        envHint.replaceChildren(icon('check', 'ico-xs'), el('span', { text: t('b_env_found', modal.envStatus.name) }));
      } else {
        envHint.className = 'ep-env-hint warn';
        envHint.replaceChildren(icon('alert', 'ico-xs'), el('span', { text: t('b_env_missing', modal.envStatus.name) }));
      }
    };

    const keyPh = modal.kind === 'anthropic' ? 'ANTHROPIC_API_KEY'
      : (modal.kind === 'google' ? 'GEMINI_API_KEY' : (modal.kind === 'node' ? 'NODE_TOKEN' : 'OPENAI_API_KEY'));
    const keyInput = inputLine(modal.key_env, (v) => {
      modal.key_env = v;
      scheduleEnvCheck(v, paintEnvHint);
      paintEnvHint();
    }, {
      class: 'mono',
      placeholder: keyPh,
      'data-field': 'key_env',
    });

    if (modal.key_env.trim() && (!modal.envStatus.checked || modal.envStatus.name !== modal.key_env.trim())) {
      scheduleEnvCheck(modal.key_env, paintEnvHint);
    }
    paintEnvHint();

    const extraFields = [];
    if (modal.kind === 'anthropic') {
      extraFields.push(field(t('b_version'), inputLine(modal.version, (v) => { modal.version = v; }, { placeholder: t('b_version_ph'), 'data-field': 'version' })));
    }
    if (modal.kind === 'anthropic' || modal.kind === 'google') {
      extraFields.push(field(t('b_max_tokens'), inputLine(modal.max_tokens, (v) => { modal.max_tokens = v; }, { inputmode: 'numeric', placeholder: t('b_max_tokens_ph'), 'data-field': 'max_tokens' })));
    }

    dynamicArea.append(
      el('div', { class: 'ep-rule' }),
      el('section', { class: 'ep-sec' },
        el('div', { class: 'ep-sec-h', text: t('b_sec_key') }),
        el('div', { class: 'form-grid' },
          field(t('b_key_env'), keyInput),
          ...extraFields),
        envHint));
  }

  // Models section (Aetox EndpointDraft Fetch Models + Checklist Picker + Manual Add)
  if (modal.kind === 'openai' || modal.kind === 'anthropic' || modal.kind === 'google') {
    const mSec = el('section', { class: 'ep-sec', 'data-field': 'models' });
    const canFetch = modal.kind === 'openai';

    const fetchBtn = canFetch ? el('button', {
      type: 'button',
      class: 'sm',
      disabled: modal.fetching || !modal.base_url.trim(),
      onclick: async () => {
        if (modal.fetching) return;
        const built = specFor(modal.kind, true);
        if (built.error) {
          modal.fetchError = built.error;
          repaint();
          return;
        }
        modal.fetching = true;
        modal.fetchError = '';
        repaint();
        try {
          const out = await probe(modal.kind, built.spec, null);
          if (!out.bad && out.data && Array.isArray(out.data.models)) {
            modal.fetched = out.data.models;
            const checked = new Set();
            for (const id of modal.fetched) {
              if (modal.models.length === 0 || modal.models.includes(id)) checked.add(id);
            }
            modal.fetchChecked = checked;
            modal.fetchQuery = '';
            modal.fetchOpen = true;
          } else {
            modal.fetchError = out.text;
          }
        } finally {
          modal.fetching = false;
          repaint();
        }
      },
    }, icon('refreshCw', 'ico-xs'), el('span', { text: modal.fetching ? t('b_models_fetching') : t('b_models_fetch') })) : null;

    const addModelToggle = el('button', {
      type: 'button',
      class: 'sm',
      onclick: () => {
        modal.addingModel = !modal.addingModel;
        repaint();
      },
    }, icon('plus', 'ico-xs'), el('span', { text: t('b_model_add') }));

    mSec.append(el('div', { class: 'ep-mhead' },
      el('span', { class: 'ep-sec-h', text: t('b_sec_models') }),
      modal.models.length ? el('span', { class: 'ep-count', text: t('b_models_count', String(modal.models.length)) }) : null,
      fetchBtn,
      addModelToggle));

    if (modal.addingModel) {
      const mInput = inputLine(modal.modelInput, (v) => { modal.modelInput = v; }, {
        class: 'mono',
        placeholder: t('b_model_id_ph'),
      });
      const commitModel = () => {
        const val = modal.modelInput.trim();
        if (val && !modal.models.includes(val)) modal.models.push(val);
        modal.modelInput = '';
        modal.addingModel = false;
        repaint();
      };
      mInput.addEventListener('keydown', (ev) => {
        if (ev.key === 'Enter') {
          ev.preventDefault();
          commitModel();
        }
      });
      mSec.append(el('div', { class: 'ep-keyrow' },
        mInput,
        el('button', { type: 'button', class: 'primary sm', text: t('b_model_add'), onclick: commitModel }),
        el('button', { type: 'button', class: 'ghost sm', text: t('b_cancel'), onclick: () => { modal.addingModel = false; modal.modelInput = ''; repaint(); } })));
    }

    if (modal.models.length) {
      const ul = el('ul', { class: 'ep-models' });
      modal.models.forEach((m, idx) => {
        ul.append(el('li', { class: 'ep-model' },
          el('span', { class: 'ep-mid', text: m }),
          idx === 0 ? el('span', { class: 'ep-def', text: t('b_model_first') }) : null,
          el('button', {
            type: 'button',
            class: 'ep-x',
            'aria-label': t('b_remove_row'),
            onclick: () => {
              modal.models = modal.models.filter((x) => x !== m);
              repaint();
            },
          }, icon('close', 'ico-xs'))));
      });
      mSec.append(ul);
    } else {
      mSec.append(el('div', { class: 'ep-empty', text: modal.kind === 'openai' ? t('b_models_empty_auto') : t('b_models_empty_required') }));
    }

    if (modal.fetchError) {
      mSec.append(el('div', { class: 'status bad', text: modal.fetchError }));
    }

    if (modal.fetchOpen) {
      const pickBox = el('div', { class: 'ep-pick' });
      const pickList = el('div', { class: 'ep-pick-list' });
      const applyBtn = el('button', { type: 'button', class: 'primary sm' });

      const paintPickList = () => {
        const fq = modal.fetchQuery.trim().toLowerCase();
        const visible = fq ? modal.fetched.filter((id) => id.toLowerCase().includes(fq)) : modal.fetched;
        pickList.replaceChildren();
        for (const id of visible) {
          const cb = el('input', { type: 'checkbox' });
          cb.checked = modal.fetchChecked.has(id);
          cb.addEventListener('change', () => {
            if (cb.checked) modal.fetchChecked.add(id);
            else modal.fetchChecked.delete(id);
            applyBtn.textContent = t('b_models_apply_picked', String(modal.fetchChecked.size));
          });
          pickList.append(el('label', { class: 'ep-opt' }, cb, el('span', { class: 'ep-mid', text: id })));
        }
        applyBtn.textContent = t('b_models_apply_picked', String(modal.fetchChecked.size));
      };

      const selectShown = (on) => {
        const fq = modal.fetchQuery.trim().toLowerCase();
        const visible = fq ? modal.fetched.filter((id) => id.toLowerCase().includes(fq)) : modal.fetched;
        for (const id of visible) {
          if (on) modal.fetchChecked.add(id);
          else modal.fetchChecked.delete(id);
        }
        paintPickList();
      };

      applyBtn.addEventListener('click', () => {
        const kept = modal.models.filter((m) => modal.fetchChecked.has(m) || !modal.fetched.includes(m));
        const added = modal.fetched.filter((m) => modal.fetchChecked.has(m) && !kept.includes(m));
        modal.models = [...kept, ...added];
        modal.fetchOpen = false;
        repaint();
      });

      pickBox.append(
        el('div', { class: 'ep-pick-head' },
          el('span', { class: 'ep-pick-title', text: t('b_models_picked_title', String(modal.fetched.length)) }),
          el('button', { type: 'button', class: 'ep-link', text: t('b_select_all'), onclick: () => selectShown(true) }),
          el('button', { type: 'button', class: 'ep-link', text: t('b_select_none'), onclick: () => selectShown(false) })));

      if (modal.fetched.length > 8) {
        const fqInput = el('input', {
          type: 'search',
          class: 'ep-search',
          value: modal.fetchQuery,
          placeholder: t('b_models_search_ph', String(modal.fetched.length)),
        });
        fqInput.addEventListener('input', () => {
          modal.fetchQuery = fqInput.value;
          paintPickList();
        });
        pickBox.append(fqInput);
      }

      paintPickList();
      pickBox.append(
        pickList,
        el('div', { class: 'ep-pick-foot' },
          el('button', { type: 'button', class: 'ghost sm', text: t('b_cancel'), onclick: () => { modal.fetchOpen = false; repaint(); } }),
          applyBtn));
      mSec.append(pickBox);
    }

    dynamicArea.append(el('div', { class: 'ep-rule' }), mSec);
  }

  // llama.cpp dedicated fields + GGUF model rows
  if (modal.kind === 'llamacpp') {
    const lRowsBox = el('div', { class: 'model-rows', 'data-field': 'models' });
    modal.rows.forEach((row, index) => lRowsBox.append(llamaModelRow(row, index, repaint)));
    lRowsBox.append(el('button', {
      type: 'button',
      class: 'ghost sm',
      onclick: () => {
        modal.rows.push({
          orig: null,
          id: '', path: '', port: '', ctx: '', ngl: '', ram_mb: '',
          args: '', kind: '', env: '', check_path: '', concurrency_limit: '',
          aliases: '', hidden: false, use_model_name: '', strip_params: '',
          set_params: '', capabilities: '', idle_timeout: '', start_timeout: '',
          protect: false, metadata: '',
        });
        repaint();
      },
    }, icon('plus', 'ico-sm'), el('span', { text: t('b_add_row') })));

    dynamicArea.append(
      el('div', { class: 'form-grid' },
        field(t('b_binary'), inputLine(modal.binary, (v) => { modal.binary = v; }, { placeholder: d.llamacpp_binary || '', 'data-field': 'binary' })),
        field(t('b_idle_timeout'), inputLine(modal.idle_timeout, (v) => { modal.idle_timeout = v; }, { placeholder: t('b_idle_ph'), 'data-field': 'idle_timeout' })),
        field(t('b_start_timeout'), inputLine(modal.start_timeout, (v) => { modal.start_timeout = v; }, { placeholder: t('b_start_ph'), 'data-field': 'start_timeout' })),
        field(t('b_budget_mb'), inputLine(modal.budget_mb, (v) => { modal.budget_mb = v; }, { inputmode: 'numeric', placeholder: t('b_budget_mb_ph'), 'data-field': 'budget_mb' })),
        field(t('b_concurrency_limit'), inputLine(modal.concurrency_limit, (v) => { modal.concurrency_limit = v; }, { inputmode: 'numeric', placeholder: t('b_concurrency_ph'), 'data-field': 'concurrency_limit' }))),
      el('div', { class: 'ep-rule' }),
      el('div', { class: 'ep-sec' },
        el('div', { class: 'ep-sec-h', text: t('b_models') }),
        lRowsBox));
  }

  // Collapsible Quick Templates (mirrors Aetox EndpointDraft ep-fold)
  let templatesBlock = null;
  if (!modal.editing) {
    const foldBtn = el('button', {
      type: 'button',
      class: 'ep-fold',
      'aria-expanded': modal.templatesOpen ? 'true' : 'false',
      onclick: () => {
        modal.templatesOpen = !modal.templatesOpen;
        repaint();
      },
    },
      icon(modal.templatesOpen ? 'chevronUp' : 'chevronDown', 'ico-xs'),
      el('span', { text: t('b_quick_templates') }),
      el('span', { class: 'ep-fold-hint', text: t('b_quick_templates_hint') }));

    const presetChips = modal.templatesOpen ? el('div', { class: 'ep-presets' },
      ...presetsList().map((p) => el('button', {
        type: 'button',
        class: 'ep-preset-chip',
        onclick: () => {
          if (!modal.name.trim()) modal.name = p.name || '';
          modal.kind = knownKind(p.kind);
          modal.brand = p.brand || p.kind;
          modal.base_url = p.base_url || '';
          modal.key_env = p.key_env || '';
          modal.remote = p.remote === true;
          modal.models = Array.isArray(p.models) ? [...p.models] : [];
          modal.templatesOpen = false;
          repaint();
        },
      }, brandTile(p.brand || p.kind, 'sm'), el('span', { text: p.label || p.name })))) : null;

    templatesBlock = el('div', { class: 'ep-fold-wrap' }, foldBtn, presetChips);
  }

  // Footer actions
  const testBtn = el('button', { type: 'button', class: 'ghost' }, icon('bolt', 'ico-sm'), el('span', { text: t('b_test') }));
  const cancelBtn = el('button', { type: 'button', class: 'ghost', text: t('b_cancel') });
  const saveBtn = el('button', { type: 'button', class: 'primary', text: t('b_save') });

  testBtn.addEventListener('click', async () => {
    const built = specFor(modal.kind, false);
    if (built.error) {
      modal.status = built.error;
      modal.bad = true;
      setStatus(status, modal.status, true);
      return;
    }
    testBtn.disabled = true;
    setStatus(status, t('b_testing'), false);
    try {
      const out = await probe(modal.kind, built.spec, status);
      modal.status = out.text;
      modal.bad = out.bad;
    } finally {
      testBtn.disabled = false;
    }
  });

  cancelBtn.addEventListener('click', () => {
    closeModal();
    redraw();
  });

  saveBtn.addEventListener('click', async () => {
    const built = specFor(modal.kind, false);
    if (built.error) {
      modal.status = built.error;
      modal.bad = true;
      setStatus(status, modal.status, true);
      return;
    }
    saveBtn.disabled = true;
    setStatus(status, t('b_saving'), false);
    const ok = await saveSpec(
      modal.kind,
      built.spec,
      (savedName) => {
        closeModal();
        testState = { key: '', text: '', bad: false };
        notice = { text: t('b_saved', savedName), bad: false };
        toast(t('b_saved', savedName), 'ok');
      },
      (errText) => {
        modal.status = errText;
        modal.bad = true;
        setStatus(status, errText, true);
      },
    );
    saveBtn.disabled = false;
    if (ok) await refreshAll();
  });

  const body = el('div', { class: 'ep-body' },
    el('div', { class: 'ep-grid2' },
      field(t('b_name'), nameInput, t('b_id_hint')),
      field(t('b_prefix'), prefixInput, t('b_prefix_hint'))),
    el('div', { class: 'ep-sec' },
      el('div', { class: 'ep-sec-h', text: t('b_wire_format') }),
      protoRow),
    dynamicArea,
    templatesBlock,
    status);

  const foot = el('div', { class: 'modal-foot ep-foot' },
    testBtn,
    el('div', { class: 'ep-foot-right' }, cancelBtn, saveBtn));

  dlg.replaceChildren(head, body, foot);
}

// ---- card action strip ---------------------------------------------------

function cardActions(kind, spec, name) {
  const key = kind + '/' + name;
  const editBtn = el('button', { type: 'button', class: 'sm' }, icon('edit', 'ico-xs'), el('span', { text: t('b_edit') }));
  const testBtn = el('button', { type: 'button', class: 'sm' }, icon('bolt', 'ico-xs'), el('span', { text: t('b_test') }));
  const delBtn = el('button', { type: 'button', class: 'ghost sm', 'aria-pressed': 'false' },
    icon('trash', 'ico-xs'),
    el('span', { text: t('b_delete') }));
  const status = el('p', { class: 'status card-test', role: 'status' });
  status.hidden = true;
  if (testState.key === key) setStatus(status, testState.text, testState.bad);
  deleteButtons.push({ key, node: delBtn });

  editBtn.addEventListener('click', () => {
    modal.deleting = '';
    openEdit(kind, spec);
  });

  testBtn.addEventListener('click', async () => {
    modal.deleting = '';
    paintDelete();
    testBtn.disabled = true;
    testBtn.replaceChildren(el('span', { class: 'spin' }), el('span', { text: t('b_testing') }));
    setStatus(status, t('b_testing'), false);
    let out;
    try {
      out = await probe(kind, spec, status);
    } finally {
      testBtn.disabled = false;
      testBtn.replaceChildren(icon('bolt', 'ico-xs'), el('span', { text: t('b_test') }));
    }
    testState = { key, text: out.text, bad: out.bad };
    if (!status.isConnected) redraw();
  });

  delBtn.addEventListener('click', () => {
    if (modal.deleting === key) {
      dropEntry(kind, name);
      return;
    }
    modal.deleting = key;
    paintDelete();
  });

  return el('div', { class: 'card-actions' }, editBtn, testBtn, delBtn, status);
}

// ---- Default local providers matcher -----------------------------------

function findLocalEntry(entries, slot) {
  if (slot === 'ollama') {
    return entries.find((e) => e.kind === 'ollama' && !e.spec.remote) || null;
  }
  if (slot === 'lmstudio') {
    return entries.find((e) => e.kind === 'openai' && !e.spec.remote && (
      String(e.spec.name || '').toLowerCase().includes('lmstudio')
      || String(e.spec.base_url || '').includes(':1234')
    )) || null;
  }
  if (slot === 'vllm' || slot === 'sglang') {
    // By name only: other servers use port 8000 too often to claim it.
    return entries.find((e) => e.kind === 'openai' && !e.spec.remote
      && inferBrand(e.spec.name, 'openai', false) === slot) || null;
  }
  if (slot === 'llamacpp') {
    return entries.find((e) => e.kind === 'llamacpp') || null;
  }
  return null;
}

// ---- main page render ----------------------------------------------------

export function render(root, pageState) {
  const d = pageState.data;
  const admin = Boolean(d && d.admin === true);

  if (consumeIntent('add-backend')) {
    if (cfg.status === 'ready') {
      openCatalog();
    } else {
      modal.pendingAdd = true;
    }
  }

  deleteButtons = [];
  const entries = (cfg.data && cfg.data.backends) || [];
  const configuredByName = new Map();
  const kinds = new Map();
  const specs = new Map();
  if (admin) {
    ensureConfig();
    for (const entry of entries) {
      if (!entry || !entry.spec || !entry.spec.name) continue;
      configuredByName.set(entry.spec.name, entry);
      kinds.set(entry.spec.name, entry.kind);
      specs.set(entry.spec.name, entry.spec);
    }
  }

  const headActions = el('div', { class: 'page-head-actions' });
  if (admin && cfg.status === 'ready') {
    if (cfg.data && cfg.data.path) {
      headActions.append(el('span', { class: 'chip', text: cfg.data.path }));
    }
    headActions.append(el('button', { type: 'button', class: 'primary', onclick: openCatalog },
      icon('plus', 'ico-sm'),
      el('span', { text: t('b_add_provider') })));
  }

  root.append(
    el('div', { class: 'page-head' },
      el('div', { class: 'page-head-text' },
        el('h1', { text: t('nav_backends') }),
        el('p', { class: 'lede', text: t('backends_lede') })),
      headActions.childNodes.length ? headActions : null),
  );

  if (!d) {
    root.append(skeleton(4));
    return;
  }

  if (notice.text) {
    root.append(el('p', { class: 'banner ' + (notice.bad ? 'bad' : '') + ' spaced', role: 'status', text: notice.text }));
  }

  if (admin && cfg.status !== 'ready' && cfg.message) {
    root.append(el('p', { class: 'dim spaced', text: cfg.message }));
  }

  const liveBackends = d.backends || [];
  const liveByName = new Map(liveBackends.map((b) => [b.name, b]));

  // ---- Section 1: Local providers (Ollama, LM Studio, llama.cpp, vLLM, SGLang)
  const presetURL = (id) => (presetsList().find((p) => p.id === id) || {}).base_url;
  const localSlots = [
    {
      slot: 'ollama',
      brand: 'ollama',
      title: 'Ollama',
      desc: t('b_local_ollama_desc'),
      defaultURL: defaults().ollama_base_url || '127.0.0.1:11434',
      presetId: 'ollama',
    },
    {
      slot: 'lmstudio',
      brand: 'lmstudio',
      title: 'LM Studio',
      desc: t('b_local_lmstudio_desc'),
      defaultURL: defaults().lmstudio_base_url || '127.0.0.1:1234/v1',
      presetId: 'lmstudio',
    },
    {
      slot: 'llamacpp',
      brand: 'llamacpp',
      title: 'llama.cpp',
      desc: t('b_local_llamacpp_desc'),
      defaultURL: defaults().llamacpp_binary || 'llama-server',
      presetId: 'llamacpp',
    },
    {
      slot: 'vllm',
      brand: 'vllm',
      title: 'vLLM',
      desc: t('b_local_vllm_desc'),
      defaultURL: presetURL('vllm') || '127.0.0.1:8000/v1',
      presetId: 'vllm',
    },
    {
      slot: 'sglang',
      brand: 'sglang',
      title: 'SGLang',
      desc: t('b_local_sglang_desc'),
      defaultURL: presetURL('sglang') || '127.0.0.1:30000/v1',
      presetId: 'sglang',
    },
  ];

  const claimedLocalNames = new Set();
  const localGrid = el('div', { class: 'local-providers-grid' });

  for (const item of localSlots) {
    const entry = admin && cfg.status === 'ready'
      ? findLocalEntry(entries, item.slot)
      : (item.slot === 'ollama' ? liveBackends.find((b) => !b.remote && b.name === 'local') : null);

    let name = '';
    let kind = '';
    let spec = null;
    if (entry && entry.spec) {
      name = entry.spec.name;
      kind = entry.kind;
      spec = entry.spec;
      claimedLocalNames.add(name);
    } else if (entry && entry.name) {
      name = entry.name;
      claimedLocalNames.add(name);
    }

    const live = name ? liveByName.get(name) : null;
    const models = name ? modelsOn(d, name) : [];
    const online = Boolean(live && models.length > 0);
    const configured = Boolean(entry);

    const statusBadge = !configured
      ? el('span', { class: 'chip', text: t('b_status_not_configured') })
      : (online
        ? el('span', { class: 'chip ok' }, el('span', { class: 'dot ok' }), el('span', { text: t('b_status_online', String(models.length)) }))
        : el('span', { class: 'chip bad' }, el('span', { class: 'dot bad' }), el('span', { text: t('b_status_offline') })));

    const subText = spec
      ? (spec.base_url || spec.binary || item.defaultURL)
      : item.defaultURL;

    const card = el('div', { class: 'card backend-card local-provider-card' + (configured ? '' : ' unconfigured') },
      el('div', { class: 'backend-card-head' },
        el('div', { class: 'backend-ident' },
          brandTile(item.brand),
          el('div', { class: 'backend-ident-text' },
            el('h3', { text: item.title }),
            el('div', { class: 'backend-sub mono', text: subText, title: subText }))),
        statusBadge),
      el('p', { class: 'backend-desc', text: item.desc }));

    if (live && live.budget_mb) {
      card.append(
        el('div', { class: 'backend-metrics' },
          el('div', { class: 'mini-well' },
            el('div', { class: 'mini-well-k', text: t('b_models') }),
            el('div', { class: 'mini-well-v', text: String(models.length) })),
          el('div', { class: 'mini-well' },
            el('div', { class: 'mini-well-k', text: t('b_budget') }),
            el('div', { class: 'mini-well-v', text: fmtMB(live.used_mb || 0) + ' / ' + fmtMB(live.budget_mb) }))),
        el('meter', { class: 'bar', min: '0', max: String(live.budget_mb), value: String(live.used_mb || 0) }));
    }

    if (admin && cfg.status === 'ready') {
      if (configured && kind && spec) {
        card.append(cardActions(kind, spec, name));
      } else {
        const preset = presetsList().find((p) => p.id === item.presetId);
        const connectBtn = el('button', {
          type: 'button',
          class: 'primary sm',
          onclick: async () => {
            if (item.slot === 'llamacpp' || !preset) {
              openPreset(preset || { id: item.slot, kind: item.slot, name: item.slot, brand: item.brand, remote: false }, false);
              return;
            }
            connectBtn.disabled = true;
            const quickSpec = {
              name: preset.name,
              base_url: preset.base_url,
              prefix: '',
              remote: false,
            };
            const ok = await saveSpec(
              preset.kind,
              quickSpec,
              (savedName) => {
                notice = { text: t('b_saved', savedName), bad: false };
                toast(t('b_saved', savedName), 'ok');
              },
              (errText) => {
                toast(errText, 'bad');
                openPreset(preset, false);
              },
            );
            connectBtn.disabled = false;
            if (ok) await refreshAll();
          },
        }, icon('plus', 'ico-xs'), el('span', { text: item.slot === 'llamacpp' ? t('b_configure') : t('b_connect_local') }));

        const customBtn = el('button', {
          type: 'button',
          class: 'ghost sm',
          onclick: () => openPreset(preset || { id: item.slot, kind: item.slot, name: item.slot, brand: item.brand, remote: false }, false),
        }, icon('settings', 'ico-xs'), el('span', { text: t('b_configure') }));

        card.append(el('div', { class: 'card-actions' }, connectBtn, item.slot !== 'llamacpp' ? customBtn : null));
      }
    }

    localGrid.append(card);
  }

  root.append(
    el('section', { class: 'backends-section' },
      el('div', { class: 'section-bar' },
        el('div', {},
          el('h2', { text: t('b_sec_local_title') }),
          el('p', { class: 'form-note', text: t('b_sec_local_note') }))),
      localGrid));

  // ---- Section 2: External & Custom Providers -----------------------------
  const externalList = liveBackends.filter((b) => !claimedLocalNames.has(b.name));
  const extSection = el('section', { class: 'backends-section' },
    el('div', { class: 'section-bar' },
      el('div', {},
        el('h2', { text: t('b_sec_external_title') }),
        el('p', { class: 'form-note', text: t('b_sec_external_note') })),
      admin && cfg.status === 'ready' ? el('button', {
        type: 'button',
        class: 'primary sm',
        onclick: openCatalog,
      }, icon('plus', 'ico-xs'), el('span', { text: t('b_add_provider') })) : null));

  if (!externalList.length) {
    extSection.append(el('div', { class: 'empty-state compact-empty' },
      icon('cloud'),
      el('p', { text: t('b_external_empty') }),
      admin && cfg.status === 'ready' ? el('button', {
        type: 'button',
        class: 'primary',
        onclick: openCatalog,
      }, icon('plus', 'ico-sm'), el('span', { text: t('b_add_provider') })) : null));
  } else {
    const extGrid = el('div', { class: 'provider-list-grid' });
    for (const b of externalList) {
      const models = modelsOn(d, b.name);
      const kind = kinds.get(b.name) || '';
      const spec = specs.get(b.name) || null;
      const online = models.length > 0;
      const brand = inferBrand(b.name, kind, b.remote);

      const statusBadge = online
        ? el('span', { class: 'chip ok' }, el('span', { class: 'dot ok' }), el('span', { text: t('b_status_online', String(models.length)) }))
        : el('span', { class: 'chip bad' }, el('span', { class: 'dot bad' }), el('span', { text: t('b_status_offline') }));

      const chips = el('div', { class: 'chips' },
        kind ? el('span', { class: 'chip solid', text: kindLabel(kind) }) : null,
        el('span', { class: 'chip' + (b.remote ? ' remote' : ''), text: b.remote ? t('b_remote') : t('b_local') }),
        spec && spec.key_env ? el('span', { class: 'chip info', text: spec.key_env }) : null,
        spec && spec.prefix ? el('span', { class: 'chip', text: 'prefix: ' + spec.prefix }) : null);

      const card = el('div', { class: 'card backend-card' },
        el('div', { class: 'backend-card-head' },
          el('div', { class: 'backend-ident' },
            brandTile(brand),
            el('div', { class: 'backend-ident-text' },
              el('h3', { text: b.name, title: b.name }),
              el('div', { class: 'backend-sub mono', text: (spec && spec.base_url) || (kind ? kindLabel(kind) : ''), title: (spec && spec.base_url) || '' }))),
          statusBadge),
        chips);

      if (b.budget_mb) {
        card.append(
          el('div', { class: 'backend-metrics' },
            el('div', { class: 'mini-well' },
              el('div', { class: 'mini-well-k', text: t('b_models') }),
              el('div', { class: 'mini-well-v', text: String(models.length) })),
            el('div', { class: 'mini-well' },
              el('div', { class: 'mini-well-k', text: t('b_budget') }),
              el('div', { class: 'mini-well-v', text: fmtMB(b.used_mb || 0) + ' / ' + fmtMB(b.budget_mb) }))),
          el('meter', { class: 'bar', min: '0', max: String(b.budget_mb), value: String(b.used_mb || 0) }));
      }
      if (admin && kind && spec) {
        card.append(cardActions(kind, spec, b.name));
      }
      extGrid.append(card);
    }
    extSection.append(extGrid);
  }
  root.append(extSection);

  // ---- Mount Modal Dialog when open ---------------------------------------
  if (admin && cfg.status === 'ready' && modal.open) {
    const dlg = buildAddModal(configuredByName);
    root.append(dlg);
    if (!dlg.open) dlg.showModal();
  }
}
