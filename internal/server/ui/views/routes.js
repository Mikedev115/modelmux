import {
  api,
  copyText,
  el,
  navigate,
  setKey,
  skeleton,
  state as hub,
  toast,
} from '/ui/lib.js';
import { t } from '/ui/i18n.js';
import { brandTile, icon } from '/ui/icons.js';
import { buildClientSnippet } from '/ui/views/connect.js';

const cfg = { status: 'idle', data: null, message: '', loading: false, triedKey: '' };

let genOpen = false;
let genName = '';
let genScopeLocal = true;
let genScopeRemote = false;
let genScopeAdmin = false;
// The key being created has to be an admin key: without one the hub refuses to
// start asking for keys, because nobody could manage it afterwards.
let genNeedsAdmin = false;
let genScopeExtra = '';
let genRPM = '';
let genDaily = '';
let genTPM = '';
let genDailyTokens = '';
let genMonthlyUSD = '';
let genEditName = '';
let genEditBase = null;
let genStatus = '';
let genBad = false;

// One-time revealed key held only in memory for this tab until dismissed.
let revealedKey = null; // { name, key, prefix }
let sessionKeys = new Map(); // name -> rawKey (only keys generated in this session)
let deletingKey = '';
let selectedProtoTab = 'openai_curl';
let selectedModel = '';
let notice = { text: '', bad: false };

function redraw() {
  window.dispatchEvent(new Event('modelmux:redraw'));
}

async function readJSON(res) {
  try {
    return await res.json();
  } catch (err) {
    return null;
  }
}

function reason(data, status) {
  if (data && data.error) {
    if (typeof data.error === 'string') return data.error;
    if (data.error.message) return data.error.message;
  }
  return t('s_fail_status', String(status));
}

function isLoopbackBind(addr) {
  const s = String(addr || '').trim();
  const at = s.lastIndexOf(':');
  if (at < 0) return true;
  let host = s.slice(0, at);
  if (host.startsWith('[') && host.endsWith(']')) host = host.slice(1, -1);
  host = host.toLowerCase();
  if (host === 'localhost' || host === '::1') return true;
  return /^127\./.test(host);
}

function parsePort(addr) {
  const s = String(addr || '').trim();
  const at = s.lastIndexOf(':');
  return at >= 0 ? s.slice(at + 1) : '11435';
}

