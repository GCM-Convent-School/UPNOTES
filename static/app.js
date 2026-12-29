'use strict';
const $ = (s, r = document) => r.querySelector(s);
function h(tag, attrs, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k === 'class') e.className = v;
    else if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
    else e.setAttribute(k, v === true ? '' : v);
  }
  for (const c of kids.flat(Infinity)) {
    if (c == null || c === false) continue;
    e.append(c.nodeType ? c : document.createTextNode(c));
  }
  return e;
}
async function api(url, opts) {
  const r = await fetch(url, opts);
  if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || r.statusText);
  return r.status === 204 ? null : r.json();
}
// Boot requests are started before sign-in and types are known; the first render picks them up
// here instead of asking again. Anything left over is dropped so later pages get fresh data.
const early = new Map();
function prefetch(url) { const p = api(url); p.catch(() => {}); early.set(url, p); return p; }
function get(url) { const p = early.get(url); early.delete(url); return p || api(url); }

const LABELS = { notes: 'Class Notes', papers: 'Past Papers', revision: 'Revision Summaries', worksheets: 'Worksheets', qbank: 'Question Bank' };
const LEVELS = { easy: 'Easy', medium: 'Medium', hard: 'Hard' };
const ICONS = { notes: '📘', papers: '📝', revision: '💡', worksheets: '✏️', qbank: '🗂️' };
// Types are managed by admins (Settings tab): LABELS is refilled from /api/types before the first page is drawn.
function paintCounts() { if (counts) document.querySelectorAll('[data-count]').forEach(e => { if (e.dataset.count !== 'notices') e.textContent = counts[e.dataset.count] || ''; }); }
async function loadTypes() {
  try {
    const d = await (await fetch('/api/types')).json();
    for (const k of Object.keys(LABELS)) delete LABELS[k];
    for (const t of d.types) LABELS[t.key] = t.label;
    document.querySelectorAll('.menu a[data-nav^="type:"]').forEach(a => a.remove());
    const nav = d.types.map(t => h('a', { href: '#/?type=' + t.key, 'data-nav': 'type:' + t.key },
      h('i', null, ICONS[t.key] || '📑'), h('span', null, t.label === 'Revision Summaries' ? 'Revision' : t.label), h('em', { class: 'count', 'data-count': t.key })));
    $('#typeTitle').after(...nav);
    paintCounts();
  } catch {}
}
const S = {
  type: sessionStorage.getItem('gcm_type') || '',
  sort: localStorage.getItem('gcm_sort') || 'name',
  view: localStorage.getItem('gcm_view') || 'grid',
};
if (!['name', 'new', 'popular'].includes(S.sort)) S.sort = 'name';
if (!['grid', 'list'].includes(S.view)) S.view = 'grid';
const app = $('#app');
let renderId = 0, lastBase = null, openedInApp = false, counts = null;

/* ---------- saved list (browser only, no login) ---------- */
function savedIds() {
  try {
    const v = JSON.parse(localStorage.getItem('gcm_saved') || '[]');
    return Array.isArray(v) ? v.filter(x => typeof x === 'string' && x) : [];
  } catch { return []; }
}
function isSaved(id) { return savedIds().includes(id); }
const starLabel = (on, name) => (on ? 'Remove from saved list' : 'Save for later') + (name ? ': ' + name : '');
function toggleSaved(id) {
  let l = savedIds();
  const on = !l.includes(id);
  l = on ? [id, ...l] : l.filter(x => x !== id);
  localStorage.setItem('gcm_saved', JSON.stringify(l.slice(0, 200)));
  updateSavedCount();
  document.querySelectorAll('[data-star-id]').forEach(b => {
    if (b.dataset.starId === id) { b.classList.toggle('on', on); b.setAttribute('aria-pressed', on); b.title = starLabel(on); b.setAttribute('aria-label', starLabel(on, b.dataset.starName)); }
  });
  if (R && lastBase && lastBase.startsWith('#/saved')) lastBase = null;
  toast(on ? 'Saved to your study list' : 'Removed from your study list');
  return on;
}
function updateSavedCount() { $('#savedCount').textContent = savedIds().length; }
function starBtn(n, cls) {
  const b = h('button', { class: 'star ' + (cls || ''), type: 'button', 'data-star-id': n.id, 'data-star-name': n.name ? niceName(n) : '' }, '★');
  const sync = () => { const on = isSaved(n.id); b.classList.toggle('on', on); b.setAttribute('aria-pressed', on); b.title = starLabel(on); b.setAttribute('aria-label', starLabel(on, b.dataset.starName)); };
  sync();
  b.addEventListener('click', e => {
    e.stopPropagation();
    toggleSaved(n.id); sync();
    if (location.hash.startsWith('#/saved')) route(true);
  });
  return b;
}
function announce(msg) { const r = $('#sr'); if (r) { r.textContent = ''; setTimeout(() => { r.textContent = msg; }, 60); } }
let toastTimer;
function toast(msg) {
  const t = $('#toast'); t.textContent = msg; t.hidden = false;
  clearTimeout(toastTimer); toastTimer = setTimeout(() => t.hidden = true, 2200);
}

/* ---------- accounts & reading progress (stored on the server, per student) ---------- */
let ME = null, PROG = {}, libTotal = 0, progressDirty = false;
const saveTimers = {};
const getProg = id => PROG[id] || null;
function setProg(id, patch) {
  if (!ME) return; // progress is only tracked for signed-in students
  const nx = { ...(PROG[id] || { p: 0, n: 0, d: false, name: '' }), ...patch, t: Date.now() };
  if (nx.n && nx.p >= nx.n) nx.d = true;
  PROG[id] = nx;
  clearTimeout(saveTimers[id]); saveTimers[id] = setTimeout(() => flushSave(id), 1500);
}
function flushSave(id) {
  clearTimeout(saveTimers[id]); delete saveTimers[id];
  const e = PROG[id];
  if (!ME || !e || !e.n) return;
  fetch('/api/me/progress/' + encodeURIComponent(id), { method: 'PUT', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ p: e.p, n: e.n }), keepalive: true }).catch(() => {});
}
const flushAll = () => Object.keys(saveTimers).forEach(flushSave);
window.addEventListener('pagehide', flushAll);
document.addEventListener('visibilitychange', () => { if (document.hidden) flushAll(); });
const pctOf = e => !e ? 0 : e.d ? 100 : (e.n ? Math.min(99, Math.round(e.p / e.n * 100)) : 0);
const doneCount = () => Math.min(Object.values(PROG).filter(e => e.d).length, libTotal);
function progBar(percent, opt = {}) {
  return h('div', null,
    h('div', { class: 'prog ' + (opt.cls || ''), role: 'progressbar', 'aria-valuemin': 0, 'aria-valuemax': 100, 'aria-valuenow': percent },
      h('i', { style: `width:${percent}%` })),
    opt.label ? h('div', { class: 'prog-label' }, h('span', null, opt.label[0]), h('span', null, opt.label[1])) : null);
}
function updateSideProg() {
  const box = $('#sideProg'); if (!box) return;
  if (!ME) {
    box.replaceChildren(h('b', null, 'Track your progress'), h('small', null, 'Sign in to save where you stop reading.'),
      h('button', { class: 'btn pri', style: 'margin-top:8px;width:100%', onclick: () => authDialog('login') }, 'Sign in'));
    return;
  }
  const done = doneCount(), p = libTotal ? Math.round(done / libTotal * 100) : 0;
  box.replaceChildren(h('b', null, 'My progress'), h('small', null, `${done} of ${libTotal} documents read`), progBar(p, { cls: 'green' }));
}

