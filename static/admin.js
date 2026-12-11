'use strict';
const $ = s => document.querySelector(s);
let token = sessionStorage.getItem('gcm_admin') || '', timer;
async function call(path, method) {
  const r = await fetch(path, { method: method || 'GET', headers: { 'X-Admin-Token': token } });
  const body = await r.json().catch(() => ({}));
  if (!r.ok) throw Object.assign(new Error(body.error || r.statusText), { status: r.status });
  return body;
}
async function refresh() {
  try {
    const d = await call('/api/admin/status');
    $('#login').hidden = true; $('#dash').hidden = false;
    $('#info').textContent = `${d.files} documents in ${d.folders} folders · automatic sync every ${d.interval_minutes} minutes` +
      (d.demo ? ' · DEMO MODE (sample data)' : '') + (d.drive_configured ? '' : ' · Google Drive is NOT configured yet (see README)');
    $('#sync').disabled = d.syncing; $('#sync').textContent = d.syncing ? '⏳ Syncing…' : '🔄 Sync now';
    const tb = $('#hist'); tb.replaceChildren();
    for (const l of d.history) {
      const tr = document.createElement('tr');
      for (const v of [l.started.replace('T', ' ').replace('Z', ''), l.trigger, l.status, l.message]) {
        const td = document.createElement('td'); td.textContent = v;
        if (v === 'ok') td.className = 'ok'; if (v === 'error') td.className = 'err';
        tr.append(td);
      }
      tb.append(tr);
    }
    clearTimeout(timer); timer = setTimeout(refresh, d.syncing ? 1500 : 10000);
  } catch (e) {
    if (e.status === 401) { sessionStorage.removeItem('gcm_admin'); $('#dash').hidden = true; $('#login').hidden = false; if (token) $('#lerr').textContent = 'Invalid token.'; }
  }
}
$('#f').addEventListener('submit', e => { e.preventDefault(); token = $('#tok').value; sessionStorage.setItem('gcm_admin', token); $('#lerr').textContent = ''; refresh(); });
$('#out').onclick = () => { sessionStorage.removeItem('gcm_admin'); token = ''; location.reload(); };
$('#sync').onclick = async () => {
  $('#msg').textContent = '';
  try { await call('/api/admin/sync', 'POST'); $('#msg').textContent = 'Sync started.'; } catch (e) { $('#msg').textContent = e.message; }
  refresh();
};
if (token) refresh();
