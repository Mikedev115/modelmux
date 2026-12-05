// Shared state and small helpers. Every value that came from the hub is put
// on the page as a text node, never as markup: model ids come from backends
// on other machines.
export const KEY_STORE = 'modelmux.key';

export const state = {
  key: sessionStorage.getItem(KEY_STORE) || '',
  data: null,
  keyRequired: false,
  error: null,
};

export function el(tag, attrs, ...kids) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k === 'class') node.className = v;
    else if (k === 'text') node.textContent = String(v);
    else if (k.startsWith('on') && typeof v === 'function') node.addEventListener(k.slice(2), v);
    else node.setAttribute(k, String(v));
  }
  for (const kid of kids.flat()) {
    if (kid === null || kid === undefined || kid === false) continue;
    node.append(kid instanceof Node ? kid : document.createTextNode(String(kid)));
  }
  return node;
}

// skeleton is what a page shows before its first state arrives: a shape with
// the page's rithym, not a spinner over a blank screen.
export function skeleton(rows) {
  const box = el('div', { class: 'skeleton-box', 'aria-label': 'loading' });
  for (let i = 0; i < rows; i += 1) box.append(el('div', { class: 'skeleton' }));
  return box;
}

export function fmtBytes(n) {
  if (!n) return '—';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let value = n;
  let i = 0;
  while (value >= 1024 && i < units.length - 1) {
    value /= 1024;
    i += 1;
  }
  const shown = i === 0 || value >= 10 ? Math.round(value) : value.toFixed(1);
  return shown + ' ' + units[i];
}

export function fmtUptime(seconds) {
  if (seconds === null || seconds === undefined) return '—';
  const d = Math.floor(seconds / 86400);
  const h = Math.floor((seconds % 86400) / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  if (d) return d + 'd ' + h + 'h';
  if (h) return h + 'h ' + m + 'm';
  return m + 'm';
}

export function fmtMB(mb) {
  if (!mb) return '0';
  return (mb / 1024).toFixed(1) + ' GB';
}

export async function api(path, init) {
  const headers = new Headers((init && init.headers) || {});
  if (state.key) headers.set('Authorization', 'Bearer ' + state.key);
  return fetch(path, Object.assign({}, init, { headers }));
}

export function setKey(value) {
  state.key = String(value || '').trim();
  if (state.key) sessionStorage.setItem(KEY_STORE, state.key);
  else sessionStorage.removeItem(KEY_STORE);
}

export function backendOf(data, name) {
  return ((data && data.backends) || []).find((b) => b.name === name) || null;
}

export function modelsOn(data, backend) {
  return ((data && data.models) || []).filter((m) => m.backend === backend);
}