/* ---------- sign in / account ---------- */
function modal(title, body) {
  const opener = document.activeElement;
  const close = () => { ov.remove(); document.removeEventListener('keydown', onKey); if (opener && opener.focus && document.contains(opener)) opener.focus(); };
  const onKey = e => {
    if (e.key === 'Escape') { close(); return; }
    if (e.key !== 'Tab') return;
    const f = [...ov.querySelectorAll('button,input,a[href],select,textarea')].filter(x => !x.disabled && x.offsetParent);
    if (!f.length) return;
    const first = f[0], last = f[f.length - 1];
    if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
    else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
    else if (!ov.contains(document.activeElement)) { e.preventDefault(); first.focus(); }
  };
  const ov = h('div', { class: 'modal-ov', onclick: e => { if (e.target === ov) close(); } },
    h('div', { class: 'modal', role: 'dialog', 'aria-modal': 'true', 'aria-label': title },
      h('button', { class: 'modal-x', type: 'button', 'aria-label': 'Close', onclick: close }, '✕'), body));
  document.addEventListener('keydown', onKey);
  document.body.append(ov);
  const f = ov.querySelector('input'); if (f) f.focus();
  return close;
}
function authDialog(mode) {
  const reg = mode === 'register';
  const err = h('p', { class: 'form-err', role: 'alert' });
  const field = (label, name, type, extra) => {
    const input = h('input', { name, type: type || 'text', required: !extra || !extra.optional, autocomplete: (extra && extra.ac) || 'off', maxlength: 100, placeholder: (extra && extra.ph) || '',
      autocapitalize: name === 'username' ? 'none' : null, spellcheck: name === 'username' || type === 'password' ? 'false' : null, minlength: reg && type === 'password' ? 6 : null });
    if (type !== 'password') return h('label', { class: 'fld' }, h('span', null, label), input);
    const tog = h('button', { class: 'pw-toggle', type: 'button', 'aria-label': 'Show password', 'aria-pressed': 'false', onclick: () => {
      const show = input.type === 'password'; input.type = show ? 'text' : 'password';
      tog.textContent = show ? 'Hide' : 'Show'; tog.setAttribute('aria-pressed', String(show)); tog.setAttribute('aria-label', show ? 'Hide password' : 'Show password');
    } }, 'Show');
    return h('label', { class: 'fld' }, h('span', null, label), h('div', { class: 'pw-wrap' }, input, tog));
  };
  const form = h('form', { class: 'auth' },
    h('h2', null, reg ? 'Create your account' : 'Welcome back'),
    h('p', { class: 'sub' }, reg ? 'Your reading progress is saved to your account, on any device.' : 'Students and teachers/admins sign in here.'),
    reg ? field('Full name', 'name', 'text', { ac: 'name' }) : null,
    reg ? field('Class (optional)', 'class', 'text', { optional: true, ph: 'e.g. Class 10' }) : null,
    field(reg ? 'Username' : 'Username or mobile number', 'username', 'text', { ac: 'username', ph: reg ? 'letters, numbers, . - _' : 'students: username · teachers: username or mobile' }),
    field('Password', 'password', 'password', { ac: reg ? 'new-password' : 'current-password', ph: reg ? 'at least 6 characters' : '' }),
    err,
    h('button', { class: 'btn pri wide', type: 'submit' }, reg ? 'Create account' : 'Sign in'),
    h('p', { class: 'switch' }, reg ? 'Already have an account? ' : 'New here? ',
      h('a', { href: '#', onclick: e => { e.preventDefault(); closeM(); authDialog(reg ? 'login' : 'register'); } }, reg ? 'Sign in' : 'Create an account')));
  const closeM = modal(reg ? 'Create account' : 'Sign in', form);
  form.addEventListener('submit', async e => {
    e.preventDefault();
    const fd = Object.fromEntries(new FormData(form));
    const btn = form.querySelector('button[type=submit]'); const btnTxt = btn.textContent; btn.disabled = true; btn.textContent = reg ? 'Creating account…' : 'Signing in…'; err.textContent = '';
    try {
      const res = await api('/api/auth/' + (reg ? 'register' : 'login'), { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(fd) });
      if (res.user && res.user.role === 'admin') { location.href = '/admin'; return; } // admins go straight to the admin panel
      closeM(); await loadMe(); progressDirty = true; route(true);
      toast(`Welcome, ${ME ? ME.name.split(' ')[0] : ''}!`);
    } catch (x) { err.textContent = '⚠ ' + x.message; btn.disabled = false; btn.textContent = btnTxt; }
  });
}
function passwordDialog() {
  const err = h('p', { class: 'form-err', role: 'alert' });
  const form = h('form', { class: 'auth' }, h('h2', null, 'Change password'),
    h('label', { class: 'fld' }, h('span', null, 'Current password'), h('input', { name: 'old', type: 'password', required: true, autocomplete: 'current-password' })),
    h('label', { class: 'fld' }, h('span', null, 'New password'), h('input', { name: 'new', type: 'password', required: true, minlength: 6, autocomplete: 'new-password' })),
    err, h('button', { class: 'btn pri wide', type: 'submit' }, 'Update password'));
  const closeM = modal('Change password', form);
  form.addEventListener('submit', async e => {
    e.preventDefault(); err.textContent = '';
    const fd = Object.fromEntries(new FormData(form));
    try { await api('/api/auth/password', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ old: fd.old, new: fd.new }) }); closeM(); toast('✓ Password updated'); }
    catch (x) { err.textContent = '⚠ ' + x.message; }
  });
}
async function logout() {
  flushAll();
  try { await fetch('/api/auth/logout', { method: 'POST' }); } catch {}
  await loadMe(); progressDirty = true; route(true); toast('Signed out');
}
function renderAccount() {
  const box = $('#acct'); if (!box) return;
  if (!ME) { box.replaceChildren(h('button', { class: 'pill-btn', onclick: () => authDialog('login') }, '👤 Sign in')); return; }
  const menu = h('div', { class: 'acct-menu', hidden: true },
    h('div', { class: 'who' }, h('b', null, ME.name), h('small', null, '@' + ME.username)),
    ME.role === 'admin' ? h('a', { class: 'mi', href: '/admin' }, '🛠 Admin panel') : null,
    h('button', { onclick: () => { menu.hidden = true; passwordDialog(); } }, '🔑 Change password'),
    h('button', { onclick: () => { menu.hidden = true; logout(); } }, '↩ Sign out'));
  const btn = h('button', { class: 'pill-btn', type: 'button', 'aria-haspopup': 'true', 'aria-expanded': 'false', 'aria-label': 'Account menu: ' + ME.name, onclick: e => { e.stopPropagation(); menu.hidden = !menu.hidden; btn.setAttribute('aria-expanded', String(!menu.hidden)); } },
    h('span', { class: 'av' }, (ME.name[0] || '?').toUpperCase()), h('span', { class: 'an' }, ME.name.split(' ')[0]));
  box.replaceChildren(btn, menu);
}
const closeAcctMenu = () => { const m = $('#acct .acct-menu'); if (m) { m.hidden = true; const b = $('#acct .pill-btn'); if (b) b.setAttribute('aria-expanded', 'false'); } };
document.addEventListener('click', closeAcctMenu);
document.addEventListener('keydown', e => { if (e.key === 'Escape') { const m = $('#acct .acct-menu'); if (m && !m.hidden) { closeAcctMenu(); const b = $('#acct .pill-btn'); if (b) b.focus(); } } });
async function loadMe() {
  try { ME = (await api('/api/auth/me')).user; } catch { ME = null; }
  PROG = {};
  if (ME) { try { PROG = (await api('/api/me/progress')).items || {}; } catch {} }
  renderAccount(); updateSideProg();
}

