import { api, el, fmtBytes, fmtNum, skeleton, state as hub, toast } from '/ui/lib.js';
import { t } from '/ui/i18n.js';
import { icon } from '/ui/icons.js';

const kn = {
  stores: { status: 'idle', list: [], error: '', loading: false, triedKey: '' },
  selectedId: '',
  detail: { id: '', status: 'idle', data: null, error: '', triedKey: '' },
  detailSeq: 0,
  tab: 'search',
  searchQuery: '',
  searchTopK: '5',
  search: { status: 'idle', error: '', results: null, query: '' },
  askModel: '',
  askQuestion: '',
  askTopK: '5',
  askRerank: false,
  askRerankModel: '',
  askTopN: '5',
  ask: { status: 'idle', error: '', answer: '', citations: [], model: '' },
  clearing: '',
  ingest: null,
};

function redraw() {
  window.dispatchEvent(new Event('modelmux:redraw'));
}

function adminNow() {
  return Boolean(hub.data && hub.data.admin === true);
}

function reason(data, status) {
  if (data && data.error) {
    if (typeof data.error === 'string') return data.error;
    if (data.error.message) return data.error.message;
  }
  return t('s_fail_status', String(status));
}

function fmtWhen(iso) {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });
}

function stateModels() {
  return (hub.data && hub.data.models) || [];
}

function embeddingModels() {
  return stateModels().filter((m) => !m.disabled && Array.isArray(m.capabilities) && m.capabilities.includes('embedding'));
}

function chatModels() {
  return stateModels().filter((m) => !m.disabled && (!m.capabilities || m.capabilities.includes('chat')));
}

function rerankModels() {
  return stateModels().filter((m) => !m.disabled && Array.isArray(m.capabilities) && m.capabilities.includes('rerank'));
}

function ragConfig() {
  return (hub.config && hub.config.rag) || {};
}

function contentTypeFor(filename) {
  const lower = String(filename || '').toLowerCase();
  if (lower.endsWith('.md')) return 'text/markdown';
  if (lower.endsWith('.json')) return 'application/json';
  if (lower.endsWith('.csv')) return 'text/csv';
  return 'text/plain';
}

function bytesToBase64(bytes) {
  const parts = [];
  for (let i = 0; i < bytes.length; i += 0x8000) {
    const slice = bytes.subarray(i, i + 0x8000);
    parts.push(String.fromCharCode.apply(null, slice));
  }
  return btoa(parts.join(''));
}

function answerText(data) {
  const msg = data && data.choices && data.choices[0] && data.choices[0].message;
  if (!msg) return '';
  if (typeof msg.content === 'string') return msg.content;
  if (Array.isArray(msg.content)) {
    return msg.content
      .map((part) => (part && typeof part === 'object' ? (part.text || '') : String(part || '')))
      .join('');
  }
  return '';
}

// ---- stores & detail ------------------------------------------------------

function ensureStores() {
  if (!hub.data) return;
  if (!adminNow()) {
    kn.stores.status = 'forbidden';
    return;
  }
  if (kn.stores.loading) return;
  if (kn.stores.status === 'forbidden') {
    if (kn.stores.triedKey === hub.key) return;
    kn.stores.status = 'idle';
    kn.stores.triedKey = '';
  }
  if (kn.stores.status !== 'idle' && kn.stores.triedKey === hub.key) return;
  fetchStores();
}

async function fetchStores() {
  kn.stores.loading = true;
  kn.stores.triedKey = hub.key;
  kn.stores.status = 'loading';
  kn.stores.error = '';
  try {
    const res = await api('/hub/v1/rag/stores');
    if (res.status === 403) {
      kn.stores.status = 'forbidden';
      kn.stores.list = [];
    } else if (!res.ok) {
      const data = await res.json().catch(() => null);
      kn.stores.status = 'error';
      kn.stores.error = reason(data, res.status);
    } else {
      const data = await res.json();
      kn.stores.status = 'ready';
      kn.stores.list = Array.isArray(data.stores) ? data.stores : [];
      if (!kn.stores.list.some((s) => s.id === kn.selectedId)) {
        kn.selectedId = kn.stores.list[0] ? kn.stores.list[0].id : '';
        kn.detail = { id: '', status: 'idle', data: null, error: '', triedKey: '' };
        kn.search = { status: 'idle', error: '', results: null, query: '' };
        kn.ask = { status: 'idle', error: '', answer: '', citations: [], model: '' };
      }
    }
  } catch (err) {
    kn.stores.status = 'error';
    kn.stores.error = t('s_local_fail') + err.message;
  } finally {
    kn.stores.loading = false;
  }
  redraw();
}

