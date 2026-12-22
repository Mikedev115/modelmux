import {
  api,
  backendKind,
  copyText,
  el,
  fmtBytes,
  fmtCompact,
  navigate,
  skeleton,
  toast,
} from '/ui/lib.js';
import { t } from '/ui/i18n.js';
import { brandTile, icon, inferBrand } from '/ui/icons.js';

let filterText = '';
let filterMode = 'all';
let openId = null;

function canChat(m) {
  return !m.capabilities || m.capabilities.includes('chat');
}

function hasLimit(m) {
  const lim = m && m.limit;
  return Boolean(lim && (lim.concurrency > 0 || lim.rpm > 0 || lim.tpm > 0 || lim.daily_tokens > 0));
}

function hasSetting(m) {
  const s = m && m.setting;
  if (!s) return false;
  return Boolean(
    m.disabled
    || (s.aliases && s.aliases.length)
    || s.max_context > 0
    || s.temperature !== undefined
    || s.max_tokens > 0
    || s.priority !== 0
    || (s.pricing && (s.pricing.input_per_mtok > 0 || s.pricing.output_per_mtok > 0))
    || s.cache,
  );
}

function formatLimitSummary(lim) {
  if (!lim) return t('models_limit_none');
  const parts = [];
  if (lim.concurrency > 0) parts.push('Conc ' + lim.concurrency);
  if (lim.rpm > 0) parts.push(lim.rpm + ' RPM');
  if (lim.tpm > 0) parts.push(fmtCompact(lim.tpm) + ' TPM');
  if (lim.daily_tokens > 0) parts.push(fmtCompact(lim.daily_tokens) + '/d');
  return parts.length ? parts.join(' · ') : t('models_limit_none');
}

function parseAliases(raw) {
  return String(raw || '')
    .split(/[\n,]/)
    .map((s) => s.trim())
    .filter((s) => s !== '');
}