/* ---------- formatting ---------- */
function fmtSize(b) {
  if (!b) return '';
  if (b < 1024 * 1024) return Math.max(1, Math.round(b / 1024)) + ' KB';
  return (b / 1048576).toFixed(1) + ' MB';
}
function fmtDate(s) {
  const d = new Date(s);
  return isNaN(d) ? '' : d.toLocaleDateString('en-IN', { day: 'numeric', month: 'short', year: 'numeric' });
}
const niceName = n => n.name.replace(/\.pdf$/i, '').replace(/_+/g, ' ').trim();
const icon = n => ICONS[n.material] || '📄';

/* ---------- navigation ---------- */
const readHref = n => '#/read/' + encodeURIComponent(n.id);
function openNode(n) { openedInApp = true; location.hash = readHref(n); }
// A real link (keyboard, middle-click and screen-reader friendly) that opens the in-app reader.
const readLink = (n, attrs, ...kids) => h('a', { href: readHref(n), onclick: () => { openedInApp = true; }, ...attrs }, ...kids);
const dlLink = (n, label) => h('a', { class: 'btn', href: `/files/${encodeURIComponent(n.id)}/download`, download: '', title: 'Download PDF', 'aria-label': 'Download ' + niceName(n), onclick: () => toast('Downloading…') }, '⬇', h('span', null, label ? ' ' + label : ' Download'));

/* ---------- cards & rows ---------- */
function metaLine(n) {
  return h('div', { class: 'meta' },
    n.size ? h('span', null, fmtSize(n.size)) : null,
    n.modified ? h('span', null, fmtDate(n.modified)) : null,
    h('span', { title: n.views + ' views' }, '👁 ' + n.views), h('span', { title: n.downloads + ' downloads' }, '⬇ ' + n.downloads));
}
const badge = n => h('div', { class: 'badges' },
  h('span', { class: 'badge b-' + n.material }, LABELS[n.material] || 'Notes'),
  n.year ? h('span', { class: 'badge b-tag' }, String(n.year)) : null,
  n.difficulty ? h('span', { class: 'badge b-tag' }, LEVELS[n.difficulty]) : null);
const byline = n => n.author ? h('div', { class: 'path', title: n.author }, '✍ ' + n.author) : null;

function cardProgress(n) {
  const e = getProg(n.id);
  return e ? progBar(pctOf(e), { cls: 'green', label: [e.d ? 'Completed ✓' : `Page ${e.p} of ${e.n}`, pctOf(e) + '%'] }) : null;
}
const ctx = n => { const t = [n.class, n.subject].filter(Boolean).join(' · '); return t ? h('div', { class: 'path', title: t }, t) : null; };
function card(n, showPath) {
  const c = h('div', { class: 'card ' + 'f-' + n.material },
    readLink(n, { class: 'thumb', 'aria-label': 'Open ' + n.name, tabindex: '-1' }, icon(n)),
    starBtn(n),
    h('div', { class: 'body' },
      badge(n),
      readLink(n, { class: 'name', title: n.name }, niceName(n)),
      showPath ? ctx(n) : null,
      byline(n),
      metaLine(n),
      cardProgress(n),
      h('div', { class: 'actions' },
        readLink(n, { class: 'btn pri grow', 'aria-label': 'Read ' + niceName(n) }, '📖 Read'), dlLink(n, ''))));
  return c;
}
function row(n, showPath) {
  return h('div', { class: 'row' },
    h('div', { class: 'ico' }, icon(n)),
    readLink(n, { class: 'main' },
      h('div', { class: 'name', title: n.name }, niceName(n)),
      showPath ? ctx(n) : null,
      byline(n),
      metaLine(n), cardProgress(n)),
    h('div', { class: 'rside' }, badge(n),
      readLink(n, { class: 'btn pri', 'aria-label': 'Read ' + niceName(n) }, '📖', h('span', null, ' Read')), dlLink(n, ''),
      starBtn(n)));
}
function items(list, showPath) {
  if (S.view === 'list') return h('div', { class: 'list' }, list.map(n => row(n, showPath)));
  return h('div', { class: 'grid' }, list.map(n => card(n, showPath)));
}
function empty(icon_, msg, extra) {
  return h('div', { class: 'empty' }, h('big', null, icon_), msg, extra ? h('div', { style: 'margin-top:12px' }, extra) : null);
}

function section(title, node) { return [h('h2', { class: 'sec' }, title), node]; }

function sortItems(list) {
  if (S.sort === 'new') return [...list].sort((a, b) => (b.modified || '').localeCompare(a.modified || ''));
  if (S.sort === 'name') return [...list].sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }));
  return list;
}

/* ---------- pages ---------- */
const DATE_LABELS = { week: 'Last 7 days', month: 'Last 30 days', '3months': 'Last 3 months', year: 'Last year' };
const SORT_LABELS = [['new', 'Newest first'], ['popular', 'Most popular'], ['name', 'Name A–Z']];
const FKEYS = ['q', 'class', 'subject', 'type', 'year', 'difficulty', 'author', 'date', 'sort'];
let curF = {}, filtersOpen = false;

