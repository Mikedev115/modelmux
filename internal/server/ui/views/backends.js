import { api, el, fmtMB, modelsOn, skeleton, state as hub } from '/ui/lib.js';
import { t } from '/ui/i18n.js';

// The kinds hub.json may hold, in the order the form offers them.
const KINDS = ['ollama', 'llamacpp', 'node', 'anthropic', 'google'];

// cfg is the editable view of the configuration: the kind of each entry, its
// raw spec, and the defaults the form offers. The state poll carries names
// only, so a card's kind and its spec come from here, merged by name.
const cfg = { status: 'idle', data: null, message: '', loading: false, triedKey: '' };

// draft is the form between redraws. The page is polled and rebuilt every few
// seconds, and a half-typed entry must not go with it, so every field writes
// here and the panel is opened again from it.
const draft = {
  open: false,
  editing: false,
  kind: 'ollama',
  name: '',
  base_url: '',
  prefix: '',
  remote: false,
  key_env: '',
  version: '',
  max_tokens: '',
  binary: '',
  idle_timeout: '',
  start_timeout: '',
  budget_mb: '',
  models: '',
  rows: [],
  status: '',
  bad: false,
  focus: false,
  deleting: '',
};

// notice is what the last save or delete said; testState is the last probe of a
// saved entry. The open form keeps its own line in the draft.
let notice = { text: '', bad: false };
let testState = { key: '', text: '', bad: false };
let deleteButtons = [];

// ---- small helpers -------------------------------------------------------

function kindLabel(kind) {
  return t('b_kind_' + kind);
}

function defaults() {
  return (cfg.data && cfg.data.defaults) || {};
}

// setStatus writes one line and keeps whatever other classes the node carries.
function setStatus(node, text, bad) {
  node.textContent = text || '';
  node.hidden = !text;
  node.classList.toggle('bad', Boolean(bad));
}

async function readJSON(res) {
  try {
    return await res.json();
  } catch (err) {
    return null;
  }
}

// reason is the hub's own sentence for a refusal, or a plain statement of what
// it answered when it gave none. The two refusals a reader meets most often
// carry a code, so they are said in their own language rather than echoed.
const REFUSALS = { last_backend: 'b_last_backend', no_such_backend: 'b_no_such_backend' };

function reason(data, status) {
  if (data && data.error) {
    if (typeof data.error === 'string') return data.error;
    if (data.error.code && REFUSALS[data.error.code]) return t(REFUSALS[data.error.code]);
    if (data.error.message) return data.error.message;
  }
  return t('b_fail_status', String(status));
}

// listOf turns a comma- or newline-separated box into the array the API takes.
function listOf(text) {
  return String(text || '')
    .split(/[\n,]/)
    .map((s) => s.trim())
    .filter((s) => s !== '');
}

// intField reads an optional whole number. Empty stays undefined, so the hub
// applies its own default instead of a zero the person never typed.
function intField(raw, label) {
  const s = String(raw === undefined || raw === null ? '' : raw).trim();
  if (s === '') return { value: undefined };
  if (!/^-?\d+$/.test(s)) return { error: t('b_need_number', label) };
  return { value: Number(s) };
}

function numberText(n) {
  return n === undefined || n === null || n === 0 ? '' : String(n);
}

// ---- configuration -------------------------------------------------------

function ensureConfig() {
  if (cfg.loading) return;
  if (cfg.status !== 'idle' && cfg.triedKey === hub.key) return;
  loadConfig();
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
      // The banner above the page already asks for a key; a second sentence
      // would only repeat it.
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
      cfg.message = '';
    }
  } catch (err) {
    cfg.status = 'error';
    cfg.data = null;
    cfg.message = t('b_load_fail', err.message);
  } finally {
    cfg.loading = false;
  }
  if (!quiet) window.dispatchEvent(new Event('modelmux:redraw'));
}

// refreshAll pulls the state and the configuration again after a change, so the
// grid shows it now rather than on the next poll.
async function refreshAll() {
  try {
    const res = await api('/hub/v1/state');
    if (res.ok) hub.data = await res.json();
  } catch (err) {
    // A stale card is better than a broken page: the poll catches up.
  }
  await loadConfig(true);
  window.dispatchEvent(new Event('modelmux:redraw'));
}

