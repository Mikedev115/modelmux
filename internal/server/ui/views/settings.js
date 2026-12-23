import { api, el, skeleton, state as hub, toast } from '/ui/lib.js';
import { t } from '/ui/i18n.js';
import { icon } from '/ui/icons.js';

const cfg = { status: 'idle', data: null, message: '', loading: false, triedKey: '' };

const protoDraft = {
  api_format: 'dual',
  enable_openai: true,
  enable_anthropic: true,
  dirty: false,
  status: '',
  bad: false,
};

const netDraft = {
  host: '127.0.0.1',
  port: '11435',
  token_env: 'MODELMUX_TOKEN',
  tls_cert: '',
  tls_key: '',
  allow_plaintext: false,
  cors_origins: '',
  dirty: false,
  status: '',
  bad: false,
};

const gwDraft = {
  request_timeout: '',
  max_retries: '0',
  fallback_policy: 'explicit',
  max_concurrent: '0',
  token_saver: 'lossless',
  streaming: true,
  dirty: false,
  status: '',
  bad: false,
};

const logDraft = {
  level: 'info',
  track_usage: true,
  retention_days: '30',
  dirty: false,
  status: '',
  bad: false,
};

const ragDraft = {
  dir: '',
  default_embedding_model: '',
  chunk_chars: '',
  chunk_overlap_chars: '',
  max_file_bytes: '',
  dirty: false,
  status: '',
  bad: false,
};

const routeDraft = {
  open: false, editing: false, originalModel: '',
  model: '', chain: '', onStart: false, onHttp: false, onEmpty: false,
  status: '', bad: false, focus: false,
};
const selectorDraft = {
  open: false, editing: false, originalName: '',
  name: '', strategy: 'pin', targets: '',
  status: '', bad: false, focus: false,
};
const keyDraft = {
  open: false, editing: false, originalName: '',
  name: '', token_env: '', scope: '', rpm: '', daily_requests: '',
  status: '', bad: false, focus: false,
};

const deleting = { key: '', route: '', selector: '' };
let clearAnalyticsChecked = false;
let notice = { text: '', bad: false };
let deleteControls = [];
let focusTarget = null;

// ---- helpers --------------------------------------------------------------

async function readJSON(res) {
  try {
    return await res.json();
  } catch (err) {
    return null;
  }
}

const REFUSALS = {
  no_such_key: 's_no_such_key',
  no_such_route: 's_no_such_route',
  no_such_selector: 's_no_such_selector',
};

function reason(data, status) {
  if (data && data.error) {
    if (typeof data.error === 'string') return data.error;
    if (data.error.code && REFUSALS[data.error.code]) return t(REFUSALS[data.error.code]);
    if (data.error.message) return data.error.message;
  }
  return t('s_fail_status', String(status));
}

function setStatus(node, text, bad) {
  node.textContent = text || '';
  node.hidden = !text;
  node.classList.toggle('bad', Boolean(bad));
  node.classList.toggle('ok', Boolean(text && !bad));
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
  if (!/^-?\d+$/.test(s)) return { error: t('s_need_number', label) };
  return { value: Number(s) };
}

function numberText(n) {
  return n === undefined || n === null ? '' : String(n);
}

function splitBind(bind) {
  const s = String(bind || '127.0.0.1:11435').trim();
  const at = s.lastIndexOf(':');
  if (at < 0) return { host: s || '127.0.0.1', port: '11435' };
  let host = s.slice(0, at);
  if (host.startsWith('[') && host.endsWith(']')) host = host.slice(1, -1);
  return { host: host || '0.0.0.0', port: s.slice(at + 1) || '11435' };
}

function joinBind(host, port) {
  const h = String(host || '127.0.0.1').trim();
  const p = String(port || '11435').trim();
  if (h.includes(':') && !h.startsWith('[')) return '[' + h + ']:' + p;
  return h + ':' + p;
}

function isLoopbackHost(host) {
  const h = String(host || '').trim().toLowerCase();
  return h === 'localhost' || h === '::1' || /^127\./.test(h);
}

