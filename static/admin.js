'use strict';
const $ = s => document.querySelector(s);
let token = sessionStorage.getItem('gcm_admin') || '', isToken = !!token, timer;
const el = (tag, attrs, ...kids) => { const e = document.createElement(tag); Object.assign(e, attrs || {}); e.append(...kids.filter(k => k != null)); return e; };

async function call(path, method, payload, form) {
  const headers = {};
  if (token) headers['X-Admin-Token'] = token;
  if (payload) headers['Content-Type'] = 'application/json';
  const r = await fetch(path, { method: method || 'GET', headers, body: form || (payload ? JSON.stringify(payload) : undefined) });
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw Object.assign(new Error(data.error || r.statusText), { status: r.status });
  return data;
}
const showLogin = msg => { $('#dash').hidden = true; $('#login').hidden = false; $('#lerr').textContent = msg ? (msg.startsWith('⚠') ? msg : '⚠ ' + msg) : ''; clearTimeout(timer); };

async function start() {
  try {
    const me = await call('/api/admin/me');
    $('#login').hidden = true; $('#dash').hidden = false;
    $('#who').textContent = me.token ? 'main admin (token)' : me.user.name;
    $('#staffTab').hidden = !me.token;
    refresh(); loadGoogle();
  } catch (e) {
    if (token) { token = ''; sessionStorage.removeItem('gcm_admin'); }
    showLogin(e.status && e.status !== 401 ? e.message : '');
  }
}

async function refresh() {
  try {
    const d = await call('/api/admin/status');
    $('#info').textContent = `${d.files} documents · automatic sync every ${d.interval_minutes} minutes` +
      (d.demo ? ' · DEMO MODE (sample data)' : '') + (d.drive_configured ? '' : ' · Google Drive is NOT configured yet (see README)');
    $('#sync').disabled = d.syncing; $('#sync').textContent = d.syncing ? '⏳ Syncing…' : '🔄 Sync now';
    const tb = $('#hist'); tb.replaceChildren();
    for (const l of d.history) {
      const tr = el('tr');
      for (const v of [(l.started || '').replace('T', ' ').replace('Z', ''), l.trigger, l.status, l.message]) {
        tr.append(el('td', { textContent: v, className: v === 'ok' ? 'ok' : v === 'error' ? 'err' : '' }));
      }
      tb.append(tr);
    }
    loadNotices(); loadStudents(); loadUploads(); if (!$('#staffTab').hidden) loadStaff();
    clearTimeout(timer); timer = setTimeout(refresh, d.syncing ? 1500 : 15000);
  } catch (e) { if (e.status === 401) showLogin('Your session ended — please sign in again.'); }
}

/* ----- login (mobile OTP, or the server admin token) ----- */
const post = (path, payload) => fetch(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload) })
  .then(async r => { const d = await r.json().catch(() => ({})); if (!r.ok) throw new Error(d.error || 'request failed'); return d; });
let mode = 'otp';
const setMode = m => {
  mode = m; $('#lerr').textContent = '';
  $('#byOtp').hidden = m !== 'otp'; $('#byEmail').hidden = m !== 'email'; $('#byToken').hidden = m !== 'token';
  $('#tok').required = m === 'token';
  document.querySelectorAll('.mode').forEach(x => x.style.fontWeight = x.dataset.mode === m ? '700' : '500');
};
document.querySelectorAll('.mode').forEach(x => x.onclick = e => { e.preventDefault(); setMode(x.dataset.mode); });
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
    if ($('#dash').hidden && !$('#lerr').textContent) $('#lerr').textContent = '⚠ Invalid admin token.';
  } catch (x) { $('#lerr').textContent = '⚠ ' + x.message; }
});
$('#out').onclick = async () => {
  sessionStorage.removeItem('gcm_admin'); token = '';
  try { await fetch('/api/auth/logout', { method: 'POST' }); } catch {}
  location.reload();
};

/* ----- tabs ----- */
$('#tabs').addEventListener('click', e => {
  const b = e.target.closest('button[data-tab]'); if (!b) return;
  document.querySelectorAll('#tabs button').forEach(x => x.classList.toggle('on', x === b));
  document.querySelectorAll('[data-panel]').forEach(p => { p.hidden = p.dataset.panel !== b.dataset.tab; });
});