// ---- draft ---------------------------------------------------------------

function resetDraft(kind) {
  draft.open = false;
  draft.editing = false;
  draft.kind = knownKind(kind);
  draft.name = '';
  draft.base_url = '';
  draft.prefix = '';
  draft.remote = false;
  draft.key_env = '';
  draft.version = '';
  draft.max_tokens = '';
  draft.binary = '';
  draft.idle_timeout = '';
  draft.start_timeout = '';
  draft.budget_mb = '';
  draft.models = '';
  draft.rows = [];
  draft.status = '';
  draft.bad = false;
  draft.deleting = '';
}

function knownKind(kind) {
  return KINDS.includes(kind) ? kind : 'ollama';
}

function closeDraft() {
  resetDraft(draft.kind);
}

function openNew() {
  resetDraft('ollama');
  draft.open = true;
  draft.focus = true;
  notice = { text: '', bad: false };
  testState = { key: '', text: '', bad: false };
  window.dispatchEvent(new Event('modelmux:redraw'));
}

function openEdit(kind, spec) {
  resetDraft(kind);
  draft.open = true;
  draft.editing = true;
  draft.focus = true;
  draft.name = spec.name || '';
  draft.base_url = spec.base_url || '';
  draft.prefix = spec.prefix || '';
  draft.remote = spec.remote === true;
  draft.key_env = spec.key_env || '';
  draft.version = spec.version || '';
  draft.max_tokens = numberText(spec.max_tokens);
  draft.binary = spec.binary || '';
  draft.idle_timeout = spec.idle_timeout || '';
  draft.start_timeout = spec.start_timeout || '';
  draft.budget_mb = numberText(spec.budget_mb);
  if (kind === 'llamacpp') {
    draft.rows = (spec.models || []).map((m) => ({
      id: m.id || '',
      path: m.path || '',
      port: numberText(m.port),
      ctx: numberText(m.ctx),
      ngl: numberText(m.ngl),
      ram_mb: numberText(m.ram_mb),
      args: (m.args || []).join('\n'),
    }));
  } else {
    draft.models = (spec.models || []).join('\n');
  }
  notice = { text: '', bad: false };
  testState = { key: '', text: '', bad: false };
  window.dispatchEvent(new Event('modelmux:redraw'));
}

// specFor builds the entry the API takes from what is in the form. Only a value
// that cannot be written as JSON at all — a number that is not one — is refused
// here; everything else is left for the hub to refuse with its own sentence.
function specFor(kind) {
  const name = draft.name.trim();
  if (!name) return { error: t('b_need_name') };
  const spec = { name, prefix: draft.prefix.trim() };

  if (kind === 'ollama') {
    spec.base_url = draft.base_url.trim();
    spec.remote = draft.remote === true;
    return { spec };
  }
  if (kind === 'node') {
    spec.base_url = draft.base_url.trim();
    spec.key_env = draft.key_env.trim();
    return { spec };
  }
  if (kind === 'anthropic' || kind === 'google') {
    const tokens = intField(draft.max_tokens, t('b_max_tokens'));
    if (tokens.error) return { error: tokens.error };
    spec.base_url = draft.base_url.trim();
    spec.key_env = draft.key_env.trim();
    if (kind === 'anthropic') spec.version = draft.version.trim();
    if (tokens.value !== undefined) spec.max_tokens = tokens.value;
    spec.models = listOf(draft.models);
    return { spec };
  }

  const budget = intField(draft.budget_mb, t('b_budget_mb'));
  if (budget.error) return { error: budget.error };
  spec.binary = draft.binary.trim();
  spec.idle_timeout = draft.idle_timeout.trim();
  spec.start_timeout = draft.start_timeout.trim();
  if (budget.value !== undefined) spec.budget_mb = budget.value;
  spec.models = [];
  for (const row of draft.rows) {
    const filled = ['id', 'path', 'port', 'ctx', 'ngl', 'ram_mb', 'args'].some((k) => String(row[k] || '').trim() !== '');
    if (!filled) continue; // an added-but-empty row is not an error
    const model = { id: row.id.trim(), path: row.path.trim() };
    for (const key of ['port', 'ctx', 'ngl', 'ram_mb']) {
      const n = intField(row[key], t('b_' + key));
      if (n.error) return { error: n.error + ' · ' + t('b_row', String(spec.models.length + 1)) };
      if (n.value !== undefined) model[key] = n.value;
    }
    model.args = listOf(row.args);
    spec.models.push(model);
  }
  return { spec };
}
// ---- form inputs ---------------------------------------------------------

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