function readFilters(hash, anyType) { // anyType: before custom types are known
  const qi = hash.indexOf('?');
  const sp = new URLSearchParams(qi < 0 ? '' : hash.slice(qi + 1));
  const f = {};
  for (const k of FKEYS) f[k] = (sp.get(k) || '').slice(0, 100);
  if (!anyType && !LABELS[f.type]) f.type = '';
  if (!DATE_LABELS[f.date]) f.date = '';
  if (!/^\d{4}$/.test(f.year)) f.year = '';
  if (!LEVELS[f.difficulty]) f.difficulty = '';
  if (!SORT_LABELS.some(x => x[0] === f.sort)) f.sort = 'new';
  return f;
}
function filterHash(f) {
  const sp = new URLSearchParams();
  for (const k of FKEYS) if (f[k] && !(k === 'sort' && f[k] === 'new')) sp.set(k, f[k]);
  const q = sp.toString();
  return '#/' + (q ? '?' + q : '');
}
const hasFilters = f => !!(f.q || f.class || f.subject || f.type || f.date || f.year || f.difficulty || f.author);
// Change filters without piling up browser-history entries.
function setFilters(patch) {
  const f = { ...curF, ...patch };
  if ('class' in patch && !('subject' in patch)) f.subject = '';
  history.replaceState(null, '', filterHash(f));
  route(true);
}

function closeDropdowns(except) {
  document.querySelectorAll('.dd.open').forEach(d => { if (d !== except && d._close) d._close(); });
}
document.addEventListener('click', () => closeDropdowns());
// A dropdown button with a pop-up list (keyboard: arrows, Enter, Esc).
function dropdown({ key, label, icon, color, allLabel, options, value, pill }) {
  const all = [{ value: '', label: allLabel }, ...options];
  if (value && !options.some(o => o.value === value)) all.push({ value, label: value });
  const cur = all.find(o => o.value === value) || all[0];
  const menu = h('ul', { class: 'dd-menu', role: 'listbox', hidden: true });
  const btn = h('button', { class: 'dd-btn', type: 'button', 'aria-haspopup': 'listbox', 'aria-expanded': 'false', 'aria-label': (() => { const l = label.replace(/^[^\w]+/, ''); return pill && !value ? l : `${l}: ${cur.label}`; })() },
    icon ? h('span', { class: 'ic', 'aria-hidden': 'true' }, icon) : null,
    h('span', { class: 'tx' }, h('span', { class: 'lb' }, label), h('span', { class: 'vl' }, pill && !value ? label : cur.label)),
    h('span', { class: 'chev', 'aria-hidden': 'true' }, '▾'));
  const root = h('div', { class: `dd${pill ? ' pill' : ''}${color ? ' c-' + color : ''}${value ? ' active' : ''}` }, btn, menu);
  let hl = -1;
  const lis = all.map((o, i) => {
    const li = h('li', { role: 'option', 'aria-selected': String(o.value === value), class: o.count === 0 ? 'zero' : '', onclick: e => { e.stopPropagation(); choose(o); } },
      h('span', null, o.label), o.count != null ? h('em', null, o.count) : null);
    menu.append(li); return li;
  });
  const mark = () => lis.forEach((li, i) => { li.classList.toggle('hl', i === hl); if (i === hl) li.scrollIntoView({ block: 'nearest' }); });
  function open() { closeDropdowns(root); menu.hidden = false; root.classList.add('open'); btn.setAttribute('aria-expanded', 'true'); hl = Math.max(0, all.findIndex(o => o.value === value)); mark(); }
  function close() { menu.hidden = true; root.classList.remove('open'); btn.setAttribute('aria-expanded', 'false'); }
  function choose(o) { close(); if (o.value !== value) setFilters({ [key]: o.value }); }
  root._close = close;
  btn.addEventListener('click', e => { e.stopPropagation(); menu.hidden ? open() : close(); });
  btn.addEventListener('keydown', e => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      if (menu.hidden) return open();
      hl = (hl + (e.key === 'ArrowDown' ? 1 : -1) + all.length) % all.length; mark();
    } else if ((e.key === 'Enter' || e.key === ' ') && !menu.hidden) { e.preventDefault(); choose(all[hl]); }
    else if (e.key === 'Escape' && !menu.hidden) { e.stopPropagation(); close(); }
    else if (e.key === 'Tab') close();
  });
  return root;
}

function greeting() {
  const hr = new Date().getHours();
  return hr < 12 ? 'Good morning 👋' : hr < 17 ? 'Good afternoon 👋' : 'Good evening 👋';
}
function progressCard(total) {
  if (!ME) {
    return h('div', { class: 'pcard guest' },
      h('div', null, h('h3', null, 'Track your study progress'),
        h('p', { class: 'gp' }, 'Create a free account to save where you stop reading, see how much you have finished and continue on any device.'),
        h('div', { class: 'gbtns' },
          h('button', { class: 'btn pri', onclick: () => authDialog('register') }, 'Create account'),
          h('button', { class: 'btn ghost', onclick: () => authDialog('login') }, 'Sign in'))));
  }
  const all = Object.entries(PROG);
  const done = doneCount();
  const p = total ? Math.round(done / total * 100) : 0;
  const cont = all.filter(([, e]) => !e.d && e.p > 0).sort((a, b) => b[1].t - a[1].t).slice(0, 3);
  return h('div', { class: 'pcard' },
    h('div', null, h('h3', null, 'Your study progress'),
      h('div', { class: 'big' }, String(done), h('small', null, ` / ${total} documents read`)),
      progBar(p, { cls: 'dark', label: ['Completed', p + '%'] })),
    h('div', null, h('h3', null, 'Continue reading'),
      h('div', { class: 'cont' }, cont.length ? cont.map(([id, e]) =>
        h('a', { href: '#/read/' + encodeURIComponent(id), onclick: () => { openedInApp = true; } },
          h('div', { class: 't' }, e.name || 'Document'),
          progBar(pctOf(e), { cls: 'dark', label: [`Page ${e.p} of ${e.n}`, pctOf(e) + '%'] })))
        : h('div', { class: 'none' }, 'Open any document and your place is saved automatically.'))));
}

/* ---------- notice board ---------- */
const fetchNotices = () => get('/api/notices').then(d => d.items || []).catch(() => []);
function noticeCard(n) {
  return h('article', { class: 'notice' + (n.pinned ? ' pin' : '') },
    h('div', { class: 'nh' }, n.pinned ? h('span', { class: 'tag' }, '📌 Pinned') : null, h('b', null, n.title), h('time', null, fmtDate(n.created))),
    h('p', null, n.body));
}
async function pageNotices(rid) {
  const list = await fetchNotices();
  if (rid !== renderId) return;
  setNoticeCount(list.length);
  app.replaceChildren(h('div', { class: 'page-head' }, h('h1', null, '📢 Notice board'), h('p', null, 'Updates and announcements from your teachers.')),
    list.length ? h('div', { class: 'notices' }, list.map(noticeCard)) : empty('📭', 'No notices right now. Check back later.'));
  document.title = 'Notice board · UPNOTES';
}
function setNoticeCount(n) { document.querySelectorAll('[data-count="notices"]').forEach(e => { e.textContent = n || ''; }); }