/* ----- notices ----- */
async function loadNotices() {
  try {
    const d = await call('/api/admin/notices'); const box = $('#nlist'); box.replaceChildren();
    if (!d.items.length) box.append(el('p', { style: 'color:var(--mute)' }, 'No notices yet.'));
    for (const n of d.items) {
      const expired = n.expires && n.expires < new Date().toISOString();
      box.append(el('div', { className: 'nrow' + (expired ? ' old' : '') },
        el('div', { className: 'ntxt' }, el('b', {}, (n.pinned ? '📌 ' : '') + n.title), el('small', {}, ' · ' + n.created.slice(0, 10) + (n.expires ? ' · hides ' + n.expires.slice(0, 10) : '') + (expired ? ' (expired)' : '')), el('p', {}, n.body)),
        el('button', { className: 'btn', onclick: async () => { await call(`/api/admin/notices/${n.id}/pin`, 'POST', { pinned: !n.pinned }); loadNotices(); } }, n.pinned ? 'Unpin' : 'Pin'),
        el('button', { className: 'btn', onclick: async () => { if (confirm('Delete this notice?')) { await call('/api/admin/notices/' + n.id, 'DELETE'); loadNotices(); } } }, 'Delete')));
    }
  } catch {}
}
$('#nform').addEventListener('submit', async e => {
  e.preventDefault(); $('#nmsg').className = ''; $('#nmsg').textContent = '';
  try {
    await call('/api/admin/notices', 'POST', { title: $('#ntitle').value, body: $('#nbody').value, pinned: $('#npin').checked, expires: $('#nexp').value });
    e.target.reset(); $('#nmsg').className = 'ok'; $('#nmsg').textContent = '✓ Notice posted.'; loadNotices();
  } catch (x) { $('#nmsg').className = 'err'; $('#nmsg').textContent = '⚠ ' + x.message; }
});