function redraw() {
  window.dispatchEvent(new Event('modelmux:redraw'));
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

function selectLine(value, options, set, attrs) {
  const box = el('select', attrs || {});
  for (const [val, label] of options) box.append(el('option', { value: val, text: label }));
  box.value = value;
  box.addEventListener('change', () => set(box.value));
  return box;
}

function field(label, input, hint, wide) {
  return el('label', { class: 'field' + (wide ? ' wide' : '') },
    el('span', { text: label }),
    input,
    hint ? el('small', { class: 'field-hint', text: hint }) : null);
}

function checkField(label, box) {
  return el('label', { class: 'field check' }, box, el('span', { text: label }));
}

function switchRow(title, desc, checked, extraAttrs, onToggle) {
  const btn = el('button', Object.assign({
    type: 'button',
    class: 'switch',
    role: 'switch',
    'aria-checked': checked ? 'true' : 'false',
    onclick: () => {
      const next = btn.getAttribute('aria-checked') !== 'true';
      btn.setAttribute('aria-checked', next ? 'true' : 'false');
      onToggle(next);
    },
  }, extraAttrs || {}), el('span', { class: 'switch-thumb' }));
  return el('div', { class: 'switch-row' },
    el('div', { class: 'switch-row-text' },
      el('div', { class: 'switch-row-title', text: title }),
      desc ? el('div', { class: 'field-hint', text: desc }) : null),
    btn);
}

function sectionHead(titleKey, noteKey, actions) {
  return el('div', { class: 'settings-head' },
    el('div', {},
      el('h2', { text: t(titleKey) }),
      el('p', { class: 'form-note', text: t(noteKey) })),
    actions ? el('div', { class: 'page-head-actions' }, actions) : null);
}

// ---- configuration sync ---------------------------------------------------

function syncDrafts(force) {
  if (!cfg.data) return;
  if (!protoDraft.dirty || force) {
    protoDraft.api_format = cfg.data.api_format || 'dual';
    protoDraft.enable_openai = cfg.data.enable_openai !== false;
    protoDraft.enable_anthropic = cfg.data.enable_anthropic !== false;
    protoDraft.dirty = false;
  }
  if (!netDraft.dirty || force) {
    const bp = splitBind(cfg.data.bind);
    netDraft.host = bp.host;
    netDraft.port = bp.port;
    netDraft.token_env = cfg.data.token_env || '';
    netDraft.tls_cert = cfg.data.tls_cert || '';
    netDraft.tls_key = cfg.data.tls_key || '';
    netDraft.allow_plaintext = cfg.data.allow_plaintext === true;
    netDraft.cors_origins = (cfg.data.cors_origins || []).join('\n');
    netDraft.dirty = false;
  }
  if (!gwDraft.dirty || force) {
    const gw = cfg.data.gateway || {};
    gwDraft.request_timeout = gw.request_timeout || '';
    gwDraft.max_retries = String(gw.max_retries || 0);
    gwDraft.fallback_policy = gw.fallback_policy || 'explicit';
    gwDraft.max_concurrent = String(gw.max_concurrent || 0);
    gwDraft.token_saver = gw.token_saver || 'lossless';
    gwDraft.streaming = gw.streaming !== false;
    gwDraft.dirty = false;
  }
  if (!logDraft.dirty || force) {
    const lg = cfg.data.logging || {};
    logDraft.level = lg.level || 'info';
    logDraft.track_usage = lg.track_usage !== false;
    logDraft.retention_days = String(lg.retention_days !== undefined ? lg.retention_days : 30);
    logDraft.dirty = false;
  }
  if (!ragDraft.dirty || force) {
    const rag = cfg.data.rag || {};
    ragDraft.dir = rag.dir || '';
    ragDraft.default_embedding_model = rag.default_embedding_model || '';
    ragDraft.chunk_chars = rag.chunk_chars !== undefined && rag.chunk_chars !== null ? String(rag.chunk_chars) : '';
    ragDraft.chunk_overlap_chars = rag.chunk_overlap_chars !== undefined && rag.chunk_overlap_chars !== null ? String(rag.chunk_overlap_chars) : '';
    ragDraft.max_file_bytes = rag.max_file_bytes !== undefined && rag.max_file_bytes !== null ? String(rag.max_file_bytes) : '';
    ragDraft.dirty = false;
  }
}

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
      syncDrafts(false);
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

async function postLive(btn, statusNode, draft, path, payload, okMsg, onSaved) {
  if (btn.disabled) return;
  btn.disabled = true;
  const labelText = btn.textContent;
  draft.status = t('s_saving');
  draft.bad = false;
  setStatus(statusNode, draft.status, false);
  btn.replaceChildren(el('span', { class: 'spin' }), el('span', { text: t('s_saving') }));
  let ok = false;
  try {
    const res = await api(path, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = await readJSON(res);
    if (!res.ok) {
      draft.status = reason(data, res.status);
      draft.bad = true;
      setStatus(statusNode, draft.status, true);
    } else {
      draft.status = '';
      draft.bad = false;
      if (onSaved) onSaved(data);
      const msg = data && data.restart_required ? t('s_saved_restart', okMsg) : t('s_saved_live', okMsg);
      if (data && data.restart_required) notice = { text: msg, bad: false };
      toast(msg, 'ok');
      ok = true;
    }
  } catch (err) {
    draft.status = t('s_local_fail') + err.message;
    draft.bad = true;
    setStatus(statusNode, draft.status, true);
  } finally {
    btn.disabled = false;
    btn.replaceChildren(el('span', { text: labelText }));
  }
  if (ok) await refreshAll();
}

// ---- delete confirm helper -----------------------------------------------

function paintDeletes() {
  for (const item of deleteControls) item.paint();
}

function deleteButton(kind, key, onDelete) {
  const btn = el('button', { type: 'button', class: 'ghost sm', 'aria-pressed': 'false' });
  const paint = () => {
    const armed = deleting[kind] === key;
    btn.className = armed ? 'danger sm' : 'ghost sm';
    btn.setAttribute('aria-pressed', armed ? 'true' : 'false');
    btn.replaceChildren(icon('trash', 'ico-xs'), el('span', { text: armed ? t('s_delete_confirm') : t('s_delete') }));
  };
  btn.addEventListener('click', () => {
    if (deleting[kind] === key) {
      onDelete();
      return;
    }
    deleting[kind] = key;
    paintDeletes();
  });
  deleteControls.push({ paint });
  paint();
  return btn;
}

// ---- 1. API Protocol & Export Format -------------------------------------

function renderProtocolSection(root) {
  const section = el('section', { class: 'settings-section' });
  section.append(sectionHead('s_cat_protocol', 's_cat_protocol_note', null));

  const apiFormatSelect = selectLine(protoDraft.api_format, [
    ['dual', t('fmt_dual')],
    ['openai', t('fmt_openai')],
    ['anthropic', t('fmt_anthropic')],
  ], (v) => {
    protoDraft.api_format = v;
    protoDraft.dirty = true;
  }, { 'data-field': 'api_format' });

  const status = el('p', { class: 'status', role: 'status', hidden: !protoDraft.status });
  if (protoDraft.status) setStatus(status, protoDraft.status, protoDraft.bad);

  const saveBtn = el('button', { type: 'button', class: 'primary', text: t('s_save') });
  saveBtn.addEventListener('click', () => {
    postLive(saveBtn, status, protoDraft, '/hub/v1/gateway', {
      api_format: protoDraft.api_format,
      enable_openai: protoDraft.enable_openai,
      enable_anthropic: protoDraft.enable_anthropic,
    }, t('s_cat_protocol'), () => {
      protoDraft.dirty = false;
    });
  });

  section.append(el('div', { class: 'card settings-card' },
    el('div', { class: 'form-grid' },
      field(t('s_api_format'), apiFormatSelect, t('s_api_format_hint'), true)),
    el('div', { class: 'switch-list' },
      switchRow(t('s_enable_openai'), t('s_enable_openai_desc'), protoDraft.enable_openai, { 'data-field': 'enable_openai' }, (v) => {
        protoDraft.enable_openai = v;
        protoDraft.dirty = true;
      }),
      switchRow(t('s_enable_anthropic'), t('s_enable_anthropic_desc'), protoDraft.enable_anthropic, { 'data-field': 'enable_anthropic' }, (v) => {
        protoDraft.enable_anthropic = v;
        protoDraft.dirty = true;
      })),
    el('div', { class: 'form-actions' }, saveBtn),
    status));

  root.append(section);
}

// ---- 2. Network & Server (Host, Port, TLS, CORS) -------------------------

function renderNetworkSection(root) {
  const section = el('section', { class: 'settings-section' });
  section.append(sectionHead('s_cat_network', 's_cat_network_note', null));

  const warnNonLoop = el('p', { class: 'settings-warn', text: t('s_warn_nonloopback') });
  const warnPlain = el('p', { class: 'settings-warn', text: t('s_warn_plaintext') });
  const warnings = el('div', { class: 'settings-warnings' }, warnNonLoop, warnPlain);
  const updateWarnings = () => {
    warnNonLoop.hidden = isLoopbackHost(netDraft.host);
    warnPlain.hidden = !netDraft.allow_plaintext;
    warnings.hidden = warnNonLoop.hidden && warnPlain.hidden;
  };

  const hostInput = inputLine(netDraft.host, (v) => {
    netDraft.host = v;
    netDraft.dirty = true;
    updateWarnings();
  }, { class: 'mono', placeholder: '127.0.0.1', 'data-field': 'bind' });

  const portInput = inputLine(netDraft.port, (v) => {
    netDraft.port = v;
    netDraft.dirty = true;
  }, { class: 'mono', inputmode: 'numeric', placeholder: '11435' });

  const quickHostBar = el('div', { class: 'chips host-presets' },
    el('button', {
      type: 'button',
      class: 'ghost sm',
      text: '127.0.0.1 (Local)',
      onclick: () => {
        netDraft.host = '127.0.0.1';
        netDraft.dirty = true;
        hostInput.value = '127.0.0.1';
        updateWarnings();
      },
    }),
    el('button', {
      type: 'button',
      class: 'ghost sm',
      text: '0.0.0.0 (External / LAN)',
      onclick: () => {
        netDraft.host = '0.0.0.0';
        netDraft.dirty = true;
        hostInput.value = '0.0.0.0';
        updateWarnings();
      },
    }));

  const tokenInput = inputLine(netDraft.token_env, (v) => {
    netDraft.token_env = v;
    netDraft.dirty = true;
  }, { class: 'mono', placeholder: 'MODELMUX_TOKEN', 'data-field': 'token_env' });

  const certInput = inputLine(netDraft.tls_cert, (v) => {
    netDraft.tls_cert = v;
    netDraft.dirty = true;
  }, { class: 'mono', 'data-field': 'tls_cert' });

  const tlsKeyInput = inputLine(netDraft.tls_key, (v) => {
    netDraft.tls_key = v;
    netDraft.dirty = true;
  }, { class: 'mono', 'data-field': 'tls_key' });

  const plainBox = el('input', { type: 'checkbox', 'data-field': 'allow_plaintext' });
  plainBox.checked = netDraft.allow_plaintext === true;
  plainBox.addEventListener('change', () => {
    netDraft.allow_plaintext = plainBox.checked;
    netDraft.dirty = true;
    updateWarnings();
  });

  const corsInput = textArea(netDraft.cors_origins, (v) => {
    netDraft.cors_origins = v;
    netDraft.dirty = true;
  }, { rows: '2', placeholder: t('s_cors_ph'), 'data-field': 'cors_origins' });

  updateWarnings();

  const status = el('p', { class: 'status', role: 'status', hidden: !netDraft.status });
  if (netDraft.status) setStatus(status, netDraft.status, netDraft.bad);

  const saveBtn = el('button', { type: 'button', class: 'primary', text: t('s_save') });
  saveBtn.addEventListener('click', () => {
    const payload = {
      bind: joinBind(netDraft.host, netDraft.port),
      token_env: netDraft.token_env.trim(),
      tls_cert: netDraft.tls_cert.trim(),
      tls_key: netDraft.tls_key.trim(),
      allow_plaintext: netDraft.allow_plaintext === true,
      cors_origins: listOf(netDraft.cors_origins),
    };
    postLive(saveBtn, status, netDraft, '/hub/v1/settings', payload, t('s_cat_network'), () => {
      netDraft.dirty = false;
    });
  });

  section.append(el('div', { class: 'card settings-card' },
    quickHostBar,
    el('div', { class: 'form-grid' },
      field(t('s_host_label'), hostInput),
      field(t('s_port_label'), portInput),
      field(t('s_token_env'), tokenInput, t('s_token_env_help')),
      field(t('s_tls_cert'), certInput),
      field(t('s_tls_key'), tlsKeyInput),
      checkField(t('s_allow_plaintext'), plainBox),
      field(t('s_cors_label'), corsInput, t('s_cors_hint'), true)),
    warnings,
    el('div', { class: 'form-actions' }, saveBtn),
    status));

  root.append(section);
}

// ---- 3. Gateway & Reliability (+ Failover Routes & Selectors) ------------

function renderGatewaySection(root) {
  const section = el('section', { class: 'settings-section' });
  section.append(sectionHead('s_cat_gateway', 's_cat_gateway_note', null));

  const timeoutInput = inputLine(gwDraft.request_timeout, (v) => {
    gwDraft.request_timeout = v;
    gwDraft.dirty = true;
  }, { class: 'mono', placeholder: '120s', 'data-field': 'request_timeout' });

  const retriesInput = inputLine(gwDraft.max_retries, (v) => {
    gwDraft.max_retries = v;
    gwDraft.dirty = true;
  }, { type: 'number', min: '0', max: '10', placeholder: '0', 'data-field': 'max_retries' });

  const policySelect = selectLine(gwDraft.fallback_policy, [
    ['explicit', t('s_fallback_explicit')],
    ['local_only', t('s_fallback_local')],
    ['fail_fast', t('s_fallback_failfast')],
  ], (v) => {
    gwDraft.fallback_policy = v;
    gwDraft.dirty = true;
  }, { 'data-field': 'fallback_policy' });

  const concInput = inputLine(gwDraft.max_concurrent, (v) => {
    gwDraft.max_concurrent = v;
    gwDraft.dirty = true;
  }, { type: 'number', min: '0', placeholder: '0', 'data-field': 'max_concurrent' });

  const tokenSaverSelect = selectLine(gwDraft.token_saver, [
    ['off', t('s_token_saver_off')],
    ['lossless', t('s_token_saver_lossless')],
    ['safe', t('s_token_saver_safe')],
  ], (v) => {
    gwDraft.token_saver = v;
    gwDraft.dirty = true;
  }, { 'data-field': 'token_saver' });

  const status = el('p', { class: 'status', role: 'status', hidden: !gwDraft.status });
  if (gwDraft.status) setStatus(status, gwDraft.status, gwDraft.bad);

  const saveBtn = el('button', { type: 'button', class: 'primary', text: t('s_save') });
  saveBtn.addEventListener('click', () => {
    const payload = {
      gateway: {
        request_timeout: gwDraft.request_timeout.trim(),
        max_retries: Math.max(0, Math.min(10, Math.floor(Number(gwDraft.max_retries) || 0))),
        fallback_policy: gwDraft.fallback_policy || 'explicit',
        max_concurrent: Math.max(0, Math.floor(Number(gwDraft.max_concurrent) || 0)),
        token_saver: gwDraft.token_saver || 'lossless',
        streaming: gwDraft.streaming === true,
      },
    };
    postLive(saveBtn, status, gwDraft, '/hub/v1/gateway', payload, t('s_cat_gateway'), () => {
      gwDraft.dirty = false;
    });
  });

  section.append(el('div', { class: 'card settings-card', 'data-field': 'gateway' },
    el('div', { class: 'form-grid' },
      field(t('s_req_timeout'), timeoutInput, t('s_req_timeout_hint')),
      field(t('s_max_retries'), retriesInput, t('s_max_retries_hint')),
      field(t('s_fallback_policy'), policySelect, t('s_fallback_policy_hint')),
      field(t('s_max_concurrent'), concInput, t('s_max_concurrent_hint')),
      field(t('s_token_saver'), tokenSaverSelect, t('s_token_saver_hint'))),
    el('div', { class: 'switch-list' },
      switchRow(t('s_streaming_label'), t('s_streaming_desc'), gwDraft.streaming, { 'data-field': 'streaming' }, (v) => {
        gwDraft.streaming = v;
        gwDraft.dirty = true;
      })),
    el('div', { class: 'form-actions' }, saveBtn),
    status));

  // Sub-panel: Failover Route Chains, Selectors, & Env Keys (advanced)
  renderRoutesSubpanel(section);
  renderSelectorsSubpanel(section);
  renderEnvKeysSubpanel(section);

  root.append(section);
}

function renderRoutesSubpanel(parent) {
  const routes = (cfg.data && cfg.data.routes) || [];
  const wrap = el('div', { class: 'card settings-card', 'data-field': 'routes' });
  const addBtn = el('button', {
    type: 'button',
    class: 'ghost sm',
    onclick: () => {
      routeDraft.open = true;
      routeDraft.editing = false;
      routeDraft.originalModel = '';
      routeDraft.model = '';
      routeDraft.chain = '';
      routeDraft.onStart = false;
      routeDraft.onHttp = false;
      routeDraft.onEmpty = false;
      routeDraft.status = '';
      routeDraft.focus = true;
      redraw();
    },
  }, icon('plus', 'ico-xs'), el('span', { text: t('s_add_route') }));

  wrap.append(el('div', { class: 'bar-head' },
    el('div', {},
      el('h3', { text: t('s_section_routes') }),
      el('p', { class: 'form-note', text: t('s_routes_note') })),
    addBtn));

  if (routeDraft.open) {
    const st = el('p', { class: 'status', role: 'status', hidden: !routeDraft.status });
    if (routeDraft.status) setStatus(st, routeDraft.status, routeDraft.bad);
    const modelInput = inputLine(routeDraft.model, (v) => { routeDraft.model = v; }, {
      placeholder: t('s_model'),
      disabled: routeDraft.editing,
      'data-field': 'model',
    });
    const chainInput = textArea(routeDraft.chain, (v) => { routeDraft.chain = v; }, {
      rows: '2',
      placeholder: t('s_route_chain_ph'),
      'data-field': 'chain',
    });
    const startBox = el('input', { type: 'checkbox', 'data-field': 'on' });
    startBox.checked = routeDraft.onStart;
    startBox.addEventListener('change', () => { routeDraft.onStart = startBox.checked; });
    const httpBox = el('input', { type: 'checkbox', 'data-field': 'on' });
    httpBox.checked = routeDraft.onHttp;
    httpBox.addEventListener('change', () => { routeDraft.onHttp = httpBox.checked; });
    const emptyBox = el('input', { type: 'checkbox', 'data-field': 'on' });
    emptyBox.checked = routeDraft.onEmpty;
    emptyBox.addEventListener('change', () => { routeDraft.onEmpty = emptyBox.checked; });

    const saveBtn = el('button', { type: 'button', class: 'primary sm', text: t('s_save') });
    saveBtn.addEventListener('click', () => {
      const model = routeDraft.editing ? routeDraft.originalModel : routeDraft.model.trim();
      const chain = listOf(routeDraft.chain);
      if (!model) { setStatus(st, t('s_need_model'), true); return; }
      if (!chain.length) { setStatus(st, t('s_need_chain'), true); return; }
      const on = [];
      if (routeDraft.onStart) on.push('start_failed');
      if (routeDraft.onHttp) on.push('http_error');
      if (routeDraft.onEmpty) on.push('empty_response');
      postLive(saveBtn, st, routeDraft, '/hub/v1/routes', { model, chain, on }, model, () => {
        routeDraft.open = false;
      });
    });

    wrap.append(el('div', { class: 'well spaced-sm' },
      el('div', { class: 'form-grid' },
        field(t('s_model'), modelInput),
        el('div', { class: 'field' },
          el('span', { text: t('s_route_on') }),
          el('div', { class: 'model-checks' },
            checkField(t('s_trigger_start_failed'), startBox),
            checkField(t('s_trigger_http_error'), httpBox),
            checkField(t('s_trigger_empty_response'), emptyBox))),
        field(t('s_route_chain'), chainInput, null, true)),
      el('div', { class: 'form-actions' },
        saveBtn,
        el('button', { type: 'button', class: 'ghost sm', text: t('s_cancel'), onclick: () => { routeDraft.open = false; redraw(); } })),
      st));
    if (routeDraft.focus) {
      routeDraft.focus = false;
      focusTarget = routeDraft.editing ? chainInput : modelInput;
    }
  }

  if (!routes.length) {
    wrap.append(el('p', { class: 'settings-empty', text: t('s_routes_empty') }));
  } else {
    const list = el('div', { class: 'settings-list' });
    for (const r of routes) {
      const model = String(r.model || '');
      const chips = el('div', { class: 'settings-meta' });
      (r.chain || []).forEach((c, i) => chips.append(el('span', { class: 'chip', text: '#' + (i + 1) + ' ' + c })));
      if (r.on && r.on.length) {
        for (const trig of r.on) chips.append(el('span', { class: 'chip info', text: trig }));
      } else {
        chips.append(el('span', { class: 'chip', text: t('r_never') }));
      }
      const editBtn = el('button', {
        type: 'button',
        class: 'sm',
        onclick: () => {
          routeDraft.open = true;
          routeDraft.editing = true;
          routeDraft.originalModel = model;
          routeDraft.model = model;
          routeDraft.chain = (r.chain || []).join('\n');
          routeDraft.onStart = (r.on || []).includes('start_failed');
          routeDraft.onHttp = (r.on || []).includes('http_error');
          routeDraft.onEmpty = (r.on || []).includes('empty_response');
          routeDraft.focus = true;
          redraw();
        },
      }, icon('edit', 'ico-xs'), el('span', { text: t('s_edit') }));
      const delBtn = deleteButton('route', model, async () => {
        deleting.route = '';
        const res = await api('/hub/v1/routes/' + encodeURIComponent(model), { method: 'DELETE' });
        if (res.ok) {
          toast(t('s_saved_restart', model), 'ok');
          await refreshAll();
        }
      });
      list.append(el('div', { class: 'well settings-row' },
        el('div', { class: 'settings-row-head' },
          el('div', { class: 'settings-row-main' },
            el('div', { class: 'settings-row-title' }, icon('routes', 'ico-sm'), el('h3', { class: 'mono', text: model })),
            chips),
          el('div', { class: 'settings-actions' }, editBtn, delBtn))));
    }
    wrap.append(list);
  }
  parent.append(wrap);
}

function renderSelectorsSubpanel(parent) {
  const map = (cfg.data && cfg.data.selectors) || {};
  const names = Object.keys(map).sort();
  const wrap = el('div', { class: 'card settings-card', 'data-field': 'selectors' });
  const addBtn = el('button', {
    type: 'button',
    class: 'ghost sm',
    onclick: () => {
      selectorDraft.open = true;
      selectorDraft.editing = false;
      selectorDraft.originalName = '';
      selectorDraft.name = '';
      selectorDraft.strategy = 'pin';
      selectorDraft.targets = '';
      selectorDraft.status = '';
      selectorDraft.focus = true;
      redraw();
    },
  }, icon('plus', 'ico-xs'), el('span', { text: t('s_add_selector') }));

  wrap.append(el('div', { class: 'bar-head' },
    el('div', {},
      el('h3', { text: t('s_section_selectors') }),
      el('p', { class: 'form-note', text: t('s_selectors_note') })),
    addBtn));

  if (selectorDraft.open) {
    const st = el('p', { class: 'status', role: 'status', hidden: !selectorDraft.status });
    if (selectorDraft.status) setStatus(st, selectorDraft.status, selectorDraft.bad);
    const nameInput = inputLine(selectorDraft.name, (v) => { selectorDraft.name = v; }, {
      placeholder: t('s_name_ph'),
      disabled: selectorDraft.editing,
      'data-field': 'name',
    });
    const strategyInput = selectLine(selectorDraft.strategy, [
      ['pin', t('s_strategy_pin')],
      ['warm', t('s_strategy_warm')],
      ['least_busy', t('s_strategy_least_busy')],
      ['latency', t('s_strategy_latency')],
      ['round_robin', t('s_strategy_round_robin')],
    ], (v) => { selectorDraft.strategy = v; }, { 'data-field': 'strategy' });
    const targetsInput = textArea(selectorDraft.targets, (v) => { selectorDraft.targets = v; }, {
      rows: '2',
      placeholder: t('s_select_targets_ph'),
      'data-field': 'targets',
    });
    const saveBtn = el('button', { type: 'button', class: 'primary sm', text: t('s_save') });
    saveBtn.addEventListener('click', () => {
      const name = selectorDraft.editing ? selectorDraft.originalName : selectorDraft.name.trim();
      const targets = listOf(selectorDraft.targets);
      if (!name) { setStatus(st, t('s_need_name'), true); return; }
      if (!targets.length) { setStatus(st, t('s_need_targets'), true); return; }
      postLive(saveBtn, st, selectorDraft, '/hub/v1/selectors', { name, strategy: selectorDraft.strategy, targets }, name, () => {
        selectorDraft.open = false;
      });
    });

    wrap.append(el('div', { class: 'well spaced-sm' },
      el('div', { class: 'form-grid' },
        field(t('s_name'), nameInput),
        field(t('s_strategy'), strategyInput, t('s_strategy_help')),
        field(t('s_select_targets'), targetsInput, null, true)),
      el('div', { class: 'form-actions' },
        saveBtn,
        el('button', { type: 'button', class: 'ghost sm', text: t('s_cancel'), onclick: () => { selectorDraft.open = false; redraw(); } })),
      st));
    if (selectorDraft.focus) {
      selectorDraft.focus = false;
      focusTarget = selectorDraft.editing ? targetsInput : nameInput;
    }
  }

  if (!names.length) {
    wrap.append(el('p', { class: 'settings-empty', text: t('s_selectors_empty') }));
  } else {
    const list = el('div', { class: 'settings-list' });
    for (const name of names) {
      const sel = map[name] || {};
      const chips = el('div', { class: 'settings-meta' },
        el('span', { class: 'chip solid', text: t('s_strategy') + ': ' + (sel.strategy || '') }),
        ...(sel.targets || []).map((tg) => el('span', { class: 'chip info', text: tg })));
      const editBtn = el('button', {
        type: 'button',
        class: 'sm',
        onclick: () => {
          selectorDraft.open = true;
          selectorDraft.editing = true;
          selectorDraft.originalName = name;
          selectorDraft.name = name;
          selectorDraft.strategy = sel.strategy || 'pin';
          selectorDraft.targets = (sel.targets || []).join('\n');
          selectorDraft.focus = true;
          redraw();
        },
      }, icon('edit', 'ico-xs'), el('span', { text: t('s_edit') }));
      const delBtn = deleteButton('selector', name, async () => {
        deleting.selector = '';
        const res = await api('/hub/v1/selectors/' + encodeURIComponent(name), { method: 'DELETE' });
        if (res.ok) {
          toast(t('s_saved_restart', name), 'ok');
          await refreshAll();
        }
      });
      list.append(el('div', { class: 'well settings-row' },
        el('div', { class: 'settings-row-head' },
          el('div', { class: 'settings-row-main' },
            el('div', { class: 'settings-row-title' }, icon('settings', 'ico-sm'), el('h3', { class: 'mono', text: name })),
            chips),
          el('div', { class: 'settings-actions' }, editBtn, delBtn))));
    }
    wrap.append(list);
  }
  parent.append(wrap);
}

function renderEnvKeysSubpanel(parent) {
  // Keeps env-backed keys + live model limits accessible under advanced gateway settings.
  const limModelInput = inputLine('', () => {}, { placeholder: 'qwen3:32b' });
  const limConcInput = inputLine('', () => {}, { inputmode: 'numeric', placeholder: '0', 'data-field': 'concurrency' });
  const limRPMInput = inputLine('', () => {}, { inputmode: 'numeric', placeholder: '0', 'data-field': 'rpm' });
  const limTPMInput = inputLine('', () => {}, { inputmode: 'numeric', placeholder: '0', 'data-field': 'tpm' });
  const limDailyInput = inputLine('', () => {}, { inputmode: 'numeric', placeholder: '0', 'data-field': 'daily_tokens' });
  const limSaveBtn = el('button', { type: 'button', class: 'sm', text: t('models_limit_save') });
  limSaveBtn.addEventListener('click', async () => {
    const model = limModelInput.value.trim();
    if (!model) return;
    const res = await api('/hub/v1/limits', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        model,
        concurrency: Math.max(0, Number(limConcInput.value) || 0),
        rpm: Math.max(0, Number(limRPMInput.value) || 0),
        tpm: Math.max(0, Number(limTPMInput.value) || 0),
        daily_tokens: Math.max(0, Number(limDailyInput.value) || 0),
      }),
    });
    if (res.ok) {
      toast(t('models_limit_saved', model), 'ok');
      limModelInput.value = '';
      limConcInput.value = '';
      limRPMInput.value = '';
      limTPMInput.value = '';
      limDailyInput.value = '';
      await refreshAll();
    } else {
      const data = await readJSON(res);
      toast(t('models_limit_fail') + reason(data, res.status), 'bad');
    }
  });

  const envKeys = ((cfg.data && cfg.data.keys) || []).filter((k) => k.token_env);
  const keyPanel = el('div', { class: 'card settings-card', 'data-field': 'keys' },
    el('div', { class: 'bar-head' },
      el('div', {},
        el('h3', { text: t('s_env_keys_title') }),
        el('p', { class: 'form-note', text: t('s_keys_note') })),
      el('button', {
        type: 'button',
        class: 'ghost sm',
        onclick: () => {
          keyDraft.open = !keyDraft.open;
          keyDraft.editing = false;
          keyDraft.name = '';
          keyDraft.token_env = '';
          keyDraft.scope = '';
          keyDraft.rpm = '';
          keyDraft.daily_requests = '';
          keyDraft.status = '';
          redraw();
        },
      }, icon('plus', 'ico-xs'), el('span', { text: t('s_add_key') }))));

  if (keyDraft.open) {
    const st = el('p', { class: 'status', role: 'status', hidden: !keyDraft.status });
    const saveBtn = el('button', { type: 'button', class: 'primary sm', text: t('s_save') });
    saveBtn.addEventListener('click', () => {
      const name = keyDraft.name.trim();
      const tokenEnv = keyDraft.token_env.trim();
      if (!name) { setStatus(st, t('s_need_name'), true); return; }
      if (!tokenEnv) { setStatus(st, t('s_need_token_env'), true); return; }
      const rpm = intField(keyDraft.rpm, t('s_rpm'));
      const daily = intField(keyDraft.daily_requests, t('s_daily_requests'));
      if (rpm.error) { setStatus(st, rpm.error, true); return; }
      if (daily.error) { setStatus(st, daily.error, true); return; }
      postLive(saveBtn, st, keyDraft, '/hub/v1/keys', {
        name,
        token_env: tokenEnv,
        scope: listOf(keyDraft.scope),
        rpm: rpm.value || 0,
        daily_requests: daily.value || 0,
      }, name, () => { keyDraft.open = false; });
    });

    keyPanel.append(el('div', { class: 'well spaced-sm' },
      el('div', { class: 'form-grid' },
        field(t('s_name'), inputLine(keyDraft.name, (v) => { keyDraft.name = v; }, { placeholder: t('s_name_ph'), 'data-field': 'name' })),
        field(t('s_token_env'), inputLine(keyDraft.token_env, (v) => { keyDraft.token_env = v; }, { placeholder: 'LAPTOP_TOKEN', 'data-field': 'token_env' })),
        field(t('s_scope_label'), textArea(keyDraft.scope, (v) => { keyDraft.scope = v; }, { rows: '2', placeholder: t('s_scope_ph'), 'data-field': 'scope' })),
        field(t('s_rpm'), inputLine(keyDraft.rpm, (v) => { keyDraft.rpm = v; }, { inputmode: 'numeric', placeholder: '0', 'data-field': 'rpm' })),
        field(t('s_daily_requests'), inputLine(keyDraft.daily_requests, (v) => { keyDraft.daily_requests = v; }, { inputmode: 'numeric', placeholder: '0', 'data-field': 'daily_requests' }))),
      el('div', { class: 'form-actions' }, saveBtn, el('button', { type: 'button', class: 'ghost sm', text: t('s_cancel'), onclick: () => { keyDraft.open = false; redraw(); } })),
      st));
  }
  if (envKeys.length) {
    const meta = el('div', { class: 'chips' });
    for (const k of envKeys) meta.append(el('span', { class: 'chip', text: k.name + ' ($' + k.token_env + ')' }));
    keyPanel.append(meta);
  }

  const limitsCard = el('details', { class: 'adv-details', 'data-field': 'model_limits' },
    el('summary', { text: t('models_limit_live') }),
    el('p', { class: 'form-note', text: t('models_limit_note') }),
    el('div', { class: 'form-grid' },
      field(t('s_model'), limModelInput),
      field(t('s_concurrency'), limConcInput),
      field(t('s_rpm'), limRPMInput),
      field(t('s_tpm'), limTPMInput),
      field(t('s_daily_tokens'), limDailyInput)),
    el('div', { class: 'form-actions' }, limSaveBtn));

  parent.append(keyPanel, limitsCard);
}