function retryStores() {
  kn.stores.status = 'idle';
  kn.stores.triedKey = '';
  fetchStores();
  redraw();
}

async function loadDetail(id) {
  kn.detailSeq += 1;
  const seq = kn.detailSeq;
  kn.detail = { id, status: 'loading', data: null, error: '', triedKey: hub.key };
  try {
    const res = await api('/hub/v1/rag/stores/' + encodeURIComponent(id));
    if (seq !== kn.detailSeq) return;
    if (!res.ok) {
      const data = await res.json().catch(() => null);
      kn.detail.status = 'error';
      kn.detail.error = reason(data, res.status);
    } else {
      kn.detail.data = await res.json();
      kn.detail.status = 'ready';
    }
  } catch (err) {
    if (seq !== kn.detailSeq) return;
    kn.detail.status = 'error';
    kn.detail.error = t('s_local_fail') + err.message;
  }
  if (seq !== kn.detailSeq) return;
  redraw();
}

function ensureDetail() {
  if (!hub.data || !adminNow() || !kn.selectedId) return;
  if (kn.detail.status === 'loading') return;
  if (kn.detail.id !== kn.selectedId) { loadDetail(kn.selectedId); return; }
  if (kn.detail.status === 'idle') { loadDetail(kn.selectedId); return; }
  if (kn.detail.triedKey !== hub.key) { loadDetail(kn.selectedId); }
}

function selectStore(id) {
  if (kn.selectedId === id) return;
  kn.selectedId = id;
  kn.detail = { id: '', status: 'idle', data: null, error: '', triedKey: '' };
  kn.search = { status: 'idle', error: '', results: null, query: '' };
  kn.ask = { status: 'idle', error: '', answer: '', citations: [], model: '' };
  kn.clearing = '';
  redraw();
}

async function deleteStore(store) {
  try {
    const res = await api('/hub/v1/rag/stores/' + encodeURIComponent(store.id), { method: 'DELETE' });
    const data = await res.json().catch(() => null);
    if (!res.ok) {
      toast(reason(data, res.status), 'bad');
      return;
    }
    toast(t('b_deleted', store.name || store.id), 'ok');
    if (kn.selectedId === store.id) {
      kn.selectedId = '';
      kn.detail = { id: '', status: 'idle', data: null, error: '', triedKey: '' };
      kn.search = { status: 'idle', error: '', results: null, query: '' };
      kn.ask = { status: 'idle', error: '', answer: '', citations: [], model: '' };
    }
    kn.clearing = '';
    await fetchStores();
  } catch (err) {
    toast(t('s_local_fail') + err.message, 'bad');
  }
}

// ---- search & ask ---------------------------------------------------------

async function runSearch() {
  if (kn.search.status === 'loading' || !kn.selectedId) return;
  const q = kn.searchQuery.trim();
  if (!q) {
    kn.search = { status: 'error', error: t('kn_query_required'), results: null, query: '' };
    redraw();
    return;
  }
  kn.search = { status: 'loading', error: '', results: null, query: q };
  redraw();
  try {
    const res = await api('/v1/vector_stores/' + encodeURIComponent(kn.selectedId) + '/search', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ query: q, max_num_results: Number(kn.searchTopK) || 5 }),
    });
    const data = await res.json().catch(() => null);
    if (!res.ok) {
      kn.search.status = 'error';
      kn.search.error = reason(data, res.status);
    } else {
      kn.search.status = 'ready';
      kn.search.results = Array.isArray(data && data.data) ? data.data : [];
    }
  } catch (err) {
    kn.search.status = 'error';
    kn.search.error = t('s_local_fail') + err.message;
  }
  redraw();
}