/* ----- uploads ----- */
const TYPES = { notes: 'Class Notes', papers: 'Past Papers', revision: 'Revision Summaries', worksheets: 'Worksheets', qbank: 'Question Bank' }; // refilled from /api/types
const LEVELS = { '': 'Difficulty: not set', easy: 'Easy', medium: 'Medium', hard: 'Hard' };
const details = f => [f.year || '', f.difficulty ? LEVELS[f.difficulty] : '', f.author ? '✍ ' + f.author : ''].filter(Boolean).map(x => ' · ' + x).join('');
let typeList = [];
async function loadTypes() {
  try {
    const d = await (await fetch('/api/types')).json();
    typeList = d.types;
    for (const k of Object.keys(TYPES)) delete TYPES[k];
    for (const t of d.types) TYPES[t.key] = t.label;
    const sel = $('#utype'), keep = sel.value;
    sel.replaceChildren(el('option', { value: '' }, 'Auto-detect'), ...d.types.map(t => el('option', { value: t.key }, t.label)));
    sel.value = TYPES[keep] ? keep : '';
    const box = $('#tlist'); box.replaceChildren();
    for (const t of d.types) {
      const inp = el('input', { value: t.label, maxLength: 40, 'aria-label': 'Type name', style: 'flex:1;min-width:0' });
      const row = el('div', { className: 'arow', style: 'margin:6px 0;gap:8px' }, inp,
        el('button', { className: 'btn pri', onclick: () => saveType('PUT', '/api/admin/types/' + t.key, { label: inp.value }, `✓ Saved “${inp.value.trim()}”.`) }, 'Save'),
        t.builtin ? el('small', { style: 'color:var(--mute);min-width:60px' }, 'built-in')
          : el('button', { className: 'btn', onclick: () => confirm(`Delete “${t.label}”? Its notes move back to Class Notes.`) && saveType('DELETE', '/api/admin/types/' + t.key, null, '✓ Deleted.') }, 'Delete'));
      box.append(row);
    }
  } catch {}
}
async function saveType(method, path, body, okMsg) {
  const m = $('#tmsg'); m.className = ''; m.textContent = 'Saving…';
  try { await call(path, method, body); m.className = 'ok'; m.textContent = okMsg; await loadTypes(); }
  catch (x) { m.className = 'err'; m.textContent = '⚠ ' + x.message; }
}
$('#tform').addEventListener('submit', async e => {
  e.preventDefault(); await saveType('POST', '/api/admin/types', { label: $('#tnew').value }, '✓ Type added. Pick it when uploading.');
  if ($('#tmsg').className === 'ok') $('#tnew').value = '';
});
loadTypes();
const fmtSize = b => b < 1048576 ? Math.max(1, Math.round(b / 1024)) + ' KB' : (b / 1048576).toFixed(1) + ' MB';
async function loadUploads() {
  try {
    const d = await call('/api/admin/uploads'); const box = $('#ulist'); box.replaceChildren();
    if (!d.items.length) box.append(el('p', { style: 'color:var(--mute)' }, 'Nothing uploaded yet.'));
    for (const u of d.items) {
      box.append(el('div', { className: 'nrow' },
        el('div', { className: 'ntxt' }, el('b', {}, u.name), el('p', {}, `${u.drive ? '☁️ Drive' : '💾 Portal'} · ${u.class} · ${u.subject} · ${TYPES[u.type] || u.type}${details(u)} · ${fmtSize(u.size)} · ${u.modified.slice(0, 10)} · 👁 ${u.views} ⬇ ${u.downloads}`)),
        el('a', { className: 'btn', href: '/#/read/' + encodeURIComponent(u.id), target: '_blank', rel: 'noopener' }, 'Open'),
        el('button', { className: 'btn', onclick: async () => {
          const nn = prompt('New file name:', u.name.replace(/\.pdf$/i, '')); if (nn === null || !nn.trim()) return;
          try { const r = await call('/api/admin/library/' + u.id, 'PUT', { class: u.class, subject: u.subject, type: u.type, name: nn });
            $('#umsg').className = 'ok'; $('#umsg').textContent = r.renamed_in_drive ? '✓ Renamed (in Google Drive too).' : '✓ Renamed.'; loadUploads(); }
          catch (x) { alert(x.message); } } }, '✏️ Rename'),
        el('button', { className: 'btn', onclick: async () => { if (confirm(`Delete "${u.name}"? Students will no longer see it.` + (u.drive ? ' The file is moved to the Google Drive trash.' : ''))) { await call('/api/admin/uploads/' + u.id, 'DELETE'); loadUploads(); } } }, 'Delete')));
    }
  } catch {}
  loadCatalog();
}
let chapters = {};
function fillChapters() { // chapter suggestions for the chosen class + subject
  const k = (norm($('#ucls').value) || '') + '|' + (norm($('#usub').value) || '');
  const list = chapters[k] || [];
  $('#chList').replaceChildren(...list.map(n => el('option', { value: n })));
}
const norm = v => { v = (v || '').trim(); if (/^\d+$/.test(v)) v = 'Class ' + v; return v.replace(/\s+/g, ' ').replace(/^(class)\s*/i, 'Class ').replace(/^Class (\w)/, (m, a) => 'Class ' + a).replace(/(^|\s)([a-z])/g, (m, s, ch) => s + ch.toUpperCase()); };
$('#ucls').addEventListener('change', fillChapters); $('#usub').addEventListener('input', fillChapters);
async function loadCatalog() { // classes / subjects that exist or were added here
  try {
    const c = await call('/api/admin/catalog');
    $('#clsList').replaceChildren(...c.classes.map(n => el('option', { value: n })));
    chapters = c.chapters || {}; fillChapters();
    const sel = $('#ucls'), keep = sel.value, have = new Set([...sel.options].map(o => o.value));
    for (const n of c.classes) if (!have.has(n)) sel.append(el('option', {}, n)); // classes added by admins (e.g. Class 11) join the dropdown
    sel.value = keep;
    $('#subList').replaceChildren(...c.subjects.map(n => el('option', { value: n })));
    fetch('/api/explore?limit=1').then(r => r.json()).then(f => $('#authList').replaceChildren(...f.facets.authors.map(x => el('option', { value: x.name }))));
    const box = $('#cat'); box.replaceChildren();
    if (!c.classes.length) box.append(el('small', { style: 'color:var(--mute)' }, 'No classes yet. Add one above, or just upload notes and they are filed automatically.'));
    for (const cl of c.classes) box.append(el('div', { style: 'margin:4px 0' }, el('b', {}, cl + ': '), (c.by_class[cl] || []).join(', ') || el('small', { style: 'color:var(--mute)' }, 'no subjects yet')));
  } catch {}
}
$('#cform').addEventListener('submit', async e => {
  e.preventDefault();
  const m = $('#cmsg'); m.className = ''; m.textContent = 'Saving…';
  try {
    const r = await call('/api/admin/catalog', 'POST', { class: $('#ccls').value, subject: $('#csub').value, chapter: $('#cchap').value });
    m.className = 'ok'; m.textContent = `✓ ${r.class}${r.subject ? ' › ' + r.subject : ''}${r.chapter ? ' › ' + r.chapter : ''} added` + (r.drive ? ' (folder created in Google Drive).' : '.');
    $('#csub').value = ''; $('#cchap').value = ''; loadCatalog();
  } catch (x) { m.className = 'err'; m.textContent = '⚠ ' + x.message; }
});
const syncYear = () => { const t = $('#utype').value; $('#uyearbox').hidden = t !== 'papers' && t !== ''; $('#uyear').required = t === 'papers'; $('#uyear').max = new Date().getFullYear() + 1; };
$('#utype').addEventListener('change', syncYear); syncYear();
$('#uform').addEventListener('submit', async e => {
  e.preventDefault();
  const files = $('#ufile').files; if (!files.length) return;
  const fd = new FormData();
  for (const f of files) fd.append('file', f);
  fd.append('class', $('#ucls').value); fd.append('subject', $('#usub').value); fd.append('type', $('#utype').value); fd.append('chapter', $('#uchap').value); fd.append('title', $('#utitle').value);
  fd.append('year', $('#uyearbox').hidden ? '' : $('#uyear').value); fd.append('difficulty', $('#udiff').value); fd.append('author', $('#uauthor').value);
  $('#ubtn').disabled = true; $('#umsg').className = ''; $('#umsg').textContent = 'Uploading…';
  try {
    const r = await call('/api/admin/uploads', 'POST', null, fd);
    $('#umsg').className = 'ok';
    $('#umsg').textContent = `✓ ${r.count} file${r.count === 1 ? '' : 's'} uploaded` + (r.where === 'drive' ? ' to Google Drive' : ' (saved in the portal)') + (r.filed && r.filed.length ? ' — filed as: ' + [...new Set(r.filed)].join('; ') : '') + '.';
    $('#ufile').value = ''; $('#utitle').value = ''; $('#uchap').value = ''; loadUploads();
  } catch (x) { $('#umsg').className = 'err'; $('#umsg').textContent = '⚠ ' + x.message; }
  $('#ubtn').disabled = false;
});