function field(label, input) {
  return el('label', { class: 'field' }, el('span', { text: label }), input);
}

function modelRow(row, index, paint) {
  const set = (key) => (v) => {
    row[key] = v;
  };
  const head = el('div', { class: 'bar-head' },
    el('strong', { text: t('b_row', String(index + 1)) }),
    el('button', {
      type: 'button',
      class: 'ghost',
      text: t('b_remove_row'),
      onclick: () => {
        draft.rows.splice(index, 1);
        paint('add');
      },
    }));
  const grid = el('div', { class: 'form-grid' },
    field(t('b_model_id'), inputLine(row.id, set('id'))),
    field(t('b_path'), inputLine(row.path, set('path'))),
    field(t('b_port'), inputLine(row.port, set('port'), { inputmode: 'numeric' })),
    field(t('b_ctx'), inputLine(row.ctx, set('ctx'), { inputmode: 'numeric' })),
    field(t('b_ngl'), inputLine(row.ngl, set('ngl'), { inputmode: 'numeric' })),
    field(t('b_ram_mb'), inputLine(row.ram_mb, set('ram_mb'), { inputmode: 'numeric' })));
  const args = el('label', { class: 'field wide' }, el('span', { text: t('b_args') }), textArea(row.args, set('args'), { rows: '2' }));
  return el('div', { class: 'model-row' }, head, grid, args);
}

function modelRows(paint) {
  const box = el('div', { class: 'model-rows' });
  draft.rows.forEach((row, index) => box.append(modelRow(row, index, paint)));
  box.append(el('button', {
    type: 'button',
    class: 'ghost',
    text: t('b_add_row'),
    onclick: () => {
      draft.rows.push({ id: '', path: '', port: '', ctx: '', ngl: '', ram_mb: '', args: '' });
      paint('row');
    },
  }));
  return box;
}

// kindFields is the part of the form that changes with the kind: what the entry
// holds beyond its name.
function kindFields(paint) {
  const d = defaults();
  const base = (placeholder) => field(t('b_base_url'), inputLine(draft.base_url, (v) => {
    draft.base_url = v;
  }, placeholder ? { placeholder } : null));
  const keyEnv = field(t('b_key_env'), inputLine(draft.key_env, (v) => {
    draft.key_env = v;
  }));
  const prefix = field(t('b_prefix'), inputLine(draft.prefix, (v) => {
    draft.prefix = v;
  }));

  if (draft.kind === 'ollama') {
    const remote = el('input', { type: 'checkbox' });
    remote.checked = draft.remote;
    remote.addEventListener('change', () => {
      draft.remote = remote.checked;
    });
    return [
      base(d.ollama_base_url || ''),
      prefix,
      el('label', { class: 'field check' }, remote, el('span', { text: t('b_remote') })),
    ];
  }
  if (draft.kind === 'node') {
    return [base(''), keyEnv, prefix];
  }
  if (draft.kind === 'anthropic' || draft.kind === 'google') {
    const out = [base(''), keyEnv, prefix];
    if (draft.kind === 'anthropic') {
      out.push(field(t('b_version'), inputLine(draft.version, (v) => {
        draft.version = v;
      })));
    }
    out.push(field(t('b_max_tokens'), inputLine(draft.max_tokens, (v) => {
      draft.max_tokens = v;
    }, { inputmode: 'numeric' })));
    out.push(el('label', { class: 'field wide' }, el('span', { text: t('b_models_list') }), textArea(draft.models, (v) => {
      draft.models = v;
    })));
    return out;
  }
  return [
    field(t('b_binary'), inputLine(draft.binary, (v) => {
      draft.binary = v;
    }, { placeholder: d.llamacpp_binary || '' })),
    field(t('b_idle_timeout'), inputLine(draft.idle_timeout, (v) => {
      draft.idle_timeout = v;
    }, { placeholder: t('b_idle_ph') })),
    field(t('b_start_timeout'), inputLine(draft.start_timeout, (v) => {
      draft.start_timeout = v;
    }, { placeholder: t('b_start_ph') })),
    field(t('b_budget_mb'), inputLine(draft.budget_mb, (v) => {
      draft.budget_mb = v;
    }, { inputmode: 'numeric' })),
    prefix,
    el('div', { class: 'field wide' }, el('span', { text: t('b_models') }), modelRows(paint)),
  ];
}