/* ---------- homepage: class -> subject -> read ---------- */
const myClass = () => localStorage.getItem('gcm_class') || '';
const shortClass = c => c.replace(/^(class|grade)\s+/i, '');
const byNumber = (a, b) => a.name.localeCompare(b.name, undefined, { numeric: true });
const step = (num, title, ...kids) => h('section', { class: 'step reveal' },
  h('div', { class: 'step-head' }, h('span', { class: 'step-no', 'aria-hidden': 'true' }, num), h('h2', null, title)), ...kids);

function classPicker(classes, total) {
  const subjects = h('div', { class: 'subjects' });
  let pick = classes.some(c => c.name === myClass()) ? myClass() : '';
  const tiles = classes.map(c => h('button', { class: 'ctile', type: 'button', 'aria-pressed': 'false', 'data-class': c.name, 'aria-label': `${c.name}, ${c.count} documents`,
    onclick: () => select(c.name, true) },
    h('b', null, shortClass(c.name)), h('small', null, `${c.count} ${c.count === 1 ? 'file' : 'files'}`)));
  async function select(name, byUser) {
    pick = name;
    localStorage.setItem('gcm_class', name);
    tiles.forEach(t => t.setAttribute('aria-pressed', String(t.dataset.class === name)));
    subjects.replaceChildren(h('p', { class: 'hint' }, 'Loading subjects…'));
    try {
      const d = await api('/api/explore?' + new URLSearchParams({ limit: 1, class: name }));
      if (pick !== name) return; // a newer choice won
      const list = d.facets.subjects.filter(x => x.count > 0).sort(byNumber);
      subjects.replaceChildren(
        ...list.map((x, i) => h('a', { class: 'stile', style: `--i:${i}`, href: filterHash({ class: name, subject: x.name, sort: 'new' }) },
          h('b', null, x.name), h('small', null, `${x.count} ${x.count === 1 ? 'file' : 'files'}`), h('i', { 'aria-hidden': 'true' }, '→'))),
        h('a', { class: 'stile all', style: `--i:${list.length}`, href: filterHash({ class: name, sort: 'new' }) },
          h('b', null, `Everything in ${name}`), h('small', null, `${d.total} ${d.total === 1 ? 'file' : 'files'}`), h('i', { 'aria-hidden': 'true' }, '→')));
      if (byUser) { announce(`${list.length} subjects for ${name}`); subjects.closest('.step').scrollIntoView({ behavior: 'smooth', block: 'nearest' }); }
    } catch {
      if (pick === name) subjects.replaceChildren(h('p', { class: 'hint' }, 'Could not load subjects. ', h('button', { class: 'btn', type: 'button', onclick: () => select(name) }, 'Try again')));
    }
  }
  const out = [
    step('01', 'Which class are you in?', h('div', { class: 'ctiles', role: 'group', 'aria-label': 'Choose your class' }, tiles)),
    step('02', 'Pick a subject', subjects),
  ];
  if (pick) select(pick); else subjects.replaceChildren(h('p', { class: 'hint' }, 'Choose your class above and your subjects appear here. We remember it for next time.'));
  return out;
}

function homeView(d, home, notices) {
  const search = h('form', { class: 'hsearch', role: 'search', onsubmit: e => {
    e.preventDefault();
    const q = e.target.elements.hq.value.trim();
    if (q) location.hash = filterHash({ q, sort: 'new' });
  } },
    h('input', { name: 'hq', type: 'search', placeholder: 'Chapter or topic…', 'aria-label': 'Search notes', enterkeyhint: 'search', autocomplete: 'off' }),
    h('button', { type: 'submit' }, 'Search'));
  const latest = notices[0];
  const hero = h('header', { class: 'hero' },
    h('p', { class: 'eyebrow' }, `${greeting()} · GCM Convent School study portal`),
    h('h1', null, 'Learning together, ', h('span', null, 'working together.')),
    h('p', { class: 'lead' }, `${home.files} notes, papers and worksheets from your teachers. Free to read, no sign-in needed.`),
    search,
    latest ? h('a', { class: 'latest', href: '#/notices' }, h('em', null, 'Latest'), h('span', null, latest.title), h('i', { 'aria-hidden': 'true' }, '→')) : null);
  const classes = [...d.facets.classes].filter(c => c.count > 0).sort(byNumber);
  const recent = home.recent.length
    ? h('section', { class: 'step reveal' }, h('div', { class: 'step-head' }, h('span', { class: 'step-no', 'aria-hidden': 'true' }, 'New'), h('h2', null, 'Fresh from your teachers')), items(home.recent, true))
    : empty('📂', 'Nothing has been added yet. New uploads appear here after the next sync.');
  return [
    hero,
    ME ? progressCard(home.files) : null, // returning students resume first
    classes.length ? classPicker(classes, home.files) : null,
    recent,
    ME ? null : progressCard(home.files), // visitors meet the sign-up pitch last
  ];
}

// Sections fade up as they scroll into view; content stays visible without motion support.
const revealer = ('IntersectionObserver' in window && !matchMedia('(prefers-reduced-motion: reduce)').matches)
  ? new IntersectionObserver(es => es.forEach(e => { if (e.isIntersecting) { e.target.classList.add('in'); revealer.unobserve(e.target); } }), { rootMargin: '0px 0px -60px 0px' })
  : null;
function revealAll() { app.querySelectorAll('.reveal').forEach(e => { if (revealer) { e.classList.add('wait'); revealer.observe(e); } }); }

