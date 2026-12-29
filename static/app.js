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
function updateSavedCount() { document.querySelectorAll('#savedCount, [data-saved]').forEach(e => { e.textContent = savedIds().length; }); }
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

/* ---------- homepage: a one-screen finder (class -> subject -> the exact paper) ---------- */
const store = (k, v) => { try { localStorage.setItem(k, v); } catch {} };
const recentDocs = () => { try { const v = JSON.parse(localStorage.getItem('gcm_recent') || '[]'); return Array.isArray(v) ? v.filter(x => x && x.id) : []; } catch { return []; } };
// Remembered on this device so anyone, signed in or not, can resume and see what is already done.
function rememberDoc(id, title) { store('gcm_recent', JSON.stringify([{ id, title }, ...recentDocs().filter(x => x.id !== id)].slice(0, 400))); }
const marks = () => { try { return JSON.parse(localStorage.getItem('gcm_marks')) || {}; } catch { return {}; } };
function setMark(id, value) { const m = marks(); if (value) m[id] = value; else delete m[id]; store('gcm_marks', JSON.stringify(m)); }
const openedIds = () => new Set([...recentDocs().map(x => x.id), ...Object.keys(PROG)]);
const shortClass = c => c.replace(/^(class|grade)\s+/i, '');
const byNumber = (a, b) => a.name.localeCompare(b.name, undefined, { numeric: true });

// "… 2025 Main Examination Question Paper (Set 55-1-1) (2).pdf" -> year, sitting, set code
function paperInfo(n) {
  const m = n.name.match(/(20\d\d)\s+(.+?)\s+Examination.*?\(Set\s+([^)]+)\)\s*(\(\d+\))?/i);
  return m ? { year: Number(n.year) || Number(m[1]), sitting: m[2].replace(/^Main$/i, 'Main exam'), set: m[3] + (m[4] ? ' ' + m[4] : '') } : null;
}
async function subjectFiles(cls, subject) {
  const files = [];
  for (let offset = 0; offset < 600; offset += 60) {
    const d = await api('/api/explore?' + new URLSearchParams({ class: cls, subject, sort: 'name', limit: 60, offset }));
    files.push(...d.items);
    if (!d.items.length || files.length >= d.total) break;
  }
  return files;
}

// long paper titles -> "Physics 2026 · Set 55-1-1"
const shortTitle = t => { if (chapterNo(t)) return `Chapter ${chapterNo(t)} · ${chapterTitle(t)}`; const m = t.match(/^Class\s*\d+\s+(.+?)\s+(20\d\d)\s.*\(Set\s+([^)]+)\)/i); return m ? `${m[1]} ${m[2]} · Set ${m[3]}` : t; };
function resumeStrip() {
  const last = recentDocs()[0];
  const cont = Object.entries(PROG).filter(([, e]) => !e.d && e.p > 1).sort((a, b) => b[1].t - a[1].t)[0];
  const doc = cont ? { id: cont[0], title: cont[1].name || 'Document', note: `page ${cont[1].p} of ${cont[1].n}` } : last ? { ...last, note: 'last opened' } : null;
  if (!doc) return null;
  return h('div', { class: 'resume' },
    readLink(doc, { class: 'resume-go' }, h('em', null, 'Continue'), h('span', null, shortTitle(doc.title)), h('small', null, doc.note), h('i', { 'aria-hidden': 'true' }, '→')),
    ME ? null : h('button', { class: 'resume-save', type: 'button', onclick: () => authDialog('register') }, 'Keep my place on any device'));
}

