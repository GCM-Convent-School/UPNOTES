'use strict';
fetch('/api/v1/openapi.json').then(r => r.json()).then(s => {
  document.getElementById('t').textContent = s.info.title + ' ' + s.info.version;
  document.getElementById('d').textContent = s.info.description;
  const box = document.getElementById('eps');
  for (const [path, ops] of Object.entries(s.paths)) for (const [m, op] of Object.entries(ops)) {
    const d = document.createElement('div'); d.className = 'ep';
    const head = document.createElement('div');
    const b = document.createElement('span'); b.className = 'm ' + m.toUpperCase(); b.textContent = m.toUpperCase();
    const c = document.createElement('code'); c.textContent = path;
    head.append(b, c, ' — ' + op.summary); d.append(head);
    if (op.description) { const p = document.createElement('p'); p.textContent = op.description; d.append(p); }
    if (op.parameters && op.parameters.length) {
      const ul = document.createElement('ul');
      for (const p of op.parameters) { const li = document.createElement('li'); li.textContent = `${p.name} (${p.in}${p.required ? ', required' : ''}): ${p.description || ''}`; ul.append(li); }
      d.append(ul);
    }
    box.append(d);
  }
});