async function runAsk() {
  if (kn.ask.status === 'loading' || !kn.selectedId) return;
  const q = kn.askQuestion.trim();
  if (!q) {
    kn.ask = { status: 'error', error: t('kn_question_required'), answer: '', citations: [], model: '' };
    redraw();
    return;
  }
  const model = kn.askModel || (chatModels()[0] && chatModels()[0].id) || '';
  if (!model) {
    kn.ask = { status: 'error', error: t('kn_no_chat_models'), answer: '', citations: [], model: '' };
    redraw();
    return;
  }
  const payload = {
    model,
    messages: [{ role: 'user', content: q }],
    stream: false,
    retrieval_config: { vector_store_id: kn.selectedId, top_k: Number(kn.askTopK) || 5 },
  };
  if (kn.askRerank) {
    if (!kn.askRerankModel) {
      kn.ask = { status: 'error', error: t('kn_no_rerank_models'), answer: '', citations: [], model: '' };
      redraw();
      return;
    }
    payload.rerank = {
      enabled: true,
      model: kn.askRerankModel,
      top_n: Math.max(1, Math.floor(Number(kn.askTopN) || 5)),
    };
  }
  kn.ask = { status: 'loading', error: '', answer: '', citations: [], model };
  redraw();
  try {
    const res = await api('/v1/rag/query', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = await res.json().catch(() => null);
    if (!res.ok) {
      kn.ask.status = 'error';
      kn.ask.error = reason(data, res.status);
    } else {
      const hidden = (data && data._hidden_params) || {};
      kn.ask.status = 'ready';
      kn.ask.answer = answerText(data);
      kn.ask.citations = Array.isArray(hidden.search_results) ? hidden.search_results : [];
    }
  } catch (err) {
    kn.ask.status = 'error';
    kn.ask.error = t('s_local_fail') + err.message;
  }
  redraw();
}

// ---- ingest dialog --------------------------------------------------------

function openIngest() {
  const em = embeddingModels();
  const rag = ragConfig();
  const preferred = rag.default_embedding_model && em.some((m) => m.id === rag.default_embedding_model)
    ? rag.default_embedding_model
    : (em[0] ? em[0].id : '');
  kn.ingest = {
    tab: 'file',
    file: null,
    pasteName: '',
    pasteText: '',
    storeChoice: kn.selectedId || '__new__',
    newName: '',
    model: preferred,
    chunkChars: '',
    chunkOverlap: '',
    error: '',
    sending: false,
  };
  redraw();
}

function closeIngest() {
  kn.ingest = null;
  redraw();
}

async function submitIngest() {
  const draft = kn.ingest;
  if (!draft || draft.sending) return;
  const fail = (msg) => {
    draft.error = msg;
    draft.sending = false;
    redraw();
  };
  const em = embeddingModels();
  if (!em.length) { fail(t('kn_no_embedding_models')); return; }
  if (!draft.model) { fail(t('kn_no_embedding_models')); return; }
  const isNew = draft.storeChoice === '__new__';
  if (!isNew && !kn.stores.list.some((s) => s.id === draft.storeChoice)) {
    fail(t('kn_empty'));
    return;
  }
  let filename = '';
  let contentType = 'text/plain';
  let bytes = null;
  const maxBytes = Number(ragConfig().max_file_bytes || 0);
  if (draft.tab === 'file') {
    if (!draft.file || !draft.file.name) { fail(t('kn_need_file')); return; }
    filename = draft.file.name;
    contentType = draft.file.type || contentTypeFor(filename);
    if (maxBytes > 0 && draft.file.size > maxBytes) { fail(t('kn_file_too_big')); return; }
    try {
      bytes = new Uint8Array(await draft.file.arrayBuffer());
    } catch (err) {
      fail(t('s_local_fail') + err.message);
      return;
    }
  } else {
    filename = draft.pasteName.trim();
    if (!filename || !draft.pasteText.trim()) { fail(t('kn_need_file')); return; }
    contentType = contentTypeFor(filename);
    bytes = new TextEncoder().encode(draft.pasteText);
    if (maxBytes > 0 && bytes.length > maxBytes) { fail(t('kn_file_too_big')); return; }
  }
  let chunkChars = 0;
  let chunkOverlap = 0;
  if (String(draft.chunkChars).trim() !== '') {
    const n = Number(draft.chunkChars);
    if (!Number.isFinite(n) || n < 0 || Math.floor(n) !== n) {
      fail(t('s_invalid_int', t('kn_chunk_chars')));
      return;
    }
    chunkChars = n;
  }
  if (String(draft.chunkOverlap).trim() !== '') {
    const n = Number(draft.chunkOverlap);
    if (!Number.isFinite(n) || n < 0 || Math.floor(n) !== n) {
      fail(t('s_invalid_int', t('kn_chunk_overlap')));
      return;
    }
    chunkOverlap = n;
  }
  const ingestOptions = {
    vector_store: isNew ? {} : { vector_store_id: draft.storeChoice },
    embedding: { model: draft.model },
  };
  if (isNew && draft.newName.trim()) ingestOptions.name = draft.newName.trim();
  if (chunkChars > 0) ingestOptions.chunk_chars = chunkChars;
  if (chunkOverlap > 0) ingestOptions.chunk_overlap_chars = chunkOverlap;
  const body = {
    file: { filename, content: bytesToBase64(bytes), content_type: contentType },
    ingest_options: ingestOptions,
  };
  draft.sending = true;
  draft.error = '';
  redraw();
  try {
    const res = await api('/v1/rag/ingest', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
    const data = await res.json().catch(() => null);
    if (!res.ok) {
      draft.sending = false;
      draft.error = reason(data, res.status);
      redraw();
      return;
    }
    const newStoreId = (data && data.vector_store_id) || (!isNew ? draft.storeChoice : '') || kn.selectedId;
    kn.ingest = null;
    toast(t('kn_ingest_ok'), 'ok');
    if (newStoreId) {
      kn.selectedId = newStoreId;
      kn.detail = { id: '', status: 'idle', data: null, error: '', triedKey: '' };
    }
    kn.stores.status = 'idle';
    kn.stores.triedKey = '';
    await fetchStores();
  } catch (err) {
    draft.sending = false;
    draft.error = t('s_local_fail') + err.message;
    redraw();
  }
}

// ---- render helpers -------------------------------------------------------

function buildStoresCard() {
  const card = el('section', { class: 'card kn-card' });
  const addBtn = el('button', {
    type: 'button',
    class: 'primary sm',
    onclick: openIngest,
  }, icon('plus', 'ico-xs'), el('span', { text: t('kn_add') }));
  card.append(el('div', { class: 'bar-head' },
    el('h3', { text: t('kn_stores_title') }),
    addBtn));

  if (kn.stores.status === 'forbidden') {
    card.append(el('p', { class: 'settings-note', role: 'note', text: t('s_readonly_note') }));
    return card;
  }
  if (kn.stores.status === 'idle' || kn.stores.status === 'loading') {
    card.append(skeleton(3));
    return card;
  }
  if (kn.stores.status === 'error') {
    card.append(el('div', { class: 'kn-error-banner', role: 'alert' },
      icon('alert', 'ico-sm'),
      el('span', { text: kn.stores.error }),
      el('button', { type: 'button', class: 'ghost sm', text: t('kn_retry'), onclick: retryStores })));
    return card;
  }
  if (!kn.stores.list.length) {
    card.append(el('div', { class: 'empty-state compact-empty' },
      icon('book'),
      el('p', { text: t('kn_empty') }),
      el('button', { type: 'button', class: 'primary', onclick: openIngest },
        icon('plus', 'ico-sm'),
        el('span', { text: t('kn_empty_cta') }))));
    return card;
  }

  const list = el('div', { class: 'kn-store-list' });
  for (const s of kn.stores.list) {
    const active = s.id === kn.selectedId;
    const armed = kn.clearing === s.id;
    const main = el('div', {
      class: 'kn-store-main',
      role: 'button',
      tabindex: '0',
      'aria-pressed': active ? 'true' : 'false',
      onclick: () => selectStore(s.id),
      onkeydown: (ev) => {
        if (ev.key === 'Enter' || ev.key === ' ') {
          ev.preventDefault();
          selectStore(s.id);
        }
      },
    },
      el('div', { class: 'kn-store-top' },
        el('strong', { class: 'kn-store-name', text: s.name || '—' }),
        el('span', { class: 'kn-store-updated mono', text: fmtWhen(s.updated_at) })),
      el('div', { class: 'kn-store-id mono', text: s.id || '' }),
      el('div', { class: 'chips' },
        el('span', { class: 'chip', text: s.embedding_model || '—' }),
        el('span', { class: 'chip', text: fmtNum(s.files || 0) + ' files' }),
        el('span', { class: 'chip', text: fmtNum(s.chunks || 0) + ' chunks' }),
        s.bytes ? el('span', { class: 'chip', text: fmtBytes(s.bytes) }) : null));

    const delBtn = el('button', {
      type: 'button',
      class: armed ? 'danger sm' : 'ghost sm',
      onclick: async () => {
        if (kn.clearing !== s.id) {
          kn.clearing = s.id;
          redraw();
          return;
        }
        await deleteStore(s);
      },
    }, icon('trash', 'ico-xs'), el('span', { text: armed ? t('kn_delete_confirm') : t('kn_delete_store') }));

    list.append(el('div', { class: 'kn-store' + (active ? ' is-active' : '') },
      main,
      el('div', { class: 'kn-store-actions' }, delBtn)));
  }
  card.append(list);

  // Selected store files
  const filesBox = el('div', { class: 'kn-files' });
  filesBox.append(el('div', { class: 'kn-files-head' },
    el('strong', { text: t('kn_files_title') })));
  if (kn.detail.status === 'idle' || kn.detail.status === 'loading') {
    filesBox.append(skeleton(2));
  } else if (kn.detail.status === 'error') {
    filesBox.append(el('div', { class: 'kn-error-banner', role: 'alert' },
      icon('alert', 'ico-sm'),
      el('span', { text: kn.detail.error }),
      el('button', {
        type: 'button',
        class: 'ghost sm',
        text: t('kn_retry'),
        onclick: () => {
          loadDetail(kn.selectedId);
          redraw();
        },
      })));
  } else {
    const meta = kn.detail.data || {};
    const files = Array.isArray(meta.files) ? meta.files : [];
    if (!files.length) {
      filesBox.append(el('p', { class: 'dim', text: t('kn_no_files') }));
    } else {
      const fileList = el('div', { class: 'kn-file-list' });
      for (const f of files) {
        fileList.append(el('div', { class: 'kn-file-row' },
          el('span', { class: 'kn-file-name', text: f.filename || f.id || '—' }),
          el('span', { class: 'chip', text: fmtNum(f.chunks || 0) + ' chunks' }),
          el('span', { class: 'chip', text: fmtBytes(f.bytes) }),
          el('span', { class: 'chip mono', text: fmtWhen(f.created_at) })));
      }
      filesBox.append(fileList);
    }
  }
  card.append(filesBox);
  return card;
}

function buildSearchPanel(hasStore) {
  const queryInput = el('input', {
    type: 'search',
    value: kn.searchQuery,
    placeholder: t('kn_search'),
    'aria-label': t('kn_search'),
    disabled: !hasStore,
    autocomplete: 'off',
  });
  queryInput.addEventListener('input', () => { kn.searchQuery = queryInput.value; });
  queryInput.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') {
      ev.preventDefault();
      runSearch();
    }
  });
  const topSel = el('select', { 'aria-label': t('kn_top_k'), disabled: !hasStore });
  for (const n of ['3', '5', '10']) topSel.append(el('option', { value: n, text: n }));
  topSel.value = kn.searchTopK;
  topSel.addEventListener('change', () => { kn.searchTopK = topSel.value; });
  const loading = kn.search.status === 'loading';
  const btn = el('button', {
    type: 'button',
    class: 'primary',
    disabled: !hasStore || loading,
    onclick: runSearch,
  }, loading ? el('span', { class: 'spin' }) : icon('search', 'ico-sm'),
    el('span', { text: loading ? t('kn_searching') : t('kn_search') }));

  const panel = el('div', { class: 'kn-panel' },
    el('div', { class: 'kn-form-row' },
      el('label', { class: 'field' }, el('span', { text: t('kn_search') }), queryInput),
      el('label', { class: 'field' }, el('span', { text: t('kn_top_k') }), topSel),
      el('div', { class: 'form-actions kn-row-action' }, btn)));

  if (loading) {
    panel.append(el('p', { class: 'status' }, el('span', { class: 'spin' }), el('span', { text: t('kn_searching') })));
  } else if (kn.search.status === 'error') {
    panel.append(el('p', { class: 'status bad', role: 'status', text: kn.search.error }));
  } else if (kn.search.status === 'ready') {
    const results = kn.search.results || [];
    if (!results.length) {
      panel.append(el('p', { class: 'dim', text: t('kn_search_empty') }));
    } else {
      panel.append(el('div', { class: 'dim kn-results-count', text: t('kn_results', String(results.length)) }));
      const list = el('div', { class: 'kn-results' });
      results.forEach((r, idx) => {
        const excerpt = (r.content || [])
          .map((c) => (c && c.text) || '')
          .filter(Boolean)
          .join('\n');
        const score = Number(r.score || 0);
        const clamped = Math.max(0, Math.min(1, Number.isFinite(score) ? score : 0));
        list.append(el('div', { class: 'kn-result' },
          el('div', { class: 'kn-result-head' },
            el('span', { class: 'kn-rank', text: '#' + (idx + 1) }),
            el('span', { class: 'chip', text: r.filename || r.file_id || '—' }),
            el('span', { class: 'kn-score mono', text: score.toFixed(3) })),
          el('meter', { class: 'bar kn-score-bar', min: '0', max: '1', value: clamped.toFixed(3) }),
          el('p', { class: 'kn-excerpt', text: excerpt || '—' })));
      });
      panel.append(list);
    }
  }
  return panel;
}