function exploreURL(f) {
  const params = new URLSearchParams({ limit: hasFilters(f) ? 24 : 1 });
  for (const k of FKEYS) if (f[k]) params.set(k, f[k]);
  return '/api/explore?' + params;
}
async function pageLibrary(f, rid) {
  curF = f;
  const dashboard = !hasFilters(f);
  const [d, home, notices] = await Promise.all([get(exploreURL(f)), dashboard ? get('/api/home') : null, dashboard ? fetchNotices() : null]);
  if (rid !== renderId) return;
  const fc = d.facets;
  const types = fc.types.map(t => ({ value: t.name, label: LABELS[t.name], count: t.count }));
  const dates = fc.dates.map(t => ({ value: t.name, label: DATE_LABELS[t.name], count: t.count }));
  const classes = fc.classes.map(c => ({ value: c.name, label: c.name, count: c.count }));
  const subjects = fc.subjects.map(c => ({ value: c.name, label: c.name, count: c.count }));

  const years = fc.years.map(t => ({ value: t.name, label: t.name, count: t.count }));
  const levels = fc.difficulties.map(t => ({ value: t.name, label: LEVELS[t.name], count: t.count }));
  const authors = fc.authors.map(t => ({ value: t.name, label: t.name, count: t.count }));
  // these dropdowns appear only once some file carries the detail
  const extra = (key, label, allLabel, options) => options.length || f[key] ? dropdown({ key, label, allLabel, options, value: f[key], pill: true }) : null;

  if (home) { libTotal = home.files; updateSideProg(); setNoticeCount(notices.length); }
  document.body.classList.toggle('is-home', dashboard);
  if (dashboard) {
    app.replaceChildren(...homeView(d, home, notices).flat().filter(Boolean));
    revealAll();
    if (!R) document.title = 'UPNOTES · GCM Convent School';
    announce('Dashboard');
    return;
  }
  const out = [];
  const parts = [f.class, f.subject, f.type ? LABELS[f.type] : '', f.year, LEVELS[f.difficulty], f.author, f.q ? `“${f.q}”` : ''].filter(Boolean);
  out.push(h('div', { class: 'page-head' },
    h('a', { class: 'back', href: '#/' }, '← Home'),
    h('h1', null, parts.join(' · ') || 'Results'),
    h('p', null, `${d.total} ${d.total === 1 ? 'document' : 'documents'} found`)));
  const active = ['class', 'subject', 'type', 'date', 'year', 'difficulty', 'author'].filter(k => f[k]).length;
  // phones only (see style.css): the dropdowns stay folded away until this is pressed
  const toggle = h('button', { class: 'btn ftoggle', type: 'button', 'aria-expanded': String(filtersOpen), 'aria-controls': 'filterBlocks filterBar',
    'aria-label': active ? `Filters, ${active} active` : 'Filters', onclick: () => {
      filtersOpen = !filtersOpen; toggle.setAttribute('aria-expanded', String(filtersOpen)); closeDropdowns();
    } }, h('span', { 'aria-hidden': 'true' }, '⚙'), 'Filters', active ? h('em', null, active) : null);
  out.push(toggle);
  out.push(h('div', { class: 'blocks', id: 'filterBlocks' },
    dropdown({ key: 'class', label: 'Class', icon: '🎒', color: 'purple', allLabel: 'All classes', options: classes, value: f.class }),
    dropdown({ key: 'subject', label: 'Subject', icon: '🧪', color: 'yellow', allLabel: 'All subjects', options: subjects, value: f.subject }),
    dropdown({ key: 'type', label: 'Type', icon: '📚', color: 'blue', allLabel: 'All types', options: types, value: f.type })));

  const clear = () => { $('#q').value = ''; history.replaceState(null, '', '#/'); route(true); };
  const sortSel = h('select', { 'aria-label': 'Sort', onchange: e => setFilters({ sort: e.target.value }) },
    SORT_LABELS.map(([v, l]) => h('option', { value: v, selected: f.sort === v }, l)));
  const vb = (v, label, t) => h('button', { class: S.view === v ? 'on' : '', title: t, 'aria-label': t, onclick: () => { S.view = v; localStorage.setItem('gcm_view', v); route(true); } }, label);
  out.push(h('div', { class: 'bar', id: 'filterBar' },
    h('div', { class: 'chips' },
      dropdown({ key: 'date', label: '📅 Date added', allLabel: 'Date added', options: dates, value: f.date, pill: true }),
      extra('year', '🗓️ Year', 'All years', years),
      extra('difficulty', '🎯 Difficulty', 'All levels', levels),
      extra('author', '✍️ Author', 'All authors', authors),
      f.q ? h('span', { class: 'chip on' }, `“${f.q}”`) : null,
      h('button', { class: 'chip', onclick: clear }, '✕ Clear filters')),
    h('div', { class: 'tools' }, sortSel, h('div', { class: 'seg' }, vb('grid', '▦', 'Grid view'), vb('list', '☰', 'List view')))));

  const holder = h('div', null);
  if (d.items.length) {
    holder.append(items(d.items, true));
    appendMore(holder, d, f);
  } else {
    holder.append(empty('🔍', 'No documents match these filters.', h('button', { class: 'btn pri', onclick: clear }, 'Clear filters')));
  }
  out.push(holder);
  app.replaceChildren(...out.flat().filter(Boolean));
  if (!R) document.title = 'UPNOTES · GCM Convent School'; // the reader may already be open on top
  announce(`${d.total} ${d.total === 1 ? 'document' : 'documents'} found`);
}
function appendMore(holder, d, f) {
  let offset = d.items.length;
  const total = d.total;
  if (offset >= total) return;
  const btn = h('button', { class: 'btn pri', style: 'margin:18px auto;display:flex' }, 'Load more');
  btn.onclick = async () => {
    btn.disabled = true; btn.textContent = 'Loading…';
    const params = new URLSearchParams({ limit: 24, offset });
    for (const k of FKEYS) if (f[k]) params.set(k, f[k]);
    try {
      const m = await api('/api/explore?' + params);
      const list = holder.querySelector('.grid, .list');
      for (const n of m.items) list.append(S.view === 'list' ? row(n, true) : card(n, true));
      offset += m.items.length;
      if (offset >= total || !m.items.length) btn.remove(); else { btn.disabled = false; btn.textContent = 'Load more'; }
    } catch { btn.disabled = false; btn.textContent = 'Try again'; }
  };
  holder.append(btn);
}

async function pageSaved(rid) {
  const ids = savedIds();
  let list = [];
  if (ids.length) {
    const chunks = [];
    for (let i = 0; i < ids.length; i += 100) chunks.push(ids.slice(i, i + 100));
    const res = await Promise.all(chunks.map(c => api('/api/files?ids=' + encodeURIComponent(c.join(',')))));
    const byId = new Map();
    for (const d of res) for (const n of d.items) byId.set(n.id, n);
    list = ids.map(i => byId.get(i)).filter(n => n && !n.is_folder);
  }
  if (rid !== renderId) return;
  app.replaceChildren(h('h2', { class: 'sec', style: 'margin-top:0' }, '★ Your saved study list'),
    h('p', { style: 'color:var(--mute);margin-top:-4px' }, 'Your saved list stays on this device.'),
    list.length ? items(list, true) : empty('⭐', 'Nothing saved yet. Tap the star on any chapter or file to keep it here.'));
  document.title = 'Saved · UPNOTES';
}

