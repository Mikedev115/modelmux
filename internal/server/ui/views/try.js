import { api, el, skeleton } from '/ui/lib.js';
import { t } from '/ui/i18n.js';

// draft survives a redraw: a poll that rebuilds this page must not take a
// prompt that was half typed, or the answer on screen, with it.
const draft = { model: '', prompt: '', answer: '', status: '', bad: false };

function refusal(status) {
  const text = t('err_' + status);
  return text === 'err_' + status ? t('try_default', String(status)) : text;
}

export function render(root, state) {
  const d = state.data;
  root.append(
    el('h1', { text: t('nav_try') }),
    el('p', { class: 'lede', text: t('try_lede') }),
  );
  if (!d) {
    root.append(skeleton(3));
    return;
  }

  const select = el('select', { 'aria-label': t('col_model') });
  for (const m of d.models || []) {
    select.append(el('option', { value: m.id, text: m.id + (m.loaded ? ' · ' + t('state_loaded') : '') }));
  }
  if (draft.model) select.value = draft.model;
  const prompt = el('textarea', { placeholder: t('try_prompt'), 'aria-label': t('try_prompt') });
  prompt.value = draft.prompt;
  const send = el('button', { class: 'primary', type: 'button', text: t('try_send') });
  const answer = el('pre', { class: 'answer', text: draft.answer });
  const status = el('p', { class: draft.bad ? 'status bad' : 'status', text: draft.status || t('try_not_sent') });

  function settle() {
    if (!status.isConnected) window.dispatchEvent(new Event('modelmux:redraw'));
  }

  select.addEventListener('change', () => {
    draft.model = select.value;
  });
  prompt.addEventListener('input', () => {
    draft.prompt = prompt.value;
  });

  send.addEventListener('click', async () => {
    send.disabled = true;
    status.className = 'status';
    status.textContent = t('try_waiting');
    answer.textContent = '';
    draft.model = select.value;
    draft.prompt = prompt.value;
    draft.answer = '';
    draft.bad = false;
    draft.status = t('try_waiting');

    const started = performance.now();
    try {
      const res = await api('/v1/chat/completions', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          model: select.value,
          stream: false,
          messages: [{ role: 'user', content: prompt.value || 'say ok' }],
        }),
      });
      const ms = Math.round(performance.now() - started);
      if (!res.ok) {
        const raw = await res.text();
        let detail = '';
        try {
          detail = JSON.parse(raw).error.message || '';
        } catch (err) {
          detail = raw.slice(0, 200);
        }
        status.className = 'status bad';
        status.textContent = refusal(res.status) + (detail ? ' — ' + detail : '');
        draft.bad = true;
        draft.status = status.textContent;
        settle();
        return;
      }
      const data = await res.json();
      const message = data.choices && data.choices[0] && data.choices[0].message;
      answer.textContent = message ? message.content : JSON.stringify(data, null, 2);
      status.textContent = t('try_answered', res.headers.get('X-Modelmux-Backend') || t('try_unknown'), String(ms));
      draft.answer = answer.textContent;
      draft.bad = false;
      draft.status = status.textContent;
      settle();
    } catch (err) {
      status.className = 'status bad';
      status.textContent = t('try_local_fail') + err.message;
      draft.bad = true;
      draft.status = status.textContent;
      settle();
    } finally {
      send.disabled = false;
    }
  });

  root.append(el('div', { class: 'filters' }, select, send), prompt, answer, status);
}