// ---- the form panel ------------------------------------------------------

function buildPanel() {
  const ident = el('div', { class: 'form-grid' });
  const fields = el('div', { class: 'form-grid' });

  const nameInput = inputLine(draft.name, (v) => {
    draft.name = v;
  }, {
    placeholder: t('b_name_ph'),
    disabled: draft.editing,
    title: draft.editing ? t('b_name_locked') : null,
  });

  const kindSelect = el('select', { 'aria-label': t('b_kind'), disabled: draft.editing });
  for (const k of KINDS) kindSelect.append(el('option', { value: k, text: kindLabel(k) }));
  kindSelect.value = draft.kind;
  kindSelect.addEventListener('change', () => {
    draft.kind = kindSelect.value;
    paint('');
  });

  // paint rebuilds only the fields the kind decides, so the kind menu and the
  // name keep their focus while it changes.
  function paint(target) {
    fields.replaceChildren(...kindFields(paint));
    if (target === 'row') {
      const rows = fields.querySelectorAll('.model-row');
      const last = rows[rows.length - 1];
      const first = last && last.querySelector('input');
      if (first) first.focus();
    } else if (target === 'add') {
      const add = fields.querySelector('.model-rows > button');
      if (add) add.focus();
    }
  }

  ident.append(field(t('b_kind'), kindSelect), field(t('b_name'), nameInput));
  paint('');

  const status = el('p', { class: 'status', role: 'status' });
  status.hidden = true;
  if (draft.status) setStatus(status, draft.status, draft.bad);

  const saveBtn = el('button', { type: 'button', class: 'primary', text: t('b_save') });
  const testBtn = el('button', { type: 'button', text: t('b_test') });
  const cancelBtn = el('button', { type: 'button', class: 'ghost', text: t('b_cancel') });
  saveBtn.addEventListener('click', () => save(saveBtn, status));
  testBtn.addEventListener('click', () => testDraft(testBtn, status));
  cancelBtn.addEventListener('click', () => {
    closeDraft();
    window.dispatchEvent(new Event('modelmux:redraw'));
  });

  const node = el('div', { class: 'card form-panel spaced' },
    el('div', { class: 'bar-head' }, el('h3', { text: draft.editing ? t('b_edit_title', draft.name) : t('b_new') })),
    el('p', { class: 'form-note', text: t('b_form_note') }),
    ident,
    fields,
    el('div', { class: 'form-actions' }, saveBtn, testBtn, cancelBtn),
    status);
  // While editing, name is disabled and cannot take the caret: the first field
  // that can is where the form starts.
  return { node, firstInput: draft.editing ? fields.querySelector('input') : nameInput };
}
// ---- actions -------------------------------------------------------------

// probe asks the hub whether an entry would work, and says what it found in
// the sentence the answer deserves: a reachable backend, an entry the hub could
// only check against its own environment, or the refusal.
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
    const out = { text: t('b_local_fail') + err.message, bad: true };
    setStatus(node, out.text, true);
    return out;
  }

  let out;
  if (data && data.ok === true) {
    if (data.checked === 'config') {
      // Anthropic and Google answer from the entry and the key this process
      // holds; the provider itself was never contacted.
      out = { text: t('b_test_config', String(data.count || 0)), bad: false };
    } else {
      const ids = (data.models || []).slice(0, 3).join(', ');
      const count = String(data.count === undefined ? (data.models || []).length : data.count);
      const ms = String(data.latency_ms === undefined ? 0 : data.latency_ms);
      out = { text: t('b_test_ok', ms, count) + (ids ? ' · ' + ids : ''), bad: false };
    }
  } else if (data) {
    out = { text: t('b_test_fail') + reason(data, res.status), bad: true };
  } else {
    out = { text: t('b_test_fail') + t('b_fail_status', String(res.status)), bad: true };
  }
  setStatus(node, out.text, out.bad);
  return out;
}

