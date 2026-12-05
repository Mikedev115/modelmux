import { el, fmtBytes, skeleton } from '/ui/lib.js';
import { t } from '/ui/i18n.js';

// filterText and openId survive a redraw: the hub is polled, and a reload must
// not close the popup or lose what was typed.
let filterText = '';
let openId = null;

export function render(root, state) {
  const d = state.data;
  root.append(
    el('h1', { text: t('nav_models') }),
    el('p', { class: 'lede', text: t('models_lede') }),
  );
  if (!d) {
    root.append(skeleton(6));
    return;
  }
  if (!(d.models || []).length) {
    root.append(el('p', { class: 'dim', text: t('models_none') }));
    return;
  }

  const filter = el('input', { type: 'search', placeholder: t('models_filter'), 'aria-label': t('models_filter') });
  filter.value = filterText;
  const body = el('tbody');
  const table = el('table', {},
    el('thead', {}, el('tr', {},
      el('th', { text: t('col_model') }),
      el('th', { text: t('col_backend') }),
      el('th', { text: t('col_context') }),
      el('th', { text: t('col_quant') }),
      el('th', { text: t('col_size') }),
      el('th', { text: t('col_state') }))),
    body);

  const title = el('strong', { class: 'mono', id: 'model-title' });
  const copy = el('button', { type: 'button', class: 'ghost', text: t('copy_id') });
  const close = el('button', { type: 'button', class: 'ghost', text: t('close') });
  const facts = el('dl', { class: 'kv' });
  const dialog = el('dialog', { class: 'modal', 'aria-labelledby': 'model-title' },
    el('div', { class: 'modal-head' }, title, el('div', { class: 'modal-actions' }, copy, close)),
    el('div', { class: 'modal-body' }, facts));

  close.addEventListener('click', () => dialog.close());
  dialog.addEventListener('close', () => {
    openId = null;
  });
  // A click outside the box lands on the dialog element itself: that is the
  // backdrop, and it closes, which is what a popup is expected to do.
  dialog.addEventListener('click', (ev) => {
    if (ev.target === dialog) dialog.close();
  });
  copy.addEventListener('click', async () => {
    const id = title.textContent;
    try {
      await navigator.clipboard.writeText(id);
      copy.textContent = t('copied');
    } catch (err) {
      // A browser that refuses the clipboard still lets the reader copy by
      // hand: select the id and say so, rather than looking broken.
      const range = document.createRange();
      range.selectNodeContents(title);
      const pick = window.getSelection();
      pick.removeAllRanges();
      pick.addRange(range);
      copy.textContent = t('copy_hint');
    }
    setTimeout(() => {
      copy.textContent = t('copy_id');
    }, 1800);
  });

  function show(m) {
    openId = m.id;
    title.textContent = m.id;
    facts.replaceChildren(
      el('dt', { text: t('detail_backend') }), el('dd', { text: m.backend }),
      el('dt', { text: t('detail_context') }), el('dd', { text: m.context_length ? String(m.context_length) : '—' }),
      el('dt', { text: t('detail_quant') }), el('dd', { text: m.quant || '—' }),
      el('dt', { text: t('detail_size') }), el('dd', { text: fmtBytes(m.size_bytes) }),
      el('dt', { text: t('detail_state') }), el('dd', { text: m.loaded ? t('state_loaded') : t('state_idle') }));
    if (!dialog.open) dialog.showModal();
  }

  function draw() {
    const q = filter.value.trim().toLowerCase();
    body.replaceChildren();
    const rows = (d.models || []).filter((m) => !q || m.id.toLowerCase().includes(q) || m.backend.toLowerCase().includes(q));
    if (!rows.length) {
      body.append(el('tr', {}, el('td', { colspan: '6', class: 'dim', text: t('models_no_match') })));
      return;
    }
    for (const m of rows) {
      const tr = el('tr', { 'data-id': m.id, tabindex: '0' },
        el('td', { class: 'mono' }, el('span', { class: 'dot' + (m.loaded ? ' ok' : '') }), m.id),
        m.remote ? el('td', {}, m.backend, el('span', { class: 'chip remote', text: t('models_remote') })) : el('td', { text: m.backend }),
        el('td', { class: 'mono dim', text: m.context_length ? String(m.context_length) : '—' }),
        el('td', { class: 'dim', text: m.quant || '—' }),
        el('td', { class: 'mono dim', text: fmtBytes(m.size_bytes) }),
        el('td', { class: m.loaded ? 'mono' : 'mono dim', text: m.loaded ? t('state_loaded') : t('state_idle') }));
      tr.addEventListener('click', () => show(m));
      tr.addEventListener('keydown', (ev) => {
        if (ev.key === 'Enter' || ev.key === ' ') {
          ev.preventDefault();
          show(m);
        }
      });
      body.append(tr);
    }
  }

  filter.addEventListener('input', () => {
    filterText = filter.value;
    draw();
  });

  root.append(el('div', { class: 'filters' }, filter), el('div', { class: 'tablewrap' }, table), dialog);
  draw();

  if (openId) {
    const m = (d.models || []).find((x) => x.id === openId);
    if (m) show(m);
  }
}
