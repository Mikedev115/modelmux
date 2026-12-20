import {
  api,
  backendKind,
  copyText,
  el,
  modelsOn,
  skeleton,
  toast,
} from '/ui/lib.js';
import { t } from '/ui/i18n.js';
import { brandTile, icon, inferBrand } from '/ui/icons.js';

let selectedClient = 'claude';
let selectedModel = '';

export function buildClientSnippet(client, origin, model, key) {
  const endpoint = origin + '/v1';
  const target = model || 'qwen3:32b';
  const apiKey = key || '$MODELMUX_TOKEN';
  switch (client) {
    case 'claude':
      return '# Claude Code CLI (Anthropic Messages API -> any model in hub)\n'
        + 'export ANTHROPIC_BASE_URL="' + origin + '"\n'
        + 'export ANTHROPIC_API_KEY="' + apiKey + '"\n'
        + 'claude --model ' + target;
    case 'cursor':
      return '// Cursor / Codex -> Override OpenAI Base URL\n'
        + '{\n'
        + '  "baseURL": "' + endpoint + '",\n'
        + '  "apiKey": "' + apiKey + '",\n'
        + '  "model": "' + target + '"\n'
        + '}';
    case 'anthropic_sdk':
      return 'import Anthropic from "@anthropic-ai/sdk";\n\n'
        + 'const client = new Anthropic({\n'
        + '  baseURL: "' + origin + '",\n'
        + '  apiKey: "' + apiKey + '",\n'
        + '});\n\n'
        + 'const msg = await client.messages.create({\n'
        + '  model: "' + target + '",\n'
        + '  max_tokens: 1024,\n'
        + '  messages: [{ role: "user", content: "Hello from modelmux!" }],\n'
        + '});';
    case 'openai_sdk':
      return 'import OpenAI from "openai";\n\n'
        + 'const client = new OpenAI({\n'
        + '  baseURL: "' + endpoint + '",\n'
        + '  apiKey: "' + apiKey + '",\n'
        + '});\n\n'
        + 'const res = await client.chat.completions.create({\n'
        + '  model: "' + target + '",\n'
        + '  messages: [{ role: "user", content: "Hello from modelmux!" }],\n'
        + '});';
    case 'ollama':
      return '# Point Ollama CLI or Open WebUI at modelmux Hub\n'
        + 'export OLLAMA_HOST="' + origin + '"\n'
        + 'ollama list\n'
        + 'ollama run ' + target;
    default:
      return 'curl ' + origin + '/v1/messages \\\n'
        + '  -H "x-api-key: ' + apiKey + '" \\\n'
        + '  -H "anthropic-version: 2023-06-01" \\\n'
        + '  -H "Content-Type: application/json" \\\n'
        + '  -d \'{"model":"' + target + '","max_tokens":256,"messages":[{"role":"user","content":"Hello"}]}\'';
  }
}

export async function saveGatewayFormat(mode, state) {
  try {
    const res = await api('/hub/v1/gateway', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ api_format: mode }),
    });
    const body = await res.json().catch(() => null);
    if (!res.ok) {
      const msg = (body && body.error && body.error.message) || String(res.status);
      toast(t('fmt_save_fail') + msg, 'bad');
      return false;
    }
    if (state.data) state.data.api_format = mode;
    if (state.config) state.config.api_format = mode;
    toast(t('fmt_saved', t('fmt_' + mode)), 'ok');
    window.dispatchEvent(new Event('modelmux:refresh'));
    return true;
  } catch (err) {
    toast(t('fmt_save_fail') + err.message, 'bad');
    return false;
  }
}

