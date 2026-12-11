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

const LABELS = { notes: 'Class Notes', papers: 'Past Papers', revision: 'Revision Summaries', worksheets: 'Worksheets' };
const ICONS = { notes: '📘', papers: '📝', revision: '💡', worksheets: '✏️' };
const S = {
  type: sessionStorage.getItem('gcm_type') || '',
  sort: localStorage.getItem('gcm_sort') || 'name',
  view: localStorage.getItem('gcm_view') || 'grid',
};
const app = $('#app');
let renderId = 0, lastBase = null, openedInApp = false, counts = null;

/* ---------- saved list (browser only, no login) ---------- */
function savedIds() { try { return JSON.parse(localStorage.getItem('gcm_saved') || '[]'); } catch { return []; } }
function isSaved(id) { return savedIds().includes(id); }
function toggleSaved(id) {
  let l = savedIds();
  const on = !l.includes(id);
  l = on ? [id, ...l] : l.filter(x => x !== id);
  localStorage.setItem('gcm_saved', JSON.stringify(l.slice(0, 200)));
  updateSavedCount();
  toast(on ? 'Saved to your study list' : 'Removed from your study list');
  return on;
}
function updateSavedCount() { $('#savedCount').textContent = savedIds().length; }
function starBtn(n, cls) {
  const b = h('button', { class: 'star ' + (cls || ''), title: 'Save for later', 'aria-label': 'Save for later' }, '★');
  const sync = () => { b.classList.toggle('on', isSaved(n.id)); b.setAttribute('aria-pressed', isSaved(n.id)); };
  sync();
  b.addEventListener('click', e => {
    e.stopPropagation();
    toggleSaved(n.id); sync();
    if (location.hash.startsWith('#/saved')) route();
  });
  return b;
}
let toastTimer;
function toast(msg) {
  const t = $('#toast'); t.textContent = msg; t.hidden = false;
  clearTimeout(toastTimer); toastTimer = setTimeout(() => t.hidden = true, 2200);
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
const niceName = n => n.name.replace(/\.pdf$/i, '');
const icon = n => n.is_folder ? '📁' : (ICONS[n.material] || '📄');

/* ---------- navigation ---------- */
function openNode(n) {
  if (n.is_folder) location.hash = '#/f/' + n.id;
  else { openedInApp = true; location.hash = '#/read/' + n.id; }
}
const dlLink = (n, label) => h('a', { class: 'btn', href: `/files/${n.id}/download`, download: '', title: 'Download PDF', onclick: () => toast('Downloading…') }, '⬇', h('span', null, label ? ' ' + label : ' Download'));

/* ---------- cards & rows ---------- */
function metaLine(n) {
  if (n.is_folder) return h('div', { class: 'meta' }, h('span', null, n.children + (n.children === 1 ? ' item' : ' items')));
  return h('div', { class: 'meta' },
    n.size ? h('span', null, fmtSize(n.size)) : null,
    n.modified ? h('span', null, fmtDate(n.modified)) : null,
    h('span', null, '👁 ' + n.views), h('span', null, '⬇ ' + n.downloads));
}
const badge = n => n.is_folder ? null : h('span', { class: 'badge b-' + n.material }, LABELS[n.material] || 'Notes');

function card(n, showPath) {
  const c = h('div', { class: 'card ' + (n.is_folder ? 'folder' : 'f-' + n.material) },
    h('div', { class: 'thumb', onclick: () => openNode(n), role: 'button', 'aria-label': 'Open ' + n.name }, icon(n)),
    starBtn(n),
    h('div', { class: 'body' },
      badge(n),
      h('div', { class: 'name', title: n.name, onclick: () => openNode(n) }, niceName(n)),
      showPath && n.path ? h('div', { class: 'path', title: n.path }, n.path) : null,
      metaLine(n),
      n.is_folder ? null : h('div', { class: 'actions' },
        h('button', { class: 'btn pri grow', onclick: () => openNode(n) }, '📖 Read'), dlLink(n, ''))));
  return c;
}
function row(n, showPath) {
  return h('div', { class: 'row' },
    h('div', { class: 'ico' }, icon(n)),
    h('div', { class: 'main', onclick: () => openNode(n) },
      h('div', { class: 'name', title: n.name }, niceName(n)),
      showPath && n.path ? h('div', { class: 'path' }, n.path) : null,
      metaLine(n)),
    h('div', { class: 'side' }, badge(n),
      n.is_folder ? null : [h('button', { class: 'btn pri', onclick: () => openNode(n) }, '📖', h('span', null, ' Read')), dlLink(n, '')],
      starBtn(n)));
}
function items(list, showPath) {
  if (S.view === 'list') return h('div', { class: 'list' }, list.map(n => row(n, showPath)));
  return h('div', { class: 'grid' }, list.map(n => card(n, showPath)));
}
function empty(icon_, msg, extra) {
  return h('div', { class: 'empty' }, h('big', null, icon_), msg, extra ? h('div', { style: 'margin-top:12px' }, extra) : null);
}

/* ---------- toolbar ---------- */
function toolbar(withCounts) {
  const chip = (val, label) => h('button', { class: 'chip' + (S.type === val ? ' on' : ''), onclick: () => { S.type = val; sessionStorage.setItem('gcm_type', val); route(true); } },
    label, withCounts && counts && val && counts[val] != null ? h('i', null, counts[val]) : null);
  const sel = h('select', { 'aria-label': 'Sort', onchange: e => { S.sort = e.target.value; localStorage.setItem('gcm_sort', S.sort); route(true); } },
    [['name', 'Name'], ['new', 'Newest'], ['popular', 'Most popular']].map(([v, l]) => h('option', { value: v, selected: S.sort === v }, l)));
  const vb = (v, label, t) => h('button', { class: S.view === v ? 'on' : '', title: t, 'aria-label': t, onclick: () => { S.view = v; localStorage.setItem('gcm_view', v); route(true); } }, label);
  return h('div', { class: 'bar' },
    h('div', { class: 'chips' }, chip('', 'All'), Object.entries(LABELS).map(([k, l]) => chip(k, l))),
    h('div', { class: 'tools' }, sel, h('div', { class: 'seg' }, vb('grid', '▦', 'Grid view'), vb('list', '☰', 'List view'))));
}
function crumbBar(crumbs) {
  const out = [];
  crumbs.forEach((c, i) => {
    if (i) out.push(h('span', { class: 'sep' }, '›'));
    out.push(i === crumbs.length - 1 ? h('span', { class: 'cur' }, c.name) : h('a', { href: c.id === 'root' ? '#/' : '#/f/' + c.id }, c.name));
  });
  return h('nav', { class: 'crumbs', 'aria-label': 'Breadcrumb' }, out);
}
function section(title, node) { return [h('h2', { class: 'sec' }, title), node]; }

/* ---------- pages ---------- */
async function pageFolder(id, rid) {
  if (id === 'root' && S.type) return pageType(rid);
  const q = `/api/browse?id=${encodeURIComponent(id)}&type=${S.type}&sort=${S.sort}`;
  const [d, home] = await Promise.all([api(q), id === 'root' ? api('/api/home') : null]);
  if (rid !== renderId) return;
  if (home) counts = home.counts;
  const folders = d.items.filter(n => n.is_folder), files = d.items.filter(n => !n.is_folder);
  const out = [];
  if (id === 'root') {
    out.push(h('div', { class: 'hero' }, h('h1', null, 'Welcome to the Study Portal'),
      h('p', null, 'Find class notes, past papers, revision summaries and worksheets — all in one place.'),
      h('div', { class: 'stats' }, h('span', null, '📄 ' + home.files + ' documents'), h('span', null, '📁 ' + home.folders + ' folders'))));
    out.push(h('div', { style: 'height:12px' }));
  } else out.push(crumbBar(d.crumbs));
  out.push(toolbar(id === 'root'));
  if (id === 'root' && home) {
    if (home.trending.length) out.push(section('🔥 Trending notes', items(home.trending, true)));
    if (folders.length) out.push(section('Browse by class', items(folders)));
    if (home.recent.length) out.push(section('🆕 Recently added', items(home.recent, true)));
  } else {
    if (folders.length) out.push(section('Folders', items(folders)));
    if (files.length) out.push(section('Files', items(files)));
  }
  if (!folders.length && !files.length)
    out.push(empty('📂', S.type ? `No ${LABELS[S.type]} in this folder.` : 'This folder is empty.',
      S.type ? h('button', { class: 'btn', onclick: () => { S.type = ''; sessionStorage.setItem('gcm_type', ''); route(true); } }, 'Show all files') : null));
  app.replaceChildren(...out.flat());
  document.title = (id === 'root' ? 'Study Portal' : d.node.name + ' – Study Portal') + ' · GCM Convent School, Dirba';
}
async function pageType(rid) {
  const [d, home] = await Promise.all([api(`/api/search?q=&type=${S.type}`), api('/api/home')]);
  if (rid !== renderId) return;
  counts = home.counts;
  let list = d.items;
  if (S.sort === 'new') list = [...list].sort((a, b) => b.modified.localeCompare(a.modified));
  if (S.sort === 'name') list = [...list].sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }));
  app.replaceChildren(crumbBar([{ id: 'root', name: 'Home' }, { id: 'x', name: LABELS[S.type] }]), toolbar(true),
    list.length ? items(list, true) : empty('📂', 'Nothing here yet.'));
}
async function pageSearch(q, rid) {
  const d = await api(`/api/search?q=${encodeURIComponent(q)}&type=${S.type}`);
  if (rid !== renderId) return;
  $('#q').value = q;
  app.replaceChildren(h('h2', { class: 'sec', style: 'margin-top:0' }, `Search results for “${q}”`), toolbar(false),
    d.items.length ? items(d.items, true) : empty('🔍', 'No matching notes found. Try different words, e.g. a subject or chapter name.'));
  document.title = `Search: ${q} · Study Portal`;
}
async function pageSaved(rid) {
  const ids = savedIds();
  let list = [];
  if (ids.length) {
    const d = await api('/api/files?ids=' + ids.join(','));
    list = ids.map(i => d.items.find(n => n.id === i)).filter(Boolean);
  }
  if (rid !== renderId) return;
  app.replaceChildren(h('h2', { class: 'sec', style: 'margin-top:0' }, '★ Your saved study list'),
    h('p', { style: 'color:var(--mute);margin-top:-4px' }, 'Saved on this device only — no login needed.'),
    list.length ? items(list, true) : empty('⭐', 'Nothing saved yet. Tap the star on any chapter or file to keep it here.'));
  document.title = 'Saved · Study Portal';
}