async function testDraft(btn, statusNode) {
  const built = specFor(draft.kind);
  if (built.error) {
    draft.status = built.error;
    draft.bad = true;
    setStatus(statusNode, draft.status, true);
    return;
  }
  btn.disabled = true;
  draft.status = t('b_testing');
  draft.bad = false;
  setStatus(statusNode, draft.status, false);
  try {
    const out = await probe(draft.kind, built.spec, statusNode);
    draft.status = out.text;
    draft.bad = out.bad;
  } finally {
    btn.disabled = false;
  }
  if (!statusNode.isConnected) window.dispatchEvent(new Event('modelmux:redraw'));
}

async function save(btn, statusNode) {
  const built = specFor(draft.kind);
  if (built.error) {
    draft.status = built.error;
    draft.bad = true;
    setStatus(statusNode, draft.status, true);
    return;
  }
  const kind = draft.kind;
  const saved = built.spec.name;
  btn.disabled = true;
  draft.status = t('b_saving');
  draft.bad = false;
  setStatus(statusNode, draft.status, false);
  try {
    const res = await api('/hub/v1/backends', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ kind, spec: built.spec }),
    });
    const data = await readJSON(res);
    if (!res.ok) {
      draft.status = reason(data, res.status);
      draft.bad = true;
      setStatus(statusNode, draft.status, true);
      return;
    }
  } catch (err) {
    draft.status = t('b_local_fail') + err.message;
    draft.bad = true;
    setStatus(statusNode, draft.status, true);
    return;
  } finally {
    btn.disabled = false;
  }
  closeDraft();
  testState = { key: '', text: '', bad: false };
  notice = { text: t('b_saved', saved), bad: false };
  await refreshAll();
}

async function dropEntry(kind, name) {
  draft.deleting = '';
  try {
    const res = await api('/hub/v1/backends/' + encodeURIComponent(kind) + '/' + encodeURIComponent(name), { method: 'DELETE' });
    const data = await readJSON(res);
    if (!res.ok) {
      notice = { text: reason(data, res.status), bad: true };
      window.dispatchEvent(new Event('modelmux:redraw'));
      return;
    }
  } catch (err) {
    notice = { text: t('b_local_fail') + err.message, bad: true };
    window.dispatchEvent(new Event('modelmux:redraw'));
    return;
  }
  if (draft.open && draft.editing && draft.name === name) closeDraft();
  if (testState.key === kind + '/' + name) testState = { key: '', text: '', bad: false };
  notice = { text: t('b_deleted', name), bad: false };
  await refreshAll();
}

// paintDelete lets one card be armed at a time: pressing ลบ turns that one
// button into ยืนยันลบ, and the other cards go back to plain ลบ.
function paintDelete() {
  for (const item of deleteButtons) {
    const armed = draft.deleting === item.key;
    item.node.textContent = armed ? t('b_delete_confirm') : t('b_delete');
    item.node.className = armed ? 'danger' : 'ghost';
    item.node.setAttribute('aria-pressed', armed ? 'true' : 'false');
  }
}