/* ----- library: assign class / subject / type ----- */
let loff = 0, ltimer;
async function loadLibrary(reset) {
  if (reset) { loff = 0; $('#llist').replaceChildren(); }
  try {
    const d = await call(`/api/admin/library?offset=${loff}&q=${encodeURIComponent($('#lq').value)}&filter=${$('#lf').value}`);
    $('#lcount').textContent = `${d.total} file${d.total === 1 ? '' : 's'}`;
    for (const f of d.items) $('#llist').append(libRow(f));
    loff += d.items.length; $('#lmore').hidden = loff >= d.total;
    if (!d.items.length && reset) $('#llist').append(el('p', { style: 'color:var(--mute)' }, 'No files found.'));
  } catch {}
}
function libRow(f) {
  const nm = el('input', { value: f.name.replace(/\.pdf$/i, ''), maxLength: 120, 'aria-label': 'File name', style: 'width:100%;font-weight:700' });
  const cls = el('input', { value: f.class, placeholder: 'Class e.g. 10', maxLength: 30, style: 'width:100%' });
  cls.setAttribute('list', 'clsList');
  const sub = el('input', { value: f.subject, placeholder: 'Subject', maxLength: 40, style: 'width:100%' });
  sub.setAttribute('list', 'subList');
  const typ = el('select', { style: 'width:100%' }, ...Object.entries(TYPES).map(([v, l]) => el('option', { value: v, selected: v === f.type }, l)));
  const yr = el('input', { type: 'number', min: 1990, max: new Date().getFullYear() + 1, value: f.year || '', placeholder: 'Year', 'aria-label': 'Year of the paper', style: 'width:100%' });
  const diff = el('select', { 'aria-label': 'Difficulty', style: 'width:100%' }, ...Object.entries(LEVELS).map(([v, l]) => el('option', { value: v, selected: v === f.difficulty }, l)));
  const auth = el('input', { value: f.author, placeholder: 'Author', maxLength: 80, 'aria-label': 'Author', style: 'width:100%' });
  auth.setAttribute('list', 'authList');
  const showYear = () => { yr.hidden = typ.value !== 'papers'; };
  typ.addEventListener('change', showYear); showYear();
  const msg = el('small', { style: 'color:var(--mute)' }, f.manual ? '✎ set by you' : f.upload ? 'uploaded' : (f.class && f.subject ? 'auto-detected' : '⚠ needs class / subject'));
  const save = el('button', { className: 'btn pri', onclick: async () => {
    save.disabled = true;
    try { const r = await call('/api/admin/library/' + f.id, 'PUT', { class: cls.value, subject: sub.value, type: typ.value, name: nm.value,
      difficulty: diff.value, author: auth.value, ...(typ.value === 'papers' ? { year: Number(yr.value) || 0 } : {}) });
      msg.textContent = r.renamed_in_drive ? '✓ saved · renamed in Google Drive too' : '✓ saved'; msg.className = 'ok'; msg.style.color = ''; }
    catch (x) { msg.textContent = '⚠ ' + x.message; msg.className = 'err'; msg.style.color = ''; }
    save.disabled = false;
  } }, 'Save');
  return el('div', { className: 'librow' }, el('div', { className: 'ntxt' }, nm, msg),
    el('div', { className: 'lfields' }, cls, sub, typ, save),
    el('div', { className: 'lfields lextra' }, diff, auth, yr));
}
$('#lq').addEventListener('input', () => { clearTimeout(ltimer); ltimer = setTimeout(() => loadLibrary(true), 300); });
$('#lf').onchange = () => loadLibrary(true);
$('#lmore').onclick = () => loadLibrary(false);
document.querySelector('[data-tab=library]').addEventListener('click', () => loadLibrary(true));