// ---- 3b. Knowledge (RAG) -------------------------------------------------

function renderRagSection(root) {
  const section = el('section', { class: 'settings-section' });
  section.append(sectionHead('s_rag_title', 's_rag_hint', null));

  const dirInput = inputLine(ragDraft.dir, (v) => {
    ragDraft.dir = v;
    ragDraft.dirty = true;
  }, { class: 'mono', placeholder: 'rag', 'data-field': 'dir' });

  const modelInput = inputLine(ragDraft.default_embedding_model, (v) => {
    ragDraft.default_embedding_model = v;
    ragDraft.dirty = true;
  }, { class: 'mono', placeholder: 'nomic-embed-text', 'data-field': 'default_embedding_model' });

  const chunkInput = inputLine(ragDraft.chunk_chars, (v) => {
    ragDraft.chunk_chars = v;
    ragDraft.dirty = true;
  }, { type: 'number', min: '128', max: '32000', placeholder: '2000', 'data-field': 'chunk_chars' });

  const overlapInput = inputLine(ragDraft.chunk_overlap_chars, (v) => {
    ragDraft.chunk_overlap_chars = v;
    ragDraft.dirty = true;
  }, { type: 'number', min: '0', placeholder: '200', 'data-field': 'chunk_overlap_chars' });

  const maxBytesInput = inputLine(ragDraft.max_file_bytes, (v) => {
    ragDraft.max_file_bytes = v;
    ragDraft.dirty = true;
  }, { type: 'number', min: '1024', placeholder: '10485760', 'data-field': 'max_file_bytes' });

  const status = el('p', { class: 'status', role: 'status', hidden: !ragDraft.status });
  if (ragDraft.status) setStatus(status, ragDraft.status, ragDraft.bad);

  const saveBtn = el('button', { type: 'button', class: 'primary', text: t('s_save') });
  saveBtn.addEventListener('click', () => {
    const payload = {
      rag: {
        dir: ragDraft.dir.trim(),
        default_embedding_model: ragDraft.default_embedding_model.trim(),
        chunk_chars: Math.max(0, Math.floor(Number(ragDraft.chunk_chars) || 0)),
        chunk_overlap_chars: Math.max(0, Math.floor(Number(ragDraft.chunk_overlap_chars) || 0)),
        max_file_bytes: Math.max(0, Math.floor(Number(ragDraft.max_file_bytes) || 0)),
      },
    };
    postLive(saveBtn, status, ragDraft, '/hub/v1/gateway', payload, t('s_rag_title'), () => {});
  });

  section.append(el('div', { class: 'card settings-card', 'data-field': 'rag' },
    el('div', { class: 'form-grid' },
      field(t('s_rag_dir'), dirInput, null, true),
      field(t('s_rag_embedding_model'), modelInput),
      field(t('s_rag_chunk_chars'), chunkInput),
      field(t('s_rag_chunk_overlap'), overlapInput),
      field(t('s_rag_max_file_bytes'), maxBytesInput)),
    el('div', { class: 'form-actions' }, saveBtn),
    status));

  root.append(section);
}

