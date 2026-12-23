'use strict';
const BASE = location.origin;
const node = (tag, props, ...kids) => { const e = Object.assign(document.createElement(tag), props || {}); e.append(...kids); return e; };
document.querySelectorAll('.base').forEach(e => { e.textContent = BASE; });

const sample = p => p.enum ? p.enum[0] : p.type === 'boolean' ? true : p.format === 'date' ? '2027-01-31' : null;
const examples = { class: 'Class 10', subject: 'Science', title: 'Unit test schedule', body: 'Tests begin on Monday.', name: 'Chapter 1 notes', expires: '2027-01-31' };

function curl(path, method, op) {
  const lines = ['curl' + (method === 'get' ? '' : ' -X ' + method.toUpperCase())];
  if (!(op.security && !op.security.length)) lines.push('-H "X-API-Key: YOUR_TOKEN"');
  const content = op.requestBody && op.requestBody.content;
  if (content && content['multipart/form-data']) {
    for (const [k, p] of Object.entries(content['multipart/form-data'].schema.properties)) {
      if (!['title', 'year', 'chapter'].includes(k)) lines.push(k === 'file' ? '-F "file=@notes.pdf"' : `-F "${k}=${examples[k] || sample(p)}"`);
    }
  } else if (content) {
    const s = content['application/json'].schema;
    const o = {};
    for (const [k, p] of Object.entries(s.properties)) if (!s.required || s.required.includes(k)) o[k] = sample(p) ?? examples[k];
    lines.push('-H "Content-Type: application/json"', `-d '${JSON.stringify(o)}'`);
  }
  lines.push(`"${BASE}${path}"`);
  return lines.join(' \\\n  ');
}

fetch('/api/v1/openapi.json').then(r => r.json()).then(s => {
  document.getElementById('t').textContent = s.info.title + ' ' + s.info.version;
  document.getElementById('d').textContent = s.info.description;
  const box = document.getElementById('eps');
  for (const [path, ops] of Object.entries(s.paths)) for (const [m, op] of Object.entries(ops)) {
    const d = node('div', { className: 'ep' });
    const head = node('div', {}, node('span', { className: 'm ' + m.toUpperCase() }, m.toUpperCase()), node('code', {}, path), ' — ' + op.summary);
    if (op['x-scope'] === 'write') head.append(node('span', { className: 'w' }, 'read & write'));
    d.append(head);
    if (op.description) d.append(node('p', {}, op.description));
    const list = (label, rows) => { if (rows.length) d.append(node('p', {}, node('b', {}, label)), node('ul', {}, ...rows.map(t => node('li', {}, t)))); };
    const note = p => [p.description, p.schema && p.schema.enum || p.enum ? 'one of: ' + (p.enum || p.schema.enum).join(', ') : ''].filter(Boolean).join(' — ');
    list('Parameters', (op.parameters || []).map(p => `${p.name} (${p.in}${p.required ? ', required' : ''}) ${note(p)}`));
    if (op.requestBody) {
      const sch = Object.values(op.requestBody.content)[0].schema;
      list('Body fields', Object.entries(sch.properties).map(([k, p]) => `${k}${(sch.required || []).includes(k) ? ' (required)' : ''} ${note(p)}`));
    }
    list('Responses', Object.entries(op.responses || {}).map(([c, r]) => `${c}: ${r.description}`));
    d.append(node('details', {}, node('summary', {}, 'Example'), node('pre', {}, curl(path, m, op))));
    box.append(d);
  }
});