function fmtDate(iso) {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' });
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
    } else if (!res.ok) {
      cfg.status = 'error';
      cfg.data = null;
      cfg.message = t('b_load_fail', String(res.status));
    } else {
      cfg.status = 'ready';
      cfg.data = await res.json();
      hub.config = cfg.data;
      cfg.message = '';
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

function buildExportSnippet(tab, origin, model, apiKey) {
  const key = apiKey || '$MODELMUX_TOKEN';
  const m = model || 'qwen3:32b';
  switch (tab) {
    case 'openai_curl':
      return 'curl ' + origin + '/v1/chat/completions \\\n'
        + '  -H "Authorization: Bearer ' + key + '" \\\n'
        + '  -H "Content-Type: application/json" \\\n'
        + '  -d \'{"model":"' + m + '","messages":[{"role":"user","content":"Hello"}]}\'';
    case 'anthropic_curl':
      return 'curl ' + origin + '/v1/messages \\\n'
        + '  -H "x-api-key: ' + key + '" \\\n'
        + '  -H "anthropic-version: 2023-06-01" \\\n'
        + '  -H "Content-Type: application/json" \\\n'
        + '  -d \'{"model":"' + m + '","max_tokens":512,"messages":[{"role":"user","content":"Hello"}]}\'';
    case 'openai_sdk':
      return buildClientSnippet('openai_sdk', origin, m, apiKey);
    case 'anthropic_sdk':
      return buildClientSnippet('anthropic_sdk', origin, m, apiKey);
    case 'claude':
      return buildClientSnippet('claude', origin, m, apiKey);
    case 'cursor':
      return buildClientSnippet('cursor', origin, m, apiKey);
    default:
      return buildClientSnippet('openai_sdk', origin, m, apiKey);
  }
}

function closeGenerateDialog() {
  genOpen = false;
  genEditName = '';
  genEditBase = null;
  redraw();
}

// firstKey says the next key turns authentication on: the hub is open, has not
// been told to stay open, and holds no admin key yet.
function firstKey() {
  const c = cfg.data;
  if (!c || c.auth_mode || !hub.data || hub.data.auth_mode !== 'none') return false;
  return !hasAdminKey(c.keys);
}

function hasAdminKey(keys) {
  return (keys || []).some((k) => !k.revoked && Array.isArray(k.scope) && k.scope.includes('admin'));
}

function openGenerateDialog(needsAdmin) {
  // Also an onclick handler, which passes its event.
  genNeedsAdmin = needsAdmin === true || firstKey();
  genOpen = true;
  genEditName = '';
  genEditBase = null;
  genName = '';
  genScopeLocal = true;
  genScopeRemote = false;
  genScopeAdmin = genNeedsAdmin;
  genScopeExtra = '';
  genRPM = '';
  genDaily = '';
  genTPM = '';
  genDailyTokens = '';
  genMonthlyUSD = '';
  genStatus = '';
  genBad = false;
  redraw();
}

function openEditDialog(k) {
  const name = String(k && k.name ? k.name : '');
  if (!name) return;
  genOpen = true;
  genNeedsAdmin = false;
  genEditName = name;
  genEditBase = k;
  genName = name;
  const scope = Array.isArray(k.scope) ? k.scope : [];
  genScopeLocal = scope.includes('local');
  genScopeRemote = scope.includes('remote');
  genScopeAdmin = scope.includes('admin');
  genScopeExtra = scope.filter((s) => s !== 'local' && s !== 'remote' && s !== 'admin').join(', ');
  genRPM = String(k.rpm || 0);
  genDaily = String(k.daily_requests || 0);
  genTPM = String(k.tpm || 0);
  genDailyTokens = String(k.daily_tokens || 0);
  genMonthlyUSD = k.monthly_usd ? String(k.monthly_usd) : '0';
  genStatus = '';
  genBad = false;
  redraw();
}

function fmtLimitCount(n) {
  const v = Number(n || 0);
  if (v >= 1e9) return String(Number((v / 1e9).toFixed(2))) + 'B';
  if (v >= 1e6) return String(Number((v / 1e6).toFixed(2))) + 'M';
  if (v >= 1e3) return String(Number((v / 1e3).toFixed(2))) + 'k';
  return String(v);
}

function fmtMonthlyUSD(n) {
  return '$' + Number(n || 0).toLocaleString(undefined, { maximumFractionDigits: 2 });
}

function buildGenerateModal() {
  const editing = Boolean(genEditName);
  const dlg = el('dialog', { class: 'modal gen-key-modal', 'aria-labelledby': 'gen-key-title' });
  dlg.addEventListener('cancel', (ev) => {
    ev.preventDefault();
    closeGenerateDialog();
  });
  dlg.addEventListener('click', (ev) => {
    if (ev.target === dlg) closeGenerateDialog();
  });

  const nameInput = el('input', {
    type: 'text',
    class: 'mono',
    value: genName,
    placeholder: t('gw_key_name_ph'),
    autocomplete: 'off',
    spellcheck: 'false',
    disabled: editing,
    'data-field': 'name',
  });
  nameInput.addEventListener('input', () => { genName = nameInput.value; });

  const mkCheck = (checked, label, disabled, onChange) => {
    const cb = el('input', { type: 'checkbox' });
    cb.checked = checked;
    cb.disabled = disabled;
    cb.addEventListener('change', () => onChange(cb.checked));
    return el('label', { class: 'field check' }, cb, el('span', { text: label }));
  };

  const extraInput = el('input', {
    type: 'text',
    class: 'mono',
    value: genScopeExtra,
    placeholder: 'model:qwen*',
    autocomplete: 'off',
    spellcheck: 'false',
    disabled: editing,
    'data-field': 'scope',
  });
  extraInput.addEventListener('input', () => { genScopeExtra = extraInput.value; });

  const rpmInput = el('input', {
    type: 'number',
    min: '0',
    value: genRPM,
    placeholder: '0',
    'data-field': 'rpm',
  });
  rpmInput.addEventListener('input', () => { genRPM = rpmInput.value; });

  const dailyInput = el('input', {
    type: 'number',
    min: '0',
    value: genDaily,
    placeholder: '0',
    'data-field': 'daily_requests',
  });
  dailyInput.addEventListener('input', () => { genDaily = dailyInput.value; });

  const tpmInput = el('input', {
    type: 'number',
    min: '0',
    step: '1',
    value: genTPM,
    placeholder: '0',
    'data-field': 'tpm',
  });
  tpmInput.addEventListener('input', () => { genTPM = tpmInput.value; });

  const dailyTokensInput = el('input', {
    type: 'number',
    min: '0',
    step: '1',
    value: genDailyTokens,
    placeholder: '0',
    'data-field': 'daily_tokens',
  });
  dailyTokensInput.addEventListener('input', () => { genDailyTokens = dailyTokensInput.value; });

  const monthlyInput = el('input', {
    type: 'number',
    min: '0',
    step: '0.01',
    value: genMonthlyUSD,
    placeholder: '0',
    'data-field': 'monthly_usd',
  });
  monthlyInput.addEventListener('input', () => { genMonthlyUSD = monthlyInput.value; });

  const statusNode = el('p', { class: 'status' + (genBad ? ' bad' : ''), role: 'status', text: genStatus, hidden: !genStatus });
  const showGenError = (msg) => {
    genStatus = msg;
    genBad = true;
    statusNode.textContent = msg;
    statusNode.className = 'status bad';
    statusNode.hidden = false;
  };
  const parseCount = (raw, label) => {
    const s = String(raw === undefined || raw === null ? '' : raw).trim();
    if (s === '') return { value: 0 };
    if (!/^\d+$/.test(s)) return { error: t('s_invalid_int', label) };
    const n = Number(s);
    if (!Number.isSafeInteger(n)) return { error: t('s_invalid_int', label) };
    return { value: n };
  };
  const parseMoney = (raw, label) => {
    const s = String(raw === undefined || raw === null ? '' : raw).trim();
    if (s === '') return { value: 0 };
    const n = Number(s);
    if (!Number.isFinite(n) || n < 0) return { error: t('s_invalid_number', label) };
    return { value: n };
  };

  const createBtn = el('button', { type: 'button', class: 'primary', text: editing ? t('s_save') : t('gw_key_create_btn') });
  createBtn.addEventListener('click', async () => {
    const name = genName.trim();
    if (!name) {
      showGenError(t('s_need_name'));
      return;
    }
    const rpm = parseCount(genRPM, t('s_rpm'));
    if (rpm.error) { showGenError(rpm.error); return; }
    const daily = parseCount(genDaily, t('s_daily_requests'));
    if (daily.error) { showGenError(daily.error); return; }
    const tpm = parseCount(genTPM, t('gw_key_tpm'));
    if (tpm.error) { showGenError(tpm.error); return; }
    const dailyTokens = parseCount(genDailyTokens, t('gw_key_daily_tokens'));
    if (dailyTokens.error) { showGenError(dailyTokens.error); return; }
    const monthly = parseMoney(genMonthlyUSD, t('gw_key_monthly_usd'));
    if (monthly.error) { showGenError(monthly.error); return; }

    createBtn.disabled = true;
    try {
      if (editing) {
        const payload = Object.assign({}, genEditBase || {}, {
          name: genEditName,
          rpm: rpm.value,
          daily_requests: daily.value,
          tpm: tpm.value,
          daily_tokens: dailyTokens.value,
          monthly_usd: monthly.value,
        });
        const res = await api('/hub/v1/keys', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(payload),
        });
        const data = await readJSON(res);
        if (!res.ok) {
          showGenError(reason(data, res.status));
          return;
        }
        const msg = data && data.restart_required ? t('s_saved_restart', genEditName) : t('s_saved_live', genEditName);
        if (data && data.restart_required) notice = { text: msg, bad: false };
        toast(msg, 'ok');
        genOpen = false;
        genEditName = '';
        genEditBase = null;
        await refreshAll();
        return;
      }
      const scope = [];
      if (genScopeLocal) scope.push('local');
      if (genScopeRemote) scope.push('remote');
      if (genScopeAdmin) scope.push('admin');
      for (const part of genScopeExtra.split(/[\n,]/)) {
        const trimmed = part.trim();
        if (trimmed && !scope.includes(trimmed)) scope.push(trimmed);
      }
      const res = await api('/hub/v1/keys/generate', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          name,
          scope,
          rpm: rpm.value,
          daily_requests: daily.value,
          tpm: tpm.value,
          daily_tokens: dailyTokens.value,
          monthly_usd: monthly.value,
        }),
      });
      const data = await readJSON(res);
      if (!res.ok) {
        showGenError(reason(data, res.status));
        return;
      }
      if (data && data.key) {
        revealedKey = {
          name,
          key: data.key,
          prefix: (data.record && data.record.key_prefix) || '',
        };
        sessionKeys.set(name, data.key);
        // The hub may have started asking for a key with this very answer;
        // without signing in, the page is refused before it can show the key.
        if (genScopeAdmin && !hub.key) {
          setKey(data.key);
          notice = { text: t('gw_first_key_signed_in', name), bad: false };
        }
      }
      genOpen = false;
      toast(t('gw_key_generated_toast', name), 'ok');
      await refreshAll();
    } catch (err) {
      showGenError(t('s_local_fail') + err.message);
    } finally {
      createBtn.disabled = false;
    }
  });

  dlg.append(
    el('div', { class: 'modal-head' },
      el('strong', { id: 'gen-key-title', text: editing ? t('gw_edit_key_title') : t('gw_key_gen_title') }),
      el('button', {
        type: 'button',
        class: 'icon-btn',
        'aria-label': t('close'),
        onclick: closeGenerateDialog,
      }, icon('close', 'ico-sm'))),
    el('div', { class: 'modal-body' },
      editing ? null : el('p', { class: 'form-note', text: t('gw_key_gen_note') }),
      genNeedsAdmin ? el('p', { class: 'form-note', text: t('gw_first_key_note') }) : null,
      el('div', { class: 'form-grid' },
        el('label', { class: 'field wide' }, el('span', { text: t('s_name') }), nameInput),
        el('div', { class: 'field wide' },
          el('span', { text: t('s_scope_label') }),
          el('div', { class: 'model-checks' },
            mkCheck(genScopeLocal, t('gw_scope_local'), editing, (v) => { genScopeLocal = v; }),
            mkCheck(genScopeRemote, t('gw_scope_remote'), editing, (v) => { genScopeRemote = v; }),
            mkCheck(genScopeAdmin, t('gw_scope_admin'), editing || genNeedsAdmin, (v) => { genScopeAdmin = v; }))),
        el('label', { class: 'field wide' },
          el('span', { text: t('gw_scope_extra_label') }),
          extraInput,
          el('small', { class: 'field-hint', text: t('gw_scope_extra_hint') })),
        el('label', { class: 'field' }, el('span', { text: t('s_rpm') }), rpmInput),
        el('label', { class: 'field' }, el('span', { text: t('s_daily_requests') }), dailyInput),
        el('label', { class: 'field' }, el('span', { text: t('gw_key_tpm') }), tpmInput),
        el('label', { class: 'field' }, el('span', { text: t('gw_key_daily_tokens') }), dailyTokensInput),
        el('label', { class: 'field' }, el('span', { text: t('gw_key_monthly_usd') }), monthlyInput)),
      statusNode),
    el('div', { class: 'modal-foot' },
      el('button', { type: 'button', class: 'ghost', text: t('s_cancel'), onclick: closeGenerateDialog }),
      createBtn));

  return dlg;
}