/* ----- students ----- */
async function loadStudents() {
  try {
    const d = await call('/api/admin/students'); const tb = $('#studs'); tb.replaceChildren();
    if (!d.items.length) tb.append(el('tr', {}, el('td', { colSpan: 6, style: 'color:var(--mute)' }, 'No students have signed up yet.')));
    for (const u of d.items) {
      tb.append(el('tr', {}, el('td', {}, u.name), el('td', {}, u.username), el('td', {}, u.class || '–'), el('td', {}, String(u.completed)),
        el('td', {}, (u.last_seen || '–').replace('T', ' ').replace('Z', '')),
        el('td', {},
          el('button', { className: 'btn', onclick: async () => { if (!confirm(`Reset password for ${u.name}?`)) return; const r = await call(`/api/admin/students/${u.id}/reset`, 'POST'); $('#smsg').className = 'ok'; $('#smsg').textContent = `✓ New password for ${u.username}: ${r.password}  (share it with the student privately)`; } }, 'Reset password'), ' ',
          el('button', { className: 'btn', onclick: async () => { if (confirm(`Delete ${u.name} and their progress?`)) { await call('/api/admin/students/' + u.id, 'DELETE'); loadStudents(); } } }, 'Delete'))));
    }
  } catch {}
}

/* ----- API tokens ----- */
async function loadTokens() {
  try {
    const d = await call('/api/admin/tokens'); const tb = $('#toks'); tb.replaceChildren();
    if (!d.items.length) tb.append(el('tr', {}, el('td', { colSpan: 7, style: 'color:var(--mute)' }, 'No tokens yet.')));
    for (const t of d.items) {
      const expired = t.expires && t.expires < new Date().toISOString();
      tb.append(el('tr', {}, el('td', {}, t.name), el('td', {}, t.prefix + '…'), el('td', {}, t.scope === 'write' ? 'Read & write' : 'Read only'),
        el('td', {}, t.created_by + ' · ' + t.created.slice(0, 10)), el('td', {}, (t.last_used || 'never').replace('T', ' ').replace('Z', '')),
        el('td', { className: expired ? 'err' : '' }, t.expires ? t.expires.slice(0, 10) + (expired ? ' (expired)' : '') : 'never'),
        el('td', {}, el('button', { className: 'btn', onclick: async () => {
          if (!confirm(`Revoke "${t.name}"? The app using it stops working immediately.`)) return;
          try { await call('/api/admin/tokens/' + t.id, 'DELETE'); $('#toknew').hidden = true; $('#tokval').value = ''; loadTokens(); } catch (x) { alert(x.message); }
        } }, 'Revoke'))));
    }
  } catch {}
}
$('#tokform').addEventListener('submit', async e => {
  e.preventDefault(); $('#tokmsg').className = ''; $('#tokmsg').textContent = '';
  try {
    const r = await call('/api/admin/tokens', 'POST', { name: $('#tokname').value, scope: $('#tokscope').value, days: Number($('#tokdays').value) });
    e.target.reset(); $('#tokval').value = r.token; $('#toknew').hidden = false; $('#tokval').select(); loadTokens();
  } catch (x) { $('#tokmsg').className = 'err'; $('#tokmsg').textContent = '⚠ ' + x.message; }
});
$('#tokcopy').onclick = async () => {
  $('#tokval').select();
  try { await navigator.clipboard.writeText($('#tokval').value); $('#tokcopy').textContent = 'Copied ✓'; } catch { $('#tokcopy').textContent = 'Press Ctrl/⌘+C'; }
  setTimeout(() => { $('#tokcopy').textContent = 'Copy'; }, 2000);
};
document.querySelector('[data-tab=api]').addEventListener('click', loadTokens);