// The student journey, one decision per screen: class → subject → material. Each screen has its own
// address, so the phone's back button works, and '#/' goes straight back to where the student was.
const courseHash = (...p) => '#/c' + p.map(x => '/' + encodeURIComponent(x)).join('');
const coursePath = () => location.hash.split('/').slice(2).map(x => { try { return decodeURIComponent(x); } catch { return x; } });
const chapterNo = name => Number(name.match(/(?:^|[\s(-])Ch(?:apter)?[\s.-]*(\d+)/i)?.[1]) || 0;
const chapterTitle = name => name.replace(/^.*?(?:^|[\s(-])Ch(?:apter)?[\s.-]*\d+[\s.:-]*/i, '') || name;

// kept for a minute, so coming back from a document redraws at once on a slow phone connection
const recent = new Map();
function cached(key, load) {
  const hit = recent.get(key);
  if (hit && Date.now() - hit.at < 60000) return hit.value;
  const value = load().catch(e => { recent.delete(key); throw e; });
  recent.set(key, { at: Date.now(), value });
  return value;
}
// what teachers added lately for this class and this student has not opened yet
async function freshFor(cls, types) {
  const lists = await Promise.all(types.filter(t => t.count && t.name !== 'papers').map(t =>
    api('/api/explore?' + new URLSearchParams({ class: cls, type: t.name, sort: 'new', limit: 6 })).then(d => d.items)));
  return lists.flat().sort((a, b) => String(b.modified).localeCompare(String(a.modified)));
}
function freshStrip(items) {
  const opened = openedIds();
  const list = items.filter(n => !opened.has(n.id) && Date.now() - Date.parse(n.modified) < 30 * 864e5).slice(0, 2);
  return list.length ? h('section', { class: 'fresh', 'aria-label': 'New from your teachers' }, h('h2', null, 'New from your teachers'),
    list.map(n => readLink(n, null, h('span', null, shortTitle(niceName(n))), h('small', null, [n.subject, LABELS[n.material]].filter(Boolean).join(' · '))))) : null;
}
function classStep(classes) {
  return h('section', { class: 'step' }, h('h1', null, 'Which class are you in?'),
    h('div', { class: 'klasses' }, classes.map(c => h('a', { class: 'klass', href: courseHash(c.name), 'aria-label': `${c.name}, ${c.count} documents` },
      h('b', null, shortClass(c.name)), h('small', null, `${c.count} documents`)))),
    h('p', { class: 'hint' }, 'We remember it on this phone, so you only pick once.'));
}

function subjectStep(cls, subs) {
  return h('section', { class: 'step' },
    h('nav', { class: 'trail', 'aria-label': 'Your choice' }, h('a', { href: courseHash() }, cls, h('small', null, 'change'))),
    h('h1', null, 'Which subject?'),
    h('div', { class: 'subjects' }, subs.map((x, i) => h('a', { href: courseHash(cls, x.name), style: `--i:${i}` },
      h('span', null, x.name), h('small', null, x.count), h('i', { 'aria-hidden': 'true' }, '→')))));
}

function subjectStepFiles(cls, subject, files) {
  const opened = openedIds(), marked = marks();
  const key = cls + ':' + subject;
  const byType = {};
  for (const n of files) (byType[n.material] ||= []).push(n);
  const all = Object.keys(LABELS).sort((a, b) => (a === 'papers') - (b === 'papers'));
  const have = [...all.filter(t => byType[t]), ...Object.keys(byType).filter(t => !LABELS[t])];
  const missing = all.filter(t => !byType[t]).map(t => LABELS[t]);
  const label = t => LABELS[t] || 'Other';
  const body = h('div', { class: 'material' }), dock = h('div', { class: 'dock' });
  const tabs = h('div', { class: 'mtabs', role: 'group', 'aria-label': 'Type of material' }, have.map(t =>
    h('button', { type: 'button', 'data-type': t, onclick: () => { store('gcm_type:' + key, t); paint(t); } }, label(t), h('small', null, byType[t].length))));
  const mark = n => marked[n.id] ? ' ' + marked[n.id] : opened.has(n.id) ? ' seen' : '';
  const size = n => n.size ? ' · ' + fmtSize(n.size) : ''; // students watch their mobile data
  const action = (n, over, text) => readLink(n, { class: 'go' }, h('span', null, h('small', null, over), h('b', null, text)), h('i', { 'aria-hidden': 'true' }, '→'));
  const row = (n, badge, title) => readLink(n, { class: 'mrow' + mark(n) },
    h('em', { 'aria-hidden': 'true' }, badge), h('span', null, title), h('i', { 'aria-hidden': 'true' }, marked[n.id] === 'done' ? '✓' : marked[n.id] === 'redo' ? '↻' : '→'));

  // any type but past papers: chapter order
  function chapterList(list) {
    const sorted = [...list].sort((a, b) => (chapterNo(niceName(a)) || 999) - (chapterNo(niceName(b)) || 999) || byNumber(a, b));
    const rows = sorted.map(n => { const name = niceName(n), ch = chapterNo(name); return row(n, ch || '•', ch ? chapterTitle(name) : name); });
    const next = sorted.find(n => !marked[n.id]);
    return [h('div', { class: 'mrows' }, rows), next ? action(next, (opened.has(next.id) ? 'Finish this one' : sorted.some(n => marked[n.id]) ? 'Next for you' : 'Start with') + size(next),
      chapterNo(niceName(next)) ? `Chapter ${chapterNo(niceName(next))} · ${chapterTitle(niceName(next))}` : niceName(next)) : null];
  }

  // past papers: one year at a time, so a phone never shows thirty buttons at once
  function paperList(list) {
    const groups = {}, loose = [], papers = [];
    for (const n of list) {
      const p = paperInfo(n);
      if (p) { ((groups[p.year] ||= {})[p.sitting] ||= []).push({ ...p, n }); } else loose.push(n);
    }
    const years = Object.keys(groups).sort((a, b) => b - a);
    const sittings = y => Object.keys(groups[y]).sort((a, b) => (b === 'Main exam') - (a === 'Main exam'));
    years.forEach(y => sittings(y).forEach(k => papers.push(...groups[y][k])));
    if (!papers.length) return chapterList(list);
    const next = papers.find(p => !marked[p.n.id]);
    const done = papers.filter(p => marked[p.n.id] === 'done').length;
    const again = papers.filter(p => marked[p.n.id] === 'redo').length;
    let year = sessionStorage.getItem('gcm_year:' + key);
    if (!groups[year]) year = String(next?.year || years[0]);
    const sheet = h('div', null);
    const pills = h('div', { class: 'years', role: 'group', 'aria-label': 'Exam year' }, years.map(y =>
      h('button', { type: 'button', 'data-year': y, onclick: () => show(y) }, y)));
    function show(y) {
      try { sessionStorage.setItem('gcm_year:' + key, y); } catch {}
      pills.querySelectorAll('button').forEach(b => b.setAttribute('aria-pressed', String(b.dataset.year === y)));
      sheet.replaceChildren(...sittings(y).map(k => h('div', { class: 'sitting' }, h('h2', null, k),
        h('div', { class: 'sets' }, groups[y][k].map(p => readLink(p.n, { class: 'set' + mark(p.n),
          'aria-label': `${p.year} ${p.sitting}, set ${p.set}${marked[p.n.id] === 'done' ? ', done' : marked[p.n.id] === 'redo' ? ', to do again' : opened.has(p.n.id) ? ', opened' : ''}` }, h('small', null, 'Set'), p.set))))));
    }
    show(year);
    return [h('p', { class: 'tally' }, done || again ? `${done} of ${papers.length} done${again ? ` · ${again} to do again` : ''}` : `${papers.length} papers · pick a year, then a set`),
      pills, sheet, loose.length ? h('div', { class: 'mrows' }, loose.sort(byNumber).map(n => row(n, '•', niceName(n)))) : null,
      next ? action(next.n, (opened.has(next.n.id) ? 'Finish this one' : done ? 'Your next paper' : 'Start with the latest') + size(next.n), `${next.year} · Set ${next.set}`) : null];
  }

  function paint(type) {
    tabs.querySelectorAll('button').forEach(b => b.setAttribute('aria-pressed', String(b.dataset.type === type)));
    const parts = (type === 'papers' ? paperList : chapterList)(byType[type]);
    const go = parts.pop(); // the last part is the main action: it sits at thumb reach
    body.replaceChildren(...parts.filter(Boolean));
    dock.replaceChildren(...(go ? [go] : []));
  }
  const saved = localStorage.getItem('gcm_type:' + key);
  paint(byType[saved] ? saved : have[0]);

  return h('section', { class: 'step' },
    h('nav', { class: 'trail', 'aria-label': 'Your choice' },
      h('a', { href: courseHash() }, cls, h('small', null, 'change')),
      h('a', { href: courseHash(cls) }, 'Subjects', h('small', null, 'change'))),
    h('h1', null, subject), tabs, body,
    missing.length ? h('p', { class: 'hint' }, `Not uploaded yet for ${subject}: ${missing.join(', ')}.`) : null,
    dock);
}

// The helper: a menu that stays on the right of the journey (a thumb button on phones) and always
// answers "where was I, where am I, and where else can I go?"
function paintHelper(cls, subject, types) {
  const recent = recentDocs().slice(0, 3);
  const link = (href, text, extra) => h('a', { href }, h('span', null, text), extra ?? h('i', { 'aria-hidden': 'true' }, '→'));
  const group = (title, ...items) => items.filter(Boolean).length ? h('section', null, h('h2', null, title), ...items.filter(Boolean)) : null;
  const names = Object.fromEntries(recentDocs().map(x => [x.id, x.title]));
  const again = Object.entries(marks()).filter(([id, m]) => m === 'redo' && names[id]).slice(0, 5);
  const progress = $('#sideProg')?.cloneNode(true);
  if (progress) progress.removeAttribute('id');
  $('#helper').replaceChildren(...[
    h('div', { class: 'helper-top' }, h('b', null, 'Your helper'), h('button', { type: 'button', 'aria-label': 'Close menu', onclick: () => helper(false) }, '✕')),
    group('Continue', ...recent.map(x => readLink(x, null, h('span', null, shortTitle(x.title)), h('i', { 'aria-hidden': 'true' }, '→')))),
    group('Do again', ...again.map(([id]) => readLink({ id }, null, h('span', null, shortTitle(names[id])), h('i', { 'aria-hidden': 'true' }, '↻')))),
    cls ? group('You are in', link(courseHash(), cls, h('small', null, 'change')), link(courseHash(cls), subject || 'Choose a subject', h('small', null, subject ? 'change' : '→'))) : null,
    group(cls ? `All of ${cls}, by type` : 'Browse by type', ...types.filter(t => t.count && LABELS[t.name]).map(t =>
      link(filterHash({ ...readFilters('#/'), class: cls || '', type: t.name }), LABELS[t.name], h('small', null, t.count)))),
    group('Keep track',
      link('#/saved', '★ Saved list', h('small', { 'data-saved': '' }, savedIds().length)),
      link('#/notices', '📢 Notice board', h('small', { 'data-count': 'notices' }, $('#side [data-count="notices"]')?.textContent || ''))),
    h('div', { class: 'helper-foot' }, progress,
      h('a', { href: '/admin' }, 'Teacher / admin')),
  ].filter(Boolean));
}
function helper(open) {
  $('#helper').classList.toggle('open', open); $('#scrim').hidden = !open;
  $('#burger').setAttribute('aria-expanded', String(open));
  if (open) $('#helper button')?.focus();
}

async function homeView(d, notices) {
  const classes = [...d.facets.classes].filter(c => c.count > 0).sort(byNumber);
  const latest = notices[0];
  const top = [
    latest ? h('a', { class: 'ticker', href: '#/notices' }, h('em', null, 'Notice'), h('span', null, latest.title), h('i', { 'aria-hidden': 'true' }, '→')) : null,
    resumeStrip(), // returning students are one tap from where they stopped
  ];
  if (!classes.length) return [...top, empty('📂', 'Nothing has been added yet. New uploads appear here after the next sync.')];
  const bare = !location.hash.startsWith('#/c');
  let [cls, subject] = bare ? [localStorage.getItem('gcm_class')] : coursePath();
  if (!classes.some(c => c.name === cls)) { paintHelper('', '', d.facets.types); return [...top, classStep(classes)]; }
  store('gcm_class', cls);
  if (bare) subject = localStorage.getItem('gcm_subject:' + cls);
  const { facets } = await cached(cls, () => api('/api/explore?' + new URLSearchParams({ limit: 1, class: cls })));
  const subs = facets.subjects.filter(x => x.count > 0).sort(byNumber);
  const fresh = freshStrip(await cached(cls + '/fresh', () => freshFor(cls, facets.types)));
  if (!subs.some(x => x.name === subject)) { paintHelper(cls, '', facets.types); return [...top, fresh, subjectStep(cls, subs)]; }
  paintHelper(cls, subject, facets.types);
  store('gcm_subject:' + cls, subject);
  return [...top, fresh, subjectStepFiles(cls, subject, await cached(cls + '/' + subject, () => subjectFiles(cls, subject)))];
}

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
    const view = await homeView(d, notices);
    if (rid !== renderId) return;
    app.replaceChildren(...view.filter(Boolean));
    if (!R) document.title = 'UPNOTES · GCM Convent School';
    announce(app.querySelector('h1')?.textContent || 'Dashboard');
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
const isLibrary = hash => hash === '#/' || hash === '#' || hash.startsWith('#/?') || hash === '#/c' || hash.startsWith('#/c/');
async function renderBase(hash) {
  const rid = ++renderId;
  const lib = isLibrary(hash);
  document.body.classList.remove('is-home');
  const f = lib ? readFilters(hash) : null;
  if (document.activeElement !== $('#q')) $('#q').value = lib ? f.q : '';
  // Re-rendering the library after a dropdown change keeps the page in place (no skeleton flash).
  if (!(lib && app.querySelector('.blocks, .step'))) {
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
let clock; // ticks the paper timer
function studyActions(box, id, node) {
  const btn = (icon, text, onclick) => { const i = h('span', { 'aria-hidden': 'true' }, icon), t = h('b', null, text); const b = h('button', { type: 'button', onclick }, i, t); b.icon = i; b.text = t; return b; };
  const done = btn('✓', 'Done', () => toggle('done', 'Marked done'));
  const redo = btn('↻', 'Do again', () => toggle('redo', 'Added to your "do again" list'));
  const paint = () => { const m = marks()[id]; done.setAttribute('aria-pressed', String(m === 'done')); redo.setAttribute('aria-pressed', String(m === 'redo')); };
  function toggle(value, said) { const on = marks()[id] !== value; setMark(id, on ? value : ''); paint(); toast(on ? said : 'Mark removed'); }

  // the start time is stored, so the timer survives closing the paper or the phone locking
  const key = 'gcm_timer:' + id;
  const timer = btn('⏱', 'Time me', () => {
    const from = Number(localStorage.getItem(key));
    if (from) { localStorage.removeItem(key); toast(`You took ${span(from)}`); } else store(key, Date.now());
    tick();
  });
  const span = from => { const s = Math.floor((Date.now() - from) / 1000); return (s >= 3600 ? Math.floor(s / 3600) + ':' : '') + String(Math.floor(s / 60) % 60).padStart(2, '0') + ':' + String(s % 60).padStart(2, '0'); };
  function tick() {
    const from = Number(localStorage.getItem(key));
    timer.icon.textContent = from ? span(from) : '⏱'; timer.text.textContent = from ? 'Stop' : 'Time me';
    timer.setAttribute('aria-pressed', String(!!from));
  }
  clearInterval(clock); clock = setInterval(tick, 1000);

  const share = btn('↗', 'Share', async () => {
    const url = location.origin + '/' + readHref({ id });
    try {
      if (navigator.share) await navigator.share({ title: niceName(node), url });
      else { await navigator.clipboard.writeText(url); toast('Link copied'); }
    } catch {} // the student closed the share sheet
  });
  paint(); tick();
  box.replaceChildren(done, redo, ...(node.material === 'papers' ? [timer] : []), share);
}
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
  clearInterval(clock); R = null; openedInApp = false; reader.hidden = true; reader.replaceChildren(); document.body.style.overflow = '';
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
  const acts = h('div', { class: 'ract', role: 'group', 'aria-label': 'Your study actions' });
  reader.replaceChildren(bar, rp, scroll, acts);
  scroll.focus({ preventScroll: true });

  try {
    const viewer = loadPdfJs();
    viewer.catch(() => {}); // reported by the await below
    const info = await api('/api/files/' + eid);
    if (R !== st) return;
    if (info.node.is_folder) { location.hash = '#/'; return; }
    title.textContent = shortTitle(niceName(info.node)); document.title = niceName(info.node) + ' · UPNOTES';
    rememberDoc(id, niceName(info.node));
    studyActions(acts, id, info.node);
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
document.addEventListener('keydown', e => {
  if (e.key !== '/' || R || e.ctrlKey || e.metaKey || /^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement.tagName)) return;
  e.preventDefault(); $('#q').focus();
});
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
burger.addEventListener('click', () => document.body.classList.contains('is-home') ? helper(!$('#helper').classList.contains('open')) : menu(!side.classList.contains('open')));
scrim.addEventListener('click', () => menu(false));
side.addEventListener('click', e => { if (e.target.closest('a')) menu(false); });
document.addEventListener('keydown', e => { if (e.key === 'Escape') menu(false); });
scrim.addEventListener('click', () => helper(false));
$('#helper').addEventListener('click', e => { if (e.target.closest('a')) helper(false); });
document.addEventListener('keydown', e => { if (e.key === 'Escape') helper(false); });
window.addEventListener('hashchange', () => { menu(false); helper(false); route(); });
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
