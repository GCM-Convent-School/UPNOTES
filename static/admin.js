'use strict';
const $ = s => document.querySelector(s);
const $$ = s => [...document.querySelectorAll(s)];
let token = sessionStorage.getItem('gcm_admin') || '';
let me = null, section = '', pollTimer;
const el = (tag, attrs, ...kids) => { const e = document.createElement(tag); Object.assign(e, attrs || {}); e.append(...kids.filter(k => k != null)); return e; };
const opt = (value, label) => el('option', { value }, label == null ? value : label);
const plural = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`;
const when = s => (s || '').replace('T', ' ').replace('Z', '');
const fmtSize = b => b < 1048576 ? Math.max(1, Math.round(b / 1024)) + ' KB' : (b / 1048576).toFixed(1) + ' MB';
const maxYear = new Date().getFullYear() + 1;
const LEVELS = { easy: 'Easy', medium: 'Medium', hard: 'Hard' };

async function call(path, method, payload, form) {
  const headers = {};
  if (token) headers['X-Admin-Token'] = token;
  if (payload) headers['Content-Type'] = 'application/json';
  const r = await fetch(path, { method: method || 'GET', headers, body: form || (payload ? JSON.stringify(payload) : undefined) });
  const data = await r.json().catch(() => ({}));
  if (!r.ok) {
    if (r.status === 401 && me) showLogin('Your session ended — please sign in again.');
    throw Object.assign(new Error(data.error || r.statusText), { status: r.status });
  }
  return data;
}

// say shows a status line: kind "ok", "err" or "" (neutral).
function say(sel, text, kind) {
  const m = $(sel);
  m.textContent = !text ? '' : (kind === 'ok' && !text.startsWith('✓') ? '✓ ' : kind === 'err' && !text.startsWith('⚠') ? '⚠ ' : '') + text;
  m.className = 'msg' + (kind ? ' ' + kind : '');
}

// ask is the confirmation box; it resolves true only when the OK button is pressed.
function ask(title, text, okLabel) {
  const d = $('#ask');
  $('#atitle').textContent = title; $('#atext').textContent = text; $('#ayes').textContent = okLabel || 'OK';
  d.returnValue = 'no'; d.showModal();
  return new Promise(res => d.addEventListener('close', () => res(d.returnValue === 'yes'), { once: true }));
}

/* ----- shared lists, fetched once and only when a section needs them ----- */
let TYPES = {}, typeList = [], typesP, catalogP;
function getTypes(force) {
  if (force || !typesP) {
    typesP = fetch('/api/types', { cache: 'no-cache' }).then(r => r.json()).then(d => {
      typeList = d.types;
      TYPES = Object.fromEntries(d.types.map(t => [t.key, t.label]));
      fillTypeSelects();
    });
    typesP.catch(() => { typesP = null; });
  }
  return typesP;
}
function refill(sel, options, keep) {
  const v = keep == null ? sel.value : keep;
  sel.replaceChildren(...options);
  if (v && ![...sel.options].some(o => o.value === v)) sel.append(opt(v));
  sel.value = v;
}
const typeOptions = first => [opt('', first), ...typeList.map(t => opt(t.key, t.label))];
function fillTypeSelects() {
  refill($('#utype'), typeOptions('Auto-detect'));
  refill($('#ftype'), typeOptions('All types'), lib.type);
  refill($('#btype'), typeOptions('Leave unchanged'));
  refill($('#etype'), typeList.map(t => opt(t.key, t.label)));
}

let catalog = { classes: [], subjects: [], by_class: {}, chapters: {}, authors: [], years: [] };
const dropCatalog = () => { catalogP = null; };
function getCatalog() {
  if (!catalogP) {
    catalogP = call('/api/admin/catalog').then(c => { catalog = c; fillCatalog(); });
    catalogP.catch(() => { catalogP = null; });
  }
  return catalogP;
}
function fillCatalog() {
  const c = catalog;
  $('#clsList').replaceChildren(...c.classes.map(n => opt(n)));
  $('#subList').replaceChildren(...c.subjects.map(n => opt(n)));
  $('#authList').replaceChildren(...c.authors.map(n => opt(n)));
  const classes = [...new Set(['Class 6', 'Class 7', 'Class 8', 'Class 9', 'Class 10', ...c.classes])];
  refill($('#ucls'), [opt('', 'Auto-detect from file name'), ...classes.map(n => opt(n))]);
  refill($('#fcls'), [opt('', 'All classes'), ...c.classes.map(n => opt(n))], lib.class);
  refill($('#fsub'), [opt('', 'All subjects'), ...c.subjects.map(n => opt(n))], lib.subject);
  refill($('#fyear'), [opt('', 'All years'), ...c.years.map(n => opt(String(n)))], lib.year);
  fillChapters();
  const box = $('#cat'); box.replaceChildren();
  if (!c.classes.length) box.append(el('p', { className: 'muted' }, 'No classes yet. Add one above, or just upload notes and they are filed automatically.'));
  for (const cl of c.classes) box.append(el('p', { className: 'catrow' }, el('b', {}, cl + ': '), (c.by_class[cl] || []).join(', ') || el('span', { className: 'muted' }, 'no subjects yet')));
}
const norm = v => { v = (v || '').trim(); if (/^\d+$/.test(v)) v = 'Class ' + v; return v.replace(/\s+/g, ' ').replace(/(^|\s)([a-z])/g, (m, s, ch) => s + ch.toUpperCase()); };
function fillChapters() { // chapter suggestions for the chosen class + subject
  const inTypes = section === 'types';
  const k = norm($(inTypes ? '#ccls' : '#ucls').value) + '|' + norm($(inTypes ? '#csub' : '#usub').value);
  $('#chList').replaceChildren(...(catalog.chapters[k] || []).map(n => opt(n)));
}
for (const s of ['#ucls', '#usub', '#ccls', '#csub']) $(s).addEventListener('input', fillChapters);
for (const s of ['#uyear', '#eyear', '#byear']) $(s).max = maxYear;

/* ----- navigation: the section (and library filters) live in the URL hash ----- */
const SECTIONS = {
  home: ['Home', loadHome], library: ['Library', loadLibrarySection], upload: ['Upload', loadUpload], notices: ['Notices', loadNotices],
  students: ['Students', loadStudents], teachers: ['Teachers', loadStaff], types: ['Classes and types', loadTypesSection],
  drive: ['Google Drive', loadDrive], api: ['API access', loadTokens]
};
function parseHash() {
  const [name, query] = location.hash.slice(1).split('?');
  let n = SECTIONS[name] ? name : 'home';
  if (n === 'teachers' && !(me && me.token)) n = 'home';
  return [n, new URLSearchParams(query || '')];
}
function menu(open) {
  $('#side').classList.toggle('open', open); $('#scrim').hidden = !open; $('#burger').setAttribute('aria-expanded', String(open));
}
function show(focus) {
  const [name, params] = parseHash();
  section = name; clearTimeout(pollTimer); menu(false); say('#loaderr', '');
  $$('dialog[open]').forEach(d => d.close());
  for (const p of $$('[data-panel]')) p.hidden = p.dataset.panel !== name;
  for (const a of $$('[data-nav]')) {
    a.classList.toggle('on', a.dataset.nav === name);
    if (a.dataset.nav === name) a.setAttribute('aria-current', 'page'); else a.removeAttribute('aria-current');
  }
  $('#ptitle').textContent = SECTIONS[name][0];
  document.title = SECTIONS[name][0] + ' – UPNOTES Admin';
  if (name === 'library') readLibHash(params);
  load();
  if (focus) { $('#main').focus({ preventScroll: true }); window.scrollTo(0, 0); }
}
async function load() {
  const name = section;
  try { await SECTIONS[name][1](); }
  catch (e) { if (name === section && e.status !== 401) say('#loaderr', 'Could not load this page: ' + e.message, 'err'); }
}
window.addEventListener('hashchange', () => { if (me && !googleReturn()) show(true); });
$('#burger').onclick = () => menu(!$('#side').classList.contains('open'));
$('#scrim').onclick = () => menu(false);
$('#side').addEventListener('click', e => { if (e.target.closest('a[data-nav]')) menu(false); });
$('#skip').onclick = e => { e.preventDefault(); $('#main').focus(); }; // the hash is the section, so no #main
document.addEventListener('keydown', e => { if (e.key === 'Escape' && $('#side').classList.contains('open')) { menu(false); $('#burger').focus(); } });
$$('[data-close]').forEach(b => { b.onclick = () => b.closest('dialog').close(); });

// watchSync polls the sync status, only while a sync is running and Home or Drive is open.
function watchSync() {
  clearTimeout(pollTimer);
  pollTimer = setTimeout(async () => {
    if (section !== 'home' && section !== 'drive') return;
    try {
      if ((await call('/api/admin/status')).syncing) return watchSync();
      dropCatalog(); load();
    } catch (e) { if (e.status !== 401) watchSync(); }
  }, 2000);
}

/* ----- sign-in (mobile OTP, email, or the server admin token) ----- */
function showLogin(msg) {
  me = null; section = ''; clearTimeout(pollTimer);
  $$('dialog[open]').forEach(d => d.close());
  $('#dash').hidden = true; $('#scrim').hidden = true; $('#login').hidden = false;
  $('#lerr').textContent = msg ? '⚠ ' + msg : '';
}
async function start() {
  try {
    me = await call('/api/admin/me');
  } catch (e) {
    if (token) { token = ''; sessionStorage.removeItem('gcm_admin'); }
    return showLogin(e.status && e.status !== 401 ? e.message : '');
  }
  $('#login').hidden = true; $('#dash').hidden = false;
  $('#who').textContent = me.token ? 'main admin (token)' : me.user.name;
  $('#staffNav').hidden = !me.token;
  if (!googleReturn()) show();
}
const post = (path, payload) => fetch(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload) })
  .then(async r => { const d = await r.json().catch(() => ({})); if (!r.ok) throw new Error(d.error || 'request failed'); return d; });
let mode = 'otp';
const setMode = m => {
  mode = m; $('#lerr').textContent = '';
  $('#byOtp').hidden = m !== 'otp'; $('#byEmail').hidden = m !== 'email'; $('#byToken').hidden = m !== 'token';
  $('#tok').required = m === 'token';
  $$('.mode').forEach(x => { x.style.fontWeight = x.dataset.mode === m ? '700' : '500'; });
};
$$('.mode').forEach(x => { x.onclick = e => { e.preventDefault(); setMode(x.dataset.mode); }; });
setMode('otp');
async function sendOtp(e) {
  if (e) e.preventDefault(); $('#lerr').textContent = '';
  try {
    const d = await post('/api/auth/admin-otp/request', { phone: $('#phone').value });
    $('#otpStep1').hidden = true; $('#otpStep2').hidden = false; $('#otp').value = ''; $('#otp').focus();
    $('#otpNote').textContent = d.mode === 'dummy'
      ? 'SMS is not connected yet, so no text is sent. Enter the dummy OTP set by the server owner. It works for ' + d.expires_minutes + ' minutes.'
      : 'We sent a code to your mobile number. It works for ' + d.expires_minutes + ' minutes.';
  } catch (x) { $('#lerr').textContent = '⚠ ' + x.message; }
}
$('#sendOtp').onclick = sendOtp; $('#resend').onclick = sendOtp;
$('#phone').addEventListener('keydown', e => { if (e.key === 'Enter') sendOtp(e); });
$('#changeNum').onclick = e => { e.preventDefault(); $('#otpStep2').hidden = true; $('#otpStep1').hidden = false; $('#lerr').textContent = ''; };
$('#f').addEventListener('submit', async e => {
  e.preventDefault(); $('#lerr').textContent = '';
  try {
    if (mode === 'token') {
      token = $('#tok').value; sessionStorage.setItem('gcm_admin', token);
    } else if (mode === 'email') {
      token = ''; sessionStorage.removeItem('gcm_admin');
      await post('/api/auth/admin-login', { email: $('#aemail').value, password: $('#apw').value });
    } else {
      token = ''; sessionStorage.removeItem('gcm_admin');
      await post('/api/auth/admin-otp/verify', { phone: $('#phone').value, code: $('#otp').value });
    }
    $('#otp').value = ''; $('#tok').value = ''; $('#apw').value = '';
    await start();
    if (!me && !$('#lerr').textContent) $('#lerr').textContent = '⚠ Invalid admin token.';
  } catch (x) { $('#lerr').textContent = '⚠ ' + x.message; }
});
$('#out').onclick = async () => {
  sessionStorage.removeItem('gcm_admin'); token = '';
  try { await fetch('/api/auth/logout', { method: 'POST' }); } catch {}
  location.replace('/admin');
};

/* ----- home ----- */
const tile = (href, value, label, alert) => el('a', { className: 'tile' + (alert ? ' alert' : ''), href }, el('b', {}, String(value)), el('span', {}, label));
async function loadHome() {
  const d = await call('/api/admin/overview');
  const need = [];
  if (d.unassigned) need.push(tile('#library?filter=unassigned', d.unassigned, `${d.unassigned === 1 ? 'file needs' : 'files need'} a class or subject`, true));
  if (d.noyear) need.push(tile('#library?filter=noyear', d.noyear, `past ${d.noyear === 1 ? 'paper has' : 'papers have'} no year`, true));
  if (d.last_sync && d.last_sync.status === 'error') need.push(tile('#drive', '!', 'The last Drive sync failed', true));
  $('#attention').replaceChildren(...(need.length ? need : [el('p', { className: 'panel' }, '✓ Nothing needs attention.')]));
  const s = d.last_sync, box = $('#lastsync');
  box.replaceChildren(
    el('p', {}, d.syncing ? '⏳ A sync is running now…' : s ? `${s.status === 'ok' ? '✓ Succeeded' : '⚠ Failed'} · ${when(s.finished)} UTC · ${s.message}` : 'No sync has run yet.'),
    el('p', { className: 'muted' }, (d.drive_configured ? '' : 'Google Drive is not connected yet. ') + (d.demo ? 'Demo mode (sample data). ' : ''), el('a', { className: 'link', href: '#drive' }, 'Google Drive settings')));
  $('#counts').replaceChildren(tile('#library', d.files, d.files === 1 ? 'file' : 'files'), tile('#students', d.students, d.students === 1 ? 'student' : 'students'),
    tile('#notices', d.notices, d.notices === 1 ? 'notice showing' : 'notices showing'), tile('#upload', '＋', 'Upload notes'));
  if (d.syncing) watchSync();
}

/* ----- library ----- */
const lib = { q: '', class: '', subject: '', type: '', year: '', filter: '', page: 1 };
const FILTERS = { q: '#lq', class: '#fcls', subject: '#fsub', type: '#ftype', year: '#fyear', filter: '#lf' };
let libItems = [], libTotal = 0, libSeq = 0, libTimer, busy = false;
const selected = new Set();

function readLibHash(params) {
  for (const k of Object.keys(FILTERS)) {
    lib[k] = params.get(k) || '';
    const c = $(FILTERS[k]);
    if (c.tagName === 'SELECT' && lib[k] && ![...c.options].some(o => o.value === lib[k])) c.append(opt(lib[k]));
    c.value = lib[k];
  }
  lib.page = Math.max(1, parseInt(params.get('page'), 10) || 1);
  selected.clear(); say('#lmsg', ''); $('#lfails').replaceChildren();
}
function libQuery() {
  const p = new URLSearchParams();
  for (const k of Object.keys(FILTERS)) if (lib[k]) p.set(k, lib[k]);
  return p;
}
function writeLibHash() {
  const p = libQuery(); if (lib.page > 1) p.set('page', lib.page);
  history.replaceState(null, '', '#library' + (String(p) ? '?' + p : ''));
}
async function loadLibrarySection() {
  await Promise.all([getTypes(), getCatalog()]);
  await loadLibrary();
}
async function loadLibrary() {
  const seq = ++libSeq, p = libQuery();
  p.set('offset', (lib.page - 1) * 50);
  const d = await call('/api/admin/library?' + p);
  if (seq !== libSeq) return;
  const pages = Math.max(1, Math.ceil(d.total / d.limit));
  if (lib.page > pages) { lib.page = pages; writeLibHash(); return loadLibrary(); }
  libItems = d.items; libTotal = d.total;
  for (const id of [...selected]) if (!libItems.some(f => f.id === id)) selected.delete(id);
  $('#lcount').textContent = d.total ? `${d.offset + 1}–${d.offset + d.items.length} of ${plural(d.total, 'file')}` : '0 files';
  $('#lpage').textContent = `Page ${lib.page} of ${pages}`;
  $('#lprev').disabled = lib.page <= 1; $('#lnext').disabled = lib.page >= pages;
  $('#llist').replaceChildren(...libItems.map(libRow));
  if (!libItems.length) $('#llist').append(el('tr', {}, el('td', { colSpan: 6, className: 'muted' }, 'No files match these filters.')));
  updateSelection();
}
const cell = (label, ...kids) => { const td = el('td', {}, ...kids); td.dataset.label = label; return td; };
const missing = () => el('span', { className: 'flag' }, 'Missing');
function libRow(f) {
  const box = el('input', { type: 'checkbox', checked: selected.has(f.id) });
  box.setAttribute('aria-label', 'Select ' + f.name);
  box.dataset.id = f.id;
  box.onchange = () => { if (box.checked) selected.add(f.id); else selected.delete(f.id); updateSelection(); };
  const name = el('button', { type: 'button', className: 'fname', onclick: () => openEdit(f) }, f.name);
  const info = [f.upload ? '💾 Portal' : '☁️ Drive', LEVELS[f.difficulty], f.author && '✍ ' + f.author, fmtSize(f.size), f.modified.slice(0, 10), `👁 ${f.views} ⬇ ${f.downloads}`].filter(Boolean).join(' · ');
  return el('tr', {},
    el('td', { className: 'sel' }, box),
    el('td', { className: 'nm' }, name, el('small', { className: 'muted' }, info)),
    cell('Class', f.class && f.class !== 'Unsorted' ? f.class : missing()),
    cell('Subject', f.subject || missing()),
    cell('Type', TYPES[f.type] || f.type),
    cell('Year', f.year ? String(f.year) : f.type === 'papers' ? missing() : '–'));
}
function updateSelection() {
  $('#bulkbar').hidden = !selected.size;
  $('#selcount').textContent = `${selected.size} selected`;
  const all = $('#selall');
  all.checked = !!libItems.length && selected.size === libItems.length;
  all.indeterminate = !!selected.size && selected.size < libItems.length;
  for (const b of $$('#llist input[type=checkbox]')) b.closest('tr').classList.toggle('on', b.checked);
}
$('#selall').onchange = e => {
  selected.clear();
  if (e.target.checked) libItems.forEach(f => selected.add(f.id));
  $$('#llist input[type=checkbox]').forEach(b => { b.checked = selected.has(b.dataset.id); });
  updateSelection();
};
function refilter(resetPage) {
  if (resetPage) lib.page = 1;
  selected.clear(); say('#lmsg', ''); $('#lfails').replaceChildren(); writeLibHash();
  loadLibrary().catch(e => say('#lmsg', e.message, 'err'));
}
for (const [k, s] of Object.entries(FILTERS)) {
  $(s).addEventListener(k === 'q' ? 'input' : 'change', () => {
    lib[k] = $(s).value; clearTimeout(libTimer);
    libTimer = setTimeout(() => refilter(true), k === 'q' ? 300 : 0);
  });
}
$('#fclear').onclick = () => { for (const [k, s] of Object.entries(FILTERS)) lib[k] = $(s).value = ''; refilter(true); };
$('#lprev').onclick = () => { lib.page--; refilter(); };
$('#lnext').onclick = () => { lib.page++; refilter(); };

/* ----- one file (side panel) ----- */
let editing = null;
const showEditYear = () => { $('#eyearbox').hidden = $('#etype').value !== 'papers'; };
$('#etype').addEventListener('change', showEditYear);
function openEdit(f) {
  editing = f;
  say('#emsg', '');
  $('#einfo').textContent = [f.upload ? 'Stored in the portal' : 'In Google Drive', fmtSize(f.size), 'changed ' + f.modified.slice(0, 10), `${f.views} views, ${f.downloads} downloads`,
    f.manual ? 'class and subject set by hand' : f.upload ? '' : 'class and subject from the folders'].filter(Boolean).join(' · ');
  $('#ename').value = f.name.replace(/\.pdf$/i, ''); $('#ecls').value = f.class; $('#esub').value = f.subject;
  refill($('#etype'), typeList.map(t => opt(t.key, t.label)), f.type);
  $('#eyear').value = f.year || ''; $('#ediff').value = f.difficulty; $('#eauthor').value = f.author;
  $('#eopen').href = '/files/' + encodeURIComponent(f.id) + '/view';
  showEditYear(); $('#edit').showModal();
}
$('#eform').addEventListener('submit', async e => {
  e.preventDefault();
  const f = editing, typ = $('#etype').value;
  $('#esave').disabled = true; say('#emsg', 'Saving…');
  try {
    const r = await call('/api/admin/library/' + encodeURIComponent(f.id), 'PUT', {
      class: $('#ecls').value, subject: $('#esub').value, type: typ, name: $('#ename').value, difficulty: $('#ediff').value, author: $('#eauthor').value,
      ...(typ === 'papers' ? { year: Number($('#eyear').value) || 0 } : {})
    });
    $('#edit').close(); dropCatalog();
    await loadLibrarySection();
    say('#lmsg', r.renamed_in_drive ? `Saved “${r.name}” (renamed in Google Drive too).` : `Saved “${r.name}”.`, 'ok');
  } catch (x) { say('#emsg', x.message, 'err'); }
  $('#esave').disabled = false;
});
$('#edel').onclick = () => deleteFiles([editing]);

/* ----- delete and bulk edit ----- */
function deleteWarning(files) {
  const portal = files.filter(f => f.upload).length, drive = files.length - portal;
  return [`Students will no longer see ${files.length === 1 ? 'this file' : 'these files'}.`,
    drive ? `${plural(drive, 'file')} in Google Drive will be moved to the Drive trash (recoverable there for 30 days).` : '',
    portal ? `${plural(portal, 'file')} stored only in the portal will be deleted permanently.` : ''].filter(Boolean).join(' ');
}
// eachFile runs one request per file, so that one failure does not hide or stop the others.
async function eachFile(files, verb, done, fn) {
  if (busy) return;
  busy = true; $('#bdel').disabled = $('#bedit').disabled = true; $('#lfails').replaceChildren();
  const failed = [];
  let ok = 0;
  for (const f of files) {
    say('#lmsg', `${verb} ${ok + failed.length + 1} of ${files.length}…`);
    try { await fn(f); ok++; }
    catch (x) { if (x.status === 401) break; failed.push({ f, error: x.message }); }
  }
  busy = false; $('#bdel').disabled = $('#bedit').disabled = false;
  dropCatalog();
  if (section !== 'library') return;
  selected.clear(); failed.forEach(x => selected.add(x.f.id)); // left selected so they can be retried
  await loadLibrarySection().catch(e => say('#lmsg', e.message, 'err'));
  say('#lmsg', `${done} ${plural(ok, 'file')}.` + (failed.length ? ` ${failed.length} failed:` : ''), failed.length ? 'err' : 'ok');
  $('#lfails').replaceChildren(...failed.map(x => el('li', {}, el('b', {}, x.f.name), ': ' + x.error)));
}
async function deleteFiles(files) {
  const title = files.length === 1 ? `Delete “${files[0].name}”?` : `Delete ${files.length} files?`;
  if (!await ask(title, deleteWarning(files), files.length === 1 ? 'Delete file' : `Delete ${files.length} files`)) return;
  if ($('#edit').open) $('#edit').close();
  await eachFile(files, 'Deleting', 'Deleted', f => call('/api/admin/library/' + encodeURIComponent(f.id), 'DELETE'));
}
const chosen = () => libItems.filter(f => selected.has(f.id));
$('#bdel').onclick = () => deleteFiles(chosen());
$('#bedit').onclick = () => {
  $('#bform').reset(); say('#bmsg', '');
  $('#btitle').textContent = `Edit ${plural(selected.size, 'file')}`;
  $('#bulk').showModal();
};
$('#bform').addEventListener('submit', async e => {
  e.preventDefault();
  const set = { class: $('#bcls').value.trim(), subject: $('#bsub').value.trim(), type: $('#btype').value, year: Number($('#byear').value) || 0,
    difficulty: $('#bdiff').value, author: $('#bauthor').value.trim() };
  if (!set.class && !set.subject && !set.type && !set.year && set.difficulty === 'keep' && !set.author) return say('#bmsg', 'Fill in at least one field to change.', 'err');
  if (set.year && (set.year < 1990 || set.year > maxYear)) return say('#bmsg', `The year must be between 1990 and ${maxYear}.`, 'err');
  const files = chosen();
  $('#bulk').close();
  // the server replaces class, subject and type on every save, so unchanged ones are sent back as they are
  await eachFile(files, 'Updating', 'Updated', f => call('/api/admin/library/' + encodeURIComponent(f.id), 'PUT', {
    class: set.class || f.class, subject: set.subject || f.subject, type: set.type || f.type,
    ...(set.year ? { year: set.year } : {}), ...(set.difficulty !== 'keep' ? { difficulty: set.difficulty } : {}), ...(set.author ? { author: set.author } : {})
  }));
});
window.addEventListener('beforeunload', e => { if (busy || uploading) e.preventDefault(); });

/* ----- upload ----- */
let plan = [], planSeq = 0, planTimer, uploading = false, planStale = false;
const yearBox = () => { const t = $('#utype').value; $('#uyearbox').hidden = t !== 'papers' && t !== ''; };
async function loadUpload() {
  await Promise.all([getTypes(), getCatalog(), call('/api/admin/google').then(renderDest)]);
  yearBox();
}
function renderDest(g) {
  const d = $('#udest'), toDrive = g.upload_to === 'drive';
  d.replaceChildren(toDrive ? `☁️ Uploads are saved into your Google Drive folder “${g.folder_name}” as Class › Subject › Type.`
    : g.connected && !g.can_write ? '⚠️ Uploads are saved in the portal only. Reconnect Google Drive to also save them there. '
      : g.connected && !g.folder_id ? '⚠️ Uploads are saved in the portal only. Choose your Drive folder to save them into Google Drive. '
        : 'Uploads are saved in the portal. Connect Google Drive to save them into your Drive folders too. ',
  toDrive ? '' : el('a', { className: 'link', href: '#drive' }, 'Google Drive settings'));
  d.className = 'udest ' + (toDrive ? 'ok' : 'warn');
}
// preview asks the server where each chosen file will go; fields edited by hand are kept.
async function preview() {
  if (uploading || !plan.length) return;
  const seq = ++planSeq;
  planStale = true; updateUpload();
  try {
    const d = await call('/api/admin/uploads/preview', 'POST', {
      names: plan.map(p => p.file.name), class: $('#ucls').value, subject: $('#usub').value, type: $('#utype').value, chapter: $('#uchap').value,
      title: $('#utitle').disabled ? '' : $('#utitle').value, year: $('#uyearbox').hidden ? '' : $('#uyear').value
    });
    if (seq !== planSeq) return;
    d.items.forEach((it, i) => {
      const p = plan[i];
      p.chapter = it.chapter; p.yearInName = it.year_in_name;
      for (const k of ['class', 'subject', 'type']) if (!p.edited.has(k)) p[k] = it[k];
      if (!p.edited.has('year')) p.year = it.year || (p.type === 'papers' ? it.year_in_name : 0) || '';
    });
    planStale = false; say('#umsg', '');
    renderPlan();
  } catch (x) { if (seq === planSeq) say('#umsg', x.message, 'err'); }
  updateUpload();
}
function updateUpload() {
  $('#uplanbox').hidden = !plan.length;
  $('#ubtn').disabled = uploading || planStale || !plan.length;
  $('#ubtn').textContent = plan.length > 1 ? `Upload ${plan.length} files` : 'Upload';
}
function planRow(p, i) {
  const input = (k, label, attrs) => {
    const c = el('input', { value: p[k], ...attrs });
    c.addEventListener('input', () => { p[k] = c.value.trim(); if (p[k]) p.edited.add(k); else p.edited.delete(k); flag(); });
    c.addEventListener('change', () => { if (!p[k]) preview(); });
    return el('label', { className: 'fld' }, el('span', {}, label), c);
  };
  const cls = input('class', 'Class', { maxLength: 30, placeholder: 'Auto' }); cls.lastChild.setAttribute('list', 'clsList');
  const sub = input('subject', 'Subject', { maxLength: 40, placeholder: 'Auto' }); sub.lastChild.setAttribute('list', 'subList');
  const year = input('year', 'Year', { type: 'number', min: 1990, max: maxYear });
  const type = el('select', {}, ...typeList.map(t => opt(t.key, t.label)));
  type.value = p.type;
  const note = el('p', { className: 'planflag' });
  const flag = () => {
    year.hidden = p.type !== 'papers';
    const bad = [p.class === 'Unsorted' && 'class not recognised', p.subject === 'General' && 'subject not recognised', p.type === 'papers' && !p.year && 'enter the year'].filter(Boolean);
    note.textContent = bad.length ? '⚠ Please check: ' + bad.join(', ') + '.' : '';
  };
  type.addEventListener('change', () => {
    p.type = type.value; p.edited.add('type');
    if (p.type === 'papers' && !p.year && p.yearInName) { p.year = p.yearInName; year.lastChild.value = p.year; }
    flag();
  });
  flag();
  return el('li', {},
    el('div', { className: 'planhead' }, el('b', {}, p.file.name), el('small', { className: 'muted' }, fmtSize(p.file.size) + (p.chapter ? ' · ' + p.chapter : '')),
      el('button', { type: 'button', className: 'btn', onclick: () => { if (uploading) return; plan.splice(i, 1); renderPlan(); preview(); updateUpload(); } }, 'Remove')),
    el('div', { className: 'planfields' }, cls, sub, el('label', { className: 'fld' }, el('span', {}, 'Type'), type), year),
    note, p.error ? el('p', { className: 'msg err' }, '⚠ Not uploaded: ' + p.error) : null);
}
const renderPlan = () => $('#uplan').replaceChildren(...plan.map(planRow));
$('#ufile').addEventListener('change', () => {
  const files = [...$('#ufile').files];
  plan = []; planSeq++; say('#umsg', '');
  if (files.length > 20) say('#umsg', 'Choose up to 20 files at a time.', 'err');
  else if (files.some(f => f.size > 25 * 1048576)) say('#umsg', 'Each file must be 25 MB or smaller: ' + files.filter(f => f.size > 25 * 1048576).map(f => f.name).join(', '), 'err');
  else plan = files.map(file => ({ file, class: '', subject: '', type: '', year: '', chapter: '', edited: new Set() }));
  $('#utitle').disabled = plan.length > 1;
  renderPlan(); updateUpload(); preview();
});
for (const s of ['#ucls', '#usub', '#utype', '#uchap', '#uyear', '#utitle']) {
  $(s).addEventListener('input', () => {
    yearBox();
    const k = { '#ucls': 'class', '#usub': 'subject', '#utype': 'type', '#uyear': 'year' }[s];
    if (k) plan.forEach(p => p.edited.delete(k)); // "apply to all" replaces what was set per file
    if (!plan.length) return;
    planStale = true; updateUpload(); clearTimeout(planTimer); planTimer = setTimeout(preview, 300);
  });
}
$('#uform').addEventListener('submit', async e => {
  e.preventDefault();
  if (uploading || planStale || !plan.length) return;
  if (plan.some(p => p.type === 'papers' && !p.year)) return say('#umsg', 'Enter the year of each past paper.', 'err');
  uploading = true; updateUpload();
  const todo = [...plan], failed = [], filed = [];
  let where = '';
  for (const [i, p] of todo.entries()) {
    say('#umsg', `Uploading ${i + 1} of ${todo.length}: ${p.file.name}…`);
    const fd = new FormData();
    fd.append('file', p.file);
    fd.append('class', p.class); fd.append('subject', p.subject); fd.append('type', p.type); fd.append('year', p.type === 'papers' ? p.year : '');
    fd.append('chapter', $('#uchap').value); fd.append('title', $('#utitle').disabled ? '' : $('#utitle').value);
    fd.append('difficulty', $('#udiff').value); fd.append('author', $('#uauthor').value);
    try { const r = await call('/api/admin/uploads', 'POST', null, fd); where = r.where; filed.push(...r.filed); }
    catch (x) { if (x.status === 401) { uploading = false; return; } p.error = x.message; failed.push(p); }
  }
  uploading = false; plan = failed; dropCatalog();
  $('#ufile').value = '';
  if (!failed.length) { $('#utitle').value = ''; $('#uchap').value = ''; $('#utitle').disabled = false; }
  renderPlan(); updateUpload();
  const ok = filed.length;
  say('#umsg', `${plural(ok, 'file')} uploaded` + (ok ? (where === 'drive' ? ' to Google Drive' : ' (saved in the portal)') + ' — filed as: ' + [...new Set(filed)].join('; ') : '') +
    (failed.length ? `. ${failed.length} failed, see below.` : '.'), failed.length ? 'err' : 'ok');
  getCatalog().catch(() => {});
});

/* ----- notices ----- */
async function loadNotices() {
  const d = await call('/api/admin/notices'); const box = $('#nlist'); box.replaceChildren();
  if (!d.items.length) box.append(el('p', { className: 'muted' }, 'No notices yet.'));
  const act = fn => async () => { try { await fn(); await loadNotices(); } catch (x) { say('#nmsg', x.message, 'err'); } };
  for (const n of d.items) {
    const expired = n.expires && n.expires < new Date().toISOString();
    box.append(el('div', { className: 'nrow' + (expired ? ' old' : '') },
      el('div', { className: 'ntxt' }, el('b', {}, (n.pinned ? '📌 ' : '') + n.title), el('small', {}, ' · ' + n.created.slice(0, 10) + (n.expires ? ' · hides ' + n.expires.slice(0, 10) : '') + (expired ? ' (expired)' : '')), el('p', {}, n.body)),
      el('button', { type: 'button', className: 'btn', onclick: act(() => call(`/api/admin/notices/${n.id}/pin`, 'POST', { pinned: !n.pinned })) }, n.pinned ? 'Unpin' : 'Pin'),
      el('button', { type: 'button', className: 'btn', onclick: async () => { if (await ask('Delete this notice?', n.title, 'Delete')) act(() => call('/api/admin/notices/' + n.id, 'DELETE'))(); } }, 'Delete')));
  }
}
$('#nform').addEventListener('submit', async e => {
  e.preventDefault(); say('#nmsg', '');
  try {
    await call('/api/admin/notices', 'POST', { title: $('#ntitle').value, body: $('#nbody').value, pinned: $('#npin').checked, expires: $('#nexp').value });
    e.target.reset(); say('#nmsg', 'Notice posted.', 'ok'); await loadNotices();
  } catch (x) { say('#nmsg', x.message, 'err'); }
});

/* ----- students ----- */
let students = [];
async function loadStudents() {
  students = (await call('/api/admin/students')).items;
  renderStudents();
}
function renderStudents() {
  const q = $('#sq').value.trim().toLowerCase();
  const list = students.filter(u => !q || [u.name, u.username, u.class].some(v => (v || '').toLowerCase().includes(q)));
  $('#scount').textContent = q ? `${list.length} of ${plural(students.length, 'student')}` : plural(students.length, 'student');
  $('#studs').replaceChildren(...list.map(u => el('tr', {},
    el('td', { className: 'nm' }, u.name), cell('Username', u.username), cell('Class', u.class || '–'), cell('Read', String(u.completed)), cell('Last seen', when(u.last_seen) || '–'),
    el('td', { className: 'acts' },
      el('button', { type: 'button', className: 'btn', onclick: async () => {
        if (!await ask(`Reset password for ${u.name}?`, 'They are signed out and the old password stops working.', 'Reset password')) return;
        try { const r = await call(`/api/admin/students/${u.id}/reset`, 'POST'); say('#smsg', `New password for ${u.username}: ${r.password}  (share it with the student privately)`, 'ok'); $('#smsg').scrollIntoView({ block: 'nearest' }); }
        catch (x) { say('#smsg', x.message, 'err'); }
      } }, 'Reset password'), ' ',
      el('button', { type: 'button', className: 'btn', onclick: async () => {
        if (!await ask(`Delete ${u.name}?`, 'The account and its reading progress are removed permanently.', 'Delete student')) return;
        try { await call('/api/admin/students/' + u.id, 'DELETE'); await loadStudents(); } catch (x) { say('#smsg', x.message, 'err'); }
      } }, 'Delete')))));
  if (!list.length) $('#studs').append(el('tr', {}, el('td', { colSpan: 6, className: 'muted' }, students.length ? 'No student matches that search.' : 'No students have signed up yet.')));
}
$('#sq').addEventListener('input', renderStudents);

/* ----- classes and note types ----- */
async function loadTypesSection() {
  await Promise.all([getCatalog(), getTypes().then(renderTypes)]);
}
function renderTypes() {
  $('#tlist').replaceChildren(...typeList.map(t => {
    const inp = el('input', { value: t.label, maxLength: 40 });
    inp.setAttribute('aria-label', 'Name of type ' + t.label);
    return el('div', { className: 'typerow' }, inp,
      el('button', { type: 'button', className: 'btn pri', onclick: () => saveType('PUT', '/api/admin/types/' + t.key, { label: inp.value }, `Saved “${inp.value.trim()}”.`) }, 'Save'),
      t.builtin ? el('small', { className: 'muted' }, 'built-in')
        : el('button', { type: 'button', className: 'btn', onclick: async () => {
          if (await ask(`Delete “${t.label}”?`, 'Its notes move back to Class Notes.', 'Delete type')) saveType('DELETE', '/api/admin/types/' + t.key, null, 'Deleted.');
        } }, 'Delete'));
  }));
}
async function saveType(method, path, body, okMsg) {
  say('#tmsg', 'Saving…');
  try { await call(path, method, body); await getTypes(true); renderTypes(); say('#tmsg', okMsg, 'ok'); return true; }
  catch (x) { say('#tmsg', x.message, 'err'); return false; }
}
$('#tform').addEventListener('submit', async e => {
  e.preventDefault();
  if (await saveType('POST', '/api/admin/types', { label: $('#tnew').value }, 'Type added. Pick it when uploading.')) $('#tnew').value = '';
});
$('#cform').addEventListener('submit', async e => {
  e.preventDefault(); say('#cmsg', 'Saving…');
  try {
    const r = await call('/api/admin/catalog', 'POST', { class: $('#ccls').value, subject: $('#csub').value, chapter: $('#cchap').value });
    $('#csub').value = ''; $('#cchap').value = ''; dropCatalog(); await getCatalog();
    say('#cmsg', `${r.class}${r.subject ? ' › ' + r.subject : ''}${r.chapter ? ' › ' + r.chapter : ''} added` + (r.drive ? ' (folder created in Google Drive).' : '.'), 'ok');
  } catch (x) { say('#cmsg', x.message, 'err'); dropCatalog(); getCatalog().catch(() => {}); }
});

/* ----- API tokens ----- */
async function loadTokens() {
  const d = await call('/api/admin/tokens'); const tb = $('#toks'); tb.replaceChildren();
  if (!d.items.length) tb.append(el('tr', {}, el('td', { colSpan: 7, className: 'muted' }, 'No tokens yet.')));
  for (const t of d.items) {
    const expired = t.expires && t.expires < new Date().toISOString();
    tb.append(el('tr', {}, el('td', {}, t.name), el('td', {}, t.prefix + '…'), el('td', {}, t.scope === 'write' ? 'Read & write' : 'Read only'),
      el('td', {}, t.created_by + ' · ' + t.created.slice(0, 10)), el('td', {}, when(t.last_used) || 'never'),
      el('td', { className: expired ? 'err' : '' }, t.expires ? t.expires.slice(0, 10) + (expired ? ' (expired)' : '') : 'never'),
      el('td', {}, el('button', { type: 'button', className: 'btn', onclick: async () => {
        if (!await ask(`Revoke “${t.name}”?`, 'The app using it stops working immediately.', 'Revoke')) return;
        try { await call('/api/admin/tokens/' + t.id, 'DELETE'); $('#toknew').hidden = true; $('#tokval').value = ''; await loadTokens(); } catch (x) { say('#tokmsg', x.message, 'err'); }
      } }, 'Revoke'))));
  }
}
$('#tokform').addEventListener('submit', async e => {
  e.preventDefault(); say('#tokmsg', '');
  try {
    const r = await call('/api/admin/tokens', 'POST', { name: $('#tokname').value, scope: $('#tokscope').value, days: Number($('#tokdays').value) });
    e.target.reset(); $('#tokval').value = r.token; $('#toknew').hidden = false; $('#tokval').select(); await loadTokens();
  } catch (x) { say('#tokmsg', x.message, 'err'); }
});
$('#tokcopy').onclick = async () => {
  $('#tokval').select();
  try { await navigator.clipboard.writeText($('#tokval').value); $('#tokcopy').textContent = 'Copied ✓'; } catch { $('#tokcopy').textContent = 'Press Ctrl/⌘+C'; }
  setTimeout(() => { $('#tokcopy').textContent = 'Copy'; }, 2000);
};

/* ----- teacher accounts (token only) ----- */
async function loadStaff() {
  const d = await call('/api/admin/staff'); const tb = $('#stafflist'); tb.replaceChildren();
  if (!d.items.length) tb.append(el('tr', {}, el('td', { colSpan: 5, className: 'muted' }, 'No teacher accounts yet.')));
  for (const u of d.items) {
    tb.append(el('tr', {}, el('td', {}, u.name), el('td', {}, u.username), el('td', {}, u.phone || '–'), el('td', {}, u.email || '–'),
      el('td', {}, el('button', { type: 'button', className: 'btn', onclick: async () => {
        if (!await ask(`Remove ${u.name}'s admin account?`, 'They can no longer sign in here.', 'Remove')) return;
        try { await call('/api/admin/staff/' + u.id, 'DELETE'); await loadStaff(); } catch (x) { say('#stmsg', x.message, 'err'); }
      } }, 'Remove'))));
  }
}
$('#sform').addEventListener('submit', async e => {
  e.preventDefault(); say('#stmsg', '');
  try {
    await call('/api/admin/staff', 'POST', { name: $('#sname').value, username: $('#suser').value, phone: $('#sphone').value, email: $('#semail').value, password: $('#spw').value });
    e.target.reset(); say('#stmsg', 'Account created.', 'ok'); await loadStaff();
  } catch (x) { say('#stmsg', x.message, 'err'); }
});