async function route(force) {
  const hash = location.hash || '#/';
  const old = hash.match(/^#\/search\/(.*)/); // old search links -> filter page
  if (old) {
    let q = old[1];
    try { q = decodeURIComponent(q); } catch {}
    location.replace(filterHash({ q, sort: 'new' }));
    return;
  }
  const rm = hash.match(/^#\/read\/([\w-]+)/);
  if (rm) {
    let behind;
    if (!app.firstChild) { lastBase = '#/'; behind = renderBase(lastBase); } // drawn while the document loads
    openReader(rm[1]);
    return behind;
  }
  const refresh = progressDirty;
  progressDirty = false;
  closeReader();
  if (!force && !refresh && hash === lastBase && app.firstChild) return;
  lastBase = hash;
  if (refresh) { const y = window.scrollY; await renderBase(hash); window.scrollTo(0, y); return; }
  window.scrollTo(0, 0);
  await renderBase(hash);
}
const setNav = key => document.querySelectorAll('.menu a[data-nav]').forEach(a => a.classList.toggle('on', a.dataset.nav === key));
const isLibrary = hash => hash === '#/' || hash === '#' || hash.startsWith('#/?');
async function renderBase(hash) {
  const rid = ++renderId;
  const lib = isLibrary(hash);
  document.body.classList.remove('is-home');
  const f = lib ? readFilters(hash) : null;
  if (document.activeElement !== $('#q')) $('#q').value = lib ? f.q : '';
  // Re-rendering the library after a dropdown change keeps the page in place (no skeleton flash).
  if (!(lib && app.querySelector('.blocks'))) {
    app.replaceChildren(h('div', { class: 'grid' }, [1, 2, 3, 4, 5, 6].map(() => h('div', { class: 'skeleton' }))));
  }
  try {
    let m;
    if (lib) { setNav(f.type && !f.q && !f.class && !f.subject && !f.date && !f.year && !f.difficulty && !f.author ? 'type:' + f.type : 'home'); await pageLibrary(f, rid); }
    else if (hash.startsWith('#/notices')) { setNav('notices'); await pageNotices(rid); }
    else if (hash.startsWith('#/saved')) { setNav('saved'); await pageSaved(rid); }
    else { setNav('home'); location.replace('#/'); }
  } catch (e) {
    if (rid === renderId) app.replaceChildren(empty('⚠️', 'Could not load this page: ' + e.message, h('button', { class: 'btn', onclick: () => route(true) }, 'Try again')));
  }
}

/* ---------- PDF reader ---------- */
const reader = $('#reader');
let pdfLib; // pdf.js is large, so it is fetched the first time a document is opened
function loadPdfJs() {
  return pdfLib || (pdfLib = new Promise((resolve, reject) => {
    const s = h('script', { src: '/static/vendor/pdf.min.js' });
    s.onload = () => resolve();
    s.onerror = () => { s.remove(); pdfLib = null; reject(new Error('PDF viewer failed to load')); };
    document.head.append(s);
  }));
}
let R = null; // current reader state
function closeReader() {
  if (!R && reader.hidden) return;
  if (R) {
    R.gen++;
    if (R.raf) cancelAnimationFrame(R.raf);
    R.tasks.forEach(t => { try { t.cancel(); } catch {} });
    R.obs && R.obs.disconnect();
    R.pdf && R.pdf.destroy().catch(() => {});
  }
  if (R) { flushAll(); updateSideProg(); }
  R = null; openedInApp = false; reader.hidden = true; reader.replaceChildren(); document.body.style.overflow = '';
}
function exitReader() {
  if (openedInApp && history.length > 1) { openedInApp = false; history.back(); }
  else location.hash = lastBase && !lastBase.startsWith('#/read') ? lastBase : '#/';
}
async function openReader(id) {
  if (R && R.id === id) return;
  closeReader();
  progressDirty = true; // lists behind the reader are refreshed (progress bars) when it closes
  document.body.style.overflow = 'hidden';
  reader.hidden = false;
  const st = R = { id, gen: 0, zoom: 1, tasks: [], pdf: null, obs: null, pages: [], cur: 1 };
  const title = h('div', { class: 'title' }, 'Loading…');
  const pg = h('span', { class: 'pg' }, '');
  const rp = h('div', { class: 'rprog', role: 'progressbar', 'aria-label': 'Reading progress' }, h('i'));
  const scroll = h('div', { class: 'rscroll', tabindex: '-1', role: 'document', 'aria-label': 'Document pages' }, h('div', { class: 'rmsg' }, h('div', { class: 'spinner', 'aria-hidden': 'true' }), 'Opening document…'));
  const star = starBtn({ id }, '');
  star.className = 'btn'; star.textContent = '★'; star.style.cssText = 'width:auto;height:auto;border-radius:9px;font-size:18px;box-shadow:none;border:0;padding:6px 11px';
  star.classList.toggle('on', isSaved(id));
  const eid = encodeURIComponent(id);
  const dl = h('a', { class: 'btn pri', href: `/files/${eid}/download`, download: '', onclick: () => toast('Downloading…') }, '⬇', h('span', { class: 'lbl' }, ' Download'));
  const zoomLbl = h('button', { class: 'btn zlbl', type: 'button', title: 'Reset zoom', 'aria-label': 'Reset zoom to 100%', onclick: () => zoomTo(1) }, '100%');
  const zoomTo = z => { if (!st.pdf) return; st.zoom = Math.min(3, Math.max(0.5, z)); zoomLbl.textContent = Math.round(st.zoom * 100) + '%'; layout(); };
  st.setZoom = zoomTo;
  const bar = h('div', { class: 'rbar' },
    h('button', { class: 'btn', onclick: exitReader, 'aria-label': 'Close reader' }, '←', h('span', { class: 'lbl' }, ' Back')),
    title, pg,
    h('button', { class: 'btn', type: 'button', onclick: () => zoomTo(st.zoom - 0.25), 'aria-label': 'Zoom out' }, '−'),
    zoomLbl,
    h('button', { class: 'btn', type: 'button', onclick: () => zoomTo(st.zoom + 0.25), 'aria-label': 'Zoom in' }, '+'),
    star, dl);
  reader.replaceChildren(bar, rp, scroll);
  scroll.focus({ preventScroll: true });

  try {
    const viewer = loadPdfJs();
    viewer.catch(() => {}); // reported by the await below
    const info = await api('/api/files/' + eid);
    if (R !== st) return;
    if (info.node.is_folder) { location.hash = '#/'; return; }
    title.textContent = niceName(info.node); document.title = niceName(info.node) + ' · UPNOTES';
    await viewer;
    if (R !== st) return;
    pdfjsLib.GlobalWorkerOptions.workerSrc = '/static/vendor/pdf.worker.min.js';
    st.pdf = await pdfjsLib.getDocument({ url: `/files/${eid}/view`, isEvalSupported: false }).promise;
    if (R !== st) return;
    fetch(`/api/files/${eid}/view`, { method: 'POST' }).catch(() => {});
    const p1 = await st.pdf.getPage(1);
    if (R !== st) return;
    const prev = getProg(id);
    if (ME) {
      setProg(id, { n: st.pdf.numPages, name: niceName(info.node), p: prev && !prev.d && prev.n === st.pdf.numPages ? prev.p : 1 });
      if (prev && !prev.d && prev.n === st.pdf.numPages && prev.p > 1) { st.cur = prev.p; toast(`Continuing from page ${prev.p}`); }
    }
    st.ratio = p1.getViewport({ scale: 1 }).height / p1.getViewport({ scale: 1 }).width;
    st.w1 = p1.getViewport({ scale: 1 }).width;
    layout();
    scroll.addEventListener('scroll', () => {
      if (st.raf) return;
      st.raf = requestAnimationFrame(() => {
        st.raf = 0;
        if (R !== st || !st.pdf) return;
        const mid = scroll.scrollTop + scroll.clientHeight / 3;
        let cur = 1;
        for (const p of st.pages) { if (p.el.offsetTop - scroll.offsetTop <= mid) cur = p.n; else break; }
        if (scroll.scrollTop + scroll.clientHeight >= scroll.scrollHeight - 24) cur = st.pdf.numPages; // reached the end
        st.cur = cur; pg.textContent = `${cur} / ${st.pdf.numPages}`;
        rp.firstChild.style.width = (cur / st.pdf.numPages * 100) + '%';
        rp.setAttribute('aria-valuenow', Math.round(cur / st.pdf.numPages * 100));
        if (st.saved !== cur) { st.saved = cur; setProg(id, { p: cur, n: st.pdf.numPages, name: niceName(info.node) }); }
      });
    }, { passive: true });
  } catch (e) {
    if (R !== st) return;
    scroll.replaceChildren(h('div', { class: 'rmsg' }, h('p', null, '⚠️ Could not open this document in the reader.'),
      h('p', { style: 'opacity:.8' }, 'You can still download it and open it on your device.'),
      h('a', { class: 'btn pri', href: `/files/${eid}/download`, download: '' }, '⬇ Download PDF'),
      ' ', h('button', { class: 'btn', type: 'button', onclick: () => { const i = R && R.id; closeReader(); if (i) openReader(i); } }, '↻ Try again')));
  }

  function layout() {
    if (!st.pdf) return;
    st.gen++; const gen = st.gen;
    st.tasks.forEach(t => { try { t.cancel(); } catch {} }); st.tasks = [];
    st.obs && st.obs.disconnect();
    const keep = st.cur;
    const fit = Math.min(scroll.clientWidth - 16, 1100);
    const cssW = fit * st.zoom;
    st.scale = cssW / st.w1;
    st.pages = [];
    const els = [];
    for (let n = 1; n <= st.pdf.numPages; n++) {
      const el = h('div', { class: 'page' }, String(n));
      el.style.width = cssW + 'px'; el.style.height = cssW * st.ratio + 'px';
      st.pages.push({ n, el, done: false }); els.push(el);
    }
    scroll.replaceChildren(...els);
    st.obs = new IntersectionObserver(es => es.forEach(en => {
      if (en.isIntersecting) { const p = st.pages[els.indexOf(en.target)]; if (p && !p.done) { p.done = true; renderPage(p, gen); } }
    }), { root: scroll, rootMargin: '800px 0px' });
    els.forEach(e => st.obs.observe(e));
    if (keep > 1 && st.pages[keep - 1]) scroll.scrollTop = st.pages[keep - 1].el.offsetTop - scroll.offsetTop - 8;
    pg.textContent = `${keep} / ${st.pdf.numPages}`;
    rp.firstChild.style.width = (keep / st.pdf.numPages * 100) + '%';
  }
  async function renderPage(p, gen) {
    try {
      const page = await st.pdf.getPage(p.n);
      if (gen !== st.gen) return;
      const vp = page.getViewport({ scale: st.scale });
      const dpr = Math.min(window.devicePixelRatio || 1, 2);
      const cv = document.createElement('canvas');
      cv.width = Math.floor(vp.width * dpr); cv.height = Math.floor(vp.height * dpr);
      cv.style.width = vp.width + 'px'; cv.style.height = vp.height + 'px';
      const task = page.render({ canvasContext: cv.getContext('2d'), viewport: vp, transform: dpr !== 1 ? [dpr, 0, 0, dpr, 0, 0] : null });
      st.tasks.push(task);
      await task.promise;
      if (gen !== st.gen) return;
      p.el.style.width = vp.width + 'px'; p.el.style.height = vp.height + 'px';
      p.el.replaceChildren(cv);
    } catch (e) { if (e && e.name !== 'RenderingCancelledException') p.done = false; }
  }
  st.layout = layout;
}
document.addEventListener('keydown', e => {
  if (!R) return;
  if (e.key === 'Escape') exitReader();
  else if (!R.pdf || e.ctrlKey || e.metaKey || e.altKey) return;
  else if (e.key === '+' || e.key === '=') R.setZoom && R.setZoom(R.zoom + .25);
  else if (e.key === '-') R.setZoom && R.setZoom(R.zoom - .25);
  else if (e.key === '0') R.setZoom && R.setZoom(1);
});
let rzT; window.addEventListener('resize', () => { if (R && R.layout && R.pdf) { clearTimeout(rzT); rzT = setTimeout(() => R && R.layout && R.pdf && R.layout(), 250); } });

/* ---------- boot ---------- */
let qTimer;
$('#q').addEventListener('input', () => {
  clearTimeout(qTimer);
  const q = $('#q').value.trim();
  if (q.length === 1) return; // wait for a meaningful query
  qTimer = setTimeout(() => {
    if ($('#q').value.trim() !== q) return;
    const here = location.hash || '#/';
    if (isLibrary(here)) { if (readFilters(here).q !== q) setFilters({ q }); }
    else if (q) location.hash = filterHash({ ...readFilters('#/'), q });
  }, 400);
});
$('#searchForm').addEventListener('submit', e => {
  clearTimeout(qTimer);
  e.preventDefault();
  const q = $('#q').value.trim();
  const here = location.hash || '#/';
  const base = isLibrary(here) ? readFilters(here) : readFilters('#/');
  location.hash = filterHash({ ...base, q });
  $('#q').blur();
});
const side = $('#side'), scrim = $('#scrim'), burger = $('#burger');
function menu(open) { side.classList.toggle('open', open); scrim.hidden = !open; burger.setAttribute('aria-expanded', String(open)); }
burger.addEventListener('click', () => menu(!side.classList.contains('open')));
scrim.addEventListener('click', () => menu(false));
side.addEventListener('click', e => { if (e.target.closest('a')) menu(false); });
document.addEventListener('keydown', e => { if (e.key === 'Escape') menu(false); });
window.addEventListener('hashchange', () => { menu(false); route(); });
// Ask for everything the first screen needs at once; drawing waits for sign-in and type names.
prefetch('/api/home').then(d => {
  libTotal = d.files; counts = d.counts;
  paintCounts();
  updateSideProg();
}).catch(() => {});
prefetch('/api/notices').then(d => setNoticeCount((d.items || []).length)).catch(() => {});
if (isLibrary(location.hash || '#/')) prefetch(exploreURL(readFilters(location.hash || '#/', true)));
else if (location.hash.startsWith('#/read/')) prefetch(exploreURL(readFilters('#/')));
try { localStorage.removeItem('gcm_progress'); } catch {} // old browser-only progress is replaced by account progress
updateSavedCount();
Promise.all([loadMe(), loadTypes()]).then(() => { if (!LABELS[S.type]) S.type = ''; return route(); }).finally(() => early.clear());
