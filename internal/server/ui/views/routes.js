import { el, skeleton } from '/ui/lib.js';
import { t } from '/ui/i18n.js';

export function render(root, state) {
  const d = state.data;
  root.append(
    el('h1', { text: t('nav_routes') }),
    el('p', { class: 'lede', text: t('routes_lede') }),
  );
  if (!d) {
    root.append(skeleton(3));
    return;
  }
  const routes = d.routes || [];
  if (!routes.length) {
    root.append(el('p', { class: 'dim', text: t('r_empty') }));
    return;
  }

  const modelBackend = new Map((d.models || []).map((m) => [m.id, m.backend]));
  const remote = new Map((d.backends || []).map((b) => [b.name, Boolean(b.remote)]));

  for (const r of routes) {
    const chain = el('div', { class: 'chips' });
    (r.chain || []).forEach((id, i) => {
      if (i) chain.append(el('span', { class: 'arrow', text: '→' }));
      const backend = modelBackend.get(id);
      const out = backend ? remote.get(backend) : false;
      chain.append(el('span', {
        class: 'chip' + (out ? ' remote' : ''),
        title: backend ? 'served by ' + backend : 'no backend lists this id',
        text: id,
      }));
    });
    root.append(el('div', { class: 'card spaced' },
      el('div', { class: 'bar-head' },
        el('h3', { class: 'mono', text: r.model }),
        el('span', { class: 'dim', text: r.on && r.on.length ? t('r_on') + r.on.join(', ') : t('r_never') })),
      chain));
  }
  root.append(el('p', { class: 'dim', text: t('r_remote_note') }));
}