export function render(root, state) {
  const d = state.data;

  root.append(
    el('div', { class: 'page-head' },
      el('div', { class: 'page-head-text' },
        el('h1', { text: t('conn_title') }),
        el('p', { class: 'lede', text: t('conn_lede') }))),
  );

  if (!d) {
    root.append(skeleton(5));
    return;
  }

  const fmt = d.api_format || 'dual';
  const admin = d.admin === true;
  const origin = location.origin;
  const models = d.models || [];
  const backends = d.backends || [];
  if (!selectedModel || !models.some((m) => m.id === selectedModel)) {
    selectedModel = models[0] ? models[0].id : '';
  }

  // ---- Step 1: Gateway API Export Format cards ----------------------------
  const modes = [
    {
      id: 'dual',
      title: t('conn_dual_title'),
      desc: t('conn_dual_desc'),
      badge: t('conn_recommended'),
      logos: ['openai', 'anthropic'],
    },
    {
      id: 'anthropic',
      title: t('conn_anthropic_title'),
      desc: t('conn_anthropic_desc'),
      badge: '/v1/messages',
      logos: ['anthropic'],
    },
    {
      id: 'openai',
      title: t('conn_openai_title'),
      desc: t('conn_openai_desc'),
      badge: '/v1/chat/completions',
      logos: ['openai'],
    },
  ];

  const cards = el('div', { class: 'format-cards' });
  for (const m of modes) {
    const active = fmt === m.id;
    const logoWrap = el('div', { class: 'chips' }, ...m.logos.map((b) => brandTile(b, 'sm')));
    const card = el('button', {
      type: 'button',
      class: 'format-card',
      'aria-pressed': active ? 'true' : 'false',
      disabled: !admin,
      title: admin ? m.title : t('b_no_scope'),
      onclick: async () => {
        if (!admin) return;
        await saveGatewayFormat(m.id, state);
      },
    },
      el('div', { class: 'format-card-head' },
        logoWrap,
        el('span', { class: 'chip' + (active ? ' ok' : ''), text: active ? t('conn_active') : m.badge })),
      el('div', { class: 'format-card-title', text: m.title }),
      el('div', { class: 'format-card-desc', text: m.desc }));
    cards.append(card);
  }

  root.append(
    el('h2', { text: t('conn_step1') }),
    cards,
  );

  // ---- Unified Hub Pool proof card ----------------------------------------
  const poolChips = el('div', { class: 'pool-bar' });
  for (const b of backends) {
    const kind = backendKind(b.name);
    const brand = inferBrand(b.name, kind, b.remote);
    const count = modelsOn(d, b.name).length;
    poolChips.append(
      el('span', { class: 'pool-chip' },
        brandTile(brand, 'sm'),
        el('span', { text: b.name }),
        el('span', { class: 'dim mono', text: '(' + count + ')' })),
    );
  }

  root.append(
    el('div', { class: 'card' },
      el('div', { class: 'bar-head' },
        el('strong', { text: t('conn_pool_title') }),
        el('span', { class: 'chip ok', text: String(backends.length) + ' · ' + String(models.length) })),
      el('p', { class: 'form-note', text: t('conn_pool_note') }),
      poolChips),
  );

  // ---- Step 2: Interactive Snippets ---------------------------------------
  const tabs = [
    ['claude', t('conn_tab_claude')],
    ['cursor', t('conn_tab_cursor')],
    ['anthropic_sdk', t('conn_tab_anthropic_sdk')],
    ['openai_sdk', t('conn_tab_openai_sdk')],
    ['ollama', t('conn_tab_ollama')],
    ['curl', t('conn_tab_curl')],
  ];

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

  const updateSnippet = () => {
    for (const item of tabBtns) {
      item.btn.setAttribute('aria-pressed', item.id === selectedClient ? 'true' : 'false');
    }
    pre.textContent = buildClientSnippet(selectedClient, origin, modelSel.value, state.key);
  };

  for (const [id, label] of tabs) {
    const btn = el('button', {
      type: 'button',
      'aria-pressed': selectedClient === id ? 'true' : 'false',
      text: label,
      onclick: () => {
        selectedClient = id;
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

  const copyBtn = el('button', { type: 'button', class: 'primary sm' }, icon('copy', 'ico-sm'), el('span', { text: t('ov_gw_copy') }));
  copyBtn.addEventListener('click', async () => {
    const ok = await copyText(pre.textContent, pre);
    toast(ok ? t('copied') : t('copy_hint'), ok ? 'ok' : '');
  });

  updateSnippet();

  root.append(
    el('h2', { text: t('conn_step2') }),
    el('div', { class: 'card connect-panel' },
      el('div', { class: 'connect-bar' },
        tabBar,
        el('div', { class: 'chips' }, modelSel, copyBtn)),
      pre),
  );
}