// ---- 4. Logging & Telemetry ----------------------------------------------

function renderLoggingSection(root) {
  const section = el('section', { class: 'settings-section' });
  section.append(sectionHead('s_cat_logging', 's_cat_logging_note', null));

  const levelSelect = selectLine(logDraft.level, [
    ['error', 'Error'],
    ['warn', 'Warn'],
    ['info', 'Info'],
    ['debug', 'Debug'],
  ], (v) => {
    logDraft.level = v;
    logDraft.dirty = true;
  }, { 'data-field': 'level' });

  const retentionInput = inputLine(logDraft.retention_days, (v) => {
    logDraft.retention_days = v;
    logDraft.dirty = true;
  }, { type: 'number', min: '0', placeholder: '30', 'data-field': 'retention_days' });

  const status = el('p', { class: 'status', role: 'status', hidden: !logDraft.status });
  if (logDraft.status) setStatus(status, logDraft.status, logDraft.bad);

  const saveBtn = el('button', { type: 'button', class: 'primary', text: t('s_save') });
  saveBtn.addEventListener('click', () => {
    postLive(saveBtn, status, logDraft, '/hub/v1/gateway', {
      logging: {
        level: logDraft.level || 'info',
        track_usage: logDraft.track_usage === true,
        retention_days: Math.max(0, Math.floor(Number(logDraft.retention_days) || 0)),
      },
    }, t('s_cat_logging'), () => {
      logDraft.dirty = false;
    });
  });

  section.append(el('div', { class: 'card settings-card', 'data-field': 'logging' },
    el('div', { class: 'form-grid' },
      field(t('s_log_level'), levelSelect, t('s_log_level_hint')),
      field(t('s_retention_days'), retentionInput, t('s_retention_days_hint'))),
    el('div', { class: 'switch-list' },
      switchRow(t('s_track_usage'), t('s_track_usage_desc'), logDraft.track_usage, { 'data-field': 'track_usage' }, (v) => {
        logDraft.track_usage = v;
        logDraft.dirty = true;
      })),
    el('div', { class: 'form-actions' }, saveBtn),
    status));

  root.append(section);
}