async function route(force) {
  const hash = location.hash || '#/';
  document.querySelectorAll('.top nav a').forEach(a => a.classList.remove('on'));
  const rm = hash.match(/^#\/read\/([\w-]+)/);
  if (rm) {
    if (!app.firstChild) {
      try { const i = await api('/api/files/' + rm[1]); lastBase = '#/f/' + i.node.parent_id; await renderBase(lastBase); }
      catch { lastBase = '#/'; await renderBase('#/'); }
    }
    return openReader(rm[1]);
  }
  closeReader();
  if (!force && hash === lastBase && app.firstChild) return;
  lastBase = hash;
  window.scrollTo(0, 0);
  await renderBase(hash);
}
async function renderBase(hash) {
  const rid = ++renderId;
  app.replaceChildren(h('div', { class: 'grid' }, [1, 2, 3, 4, 5, 6].map(() => h('div', { class: 'skeleton' }))));
  try {
    let m;
    if ((m = hash.match(/^#\/f\/([\w-]+)/))) await pageFolder(m[1], rid);
    else if ((m = hash.match(/^#\/search\/(.*)/))) await pageSearch(decodeURIComponent(m[1]), rid);
    else if (hash.startsWith('#/saved')) { $('#navSaved').classList.add('on'); await pageSaved(rid); }
    else { $('#navHome').classList.add('on'); await pageFolder('root', rid); }
    if (hash.startsWith('#/f/') || hash === '#/') $('#navHome').classList.add('on');
  } catch (e) {
    if (rid === renderId) app.replaceChildren(empty('⚠️', 'Could not load this page: ' + e.message, h('button', { class: 'btn', onclick: () => route(true) }, 'Try again')));
  }
}

/* ---------- PDF reader ---------- */
const reader = $('#reader');
let R = null; // current reader state
function closeReader() {
  if (!R && reader.hidden) return;
  if (R) { R.gen++; R.tasks.forEach(t => { try { t.cancel(); } catch {} }); R.obs && R.obs.disconnect(); R.pdf && R.pdf.destroy().catch(() => {}); }
  R = null; reader.hidden = true; reader.replaceChildren(); document.body.style.overflow = '';
}
function exitReader() {
  if (openedInApp && history.length > 1) { openedInApp = false; history.back(); }
  else location.hash = lastBase && !lastBase.startsWith('#/read') ? lastBase : '#/';
}
async function openReader(id) {
  if (R && R.id === id) return;
  closeReader();
  document.body.style.overflow = 'hidden';
  reader.hidden = false;
  const st = R = { id, gen: 0, zoom: 1, tasks: [], pdf: null, obs: null, pages: [], cur: 1 };
  const title = h('div', { class: 'title' }, 'Loading…');
  const pg = h('span', { class: 'pg' }, '');
  const scroll = h('div', { class: 'rscroll' }, h('div', { class: 'rmsg' }, 'Opening document…'));
  const star = starBtn({ id }, '');
  star.className = 'btn'; star.textContent = '★'; star.style.cssText = 'width:auto;height:auto;border-radius:9px;font-size:18px;box-shadow:none;border:0;padding:6px 11px';
  const upd = () => { star.classList.toggle('on', isSaved(id)); };
  star.addEventListener('click', upd); upd();
  const dl = h('a', { class: 'btn pri', href: `/files/${id}/download`, download: '', onclick: () => toast('Downloading…') }, '⬇', h('span', { class: 'lbl' }, ' Download'));
  const zoomTo = z => { st.zoom = Math.min(3, Math.max(0.5, z)); layout(); };
  const bar = h('div', { class: 'rbar' },
    h('button', { class: 'btn', onclick: exitReader, 'aria-label': 'Close reader' }, '←', h('span', { class: 'lbl' }, ' Back')),
    title, pg,
    h('button', { class: 'btn', onclick: () => zoomTo(st.zoom - 0.25), 'aria-label': 'Zoom out' }, '−'),
    h('button', { class: 'btn', onclick: () => zoomTo(st.zoom + 0.25), 'aria-label': 'Zoom in' }, '+'),
    star, dl);
  reader.replaceChildren(bar, scroll);

  try {
    const info = await api('/api/files/' + id);
    if (R !== st) return;
    title.textContent = niceName(info.node); document.title = niceName(info.node) + ' · Study Portal';
    star.onclick = null;
    if (typeof pdfjsLib === 'undefined') throw new Error('PDF viewer failed to load');
    pdfjsLib.GlobalWorkerOptions.workerSrc = '/static/vendor/pdf.worker.min.js';
    st.pdf = await pdfjsLib.getDocument({ url: `/files/${id}/view`, isEvalSupported: false }).promise;
    if (R !== st) return;
    fetch(`/api/files/${id}/view`, { method: 'POST' }).catch(() => {});
    const p1 = await st.pdf.getPage(1);
    st.ratio = p1.getViewport({ scale: 1 }).height / p1.getViewport({ scale: 1 }).width;
    st.w1 = p1.getViewport({ scale: 1 }).width;
    layout();
    scroll.addEventListener('scroll', () => {
      if (st.raf) return;
      st.raf = requestAnimationFrame(() => {
        st.raf = 0;
        const mid = scroll.scrollTop + scroll.clientHeight / 3;
        let cur = 1;
        for (const p of st.pages) { if (p.el.offsetTop <= mid) cur = p.n; else break; }
        st.cur = cur; pg.textContent = `${cur} / ${st.pdf.numPages}`;
      });
    }, { passive: true });
  } catch (e) {
    if (R !== st) return;
    scroll.replaceChildren(h('div', { class: 'rmsg' }, h('p', null, '⚠️ Could not open this document in the reader.'),
      h('p', { style: 'opacity:.8' }, 'You can still download it and open it on your device.'),
      h('a', { class: 'btn pri', href: `/files/${id}/download`, download: '' }, '⬇ Download PDF')));
  }

  function layout() {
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
    if (keep > 1 && st.pages[keep - 1]) scroll.scrollTop = st.pages[keep - 1].el.offsetTop - 8;
    pg.textContent = `${keep} / ${st.pdf.numPages}`;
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
  else if (e.key === '+' || e.key === '=') { R.zoom = Math.min(3, R.zoom + .25); R.layout && R.layout(); }
  else if (e.key === '-') { R.zoom = Math.max(.5, R.zoom - .25); R.layout && R.layout(); }
});
let rzT; window.addEventListener('resize', () => { if (R && R.layout && R.pdf) { clearTimeout(rzT); rzT = setTimeout(() => R && R.layout(), 250); } });

/* ---------- boot ---------- */
$('#searchForm').addEventListener('submit', e => {
  e.preventDefault();
  const q = $('#q').value.trim();
  location.hash = q ? '#/search/' + encodeURIComponent(q) : '#/';
  $('#q').blur();
});
window.addEventListener('hashchange', () => route());
updateSavedCount();
route();