/* ----- sync ----- */
$('#sync').onclick = async () => {
  $('#msg').className = ''; $('#msg').textContent = '';
  try { await call('/api/admin/sync', 'POST'); $('#msg').className = 'ok'; $('#msg').textContent = '✓ Sync started.'; } catch (e) { $('#msg').className = 'err'; $('#msg').textContent = '⚠ ' + e.message; }
  refresh();
};

/* ----- teacher accounts (token only) ----- */
async function loadStaff() {
  try {
    const d = await call('/api/admin/staff'); const tb = $('#stafflist'); tb.replaceChildren();
    if (!d.items.length) tb.append(el('tr', {}, el('td', { colSpan: 5, style: 'color:var(--mute)' }, 'No teacher accounts yet.')));
    for (const u of d.items) {
      tb.append(el('tr', {}, el('td', {}, u.name), el('td', {}, u.username), el('td', {}, u.phone || '–'), el('td', {}, u.email || '–'),
        el('td', {}, el('button', { className: 'btn', onclick: async () => { if (confirm(`Remove ${u.name}'s admin account?`)) { await call('/api/admin/staff/' + u.id, 'DELETE'); loadStaff(); } } }, 'Remove'))));
    }
  } catch {}
}
$('#sform').addEventListener('submit', async e => {
  e.preventDefault(); $('#stmsg').className = ''; $('#stmsg').textContent = '';
  try {
    await call('/api/admin/staff', 'POST', { name: $('#sname').value, username: $('#suser').value, phone: $('#sphone').value, email: $('#semail').value, password: $('#spw').value });
    e.target.reset(); $('#stmsg').className = 'ok'; $('#stmsg').textContent = '✓ Account created.'; loadStaff();
  } catch (x) { $('#stmsg').className = 'err'; $('#stmsg').textContent = '⚠ ' + x.message; }
});


