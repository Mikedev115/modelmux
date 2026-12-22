// One vocabulary for what a model or a backend is doing. Every page draws its
// badge, progress bar and reason from here, so a model that is loading reads
// the same on its card, on Try and in the console.

import { el, state } from '/ui/lib.js';
import { t } from '/ui/i18n.js';

const ACTIVE = ['waiting', 'loading', 'stopping'];

const FAILURES = {
  port_busy: () => t('st_fail_port_busy'),
  no_memory: () => t('st_fail_no_memory'),
  exited: () => t('st_fail_exited'),
  crashed: () => t('st_fail_crashed'),
  timeout: () => t('st_fail_timeout'),
  start_failed: () => t('st_fail_start_failed'),
};

const OFFLINE = {
  timeout: () => t('st_off_timeout'),
  refused: () => t('st_off_refused'),
  dns: () => t('st_off_dns'),
  unauthorized: () => t('st_off_unauthorized'),
  error: () => t('st_off_error'),
};

function phaseOf(m) {
  return (m.status && m.status.phase) || '';
}

export function isActive(m) {
  return ACTIVE.includes(phaseOf(m));
}

export function anyActive(data) {
  return Boolean(data && (data.models || []).some(isActive));
}

function look(m) {
  switch (phaseOf(m)) {
    case 'waiting': return { key: 'waiting', tone: 'warn', spin: true, text: t('st_waiting') };
    case 'loading': return { key: 'loading', tone: 'info', spin: true, text: t('st_loading') };
    case 'stopping': return { key: 'stopping', tone: '', spin: true, text: t('st_stopping') };
    case 'failed': return { key: 'failed', tone: 'bad', text: m.status.code === 'crashed' ? t('st_crashed') : t('st_failed') };
    default: return m.loaded
      ? { key: 'loaded', tone: 'ok', text: t('state_loaded') }
      : { key: 'idle', tone: '', text: t('state_idle') };
  }
}

function fmtSeconds(ms) {
  const s = Math.max(0, ms / 1000);
  if (s < 10) return s.toFixed(1) + 's';
  if (s < 60) return Math.round(s) + 's';
  return Math.floor(s / 60) + 'm ' + String(Math.round(s % 60)).padStart(2, '0') + 's';
}

function fillChip(chip, m) {
  const v = look(m);
  if (chip.dataset.state === v.key + v.text) return;
  chip.dataset.state = v.key + v.text;
  chip.className = 'chip' + (v.tone ? ' ' + v.tone : '');
  chip.replaceChildren(
    v.spin ? el('span', { class: 'spin' }) : el('span', { class: 'dot' + (v.tone ? ' ' + v.tone : '') }),
    el('span', { text: v.text }));
}

// modelChip is the badge. It keeps itself current through patchStatus.
export function modelChip(m) {
  const chip = el('span', { 'data-status-chip': m.id });
  fillChip(chip, m);
  return chip;
}

function fillSlot(slot, m) {
  if (m && isActive(m)) {
    const st = m.status;
    // A bar already on screen is moved, not rebuilt: a new element would
    // restart its animation on every poll.
    let bar = slot.querySelector('progress');
    if (!bar || slot.dataset.phase !== st.phase) {
      slot.dataset.phase = st.phase;
      bar = el('progress', { class: 'load-progress', max: '1', 'aria-label': look(m).text + ' ' + m.id });
      slot.replaceChildren(el('div', { class: 'load-head' }, el('span', { class: 'load-what' }), el('span', { class: 'load-num mono' })), bar);
    }
    const known = typeof st.progress === 'number';
    if (known) bar.value = st.progress;
    else bar.removeAttribute('value');
    const parts = [];
    if (st.phase === 'loading' && !known && st.last_load_ms) parts.push(t('st_last_load', fmtSeconds(st.last_load_ms)));
    slot.querySelector('.load-what').textContent = [
      st.phase === 'waiting' ? t('st_waiting_long') : st.phase === 'stopping' ? t('st_stopping_long') : t('st_loading_long'),
      ...parts].join(' · ');
    slot.querySelector('.load-num').textContent = (known ? Math.round(st.progress * 100) + '% · ' : '') + fmtSeconds(st.elapsed_ms || 0);
    slot.className = 'load-slot is-' + st.phase;
    slot.hidden = false;
    return;
  }
  if (m && phaseOf(m) === 'failed') {
    const st = m.status;
    const key = 'failed ' + st.code + (st.detail || '');
    if (slot.dataset.phase !== key) {
      slot.dataset.phase = key;
      slot.className = 'load-slot is-failed';
      slot.replaceChildren(...reasonNodes(FAILURES[st.code] || FAILURES.start_failed, st.detail));
    }
    slot.hidden = false;
    return;
  }
  slot.dataset.phase = '';
  slot.hidden = true;
  slot.replaceChildren();
}

function reasonNodes(say, detail) {
  return [
    el('p', { class: 'load-reason', text: say() }),
    detail ? el('p', { class: 'load-detail mono', text: detail, title: detail }) : null,
  ].filter(Boolean);
}

// loadSlot is the place a model's progress bar, or the reason it failed,
// appears in. It stays empty and hidden the rest of the time.
export function loadSlot(id) {
  const slot = el('div', { class: 'load-slot', 'data-load-slot': id });
  fillSlot(slot, find(id));
  return slot;
}

function find(id) {
  return ((state.data && state.data.models) || []).find((m) => m.id === id);
}

// patchStatus brings every badge and bar on screen up to date in place.
export function patchStatus() {
  for (const slot of document.querySelectorAll('[data-load-slot]')) fillSlot(slot, find(slot.dataset.loadSlot));
  for (const chip of document.querySelectorAll('[data-status-chip]')) {
    const m = find(chip.dataset.statusChip);
    if (m) fillChip(chip, m);
  }
}

// backendOnline is what the hub found when it asked, not a guess from the
// model count: a server with no model installed is still there.
export function backendOnline(b) {
  return Boolean(b && b.online);
}

export function backendChip(b, count) {
  const on = backendOnline(b);
  return el('span', { class: 'chip ' + (on ? 'ok' : 'bad') },
    el('span', { class: 'dot ' + (on ? 'ok' : 'bad') }),
    el('span', { text: on ? t('b_status_online', String(count)) : t('b_status_offline') }));
}

// backendReason is why a backend is offline, or null. b is missing when the
// entry is saved but the hub did not start it, which happens to a llama.cpp
// entry with no model file on disk.
export function backendReason(b, kind) {
  if (backendOnline(b)) return null;
  const box = (say, detail) => el('div', { class: 'load-slot is-failed' }, ...reasonNodes(say, detail));
  if (!b) return kind === 'llamacpp' ? box(() => t('st_off_no_files'), '') : null;
  const p = b.problem || {};
  return box(OFFLINE[p.code] || OFFLINE.error, p.detail);
}
