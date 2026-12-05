import { el, fmtMB, fmtUptime, skeleton } from '/ui/lib.js';
import { t } from '/ui/i18n.js';

export function render(root, state) {
  const d = state.data;
  root.append(
    el('h1', { text: t('nav_overview') }),
    el('p', { class: 'lede', text: t('ov_lede') }),
  );
  if (!d) {
    root.append(state.keyRequired ? el('p', { class: 'dim', text: t('ov_wait_key') }) : skeleton(4));
    return;
  }

  const models = d.models || [];
  const loaded = models.filter((m) => m.loaded).length;
  const backends = d.backends || [];

  root.append(el('dl', { class: 'kv card' },
    el('dt', { text: t('ov_version') }), el('dd', { text: d.machine.version }),
    el('dt', { text: t('ov_host') }), el('dd', { text: d.machine.hostname + ' · ' + d.machine.os + '/' + d.machine.arch }),
    el('dt', { text: t('ov_uptime') }), el('dd', { 'data-uptime': '1', text: fmtUptime(d.machine.uptime_s) }),
    el('dt', { text: t('ov_models') }), el('dd', {}, models.length + ' · ', loaded ? el('span', { class: 'accent', text: loaded + ' ' + t('ov_loaded') }) : '0 ' + t('ov_loaded')),
    el('dt', { text: t('ov_backends') }), el('dd', { text: String(backends.length) }),
  ));

  if ((d.conflicts || []).length) {
    root.append(el('h2', { text: t('ov_conflicts') }));
    for (const c of d.conflicts) {
      root.append(el('p', { class: 'banner alert' },
        el('strong', { class: 'mono', text: c.id }),
        ' ' + t('ov_conflict_tail', c.kept, c.dropped, c.kept)));
    }
  }

  root.append(el('h2', { text: t('ov_memory') }));
  const budgeted = backends.filter((b) => b.budget_mb);
  if (!budgeted.length) {
    root.append(el('p', { class: 'dim', text: t('ov_no_budget') }));
    return;
  }
  for (const b of budgeted) {
    // A meter carries the figure itself, so nothing here has to set a width
    // and the page needs no inline style the CSP would refuse.
    root.append(el('div', { class: 'card spaced' },
      el('div', { class: 'bar-head' },
        el('strong', { text: b.name }),
        el('span', { class: 'mono dim', text: fmtMB(b.used_mb || 0) + ' / ' + fmtMB(b.budget_mb) })),
      el('meter', { class: 'bar', min: '0', max: String(b.budget_mb), value: String(b.used_mb || 0) })));
  }
}