/* ----- Google Drive (sign in with Gmail) ----- */
let gstack = [];
const gmsg = (t, ok) => {
  const m = $('#gmsg');
  m.textContent = t ? (ok ? (t.startsWith('✓') ? t : '✓ ' + t) : (t.startsWith('⚠') ? t : '⚠ ' + t)) : '';
  m.className = t ? (ok ? 'ok' : 'err') : '';
  m.style.color = '';
};
async function loadGoogle() {
  try {
    const g = await call('/api/admin/google');
    $('#gredir').textContent = g.redirect_uri;
    $('#gsetup').hidden = g.configured;
    $('#gform').hidden = !g.configured || g.connected;
    $('#gconn').hidden = !g.connected;
    $('#udest').textContent = g.upload_to === 'drive' ? `☁️ Uploads are saved into your Google Drive folder “${g.folder_name}” as Class › Subject › Type.` : (g.connected && !g.can_write ? '⚠️ Uploads are saved in the portal only. In the Drive sync tab, press Reconnect to also save them into Google Drive.' : g.connected && !g.folder_id ? '⚠️ Uploads are saved in the portal only. Choose your Drive folder in the Drive sync tab to save them into Google Drive.' : 'Uploads are saved in the portal. Connect Google Drive (Drive sync tab) to save them into your Drive folders too.');
    $('#udest').className = 'udest ' + (g.upload_to === 'drive' ? 'ok' : 'warn');
    $('#gwarn').hidden = !(g.connected && !g.can_write);
    if (g.connected) {
      $('#gemail').textContent = g.email;
      $('#gfoldline').textContent = g.folder_name ? ` · syncing folder “${g.folder_name}”` : ' · now choose the folder to sync';
      if (!g.folder_name && $('#gpicker').hidden) openPicker();
    }
  } catch {}
}
function gmark() { return gstack.map(x => x.name).join(' › '); }
async function gload(parent) {
  $('#glist').replaceChildren(el('p', { style: 'color:var(--mute)' }, 'Loading…'));
  try {
    const d = await call('/api/admin/google/folders?parent=' + encodeURIComponent(parent));
    $('#gcrumb').replaceChildren();
    const cur = gstack[gstack.length - 1];
    $('#gcrumb').append(el('span', {}, '📁 ' + gmark() + ' '),
      gstack.length > 1 ? el('button', { className: 'btn', onclick: () => { gstack.pop(); gload(gstack[gstack.length - 1].id); } }, '← Back') : '', ' ',
      cur.id !== 'root' && cur.id !== 'shared' ? el('button', { className: 'btn pri', onclick: () => gchoose(cur.id) }, 'Use this folder') : '');
    const box = $('#glist'); box.replaceChildren();
    if (!d.items.length) box.append(el('p', { style: 'color:var(--mute)' }, 'No folders here.'));
    for (const f of d.items) {
      box.append(el('div', { className: 'nrow' }, el('div', { className: 'ntxt' }, el('b', {}, '📁 ' + f.name)),
        el('button', { className: 'btn', onclick: () => { gstack.push({ id: f.id, name: f.name }); gload(f.id); } }, 'Open'),
        el('button', { className: 'btn pri', onclick: () => gchoose(f.id) }, 'Use')));
    }
  } catch (x) { $('#glist').replaceChildren(el('p', { className: 'err' }, '⚠ ' + x.message)); }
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
    gmsg(`✓ Now syncing “${r.folder_name}”. The first sync has started.`, true);
    $('#gpicker').hidden = true; loadGoogle(); setTimeout(refresh, 1500);
  } catch (x) { gmsg(x.message, false); }
}
$('#gcred').addEventListener('submit', async e => {
  e.preventDefault(); gmsg('');
  try { await call('/api/admin/google/credentials', 'POST', { client_id: $('#gcid').value, client_secret: $('#gcsec').value }); $('#gcsec').value = ''; gmsg('Saved. Now enter your Gmail below and connect.', true); loadGoogle(); }
  catch (x) { gmsg(x.message, false); }
});
$('#gchange').onclick = async e => {
  e.preventDefault();
  if (!confirm('Remove the saved Google Client ID and secret?')) return;
  await call('/api/admin/google/credentials', 'DELETE'); gmsg(''); loadGoogle();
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
  if (!confirm('Disconnect this Google account? The library keeps its current files until the next sync.')) return;
  await call('/api/admin/google/disconnect', 'POST'); gmsg('Disconnected.', true); $('#gpicker').hidden = true; loadGoogle(); refresh();
};
function googleReturn() { // back from Google: #google-ok=… or #google-error=…
  const m = location.hash.match(/^#google-(ok|error)=(.*)$/); if (!m) return false;
  history.replaceState(null, '', '/admin');
  document.querySelector('[data-tab=sync]').click();
  let t = m[2]; try { t = decodeURIComponent(t.replace(/\+/g, ' ')); } catch {}
  setTimeout(() => gmsg(t, m[1] === 'ok'), 300);
  return true;
}

start().then(() => { if (!$('#dash').hidden) { googleReturn(); } });