// ---- 5. System & Maintenance (Export / Import / Clear Logs / Clear Cache)

function renderMaintenanceSection(root) {
  const section = el('section', { class: 'settings-section' });
  section.append(sectionHead('s_cat_system', 's_cat_system_note', null));

  // Export hub.json
  const exportBtn = el('button', { type: 'button' }, icon('download', 'ico-sm'), el('span', { text: t('s_export_config') }));
  exportBtn.addEventListener('click', async () => {
    exportBtn.disabled = true;
    try {
      const res = await api('/hub/v1/config/export');
      if (!res.ok) {
        const data = await readJSON(res);
        toast(reason(data, res.status), 'bad');
        return;
      }
      const text = await res.text();
      const blob = new Blob([text], { type: 'application/json' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = 'hub.json';
      document.body.append(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
      toast(t('s_export_ok'), 'ok');
    } catch (err) {
      toast(t('s_local_fail') + err.message, 'bad');
    } finally {
      exportBtn.disabled = false;
    }
  });

  // Import hub.json
  const fileInput = el('input', { type: 'file', accept: '.json,application/json', hidden: true });
  const importBtn = el('button', { type: 'button', onclick: () => fileInput.click() },
    icon('upload', 'ico-sm'),
    el('span', { text: t('s_import_config') }));
  fileInput.addEventListener('change', async () => {
    const file = fileInput.files && fileInput.files[0];
    fileInput.value = '';
    if (!file) return;
    importBtn.disabled = true;
    try {
      const raw = await file.text();
      const res = await api('/hub/v1/config/import', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: raw,
      });
      const data = await readJSON(res);
      if (!res.ok) {
        toast(reason(data, res.status), 'bad');
        return;
      }
      syncDrafts(true);
      notice = { text: t('s_import_ok'), bad: false };
      toast(t('s_import_ok'), 'ok');
      await refreshAll();
    } catch (err) {
      toast(t('s_local_fail') + err.message, 'bad');
    } finally {
      importBtn.disabled = false;
    }
  });

  // Clear Logs
  const clearLogsBtn = el('button', { type: 'button', class: 'ghost' }, icon('trash', 'ico-sm'), el('span', { text: t('s_clear_logs') }));
  clearLogsBtn.addEventListener('click', async () => {
    clearLogsBtn.disabled = true;
    try {
      const res = await api('/hub/v1/maintenance/clear-logs', { method: 'POST' });
      if (!res.ok) {
        const data = await readJSON(res);
        toast(reason(data, res.status), 'bad');
        return;
      }
      toast(t('s_clear_logs_ok'), 'ok');
    } catch (err) {
      toast(t('s_local_fail') + err.message, 'bad');
    } finally {
      clearLogsBtn.disabled = false;
    }
  });

  // Clear Cache (+ optional analytics)
  const analyticsCheck = el('input', { type: 'checkbox' });
  analyticsCheck.checked = clearAnalyticsChecked;
  analyticsCheck.addEventListener('change', () => { clearAnalyticsChecked = analyticsCheck.checked; });

  const clearCacheBtn = el('button', { type: 'button', class: 'danger' }, icon('refreshCw', 'ico-sm'), el('span', { text: t('s_clear_cache') }));
  clearCacheBtn.addEventListener('click', async () => {
    clearCacheBtn.disabled = true;
    try {
      const res = await api('/hub/v1/maintenance/clear-cache', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ clear_analytics: clearAnalyticsChecked }),
      });
      if (!res.ok) {
        const data = await readJSON(res);
        toast(reason(data, res.status), 'bad');
        return;
      }
      toast(t('s_clear_cache_ok'), 'ok');
      await refreshAll();
    } catch (err) {
      toast(t('s_local_fail') + err.message, 'bad');
    } finally {
      clearCacheBtn.disabled = false;
    }
  });

  section.append(el('div', { class: 'maint-grid' },
    el('div', { class: 'card settings-card' },
      el('h3', { text: t('s_maint_config_title') }),
      el('p', { class: 'form-note', text: t('s_maint_config_desc') }),
      fileInput,
      el('div', { class: 'form-actions' }, exportBtn, importBtn)),
    el('div', { class: 'card settings-card' },
      el('h3', { text: t('s_maint_cleanup_title') }),
      el('p', { class: 'form-note', text: t('s_maint_cleanup_desc') }),
      el('label', { class: 'field check maint-check' }, analyticsCheck, el('span', { text: t('s_clear_analytics_opt') })),
      el('div', { class: 'form-actions' }, clearLogsBtn, clearCacheBtn))));

  root.append(section);
}