export function render(root, state) {
  const d = state.data;
  const admin = Boolean(d && d.admin === true);

  if (admin) ensureConfig();

  const headActions = el('div', { class: 'page-head-actions' });
  if (admin && cfg.status === 'ready') {
    headActions.append(el('button', {
      type: 'button',
      class: 'primary',
      onclick: openGenerateDialog,
    }, icon('plus', 'ico-sm'), el('span', { text: t('gw_generate_key') })));
  }

  root.append(
    el('div', { class: 'page-head' },
      el('div', { class: 'page-head-text' },
        el('h1', { text: t('nav_routes') }),
        el('p', { class: 'lede', text: t('gw_export_lede') })),
      headActions.childNodes.length ? headActions : null),
  );

  if (!d) {
    root.append(skeleton(4));
    return;
  }

  if (notice.text) {
    root.append(el('div', { class: 'restart-banner' + (notice.bad ? ' bad' : ''), role: 'status' },
      icon('alert', 'ico-sm'),
      el('span', { text: notice.text })));
  }

  // ---- One-Time Key Reveal Banner -----------------------------------------
  if (revealedKey) {
    const copyNewBtn = el('button', {
      type: 'button',
      class: 'primary sm',
      onclick: async () => {
        const ok = await copyText(revealedKey.key);
        toast(ok ? t('copied') : t('copy_hint'), ok ? 'ok' : '');
      },
    }, icon('copy', 'ico-xs'), el('span', { text: t('gw_copy_key') }));

    const dismissBtn = el('button', {
      type: 'button',
      class: 'ghost sm',
      text: t('close'),
      onclick: () => {
        revealedKey = null;
        redraw();
      },
    });

    root.append(el('div', { class: 'card key-reveal-card' },
      el('div', { class: 'bar-head' },
        el('div', { class: 'key-reveal-head' },
          icon('check', 'ico-sm'),
          el('strong', { text: t('gw_key_reveal_title', revealedKey.name) })),
        dismissBtn),
      el('p', { class: 'form-note', text: t('gw_key_reveal_note') }),
      el('div', { class: 'key-reveal-row' },
        el('code', { class: 'key-reveal-val mono', text: revealedKey.key }),
        copyNewBtn)));
  }

  const activeCfg = cfg.status === 'ready' && cfg.data ? cfg.data : null;
  const bindAddr = (activeCfg && activeCfg.bind) || location.host;
  const isLocalBind = isLoopbackBind(bindAddr);
  const effectiveAuthMode = (activeCfg && activeCfg.auth_mode) || d.auth_mode || 'none';
  const keys = (activeCfg && activeCfg.keys) || [];
  const enableOpenAI = activeCfg ? activeCfg.enable_openai !== false : d.enable_openai !== false;
  const enableAnthropic = activeCfg ? activeCfg.enable_anthropic !== false : d.enable_anthropic !== false;

  // ---- Section 1: Auth Mode & Interface Exposure --------------------------
  const setAuthMode = async (mode) => {
    if (!admin || !activeCfg) return;
    try {
      const res = await api('/hub/v1/auth-mode', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ auth_mode: mode }),
      });
      const data = await readJSON(res);
      if (!res.ok) {
        if (data && data.error && data.error.code === 'no_admin_key') {
          toast(t('gw_need_admin_first'), 'bad');
          openGenerateDialog(true);
          return;
        }
        toast(reason(data, res.status), 'bad');
        return;
      }
      if (data && data.restart_required) {
        notice = { text: t('s_saved_restart', 'auth_mode'), bad: false };
      }
      toast(t('gw_auth_saved', mode === 'none' ? t('gw_auth_none_title') : t('gw_auth_key_title')), 'ok');
      await refreshAll();
    } catch (err) {
      toast(t('s_local_fail') + err.message, 'bad');
    }
  };

  const setInterfaceMode = async (external) => {
    if (!admin || !activeCfg) return;
    const port = parsePort(activeCfg.bind);
    const nextBind = (external ? '0.0.0.0:' : '127.0.0.1:') + port;
    if (nextBind === activeCfg.bind) return;
    const payload = {
      bind: nextBind,
      token_env: activeCfg.token_env || 'MODELMUX_TOKEN',
      tls_cert: activeCfg.tls_cert || '',
      tls_key: activeCfg.tls_key || '',
      allow_plaintext: external ? (activeCfg.allow_plaintext || (!activeCfg.tls_cert && !activeCfg.tls_key)) : activeCfg.allow_plaintext,
      auth_mode: external && activeCfg.auth_mode === 'none' ? 'api_key' : activeCfg.auth_mode,
    };
    try {
      const res = await api('/hub/v1/settings', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      });
      const data = await readJSON(res);
      if (!res.ok) {
        toast(reason(data, res.status), 'bad');
        return;
      }
      notice = { text: t('s_saved_restart', nextBind), bad: false };
      toast(t('s_saved_restart', nextBind), 'ok');
      await refreshAll();
    } catch (err) {
      toast(t('s_local_fail') + err.message, 'bad');
    }
  };

  const authCards = el('div', { class: 'gw-mode-grid', 'data-field': 'auth_mode' },
    el('button', {
      type: 'button',
      class: 'format-card',
      'aria-pressed': effectiveAuthMode === 'none' ? 'true' : 'false',
      disabled: !admin || !activeCfg || !isLocalBind,
      title: !isLocalBind ? t('gw_noauth_local_only') : '',
      onclick: () => setAuthMode('none'),
    },
      el('div', { class: 'format-card-head' },
        el('span', { class: 'node-ico' }, icon('monitor', 'ico-sm')),
        el('span', { class: 'chip' + (effectiveAuthMode === 'none' ? ' ok' : ''), text: effectiveAuthMode === 'none' ? t('conn_active') : t('b_local') })),
      el('div', { class: 'format-card-title', text: t('gw_auth_none_title') }),
      el('div', { class: 'format-card-desc', text: t('gw_auth_none_desc') })),
    el('button', {
      type: 'button',
      class: 'format-card',
      'aria-pressed': effectiveAuthMode === 'api_key' ? 'true' : 'false',
      disabled: !admin || !activeCfg,
      onclick: () => setAuthMode('api_key'),
    },
      el('div', { class: 'format-card-head' },
        el('span', { class: 'node-ico' }, icon('shield', 'ico-sm')),
        el('span', { class: 'chip' + (effectiveAuthMode === 'api_key' ? ' ok' : ''), text: effectiveAuthMode === 'api_key' ? t('conn_active') : t('gw_recommended_ext') })),
      el('div', { class: 'format-card-title', text: t('gw_auth_key_title') }),
      el('div', { class: 'format-card-desc', text: t('gw_auth_key_desc') })));

  const ifaceCards = el('div', { class: 'gw-mode-grid' },
    el('button', {
      type: 'button',
      class: 'format-card',
      'aria-pressed': isLocalBind ? 'true' : 'false',
      disabled: !admin || !activeCfg,
      onclick: () => setInterfaceMode(false),
    },
      el('div', { class: 'format-card-head' },
        el('span', { class: 'node-ico' }, icon('monitor', 'ico-sm')),
        el('span', { class: 'chip mono' + (isLocalBind ? ' ok' : ''), text: '127.0.0.1:' + parsePort(bindAddr) })),
      el('div', { class: 'format-card-title', text: t('gw_iface_local_title') }),
      el('div', { class: 'format-card-desc', text: t('gw_iface_local_desc') })),
    el('button', {
      type: 'button',
      class: 'format-card',
      'aria-pressed': !isLocalBind ? 'true' : 'false',
      disabled: !admin || !activeCfg,
      onclick: () => setInterfaceMode(true),
    },
      el('div', { class: 'format-card-head' },
        el('span', { class: 'node-ico' }, icon('globe', 'ico-sm')),
        el('span', { class: 'chip mono' + (!isLocalBind ? ' ok' : ''), text: '0.0.0.0:' + parsePort(bindAddr) })),
      el('div', { class: 'format-card-title', text: t('gw_iface_ext_title') }),
      el('div', { class: 'format-card-desc', text: t('gw_iface_ext_desc') })));

  root.append(
    el('section', { class: 'gw-section' },
      el('h2', { text: t('gw_sec_auth_title') }),
      authCards),
    el('section', { class: 'gw-section' },
      el('div', { class: 'section-bar' },
        el('div', {},
          el('h2', { text: t('gw_sec_iface_title') }),
          el('p', { class: 'form-note', text: t('gw_sec_iface_note') })),
        el('button', {
          type: 'button',
          class: 'ghost sm',
          onclick: () => navigate('/settings'),
        }, icon('settings', 'ico-xs'), el('span', { text: t('gw_open_network_settings') }))),
      ifaceCards));

  // ---- Section 2: API Keys Management Table -------------------------------
  const keysSection = el('section', { class: 'gw-section' },
    el('div', { class: 'section-bar' },
      el('div', {},
        el('h2', { text: t('gw_sec_keys_title') }),
        el('p', { class: 'form-note', text: t('gw_sec_keys_note') })),
      admin && activeCfg ? el('button', {
        type: 'button',
        class: 'primary sm',
        onclick: openGenerateDialog,
      }, icon('plus', 'ico-xs'), el('span', { text: t('gw_generate_key') })) : null));

  if (!admin) {
    keysSection.append(el('p', { class: 'settings-note', text: t('s_readonly_note') }));
  } else if (cfg.status !== 'ready') {
    keysSection.append(el('p', { class: 'dim', text: cfg.message || t('b_no_config') }));
  } else if (!keys.length) {
    keysSection.append(el('div', { class: 'empty-state compact-empty' },
      icon('key'),
      el('p', { text: t('gw_keys_empty') }),
      el('button', { type: 'button', class: 'primary', onclick: openGenerateDialog },
        icon('plus', 'ico-sm'),
        el('span', { text: t('gw_generate_key') }))));
  } else {
    const tbody = el('tbody');
    for (const k of keys) {
      const name = String(k.name || '');
      const isRevoked = k.revoked === true;
      const masked = k.key_prefix || (k.token_env ? '$' + k.token_env : '••••••••');
      const scope = Array.isArray(k.scope) && k.scope.length ? k.scope : ['local'];
      const fullKey = sessionKeys.get(name) || '';

      const editBtn = el('button', {
        type: 'button',
        class: 'ghost sm',
        onclick: () => openEditDialog(k),
      }, icon('edit', 'ico-xs'), el('span', { text: t('gw_edit_limits') }));

      const copyBtn = el('button', {
        type: 'button',
        class: 'ghost sm',
        title: fullKey ? t('gw_copy_key') : t('gw_copy_prefix'),
        onclick: async () => {
          const val = fullKey || masked;
          const ok = await copyText(val);
          toast(ok ? t('copied') : t('copy_hint'), ok ? 'ok' : '');
        },
      }, icon('copy', 'ico-xs'), el('span', { text: t('gw_copy_short') }));

      const revokeBtn = el('button', {
        type: 'button',
        class: isRevoked ? 'sm' : 'ghost sm',
        'data-field': 'revoked',
        onclick: async () => {
          revokeBtn.disabled = true;
          try {
            const res = await api('/hub/v1/keys/' + encodeURIComponent(name) + '/revoke', {
              method: 'POST',
              headers: { 'Content-Type': 'application/json' },
              body: JSON.stringify({ revoked: !isRevoked }),
            });
            const data = await readJSON(res);
            if (!res.ok) {
              toast(reason(data, res.status), 'bad');
              return;
            }
            toast(isRevoked ? t('gw_key_restored', name) : t('gw_key_revoked', name), 'ok');
            await refreshAll();
          } catch (err) {
            toast(t('s_local_fail') + err.message, 'bad');
          } finally {
            revokeBtn.disabled = false;
          }
        },
      }, el('span', { text: isRevoked ? t('gw_key_restore') : t('gw_key_revoke') }));

      const armed = deletingKey === name;
      const delBtn = el('button', {
        type: 'button',
        class: armed ? 'danger sm' : 'ghost sm',
        onclick: async () => {
          if (deletingKey !== name) {
            deletingKey = name;
            redraw();
            return;
          }
          deletingKey = '';
          try {
            const res = await api('/hub/v1/keys/' + encodeURIComponent(name), { method: 'DELETE' });
            const data = await readJSON(res);
            if (!res.ok) {
              toast(reason(data, res.status), 'bad');
              return;
            }
            sessionKeys.delete(name);
            toast(t('gw_key_deleted', name), 'ok');
            await refreshAll();
          } catch (err) {
            toast(t('s_local_fail') + err.message, 'bad');
          }
        },
      }, icon('trash', 'ico-xs'), el('span', { text: armed ? t('s_delete_confirm') : t('s_delete') }));

      tbody.append(el('tr', { class: isRevoked ? 'row-revoked' : '' },
        el('td', {},
          el('div', { class: 'key-name-cell' },
            icon('key', 'ico-xs'),
            el('strong', { class: 'mono', text: name })),
          el('div', { class: 'chips key-scope-chips' },
            ...scope.map((sc) => el('span', { class: 'chip info', text: sc })),
            k.rpm > 0 ? el('span', { class: 'chip', text: k.rpm + ' RPM' }) : null,
            k.tpm > 0 ? el('span', { class: 'chip', text: fmtLimitCount(k.tpm) + ' TPM' }) : null,
            k.daily_tokens > 0 ? el('span', { class: 'chip', text: fmtLimitCount(k.daily_tokens) + ' tok/day' }) : null,
            k.monthly_usd > 0 ? el('span', { class: 'chip', text: fmtMonthlyUSD(k.monthly_usd) + '/mo' }) : null)),
        el('td', { class: 'mono', 'data-field': 'key_prefix' },
          el('span', { text: masked, 'data-field': 'token_hash' })),
        el('td', {},
          el('span', { class: 'chip ' + (isRevoked ? 'bad' : 'ok'), text: isRevoked ? t('gw_status_revoked') : t('gw_status_active') })),
        el('td', { class: 'mono dim', 'data-field': 'created_at', text: fmtDate(k.created_at) }),
        el('td', {},
          el('div', { class: 'table-actions' }, editBtn, copyBtn, revokeBtn, delBtn))));
    }

    keysSection.append(el('div', { class: 'card table-card' },
      el('table', { class: 'data-table' },
        el('thead', {},
          el('tr', {},
            el('th', { text: t('gw_col_name') }),
            el('th', { text: t('gw_col_prefix') }),
            el('th', { text: t('gw_col_status') }),
            el('th', { text: t('gw_col_created') }),
            el('th', { text: t('gw_col_actions') }))),
        tbody)));
  }
  root.append(keysSection);

  // ---- Section 3: Endpoint & Export Preview -------------------------------
  const origin = location.origin;
  const models = d.models || [];
  if (!selectedModel || !models.some((m) => m.id === selectedModel)) {
    selectedModel = models[0] ? models[0].id : '';
  }

  const endpointCards = el('div', { class: 'gw-mode-grid' },
    el('div', { class: 'card ep-preview-card' + (enableOpenAI ? '' : ' is-disabled') },
      el('div', { class: 'bar-head' },
        el('div', { class: 'chips' },
          brandTile('openai', 'sm'),
          el('strong', { text: t('gw_proto_openai') })),
        el('span', { class: 'chip ' + (enableOpenAI ? 'ok' : 'bad'), text: enableOpenAI ? t('models_status_enabled') : t('models_status_disabled') })),
      el('div', { class: 'ep-url-row' },
        el('code', { class: 'mono', text: origin + '/v1' }),
        el('button', {
          type: 'button',
          class: 'ghost sm',
          onclick: async () => {
            const ok = await copyText(origin + '/v1');
            toast(ok ? t('copied') : t('copy_hint'), ok ? 'ok' : '');
          },
        }, icon('copy', 'ico-xs'), el('span', { text: t('gw_copy_short') }))),
      el('div', { class: 'dim mono ep-paths', text: '/v1/chat/completions · /v1/models · /v1/embeddings' })),
    el('div', { class: 'card ep-preview-card' + (enableAnthropic ? '' : ' is-disabled') },
      el('div', { class: 'bar-head' },
        el('div', { class: 'chips' },
          brandTile('anthropic', 'sm'),
          el('strong', { text: t('gw_proto_anthropic') })),
        el('span', { class: 'chip ' + (enableAnthropic ? 'ok' : 'bad'), text: enableAnthropic ? t('models_status_enabled') : t('models_status_disabled') })),
      el('div', { class: 'ep-url-row' },
        el('code', { class: 'mono', text: origin }),
        el('button', {
          type: 'button',
          class: 'ghost sm',
          onclick: async () => {
            const ok = await copyText(origin);
            toast(ok ? t('copied') : t('copy_hint'), ok ? 'ok' : '');
          },
        }, icon('copy', 'ico-xs'), el('span', { text: t('gw_copy_short') }))),
      el('div', { class: 'dim mono ep-paths', text: '/v1/messages (Claude Code & Anthropic SDK)' })));

  const snippetTabs = [];
  if (enableOpenAI) {
    snippetTabs.push(['openai_curl', 'OpenAI cURL'], ['openai_sdk', 'OpenAI SDK'], ['cursor', 'Cursor / Codex']);
  }
  if (enableAnthropic) {
    snippetTabs.push(['anthropic_curl', 'Anthropic cURL'], ['anthropic_sdk', 'Anthropic SDK'], ['claude', 'Claude Code']);
  }
  if (!snippetTabs.length) {
    snippetTabs.push(['openai_curl', 'OpenAI cURL']);
  }
  if (!snippetTabs.some(([id]) => id === selectedProtoTab)) {
    selectedProtoTab = snippetTabs[0][0];
  }

  const tabBar = el('div', { class: 'snippet-tabs', role: 'group' });
  const tabBtns = [];
  const pre = el('pre', { class: 'snippet-pre' });
  const modelSel = el('select', { 'aria-label': t('conn_model_label') });
  if (models.length) {
    for (const m of models) {
      modelSel.append(el('option', { value: m.id, text: m.id + ' (' + m.backend + ')' }));
    }
    modelSel.value = selectedModel;
  } else {
    modelSel.append(el('option', { value: 'qwen3:32b', text: 'qwen3:32b' }));
  }

  const activeKeyForSnippet = (revealedKey && revealedKey.key) || state.key || '';
  const updateSnippet = () => {
    for (const item of tabBtns) {
      item.btn.setAttribute('aria-pressed', item.id === selectedProtoTab ? 'true' : 'false');
    }
    pre.textContent = buildExportSnippet(selectedProtoTab, origin, modelSel.value, activeKeyForSnippet);
  };

  for (const [id, label] of snippetTabs) {
    const btn = el('button', {
      type: 'button',
      'aria-pressed': selectedProtoTab === id ? 'true' : 'false',
      text: label,
      onclick: () => {
        selectedProtoTab = id;
        updateSnippet();
      },
    });
    tabBtns.push({ id, btn });
    tabBar.append(btn);
  }
  modelSel.addEventListener('change', () => {
    selectedModel = modelSel.value;
    updateSnippet();
  });

  const copySnipBtn = el('button', {
    type: 'button',
    class: 'primary sm',
    onclick: async () => {
      const ok = await copyText(pre.textContent, pre);
      toast(ok ? t('copied') : t('copy_hint'), ok ? 'ok' : '');
    },
  }, icon('copy', 'ico-xs'), el('span', { text: t('ov_gw_copy') }));

  updateSnippet();

  root.append(
    el('section', { class: 'gw-section' },
      el('h2', { text: t('gw_sec_preview_title') }),
      endpointCards,
      el('div', { class: 'card connect-panel' },
        el('div', { class: 'connect-bar' },
          tabBar,
          el('div', { class: 'chips' }, modelSel, copySnipBtn)),
        pre)));

  if (genOpen && admin && activeCfg) {
    const dlg = buildGenerateModal();
    root.append(dlg);
    if (!dlg.open) dlg.showModal();
  }
}