function buildAskPanel(hasStore) {
  const models = chatModels();
  if (!kn.askModel || !models.some((m) => m.id === kn.askModel)) {
    kn.askModel = models[0] ? models[0].id : '';
  }
  const rmodels = rerankModels();
  if (!kn.askRerankModel || !rmodels.some((m) => m.id === kn.askRerankModel)) {
    kn.askRerankModel = rmodels[0] ? rmodels[0].id : '';
  }

  const modelSel = el('select', { disabled: !hasStore || !models.length, 'aria-label': t('kn_model') });
  for (const m of models) {
    modelSel.append(el('option', { value: m.id, text: m.id + ' (' + m.backend + ')' }));
  }
  modelSel.value = kn.askModel;
  modelSel.addEventListener('change', () => { kn.askModel = modelSel.value; });

  const questionInput = el('textarea', {
    rows: '3',
    placeholder: t('kn_question'),
    'aria-label': t('kn_question'),
    disabled: !hasStore,
  });
  questionInput.value = kn.askQuestion;
  questionInput.addEventListener('input', () => { kn.askQuestion = questionInput.value; });

  const topSel = el('select', { 'aria-label': t('kn_top_k'), disabled: !hasStore });
  for (const n of ['3', '5', '10']) topSel.append(el('option', { value: n, text: n }));
  topSel.value = kn.askTopK;
  topSel.addEventListener('change', () => { kn.askTopK = topSel.value; });

  const rerankBox = el('input', {
    type: 'checkbox',
    disabled: !hasStore || !rmodels.length,
  });
  rerankBox.checked = kn.askRerank;
  rerankBox.addEventListener('change', () => {
    kn.askRerank = rerankBox.checked;
    redraw();
  });

  const rerankSel = el('select', {
    'aria-label': t('kn_rerank'),
    disabled: !hasStore || !kn.askRerank || !rmodels.length,
  });
  for (const m of rmodels) {
    rerankSel.append(el('option', { value: m.id, text: m.id + ' (' + m.backend + ')' }));
  }
  rerankSel.value = kn.askRerankModel;
  rerankSel.addEventListener('change', () => { kn.askRerankModel = rerankSel.value; });

  const topNInput = el('input', {
    type: 'number',
    min: '1',
    step: '1',
    value: kn.askTopN,
    placeholder: '5',
    'aria-label': t('kn_top_n'),
    disabled: !hasStore || !kn.askRerank,
  });
  topNInput.addEventListener('input', () => { kn.askTopN = topNInput.value; });

  const loading = kn.ask.status === 'loading';
  const askBtn = el('button', {
    type: 'button',
    class: 'primary',
    disabled: !hasStore || !models.length || loading,
    onclick: runAsk,
  }, loading ? el('span', { class: 'spin' }) : icon('arrowRight', 'ico-sm'),
    el('span', { text: loading ? t('kn_asking') : t('kn_ask') }));

  const panel = el('div', { class: 'kn-panel' });
  if (!models.length) panel.append(el('p', { class: 'dim', text: t('kn_no_chat_models') }));
  panel.append(
    el('div', { class: 'kn-form-row' },
      el('label', { class: 'field' }, el('span', { text: t('kn_model') }), modelSel),
      el('label', { class: 'field' }, el('span', { text: t('kn_top_k') }), topSel)),
    el('label', { class: 'field' },
      el('span', { text: t('kn_question') }),
      questionInput),
    el('div', { class: 'kn-form-row' },
      el('label', { class: 'field check kn-inline-check' }, rerankBox, el('span', { text: t('kn_rerank') })),
      el('label', { class: 'field' }, el('span', { text: t('kn_model') }), rerankSel),
      el('label', { class: 'field' }, el('span', { text: t('kn_top_n') }), topNInput)),
    el('div', { class: 'kn-ask-row' }, askBtn));
  if (!rmodels.length) panel.append(el('p', { class: 'field-hint', text: t('kn_no_rerank_models') }));

  if (loading) {
    panel.append(el('p', { class: 'status' }, el('span', { class: 'spin' }), el('span', { text: t('kn_asking') })));
  } else if (kn.ask.status === 'error') {
    panel.append(el('p', { class: 'status bad', role: 'status', text: kn.ask.error }));
  } else if (kn.ask.status === 'ready') {
    const block = el('div', { class: 'kn-answer-block' },
      el('strong', { text: t('kn_answer') }),
      el('div', { class: 'kn-answer-text', text: kn.ask.answer || '—' }));
    if (kn.ask.citations && kn.ask.citations.length) {
      block.append(el('strong', { text: t('kn_citations') }));
      const cites = el('div', { class: 'kn-cite-list' });
      for (const c of kn.ask.citations) {
        const score = Number(c.score || 0);
        cites.append(el('div', { class: 'kn-cite' },
          el('div', { class: 'kn-cite-head' },
            el('span', { class: 'chip', text: c.filename || c.file_id || '—' }),
            el('span', { class: 'kn-score mono', text: Number.isFinite(score) ? score.toFixed(3) : '—' })),
          el('p', { class: 'kn-excerpt', text: c.text || '—' })));
      }
      block.append(cites);
    }
    panel.append(block);
  }
  return panel;
}

