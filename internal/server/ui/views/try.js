import { api, backendKind, consumeIntent, copyText, el, skeleton, toast } from '/ui/lib.js';
import { t } from '/ui/i18n.js';
import { loadSlot, modelChip, patchStatus } from '/ui/status.js';
import { brandLabel, brandTile, icon, inferBrand } from '/ui/icons.js';

// draft survives a redraw: a poll that rebuilds this page must not take a
// prompt that was half typed, or the answer on screen, with it.
const draft = { model: '', prompt: '', answer: '', status: '', bad: false, ok: false, stream: true };

function refusal(status) {
  const text = t('err_' + status);
  return text === 'err_' + status ? t('try_default', String(status)) : text;
}

function chatModels(models) {
  return (models || []).filter((m) => !m.capabilities || m.capabilities.includes('chat'));
}

async function readStreamResponse(res, onToken) {
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buf = '';
  let text = '';
  while (true) {
    const { value, done } = await reader.read();
    if (done) break;
    buf += decoder.decode(value, { stream: true });
    let idx;
    while ((idx = buf.indexOf('\n')) !== -1) {
      const line = buf.slice(0, idx).trim();
      buf = buf.slice(idx + 1);
      if (!line.startsWith('data:')) continue;
      const payload = line.slice(5).trim();
      if (!payload || payload === '[DONE]') continue;
      try {
        const parsed = JSON.parse(payload);
        if (parsed.error && parsed.error.message) {
          throw new Error(parsed.error.message);
        }
        const delta = parsed.choices && parsed.choices[0] && parsed.choices[0].delta;
        const piece = (delta && (delta.content || delta.reasoning_content)) || '';
        if (piece) {
          text += piece;
          onToken(text);
        }
      } catch (err) {
        if (err instanceof SyntaxError) continue;
        throw err;
      }
    }
  }
  return text;
}