export function render(root, state) {
  const d = state.data;
  const totalCount = d && d.models ? d.models.length : 0;

  root.append(
    el('div', { class: 'page-head' },
      el('div', { class: 'page-head-text' },
        el('h1', { text: t('nav_models') }),
        el('p', { class: 'lede', text: t('models_lede') })),
      d ? el('div', { class: 'page-head-actions' },
        el('span', { class: 'chip solid', text: t('models_count', String(totalCount)) })) : null),
  );

  if (!d) {
    root.append(skeleton(6));
    return;
  }
  const allModels = d.models || [];
  if (!allModels.length) {
    root.append(el('div', { class: 'empty-state' },
      icon('models'),
      el('p', { text: t('models_none') }),
      el('button', { type: 'button', class: 'primary', text: t('nav_backends'), onclick: () => navigate('/backends') })));
    return;
  }

  const admin = d.admin === true;
  const filter = el('input', { type: 'search', placeholder: t('models_filter'), 'aria-label': t('models_filter') });
  filter.value = filterText;

  const modes = [
    ['all', t('models_all')],
    ['loaded', t('models_loaded_only')],
    ['local', t('models_local_only')],
    ['remote', t('models_remote_only')],
    ['limited', t('models_limited_only')],
    ['disabled', t('models_disabled_only')],
  ];
  const modeButtons = [];
  const seg = el('div', { class: 'seg-pills', role: 'group' });
  for (const [key, label] of modes) {
    const btn = el('button', {
      type: 'button',
      'aria-pressed': filterMode === key ? 'true' : 'false',
      text: label,
      onclick: () => {
        filterMode = key;
        for (const item of modeButtons) item.btn.setAttribute('aria-pressed', item.key === filterMode ? 'true' : 'false');
        draw();
      },
    });
    modeButtons.push({ key, btn });
    seg.append(btn);
  }

  const grid = el('div', { class: 'model-grid' });

  // ---- Editable Model Detail & Settings Modal -----------------------------
  const title = el('strong', { class: 'mono', id: 'model-title' });
  const copy = el('button', { type: 'button', class: 'ghost sm' }, icon('copy', 'ico-xs'), el('span', { text: t('copy_id') }));
  const close = el('button', { type: 'button', class: 'icon-btn', 'aria-label': t('close') }, icon('close', 'ico-sm'));
  const facts = el('dl', { class: 'kv' });
  const formWrap = el('div', { class: 'model-edit-sections' });
  const statusMsg = el('p', { class: 'status', role: 'status', hidden: true });
  const foot = el('div', { class: 'modal-foot' });

  const dialog = el('dialog', { class: 'modal model-detail-modal', 'aria-labelledby': 'model-title' },
    el('div', { class: 'modal-head' }, title, el('div', { class: 'modal-actions' }, copy, close)),
    el('div', { class: 'modal-body' },
      el('div', { class: 'well' }, facts),
      formWrap,
      statusMsg),
    foot);

  close.addEventListener('click', () => dialog.close());
  dialog.addEventListener('close', () => { openId = null; });
  dialog.addEventListener('click', (ev) => { if (ev.target === dialog) dialog.close(); });
  copy.addEventListener('click', async () => {
    const id = title.textContent;
    const ok = await copyText(id, title);
    toast(ok ? t('copied') : t('copy_hint'), ok ? 'ok' : '');
  });

  function show(m) {
    openId = m.id;
    title.textContent = m.id;
    statusMsg.hidden = true;
    statusMsg.textContent = '';

    const setting = m.setting || {};
    const lim = m.limit || {};

    const rows = [
      el('dt', { text: t('detail_backend') }), el('dd', { text: m.backend + (m.remote ? ' (' + t('models_remote') + ')' : '') }),
      el('dt', { text: t('detail_context') }), el('dd', { text: m.context_length ? String(m.context_length) : '—' }),
      el('dt', { text: t('detail_quant') }), el('dd', { text: m.quant || '—' }),
      el('dt', { text: t('detail_size') }), el('dd', { text: fmtBytes(m.size_bytes) }),
      el('dt', { text: t('detail_state') }), el('dd', {},
        el('div', { class: 'chips' },
          el('span', { class: 'chip' + (m.loaded ? ' ok' : ''), text: m.loaded ? t('state_loaded') : t('state_idle') }),
          m.disabled ? el('span', { class: 'chip bad', text: t('models_status_disabled') }) : el('span', { class: 'chip ok', text: t('models_status_enabled') }))),
    ];
    if (m.capabilities && m.capabilities.length) {
      rows.push(el('dt', { text: t('detail_caps') }), el('dd', { text: m.capabilities.join(', ') }));
    }
    if (m.meta) {
      for (const [k, v] of Object.entries(m.meta)) {
        rows.push(el('dt', { text: k }), el('dd', { text: String(v) }));
      }
    }
    facts.replaceChildren(...rows);

    // Editable controls
    let enabledVal = !m.disabled;
    const enableSwitch = el('button', {
      type: 'button',
      class: 'switch',
      role: 'switch',
      'aria-checked': enabledVal ? 'true' : 'false',
      disabled: !admin,
      'data-field': 'enabled',
    }, el('span', { class: 'switch-thumb' }));
    const enableLabel = el('span', { class: 'model-switch-label', text: enabledVal ? t('models_status_enabled') : t('models_status_disabled') });
    enableSwitch.addEventListener('click', () => {
      if (!admin) return;
      enabledVal = !enabledVal;
      enableSwitch.setAttribute('aria-checked', enabledVal ? 'true' : 'false');
      enableLabel.textContent = enabledVal ? t('models_status_enabled') : t('models_status_disabled');
    });

    const aliasInput = el('input', {
      type: 'text',
      value: (setting.aliases || []).join(', '),
      placeholder: t('models_alias_ph'),
      disabled: !admin,
      autocomplete: 'off',
      spellcheck: 'false',
      'data-field': 'aliases',
    });
    const maxCtxInput = el('input', {
      type: 'number',
      min: '0',
      step: '1024',
      value: setting.max_context ? String(setting.max_context) : '',
      placeholder: m.context_length ? String(m.context_length) : '0',
      disabled: !admin,
      'data-field': 'max_context',
    });
    const concInput = el('input', {
      type: 'number',
      min: '0',
      value: lim.concurrency ? String(lim.concurrency) : '0',
      placeholder: '0',
      disabled: !admin,
      'data-field': 'concurrency',
    });
    const rpmInput = el('input', {
      type: 'number',
      min: '0',
      value: lim.rpm ? String(lim.rpm) : '0',
      placeholder: '0',
      disabled: !admin,
      'data-field': 'rpm',
    });
    const tpmInput = el('input', {
      type: 'number',
      min: '0',
      step: '1000',
      value: lim.tpm ? String(lim.tpm) : '0',
      placeholder: '0',
      disabled: !admin,
      'data-field': 'tpm',
    });
    const dailyInput = el('input', {
      type: 'number',
      min: '0',
      step: '10000',
      value: lim.daily_tokens ? String(lim.daily_tokens) : '0',
      placeholder: '0',
      disabled: !admin,
      'data-field': 'daily_tokens',
    });
    const tempInput = el('input', {
      type: 'number',
      min: '0',
      max: '2',
      step: '0.1',
      value: setting.temperature !== undefined && setting.temperature !== null ? String(setting.temperature) : '',
      placeholder: t('models_default_unset'),
      disabled: !admin,
      'data-field': 'temperature',
    });
    const maxTokInput = el('input', {
      type: 'number',
      min: '0',
      step: '256',
      value: setting.max_tokens ? String(setting.max_tokens) : '',
      placeholder: t('models_default_unset'),
      disabled: !admin,
      'data-field': 'max_tokens',
    });
    const prioInput = el('input', {
      type: 'number',
      step: '1',
      value: setting.priority ? String(setting.priority) : '0',
      placeholder: '0',
      disabled: !admin,
      'data-field': 'priority',
    });
    const pricing = setting.pricing || null;
    const cacheCfg = setting.cache || null;
    const priceInInput = el('input', {
      type: 'number',
      min: '0',
      step: '0.01',
      value: pricing && pricing.input_per_mtok !== undefined && pricing.input_per_mtok !== null ? String(pricing.input_per_mtok) : '',
      placeholder: '0',
      disabled: !admin,
      'data-field': 'input_per_mtok',
    });
    const priceOutInput = el('input', {
      type: 'number',
      min: '0',
      step: '0.01',
      value: pricing && pricing.output_per_mtok !== undefined && pricing.output_per_mtok !== null ? String(pricing.output_per_mtok) : '',
      placeholder: '0',
      disabled: !admin,
      'data-field': 'output_per_mtok',
    });
    let cacheOn = Boolean(cacheCfg);
    const cacheToggle = el('input', { type: 'checkbox' });
    cacheToggle.checked = cacheOn;
    cacheToggle.disabled = !admin;
    const cacheTtlInput = el('input', {
      type: 'text',
      class: 'mono',
      value: cacheCfg && cacheCfg.ttl ? String(cacheCfg.ttl) : '5m',
      placeholder: '5m',
      disabled: !admin || !cacheOn,
      autocomplete: 'off',
      spellcheck: 'false',
      'data-field': 'ttl',
    });
    const cacheEntriesInput = el('input', {
      type: 'number',
      min: '0',
      step: '1',
      value: cacheCfg && cacheCfg.max_entries ? String(cacheCfg.max_entries) : '128',
      placeholder: '128',
      disabled: !admin || !cacheOn,
      'data-field': 'max_entries',
    });
    const cacheMiB = cacheCfg && cacheCfg.max_bytes ? Number((cacheCfg.max_bytes / 1048576).toFixed(4)) : 8;
    const cacheBytesInput = el('input', {
      type: 'number',
      min: '0',
      step: '0.5',
      value: String(cacheMiB),
      placeholder: '8',
      disabled: !admin || !cacheOn,
      'data-field': 'max_bytes',
    });
    const updateCacheFields = () => {
      cacheTtlInput.disabled = !admin || !cacheOn;
      cacheEntriesInput.disabled = !admin || !cacheOn;
      cacheBytesInput.disabled = !admin || !cacheOn;
    };
    cacheToggle.addEventListener('change', () => {
      cacheOn = cacheToggle.checked;
      updateCacheFields();
    });

    formWrap.replaceChildren(
      el('div', { class: 'model-edit-group', 'data-field': 'model_settings' },
        el('div', { class: 'model-edit-head' },
          el('strong', { text: t('models_sec_general') }),
          el('div', { class: 'model-switch-wrap' }, enableLabel, enableSwitch)),
        el('div', { class: 'form-grid' },
          el('label', { class: 'field wide' },
            el('span', { text: t('models_alias_label') }),
            aliasInput,
            el('small', { class: 'field-hint', text: t('models_alias_hint') })))),
      el('div', { class: 'model-edit-group' },
        el('div', { class: 'model-edit-head' },
          el('strong', { text: t('models_sec_limits') }),
          el('span', { class: 'dim', text: t('models_limit_zero_hint') })),
        el('div', { class: 'form-grid' },
          el('label', { class: 'field' }, el('span', { text: t('models_limit_conc') }), concInput),
          el('label', { class: 'field' }, el('span', { text: t('models_limit_rpm') }), rpmInput),
          el('label', { class: 'field' }, el('span', { text: t('models_limit_tpm') }), tpmInput),
          el('label', { class: 'field' }, el('span', { text: t('models_limit_daily') }), dailyInput),
          el('label', { class: 'field' }, el('span', { text: t('models_max_ctx_label') }), maxCtxInput))),
      el('div', { class: 'model-edit-group' },
        el('div', { class: 'model-edit-head' },
          el('strong', { text: t('models_sec_defaults') })),
        el('div', { class: 'form-grid' },
          el('label', { class: 'field' }, el('span', { text: t('models_temp_label') }), tempInput),
          el('label', { class: 'field' }, el('span', { text: t('models_max_tok_label') }), maxTokInput),
          el('label', { class: 'field' }, el('span', { text: t('models_priority_label') }), prioInput, el('small', { class: 'field-hint', text: t('models_priority_help') })))),
      el('div', { class: 'model-edit-group', 'data-field': 'pricing' },
        el('div', { class: 'model-edit-head' },
          el('strong', { text: t('models_pricing_title') })),
        el('div', { class: 'form-grid' },
          el('label', { class: 'field' }, el('span', { text: t('models_pricing_in') }), priceInInput),
          el('label', { class: 'field' }, el('span', { text: t('models_pricing_out') }), priceOutInput)),
        el('p', { class: 'field-hint spaced-sm', text: t('models_pricing_help') })),
      el('div', { class: 'model-edit-group', 'data-field': 'cache' },
        el('div', { class: 'model-edit-head' },
          el('strong', { text: t('models_cache_title') }),
          el('label', { class: 'model-check-inline' }, cacheToggle, el('span', { text: t('models_cache_enable') }))),
        el('div', { class: 'form-grid' },
          el('label', { class: 'field' }, el('span', { text: t('models_cache_ttl') }), cacheTtlInput),
          el('label', { class: 'field' }, el('span', { text: t('models_cache_entries') }), cacheEntriesInput),
          el('label', { class: 'field' }, el('span', { text: t('models_cache_size') }), cacheBytesInput)),
        el('p', { class: 'field-hint spaced-sm', text: t('models_cache_help') })),
    );

    const actions = [];
    if (admin && m.loaded) {
      const unloadBtn = el('button', { type: 'button', class: 'danger' },
        icon('power', 'ico-sm'),
        el('span', { text: t('detail_unload') }));
      unloadBtn.addEventListener('click', async () => {
        unloadBtn.disabled = true;
        try {
          const res = await api('/hub/v1/models/' + encodeURIComponent(m.id) + '/unload', { method: 'POST' });
          const data = await res.json().catch(() => null);
          if (!res.ok) {
            toast(t('detail_unload_fail') + ((data && data.error && data.error.message) || String(res.status)), 'bad');
            unloadBtn.disabled = false;
            return;
          }
          toast(t('detail_unloaded', m.id), 'ok');
          dialog.close();
          window.dispatchEvent(new Event('modelmux:refresh'));
        } catch (err) {
          toast(t('detail_unload_fail') + err.message, 'bad');
          unloadBtn.disabled = false;
        }
      });
      actions.push(unloadBtn);
    }

    if (admin && (hasLimit(m) || hasSetting(m))) {
      const resetBtn = el('button', { type: 'button', class: 'ghost', text: t('models_reset_btn') });
      resetBtn.addEventListener('click', async () => {
        resetBtn.disabled = true;
        try {
          const res = await api('/hub/v1/models/' + encodeURIComponent(m.id) + '/settings', { method: 'DELETE' });
          if (!res.ok) {
            const data = await res.json().catch(() => null);
            toast(t('models_save_fail') + ((data && data.error && data.error.message) || String(res.status)), 'bad');
            return;
          }
          toast(t('models_reset_ok', m.id), 'ok');
          dialog.close();
          window.dispatchEvent(new Event('modelmux:refresh'));
        } catch (err) {
          toast(t('models_save_fail') + err.message, 'bad');
        } finally {
          resetBtn.disabled = false;
        }
      });
      actions.push(resetBtn);
    }

    if (canChat(m) && !m.disabled) {
      actions.push(el('button', {
        type: 'button',
        class: 'ghost',
        onclick: () => {
          dialog.close();
          navigate('/try', { type: 'try-model', model: m.id });
        },
      }, icon('play', 'ico-sm'), el('span', { text: t('detail_try') })));
    }

    if (admin) {
      const saveBtn = el('button', { type: 'button', class: 'primary', text: t('models_save_btn') });
      saveBtn.addEventListener('click', async () => {
        statusMsg.hidden = true;
        const failMsg = (msg) => {
          statusMsg.textContent = msg;
          statusMsg.className = 'status bad';
          statusMsg.hidden = false;
        };
        const tempRaw = tempInput.value.trim();
        let tempVal = null;
        if (tempRaw !== '') {
          const parsed = Number(tempRaw);
          if (Number.isNaN(parsed) || parsed < 0 || parsed > 2) {
            failMsg(t('models_temp_invalid'));
            return;
          }
          tempVal = parsed;
        }
        const readNum = (raw, label, integer) => {
          const s = String(raw).trim();
          if (s === '') return { value: 0 };
          const n = Number(s);
          if (!Number.isFinite(n) || n < 0 || (integer && Math.floor(n) !== n)) {
            return { error: t(integer ? 's_invalid_int' : 's_invalid_number', label) };
          }
          return { value: n };
        };
        const priceIn = readNum(priceInInput.value, t('models_pricing_in'), false);
        if (priceIn.error) { failMsg(priceIn.error); return; }
        const priceOut = readNum(priceOutInput.value, t('models_pricing_out'), false);
        if (priceOut.error) { failMsg(priceOut.error); return; }
        const pricingVal = priceIn.value > 0 || priceOut.value > 0
          ? { input_per_mtok: priceIn.value, output_per_mtok: priceOut.value }
          : null;
        let cacheVal = null;
        if (cacheOn) {
          const entries = readNum(cacheEntriesInput.value, t('models_cache_entries'), true);
          if (entries.error) { failMsg(entries.error); return; }
          const mib = readNum(cacheBytesInput.value, t('models_cache_size'), false);
          if (mib.error) { failMsg(mib.error); return; }
          const ttl = cacheTtlInput.value.trim() || '5m';
          cacheVal = {
            ttl,
            max_entries: entries.value > 0 ? entries.value : 128,
            max_bytes: mib.value > 0 ? Math.round(mib.value * 1048576) : 8388608,
          };
        }
        const payload = {
          enabled: enabledVal,
          aliases: parseAliases(aliasInput.value),
          max_context: Math.max(0, Math.floor(Number(maxCtxInput.value) || 0)),
          max_tokens: Math.max(0, Math.floor(Number(maxTokInput.value) || 0)),
          priority: Math.trunc(Number(prioInput.value) || 0),
          pricing: pricingVal,
          cache: cacheVal,
          limit: {
            concurrency: Math.max(0, Math.floor(Number(concInput.value) || 0)),
            rpm: Math.max(0, Math.floor(Number(rpmInput.value) || 0)),
            tpm: Math.max(0, Math.floor(Number(tpmInput.value) || 0)),
            daily_tokens: Math.max(0, Math.floor(Number(dailyInput.value) || 0)),
          },
        };
        if (tempVal !== null) payload.temperature = tempVal;

        saveBtn.disabled = true;
        try {
          const res = await api('/hub/v1/models/' + encodeURIComponent(m.id) + '/settings', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(payload),
          });
          const data = await res.json().catch(() => null);
          if (!res.ok) {
            const msg = (data && data.error && data.error.message) || String(res.status);
            statusMsg.textContent = t('models_save_fail') + msg;
            statusMsg.className = 'status bad';
            statusMsg.hidden = false;
            return;
          }
          toast(t('models_saved_ok', m.id), 'ok');
          dialog.close();
          window.dispatchEvent(new Event('modelmux:refresh'));
        } catch (err) {
          statusMsg.textContent = t('models_save_fail') + err.message;
          statusMsg.className = 'status bad';
          statusMsg.hidden = false;
        } finally {
          saveBtn.disabled = false;
        }
      });
      actions.push(saveBtn);
    }

    foot.replaceChildren(...actions);
    foot.hidden = actions.length === 0;
    if (!dialog.open) dialog.showModal();
  }

  function draw() {
    const q = filter.value.trim().toLowerCase();
    grid.replaceChildren();
    const rows = allModels.filter((m) => {
      if (filterMode === 'loaded' && !m.loaded) return false;
      if (filterMode === 'local' && m.remote) return false;
      if (filterMode === 'remote' && !m.remote) return false;
      if (filterMode === 'limited' && !hasLimit(m)) return false;
      if (filterMode === 'disabled' && !m.disabled) return false;
      if (q) {
        const aliases = (m.setting && m.setting.aliases) || [];
        const matchAlias = aliases.some((a) => a.toLowerCase().includes(q));
        if (!m.id.toLowerCase().includes(q) && !m.backend.toLowerCase().includes(q) && !matchAlias) return false;
      }
      return true;
    });

    if (!rows.length) {
      grid.append(el('div', { class: 'card dim', text: t('models_no_match') }));
      return;
    }

    for (const m of rows) {
      const kind = backendKind(m.backend);
      const modelBrand = inferBrand(m.id, kind, m.remote);
      const provBrand = inferBrand(m.backend, kind, m.remote);
      const limited = hasLimit(m);
      const setting = m.setting || {};

      const metaParts = [
        el('span', { class: 'chip' }, brandTile(provBrand, 'sm'), el('span', { text: m.backend })),
      ];
      if (m.context_length) metaParts.push(el('span', { class: 'mono', text: fmtCompact(m.context_length) + ' ctx' }));
      if (m.quant) metaParts.push(el('span', { text: m.quant }));
      if (m.size_bytes) metaParts.push(el('span', { class: 'mono', text: fmtBytes(m.size_bytes) }));

      const capsRow = el('div', { class: 'chips' });
      for (const cap of m.capabilities || []) {
        capsRow.append(el('span', { class: 'chip', text: cap }));
      }
      if (m.remote) capsRow.append(el('span', { class: 'chip remote', text: t('models_remote') }));
      for (const alias of setting.aliases || []) {
        capsRow.append(el('span', { class: 'chip info', text: 'alias: ' + alias }));
      }
      if (setting.priority) {
        capsRow.append(el('span', { class: 'chip solid', text: 'P' + setting.priority }));
      }
      if (setting.pricing && (setting.pricing.input_per_mtok > 0 || setting.pricing.output_per_mtok > 0)) {
        capsRow.append(el('span', { class: 'chip info', text: '$', title: t('models_pricing_title') }));
      }
      if (setting.cache) {
        capsRow.append(el('span', { class: 'chip solid', text: 'cache', title: t('models_cache_title') }));
      }

      const limitBar = el('div', { class: 'model-limit-bar' + (limited ? ' active' : '') },
        el('div', { class: 'model-limit-text' },
          el('div', { class: 'model-limit-lbl', text: t('models_limit_live') }),
          el('div', { class: 'model-limit-val', text: formatLimitSummary(m.limit) })),
        admin ? el('button', {
          type: 'button',
          class: 'sm',
          onclick: (ev) => {
            ev.stopPropagation();
            show(m);
          },
        }, icon('settings', 'ico-xs'), el('span', { text: t('models_configure_btn') })) : null);

      const statusBadge = m.disabled
        ? el('span', { class: 'chip bad', text: t('models_status_disabled') })
        : el('span', { class: 'chip' + (m.loaded ? ' ok' : ''), text: m.loaded ? t('state_loaded') : t('state_idle') });

      const card = el('article', { class: 'model-card' + (m.disabled ? ' is-disabled' : ''), 'data-id': m.id },
        el('div', { class: 'model-card-head' },
          el('div', { class: 'model-card-ident' },
            brandTile(modelBrand, 'lg'),
            el('div', { class: 'node-body' },
              el('div', { class: 'model-card-title', text: m.id, title: m.id }),
              el('div', { class: 'model-card-sub' }, ...metaParts))),
          statusBadge),
        capsRow.childElementCount ? capsRow : null,
        limitBar,
        el('div', { class: 'model-card-actions' },
          el('button', {
            type: 'button',
            class: 'ghost sm',
            onclick: () => show(m),
          }, icon('edit', 'ico-xs'), el('span', { text: admin ? t('models_edit_detail') : t('copy_id') + ' / Info' })),
          canChat(m) && !m.disabled ? el('button', {
            type: 'button',
            class: 'primary sm',
            onclick: () => navigate('/try', { type: 'try-model', model: m.id }),
          }, icon('play', 'ico-xs'), el('span', { text: t('detail_try') })) : null));

      grid.append(card);
    }
  }

  filter.addEventListener('input', () => {
    filterText = filter.value;
    draw();
  });

  root.append(
    el('div', { class: 'toolbar' },
      el('div', { class: 'search-box' }, icon('search', 'ico-sm'), filter),
      seg),
    grid,
    dialog);
  draw();

  if (openId) {
    const m = allModels.find((x) => x.id === openId);
    if (m) show(m);
  }
}