function cardActions(kind, spec, name) {
  const key = kind + '/' + name;
  const testBtn = el('button', { type: 'button', text: t('b_test') });
  const editBtn = el('button', { type: 'button', text: t('b_edit') });
  const delBtn = el('button', { type: 'button', text: t('b_delete'), class: 'ghost', 'aria-pressed': 'false' });
  const status = el('p', { class: 'status card-test', role: 'status' });
  status.hidden = true;
  if (testState.key === key) setStatus(status, testState.text, testState.bad);
  deleteButtons.push({ key, node: delBtn });

  editBtn.addEventListener('click', () => {
    draft.deleting = '';
    openEdit(kind, spec);
  });

  testBtn.addEventListener('click', async () => {
    draft.deleting = '';
    paintDelete();
    testBtn.disabled = true;
    setStatus(status, t('b_testing'), false);
    let out;
    try {
      out = await probe(kind, spec, status);
    } finally {
      testBtn.disabled = false;
    }
    testState = { key, text: out.text, bad: out.bad };
    if (!status.isConnected) window.dispatchEvent(new Event('modelmux:redraw'));
  });

  delBtn.addEventListener('click', () => {
    if (draft.deleting === key) {
      dropEntry(kind, name);
      return;
    }
    draft.deleting = key;
    paintDelete();
  });

  return el('div', { class: 'card-actions' }, editBtn, testBtn, delBtn, status);
}

// ---- the page ------------------------------------------------------------

export function render(root, pageState) {
  const d = pageState.data;
  root.append(
    el('h1', { text: t('nav_backends') }),
    el('p', { class: 'lede', text: t('backends_lede') }),
  );
  if (!d) {
    root.append(skeleton(3));
    return;
  }

  deleteButtons = [];
  const admin = d.admin === true;
  const kinds = new Map();
  const specs = new Map();
  if (admin) {
    ensureConfig();
    for (const entry of (cfg.data && cfg.data.backends) || []) {
      if (!entry || !entry.spec || !entry.spec.name) continue;
      kinds.set(entry.spec.name, entry.kind);
      specs.set(entry.spec.name, entry.spec);
    }
  }

  if (notice.text) {
    const line = el('p', { class: 'status spaced', role: 'status', text: notice.text });
    line.classList.toggle('bad', notice.bad);
    root.append(line);
  }

  let firstInput = null;
  if (admin) {
    if (cfg.status !== 'ready' && cfg.message) {
      root.append(el('p', { class: 'dim spaced', text: cfg.message }));
    }
    if (cfg.status === 'ready') {
      const add = el('button', { type: 'button', class: 'primary', text: t('b_add') });
      add.addEventListener('click', openNew);
      const bar = el('div', { class: 'filters' }, add);
      if (cfg.data && cfg.data.path) bar.append(el('span', { class: 'dim mono', text: cfg.data.path }));
      root.append(bar);
      if (draft.open) {
        const panel = buildPanel();
        firstInput = panel.firstInput;
        root.append(panel.node);
      }
    }
  }

  const list = d.backends || [];
  if (!list.length) {
    root.append(el('p', { class: 'dim', text: t('b_empty') }));
  } else {
    const grid = el('div', { class: 'grid' });
    for (const b of list) {
      const models = modelsOn(d, b.name);
      const kind = kinds.get(b.name) || '';
      const spec = specs.get(b.name) || null;
      const chip = el('span', {
        class: 'chip' + (b.remote ? ' remote' : ''),
        text: b.remote ? t('b_remote') : t('b_local'),
      });
      const head = kind && admin
        ? el('div', { class: 'bar-head' },
          el('h3', { text: b.name }),
          el('div', { class: 'chips' },
            el('span', { class: 'chip', text: kindLabel(kind) }),
            chip))
        : el('div', { class: 'bar-head' }, el('h3', { text: b.name }), chip);
      const card = el('div', { class: 'card' }, head,
        el('dl', { class: 'kv' },
          el('dt', { text: t('b_models') }), el('dd', { text: String(models.length) }),
          el('dt', { text: t('b_budget') }), el('dd', { text: b.budget_mb ? fmtMB(b.used_mb || 0) + ' / ' + fmtMB(b.budget_mb) : t('b_nocap') })));

      if (b.budget_mb) {
        card.append(el('meter', { class: 'bar', min: '0', max: String(b.budget_mb), value: String(b.used_mb || 0) }));
      }
      if (!models.length) {
        card.append(el('p', { class: 'status bad', text: t('b_none') }));
      }
      if (admin && kind && spec) {
        card.append(cardActions(kind, spec, b.name));
      }
      grid.append(card);
    }
    root.append(grid);
  }

  if (draft.focus && firstInput) {
    firstInput.focus();
    draft.focus = false;
  }
}