export function render(root, state) {
  const d = state.data;
  const intent = consumeIntent('try-model');
  if (intent && intent.model) {
    draft.model = intent.model;
  }

  root.append(
    el('div', { class: 'page-head' },
      el('div', { class: 'page-head-text' },
        el('h1', { text: t('nav_try') }),
        el('p', { class: 'lede', text: t('try_lede') }))),
  );
  if (!d) {
    root.append(skeleton(4));
    return;
  }

  const chat = chatModels(d.models);
  const known = chat.some((m) => m.id === draft.model);
  const smallest = [...chat].sort(
    (a, b) => (a.size_bytes || Number.MAX_SAFE_INTEGER) - (b.size_bytes || Number.MAX_SAFE_INTEGER),
  )[0];
  const fallback = chat.find((m) => m.loaded) || smallest;
  let selectedId = known ? draft.model : (fallback ? fallback.id : '');
  draft.model = selectedId;

  function modelMeta(m) {
    const kind = backendKind(m.backend);
    const brand = inferBrand(m.id, kind, m.remote);
    const vendor = brandLabel(brand);
    const source = vendor && vendor.toLowerCase() !== String(m.backend || '').toLowerCase()
      ? vendor + ' / ' + m.backend
      : m.backend;
    return { brand, source };
  }

  function buildPickerContent(m) {
    if (!m) {
      return el('span', { class: 'model-picker-row' },
        el('span', { class: 'model-picker-meta', text: t('try_no_chat') }));
    }
    const { brand, source } = modelMeta(m);
    return el('span', { class: 'model-picker-row' },
      brandTile(brand, 'sm'),
      el('span', { class: 'model-picker-text' },
        el('span', { class: 'model-picker-id', text: m.id }),
        el('span', { class: 'model-picker-meta', text: source })),
      modelChip(m));
  }

  const pickerBtn = el('button', {
    type: 'button',
    class: 'model-picker-btn',
    'aria-label': t('col_model'),
    'aria-haspopup': 'listbox',
    'aria-expanded': 'false',
    disabled: !chat.length,
  });
  const pickerMenu = el('div', {
    class: 'model-picker-menu',
    role: 'listbox',
    'aria-label': t('col_model'),
    hidden: true,
  });
  const select = el('div', { class: 'studio-model model-picker' }, pickerBtn, pickerMenu);

  // What the chosen model is doing: the load it is in, or why it would not start.
  const loading = loadSlot(selectedId);

  const optionEls = [];
  let activeIdx = -1;

  function closeMenu() {
    pickerMenu.hidden = true;
    pickerBtn.setAttribute('aria-expanded', 'false');
    activeIdx = -1;
    for (const opt of optionEls) opt.classList.remove('is-active');
  }

  function setActive(idx) {
    if (!optionEls.length) return;
    activeIdx = (idx + optionEls.length) % optionEls.length;
    optionEls.forEach((opt, i) => opt.classList.toggle('is-active', i === activeIdx));
    optionEls[activeIdx].scrollIntoView({ block: 'nearest' });
  }

  function openMenu() {
    if (!chat.length) return;
    pickerMenu.hidden = false;
    pickerBtn.setAttribute('aria-expanded', 'true');
    const cur = chat.findIndex((m) => m.id === selectedId);
    setActive(cur >= 0 ? cur : 0);
  }

  function renderSelected() {
    const cur = chat.find((m) => m.id === selectedId);
    pickerBtn.replaceChildren(
      buildPickerContent(cur),
      icon('chevronDown', 'ico-sm model-picker-caret'),
    );
    loading.dataset.loadSlot = selectedId;
    patchStatus();
    optionEls.forEach((opt, i) => {
      opt.setAttribute('aria-selected', chat[i].id === selectedId ? 'true' : 'false');
    });
  }

  function pickModel(id) {
    selectedId = id;
    draft.model = id;
    renderSelected();
    closeMenu();
    pickerBtn.focus();
  }

  for (let i = 0; i < chat.length; i += 1) {
    const m = chat[i];
    const opt = el('button', {
      type: 'button',
      role: 'option',
      class: 'model-picker-opt',
      'aria-selected': m.id === selectedId ? 'true' : 'false',
      onclick: () => pickModel(m.id),
    }, buildPickerContent(m));
    optionEls.push(opt);
    pickerMenu.append(opt);
  }
  renderSelected();

  pickerBtn.addEventListener('click', () => {
    if (pickerMenu.hidden) openMenu();
    else closeMenu();
  });

  select.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape' && !pickerMenu.hidden) {
      ev.preventDefault();
      closeMenu();
      pickerBtn.focus();
    } else if (ev.key === 'ArrowDown') {
      ev.preventDefault();
      if (pickerMenu.hidden) openMenu();
      else setActive(activeIdx + 1);
    } else if (ev.key === 'ArrowUp') {
      ev.preventDefault();
      if (pickerMenu.hidden) openMenu();
      else setActive(activeIdx - 1);
    } else if ((ev.key === 'Enter' || ev.key === ' ') && !pickerMenu.hidden && activeIdx >= 0) {
      ev.preventDefault();
      pickModel(chat[activeIdx].id);
    }
  });

  document.addEventListener('pointerdown', (ev) => {
    if (!select.isConnected || pickerMenu.hidden) return;
    if (!select.contains(ev.target)) closeMenu();
  });

  const streamBox = el('input', { type: 'checkbox' });
  streamBox.checked = draft.stream;
  streamBox.addEventListener('change', () => {
    draft.stream = streamBox.checked;
  });

  const prompt = el('textarea', { placeholder: t('try_prompt'), 'aria-label': t('try_prompt_label'), rows: '3' });
  prompt.value = draft.prompt;

  const send = el('button', { class: 'primary', type: 'button' }, icon('try', 'ico-sm'), el('span', { text: t('try_send') }));
  const answer = el('pre', {
    class: 'answer' + (draft.answer ? '' : ' empty'),
    text: draft.answer || t('try_empty_answer'),
  });
  const copyAns = el('button', { type: 'button', class: 'ghost', disabled: !draft.answer },
    icon('copy', 'ico-sm'),
    el('span', { text: t('try_copy') }));

  const idle = chat.length ? t('try_not_sent') : t('try_no_chat');
  const status = el('p', {
    class: 'status' + (draft.bad ? ' bad' : draft.ok ? ' ok' : ''),
    text: draft.status || idle,
  });
  if (!chat.length) send.disabled = true;

  function settle() {
    if (!status.isConnected) window.dispatchEvent(new Event('modelmux:redraw'));
  }

  prompt.addEventListener('input', () => {
    draft.prompt = prompt.value;
  });
  copyAns.addEventListener('click', async () => {
    if (!draft.answer) return;
    const ok = await copyText(draft.answer, answer);
    copyAns.replaceChildren(icon('check', 'ico-sm'), el('span', { text: ok ? t('copied') : t('copy_hint') }));
    toast(ok ? t('copied') : t('copy_hint'), ok ? 'ok' : '');
    setTimeout(() => {
      copyAns.replaceChildren(icon('copy', 'ico-sm'), el('span', { text: t('try_copy') }));
    }, 1600);
  });

  async function runRequest() {
    if (send.disabled || !selectedId) return;
    send.disabled = true;
    send.replaceChildren(el('span', { class: 'spin' }), el('span', { text: t('try_sending') }));
    status.className = 'status';
    status.textContent = t('try_waiting');
    answer.className = 'answer empty';
    answer.textContent = t('try_waiting');
    copyAns.disabled = true;
    draft.model = selectedId;
    draft.prompt = prompt.value;
    draft.answer = '';
    draft.bad = false;
    draft.ok = false;
    draft.status = t('try_waiting');

    const started = performance.now();
    // Refresh in-flight console indicator shortly after dispatch.
    const bumpTimer = setTimeout(() => window.dispatchEvent(new Event('modelmux:console-bump')), 250);
    window.dispatchEvent(new Event('modelmux:watch'));
    try {
      const res = await api('/v1/chat/completions', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          model: selectedId,
          stream: draft.stream,
          messages: [{ role: 'user', content: prompt.value || 'say ok' }],
        }),
      });
      if (!res.ok) {
        const raw = await res.text();
        let detail = '';
        try {
          detail = JSON.parse(raw).error.message || '';
        } catch (err) {
          detail = raw.slice(0, 200);
        }
        status.className = 'status bad';
        status.textContent = res.status === 400 && detail ? detail : refusal(res.status) + (detail ? ' — ' + detail : '');
        answer.className = 'answer empty';
        answer.textContent = t('try_empty_answer');
        draft.bad = true;
        draft.status = status.textContent;
        settle();
        return;
      }

      const ct = res.headers.get('Content-Type') || '';
      const backendName = res.headers.get('X-Modelmux-Backend') || t('try_unknown');
      if (ct.includes('text/event-stream') && res.body) {
        const full = await readStreamResponse(res, (partial) => {
          answer.className = 'answer';
          answer.textContent = partial;
          status.textContent = t('try_streaming');
          draft.status = status.textContent;
          draft.answer = partial;
        });
        answer.className = 'answer' + (full ? '' : ' empty');
        answer.textContent = full || t('try_empty_answer');
        draft.answer = full;
      } else {
        const data = await res.json();
        const message = data.choices && data.choices[0] && data.choices[0].message;
        const text = message ? message.content : JSON.stringify(data, null, 2);
        answer.className = 'answer';
        answer.textContent = text;
        draft.answer = text;
      }

      const ms = Math.round(performance.now() - started);
      status.className = 'status ok';
      status.textContent = t('try_answered', backendName, String(ms));
      copyAns.disabled = !draft.answer;
      draft.bad = false;
      draft.ok = true;
      draft.status = status.textContent;
      settle();
    } catch (err) {
      status.className = 'status bad';
      status.textContent = t('try_local_fail') + err.message;
      draft.bad = true;
      draft.status = status.textContent;
      settle();
    } finally {
      clearTimeout(bumpTimer);
      send.disabled = !chat.length;
      send.replaceChildren(icon('try', 'ico-sm'), el('span', { text: t('try_send') }));
      window.dispatchEvent(new Event('modelmux:console-bump'));
    }
  }

  send.addEventListener('click', runRequest);
  prompt.addEventListener('keydown', (ev) => {
    if ((ev.ctrlKey || ev.metaKey) && ev.key === 'Enter') {
      ev.preventDefault();
      runRequest();
    }
  });

  root.append(el('div', { class: 'card studio-card' },
    el('div', { class: 'studio-bar' },
      select,
      el('div', { class: 'studio-controls' },
        el('label', { class: 'stream-toggle' }, streamBox, el('span', { text: t('try_stream') })),
        send)),
    el('div', { class: 'studio-body' },
      el('div', {},
        el('div', { class: 'studio-section-head' }, el('span', { text: t('try_prompt_label') })),
        prompt),
      el('div', {},
        el('div', { class: 'studio-section-head' }, el('span', { text: t('try_answer_label') }), copyAns),
        answer)),
    el('div', { class: 'studio-foot' }, loading, status)));
}