/* ----- Google Drive: connection and sync ----- */
let gstack = [];
const gmsg = (t, ok) => say('#gmsg', t, ok ? 'ok' : 'err');
async function loadDrive() { await Promise.all([loadGoogle(), loadSync()]); }
async function loadSync() {
  const d = await call('/api/admin/status');
  $('#info').textContent = `${plural(d.files, 'document')} · automatic sync every ${d.interval_minutes} minutes` +
    (d.demo ? ' · DEMO MODE (sample data)' : '') + (d.drive_configured ? '' : ' · Google Drive is NOT configured yet (see README)');
  $('#sync').disabled = d.syncing; $('#sync').textContent = d.syncing ? '⏳ Syncing…' : '🔄 Sync now';
  $('#hist').replaceChildren(...d.history.map(l => el('tr', {}, ...[when(l.started), l.trigger, l.status, l.message]
    .map(v => el('td', { textContent: v, className: v === 'ok' ? 'ok' : v === 'error' ? 'err' : '' })))));
  if (d.syncing) watchSync();
}
async function loadGoogle() {
  const g = await call('/api/admin/google');
  $('#gredir').textContent = g.redirect_uri;
  $('#gsetup').hidden = g.configured;
  $('#gform').hidden = !g.configured || g.connected;
  $('#gconn').hidden = !g.connected;
  $('#gwarn').hidden = !(g.connected && !g.can_write);
  if (g.connected) {
    $('#gemail').textContent = g.email;
    $('#gfoldline').textContent = g.folder_name ? ` · syncing folder “${g.folder_name}”` : ' · now choose the folder to sync';
    if (!g.folder_name && $('#gpicker').hidden) openPicker();
  } else $('#gpicker').hidden = true;
}
$('#sync').onclick = async () => {
  say('#msg', '');
  try { await call('/api/admin/sync', 'POST'); say('#msg', 'Sync started.', 'ok'); } catch (e) { say('#msg', e.message, 'err'); }
  loadSync().catch(() => {});
};
async function gload(parent) {
  $('#glist').replaceChildren(el('p', { className: 'muted' }, 'Loading…'));
  try {
    const d = await call('/api/admin/google/folders?parent=' + encodeURIComponent(parent));
    const cur = gstack[gstack.length - 1];
    $('#gcrumb').replaceChildren(el('span', {}, '📁 ' + gstack.map(x => x.name).join(' › ') + ' '),
      gstack.length > 1 ? el('button', { type: 'button', className: 'btn', onclick: () => { gstack.pop(); gload(gstack[gstack.length - 1].id); } }, '← Back') : '', ' ',
      cur.id !== 'root' && cur.id !== 'shared' ? el('button', { type: 'button', className: 'btn pri', onclick: () => gchoose(cur.id) }, 'Use this folder') : '');
    const box = $('#glist'); box.replaceChildren();
    if (!d.items.length) box.append(el('p', { className: 'muted' }, 'No folders here.'));
    for (const f of d.items) {
      box.append(el('div', { className: 'nrow' }, el('div', { className: 'ntxt' }, el('b', {}, '📁 ' + f.name)),
        el('button', { type: 'button', className: 'btn', onclick: () => { gstack.push({ id: f.id, name: f.name }); gload(f.id); } }, 'Open'),
        el('button', { type: 'button', className: 'btn pri', onclick: () => gchoose(f.id) }, 'Use')));
    }
  } catch (x) { $('#glist').replaceChildren(el('p', { className: 'msg err' }, '⚠ ' + x.message)); }
}
function openPicker(root) {
  $('#gpicker').hidden = false;
  const r = root || 'root';
  gstack = [{ id: r, name: r === 'shared' ? 'Shared with me' : 'My Drive' }]; gload(r);
}
async function gchoose(id) {
  gmsg('Checking the folder…', true);
  try {
    const r = await call('/api/admin/google/folder', 'POST', { folder: id });
    gmsg(`Now syncing “${r.folder_name}”. The first sync has started.`, true);
    $('#gpicker').hidden = true; dropCatalog(); await loadDrive();
  } catch (x) { gmsg(x.message, false); }
}
$('#gcred').addEventListener('submit', async e => {
  e.preventDefault(); gmsg('');
  try { await call('/api/admin/google/credentials', 'POST', { client_id: $('#gcid').value, client_secret: $('#gcsec').value }); $('#gcsec').value = ''; gmsg('Saved. Now enter your Gmail below and connect.', true); await loadGoogle(); }
  catch (x) { gmsg(x.message, false); }
});
$('#gchange').onclick = async e => {
  e.preventDefault();
  if (!await ask('Use a different Client ID?', 'The saved Google Client ID and secret are removed.', 'Remove')) return;
  try { await call('/api/admin/google/credentials', 'DELETE'); gmsg(''); await loadGoogle(); } catch (x) { gmsg(x.message, false); }
};
$('#gform').addEventListener('submit', async e => {
  e.preventDefault(); gmsg('');
  try { const r = await call('/api/admin/google/connect', 'POST', { email: $('#gmail').value }); location.href = r.url; }
  catch (x) { gmsg(x.message, false); }
});
$('#gpick').onclick = () => openPicker();
$('#greconnect').onclick = async () => { try { const g = await call('/api/admin/google'); const r = await call('/api/admin/google/connect', 'POST', { email: g.email }); location.href = r.url; } catch (x) { gmsg(x.message, false); } };
$('#gpicker').addEventListener('click', e => { const b = e.target.closest('[data-root]'); if (b) openPicker(b.dataset.root); });
$('#glink').addEventListener('submit', e => { e.preventDefault(); gchoose($('#gurl').value); });
$('#gdisc').onclick = async () => {
  if (!await ask('Disconnect this Google account?', 'The library keeps its current files until the next sync.', 'Disconnect')) return;
  try { await call('/api/admin/google/disconnect', 'POST'); gmsg('Disconnected.', true); $('#gpicker').hidden = true; await loadDrive(); } catch (x) { gmsg(x.message, false); }
};
function googleReturn() { // back from Google: #google-ok=… or #google-error=…
  const m = location.hash.match(/^#google-(ok|error)=(.*)$/); if (!m) return false;
  history.replaceState(null, '', '/admin#drive');
  show();
  let t = m[2]; try { t = decodeURIComponent(t.replace(/\+/g, ' ')); } catch {}
  gmsg(t, m[1] === 'ok');
  return true;
}

start();