// ---- read-only fallback --------------------------------------------------

function renderReadonly(root, d) {
  root.append(el('p', { class: 'settings-note', role: 'note', text: t('s_readonly_note') }));
  const routes = d.routes || [];
  const backends = d.backends || [];
  const models = d.models || [];
  root.append(el('div', { class: 'card settings-card' },
    el('h3', { text: t('s_readonly_summary') }),
    el('div', { class: 'settings-meta' },
      el('span', { class: 'chip', text: t('s_section_routes') + ': ' + routes.length }),
      el('span', { class: 'chip', text: t('nav_backends') + ': ' + backends.length }),
      el('span', { class: 'chip', text: t('nav_models') + ': ' + models.length }))));
}

// ---- main page -----------------------------------------------------------

export function render(root, pageState) {
  const d = pageState.data;
  const admin = Boolean(d && d.admin === true);
  deleteControls = [];
  focusTarget = null;

  const headActions = el('div', { class: 'page-head-actions' });
  if (admin && cfg.status === 'ready' && cfg.data && cfg.data.path) {
    headActions.append(el('span', { class: 'chip', text: cfg.data.path }));
  }
  root.append(el('div', { class: 'page-head' },
    el('div', { class: 'page-head-text' },
      el('h1', { text: t('nav_settings') }),
      el('p', { class: 'lede', text: t('settings_lede') })),
    headActions.childNodes.length ? headActions : null));

  if (!d) {
    root.append(skeleton(4));
    return;
  }

  if (notice.text) {
    root.append(el('div', { class: 'restart-banner' + (notice.bad ? ' bad' : ''), role: 'status' },
      icon('alert', 'ico-sm'),
      el('span', { text: notice.text })));
  }

  if (!admin) {
    renderReadonly(root, d);
    return;
  }

  ensureConfig();
  if (cfg.status !== 'ready') {
    if (cfg.message) root.append(el('p', { class: 'dim spaced', text: cfg.message }));
    if (cfg.status === 'idle' || cfg.status === 'error') root.append(skeleton(3));
    return;
  }

  renderProtocolSection(root);
  renderNetworkSection(root);
  renderGatewaySection(root);
  renderRagSection(root);
  renderLoggingSection(root);
  renderMaintenanceSection(root);

  if (focusTarget) {
    focusTarget.focus();
    focusTarget = null;
  }
}