function buildRightCard() {
  const hasStore = Boolean(kn.selectedId);
  const card = el('section', { class: 'card kn-card' });
  const tabSearch = el('button', {
    type: 'button',
    'aria-pressed': kn.tab === 'search' ? 'true' : 'false',
    text: t('kn_search_tab'),
    onclick: () => { kn.tab = 'search'; redraw(); },
  });
  const tabAsk = el('button', {
    type: 'button',
    'aria-pressed': kn.tab === 'ask' ? 'true' : 'false',
    text: t('kn_ask_tab'),
    onclick: () => { kn.tab = 'ask'; redraw(); },
  });
  card.append(el('div', { class: 'bar-head kn-head-wrap' },
    el('h3', { text: t('kn_search_ask_title') }),
    el('div', { class: 'seg-pills', role: 'group' }, tabSearch, tabAsk)));
  if (!hasStore) {
    card.append(el('p', { class: 'dim', text: t('kn_empty') }));
    return card;
  }
  card.append(kn.tab === 'ask' ? buildAskPanel(hasStore) : buildSearchPanel(hasStore));
  return card;
}

function buildIngestModal() {
  const draft = kn.ingest;
  if (!draft) return null;
  const em = embeddingModels();
  if (!draft.model || !em.some((m) => m.id === draft.model)) {
    draft.model = em[0] ? em[0].id : '';
  }
  const rag = ragConfig();
  const isNew = draft.storeChoice === '__new__';
  const dlg = el('dialog', { class: 'modal kn-ingest-modal', 'aria-labelledby': 'kn-ingest-title' });
  dlg.addEventListener('cancel', (ev) => {
    ev.preventDefault();
    closeIngest();
  });
  dlg.addEventListener('click', (ev) => {
    if (ev.target === dlg) closeIngest();
  });

  const tabBar = el('div', { class: 'seg-pills kn-modal-tabs', role: 'group' },
    el('button', {
      type: 'button',
      'aria-pressed': draft.tab === 'file' ? 'true' : 'false',
      text: t('kn_ingest_file'),
      onclick: () => { draft.tab = 'file'; draft.error = ''; redraw(); },
    }),
    el('button', {
      type: 'button',
      'aria-pressed': draft.tab === 'paste' ? 'true' : 'false',
      text: t('kn_ingest_paste'),
      onclick: () => { draft.tab = 'paste'; draft.error = ''; redraw(); },
    }));

  const bodyKids = [tabBar];
  if (draft.tab === 'file') {
    const fileInput = el('input', {
      type: 'file',
      accept: '.txt,.md,.json,.csv,.log,.text',
      disabled: draft.sending,
      'aria-label': t('kn_ingest_file'),
    });
    const picked = el('span', { class: 'kn-file-hint mono', text: draft.file ? draft.file.name : '' });
    fileInput.addEventListener('change', () => {
      draft.file = fileInput.files && fileInput.files[0] ? fileInput.files[0] : null;
      picked.textContent = draft.file ? draft.file.name : '';
    });
    bodyKids.push(el('label', { class: 'field' },
      el('span', { text: t('kn_ingest_file') }),
      fileInput,
      picked));
  } else {
    const nameInput = el('input', {
      type: 'text',
      value: draft.pasteName,
      placeholder: 'notes.md',
      autocomplete: 'off',
      spellcheck: 'false',
      disabled: draft.sending,
      'data-field': 'paste_name',
    });
    nameInput.addEventListener('input', () => { draft.pasteName = nameInput.value; });
    const textInput = el('textarea', {
      rows: '5',
      disabled: draft.sending,
      'aria-label': t('kn_ingest_paste'),
    });
    textInput.value = draft.pasteText;
    textInput.addEventListener('input', () => { draft.pasteText = textInput.value; });
    bodyKids.push(
      el('label', { class: 'field' }, el('span', { text: 'filename' }), nameInput),
      el('label', { class: 'field' }, el('span', { text: t('kn_ingest_paste') }), textInput));
  }

  const storeSel = el('select', { disabled: draft.sending });
  storeSel.append(el('option', { value: '__new__', text: t('kn_store_new') }));
  for (const s of kn.stores.list) {
    storeSel.append(el('option', { value: s.id, text: (s.name || s.id) + ' · ' + s.id }));
  }
  storeSel.value = isNew ? '__new__' : draft.storeChoice;
  storeSel.addEventListener('change', () => {
    draft.storeChoice = storeSel.value;
    draft.error = '';
    redraw();
  });

  const gridKids = [
    el('label', { class: 'field' }, el('span', { text: t('kn_store') }), storeSel),
  ];
  if (isNew) {
    const newNameInput = el('input', {
      type: 'text',
      value: draft.newName,
      placeholder: t('kn_store_name'),
      autocomplete: 'off',
      spellcheck: 'false',
      disabled: draft.sending,
      'data-field': 'store_name',
    });
    newNameInput.addEventListener('input', () => { draft.newName = newNameInput.value; });
    gridKids.push(el('label', { class: 'field' }, el('span', { text: t('kn_store_name') }), newNameInput));
  }

  const modelSel = el('select', {
    disabled: draft.sending || !em.length,
    'aria-label': t('kn_embedding_model'),
  });
  for (const m of em) {
    modelSel.append(el('option', { value: m.id, text: m.id + ' (' + m.backend + ')' }));
  }
  modelSel.value = draft.model;
  modelSel.addEventListener('change', () => { draft.model = modelSel.value; });
  gridKids.push(el('label', { class: 'field' }, el('span', { text: t('kn_embedding_model') }), modelSel));

  const chunkInput = el('input', {
    type: 'number',
    min: '0',
    step: '1',
    value: draft.chunkChars,
    placeholder: String(rag.chunk_chars || 2000),
    disabled: draft.sending,
    'data-field': 'chunk_chars',
  });
  chunkInput.addEventListener('input', () => { draft.chunkChars = chunkInput.value; });
  const overlapInput = el('input', {
    type: 'number',
    min: '0',
    step: '1',
    value: draft.chunkOverlap,
    placeholder: String(rag.chunk_overlap_chars || 200),
    disabled: draft.sending,
    'data-field': 'chunk_overlap_chars',
  });
  overlapInput.addEventListener('input', () => { draft.chunkOverlap = overlapInput.value; });
  gridKids.push(
    el('label', { class: 'field' }, el('span', { text: t('kn_chunk_chars') }), chunkInput),
    el('label', { class: 'field' }, el('span', { text: t('kn_chunk_overlap') }), overlapInput));

  if (!em.length) bodyKids.push(el('p', { class: 'status bad', text: t('kn_no_embedding_models') }));
  bodyKids.push(el('div', { class: 'form-grid' }, gridKids));
  if (draft.error) bodyKids.push(el('p', { class: 'status bad', role: 'status', text: draft.error }));

  const submitBtn = el('button', {
    type: 'button',
    class: 'primary',
    disabled: draft.sending || !em.length,
    onclick: submitIngest,
  });
  if (draft.sending) submitBtn.append(el('span', { class: 'spin' }));
  submitBtn.append(el('span', { text: t('kn_add') }));

  dlg.append(
    el('div', { class: 'modal-head' },
      el('strong', { id: 'kn-ingest-title', text: t('kn_ingest_title') }),
      el('button', {
        type: 'button',
        class: 'icon-btn',
        'aria-label': t('close'),
        onclick: closeIngest,
      }, icon('close', 'ico-sm'))),
    el('div', { class: 'modal-body' }, bodyKids),
    el('div', { class: 'modal-foot' },
      el('button', { type: 'button', class: 'ghost', text: t('s_cancel'), onclick: closeIngest }),
      submitBtn));
  return dlg;
}

export function render(root, pageState) {
  const d = pageState.data;
  const admin = Boolean(d && d.admin === true);
  ensureStores();
  ensureDetail();

  const headActions = el('div', { class: 'page-head-actions' });
  if (admin) {
    headActions.append(el('button', {
      type: 'button',
      class: 'primary',
      onclick: openIngest,
    }, icon('plus', 'ico-sm'), el('span', { text: t('kn_add') })));
  }
  root.append(
    el('div', { class: 'page-head' },
      el('div', { class: 'page-head-text' },
        el('h1', { text: t('kn_title') }),
        el('p', { class: 'lede', text: t('kn_lede') })),
      headActions.childNodes.length ? headActions : null));

  if (!d) {
    root.append(skeleton(5));
    return;
  }
  if (!admin) {
    root.append(el('p', { class: 'settings-note', role: 'note', text: t('s_readonly_note') }));
    return;
  }

  root.append(el('div', { class: 'kn-grid' }, buildStoresCard(), buildRightCard()));

  if (kn.ingest) {
    const dlg = buildIngestModal();
    if (dlg) {
      root.append(dlg);
      if (!dlg.open) dlg.showModal();
    }
  }
}
