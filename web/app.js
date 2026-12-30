'use strict';

const $ = (s, el = document) => el.querySelector(s);
const $$ = (s, el = document) => [...el.querySelectorAll(s)];
const main = $('#main'), dialog = $('#dialog');

const esc = v => String(v ?? '').replace(/[&<>"']/g, c => `&#${c.charCodeAt(0)};`);
const num = n => Number(n).toLocaleString('en-US');
const usd = (n, digits = 2) => Number(n).toLocaleString('en-US', { style: 'currency', currency: 'USD', minimumFractionDigits: digits, maximumFractionDigits: digits });
const plural = (n, one, many = one + 's') => `${num(n)} ${n === 1 ? one : many}`;
const enc = encodeURIComponent;

async function api(path, data) {
  let r;
  try {
    r = await fetch(path, data === undefined ? {} : {
      method: 'POST', headers: { 'X-App': '1', 'Content-Type': 'application/json' }, body: JSON.stringify(data),
    });
  } catch { throw new Error('The application is no longer running. Please restart it.'); }
  const body = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(body.error || 'Something went wrong.');
  return body;
}

// The phone version works without the internet; this is known once it has started.
let offline = false;

let toastTimer;
function toast(msg) {
  const t = $('#toast');
  t.textContent = msg;
  t.classList.add('on');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => t.classList.remove('on'), 5000);
}

// Rebrickable serves resized copies of its images; other hosts are used as is.
// Size 0 is the original.
const thumb = (u, size = 250) =>
  size && u.startsWith('https://cdn.rebrickable.com/media/') && !u.includes('/thumbs/')
    ? u.replace('/media/', '/media/thumbs/') + `/${size}x${size}p.${u.split('.').pop()}` : u;

const image = (u, cls, size) => u
  ? offline ? `<img class="${cls}" loading="lazy" alt="" src="/pic?u=${enc(u)}">` : `<img class="${cls}" loading="lazy" alt="" src="${esc(thumb(u, size))}" data-full="${esc(u)}">`
  : `<div class="${cls} noimg">No image</div>`;

document.addEventListener('error', e => {
  const i = e.target;
  if (i.tagName !== 'IMG' || !(i.dataset.full || offline)) return;
  if (!offline && i.src !== i.dataset.full) { i.src = i.dataset.full; return; }
  const d = document.createElement('div');
  d.className = i.className + ' noimg';
  d.textContent = 'No image';
  i.replaceWith(d);
}, true);

const swatch = c => `<span class="sw${c.trans ? ' t' : ''}" style="background:#${esc(c.rgb)}"></span>`;
// Offline there are no pictures of single parts, so their color is shown instead.
const partImage = (p, cls, size) => offline ? `<div class="${cls} flat" style="background:#${esc(p.color.rgb)}"></div>` : image(p.img, cls, size);
const setHref = n => `#/set/${enc(n)}`;

// External links open in the user's own browser, never inside the app window.
document.addEventListener('click', e => {
  const a = e.target.closest('a[href^="https:"]');
  if (a) {
    e.preventDefault();
    if (window.Android) return Android.open(a.href);
    api('/api/open', { url: a.href }).catch(err => toast(err.message));
    return;
  }
  if (e.target.closest('a[href^="#"]')) { if (dialog.open) dialog.close(); return; }
  const p = e.target.closest('[data-part]');
  if (p && !e.target.closest('summary, .chip, .find')) return showPart(p.dataset.part, p.dataset.color);
  const f = e.target.closest('[data-fig]');
  if (f && !e.target.closest('.chip')) return showFig(f.dataset.fig);
});

/* ---------- Dialogs ---------- */

function openDialog(html) {
  dialog.innerHTML = `<div class="dlg">${html}</div>`;
  if (!dialog.open) dialog.showModal();
  dialog.scrollTop = 0;
}
dialog.addEventListener('click', e => {
  if (e.target === dialog || e.target.closest('[data-close]')) dialog.close();
});

function confirmBox(title, text, action) {
  return new Promise(done => {
    openDialog(`<h2 style="margin-top:0">${esc(title)}</h2><p>${esc(text)}</p>
      <div class="actions"><button class="btn" data-close>Cancel</button><button class="btn danger" id="yes">${esc(action)}</button></div>`);
    let ok = false;
    $('#yes').onclick = () => { ok = true; dialog.close(); };
    dialog.addEventListener('close', () => done(ok), { once: true });
  });
}

const inSets = list => list.length ? `<table><thead><tr><th>Your set</th><th>Theme</th><th class="r">Quantity</th></tr></thead><tbody>
  ${list.map(s => `<tr><td><a href="${setHref(s.num)}">${esc(s.num)}</a> ${esc(s.name)}</td><td class="dim">${esc(s.theme)}</td>
    <td class="r num">${num(s.n)}${s.spare ? ` <span class="dim">+${num(s.spare)} spare</span>` : ''}</td></tr>`).join('')}</tbody></table>`
  : '<p class="dim">None of your sets contain it.</p>';

async function showPart(part, color) {
  let p;
  try { p = await api(`/api/part?part=${enc(part)}&color=${enc(color)}`); } catch (e) { return toast(e.message); }
  openDialog(`<div class="look">${partImage(p, 'big', 0)}
    <div><div class="row top-row"><h1 class="grow">${esc(p.name)}</h1><button class="btn" data-close>Close</button></div>
      <dl class="facts">
        <dt>Color</dt><dd>${swatch(p.color)}${esc(p.color.name)}</dd>
        <dt>Part number</dt><dd>${esc(p.part)}</dd>
        ${p.elements?.length ? `<dt>Element IDs</dt><dd>${esc(p.elements.slice(0, 8).join(', '))}</dd>` : ''}
        <dt>Category</dt><dd>${esc(p.category)}</dd>
        ${p.size ? `<dt>Size</dt><dd>${esc(p.size)}${/mm|long/.test(p.size) ? '' : ' studs'}</dd>` : ''}
        <dt>You own</dt><dd>${plural(p.qty, 'piece')}${p.spare ? ` + ${plural(p.spare, 'spare')}` : ''}${p.fig ? ` <span class="dim">(${num(p.fig)} in minifigures)</span>` : ''}</dd>
        <dt>Rarity</dt><dd>In ${plural(p.sets, 'LEGO set')} in this color, ${num(p.moldSets)} in any color</dd>
      </dl>
    <h2>Your sets with this part</h2>${inSets(p.in)}
    ${p.others.length ? `<h2>Other colors</h2><div class="chips scroll" style="max-width:none">${p.others.map(o =>
      `<button class="chip${o.qty ? '' : ' soft'}" data-other="${o.color.id}">${swatch(o.color)}${esc(o.color.name)}${o.qty ? `: own ${num(o.qty)}` : ''}</button>`).join('')}</div>` : ''}
    <p style="margin-top:18px"><a href="https://rebrickable.com/parts/${enc(p.part)}/">View on Rebrickable</a></p></div></div>`);
  $$('[data-other]', dialog).forEach(b => b.onclick = () => showPart(part, b.dataset.other));
}

async function showFig(id) {
  let f;
  try { f = await api('/api/minifig?num=' + enc(id)); } catch (e) { return toast(e.message); }
  openDialog(`<div class="look">${image(f.img, 'big', 0)}
    <div><div class="row top-row"><h1 class="grow">${esc(f.name)}</h1><button class="btn" data-close>Close</button></div>
      <dl class="facts"><dt>Number</dt><dd>${esc(f.num)}</dd><dt>You own</dt><dd>${num(f.qty)}</dd>
      <dt>Rarity</dt><dd>In ${plural(f.sets, 'LEGO set')}</dd></dl>
    <h2>Your sets with this minifigure</h2>${inSets(f.in)}
    <h2>Parts</h2>${partTable(f.parts, { shared: false })}</div></div>`);
}

/* ---------- Shared part table (set page, minifigures) ---------- */

let setNames = {};
const setChip = (n, qty, soft) => `<a class="chip${soft ? ' soft' : ''}" href="${setHref(n)}" title="${esc(setNames[n] || '')}">${esc(n)}${qty ? ` <span class="dim">×${num(qty)}</span>` : ''}</a>`;

function chipList(items, render) {
  const LIMIT = 6;
  const h = items.map(render);
  return h.length <= LIMIT ? h.join('')
    : h.slice(0, LIMIT).join('') + `<button class="chip" data-more="${esc(h.slice(LIMIT).join(''))}">+${h.length - LIMIT} more</button>`;
}
document.addEventListener('click', e => {
  const b = e.target.closest('[data-more]');
  if (b) { e.stopPropagation(); b.outerHTML = b.dataset.more; }
}, true);

const sharing = p => {
  const same = p.shared.length ? `<div class="chips">${chipList(p.shared, ([n, q]) => setChip(n, q))}</div>` : '';
  const seen = new Set(p.shared.map(x => x[0]));
  const rest = p.otherColors.filter(n => !seen.has(n));
  const other = rest.length ? `<div class="chips" style="margin-top:4px"><span class="dim">Other colors:</span>${chipList(rest, n => setChip(n, 0, true))}</div>` : '';
  return same || other ? same + other : '<span class="dim">Only this set</span>';
};

const partCells = p => `<td style="width:72px">${partImage(p, 'pic')}</td>
  <td><button class="pname">${esc(p.name)}</button><div class="dim">${esc(p.part)}</div></td>
  <td style="white-space:nowrap">${swatch(p.color)}${esc(p.color.name)}</td>`;

// The control for marking a piece as found; `st` is the copy being checked.
const findCell = (p, st) => {
  if (!p.need) return '<td class="find"></td>';
  const n = Math.min(st.found[p.key] || 0, p.need), b = (to, label, text, off) => `<button data-to="${to}" aria-label="${label}"${off ? ' disabled' : ''}>${text}</button>`;
  return `<td class="find${n === p.need ? ' done' : ''}" data-key="${esc(p.key)}" data-need="${p.need}"><span class="tick">${p.need > 1 ? b(n - 1, 'One fewer found', '−', n === 0) : ''}
    <span class="num">${num(n)} / ${num(p.need)}</span>${p.need > 1 ? b(n + 1, 'One more found', '+', n === p.need) : ''}
    <button class="all" data-to="${n === p.need ? 0 : p.need}" aria-pressed="${n === p.need}">${n === p.need ? '✓ Found' : p.need > 1 ? 'All found' : 'Found'}</button></span></td>`;
};

const partRowHTML = (p, shared, st) => `<tr class="go" data-part="${esc(p.part)}" data-color="${p.color.id}">${partCells(p)}
  <td class="r num">${num(p.qty)}${p.spare ? `<div class="dim">+${num(p.spare)} spare</div>` : ''}</td>${st ? findCell(p, st) : ''}${shared ? `<td>${sharing(p)}</td>` : ''}</tr>`;

function partTable(parts, { shared = true, group = '', check = null } = {}) {
  let last = null;
  const key = p => group === 'color' ? p.color.name : p.category;
  const rows = parts.map(p => {
    let h = '';
    if (group && key(p) !== last) {
      last = key(p);
      const n = parts.filter(x => key(x) === last).reduce((a, x) => a + x.qty, 0);
      h = `<tr class="ghead"><td colspan="6">${group === 'color' ? swatch(p.color) : ''}${esc(last)} <span class="dim">${plural(n, 'piece')}</span></td></tr>`;
    }
    return h + partRowHTML(p, shared, check);
  }).join('');
  return `<table class="set-parts"><thead><tr><th></th><th>Part</th><th>Color</th><th class="r">Quantity</th>${check ? '<th>Found</th>' : ''}${shared ? '<th>Also in your sets</th>' : ''}</tr></thead><tbody>${rows}</tbody></table>`;
}

/* ---------- Sets ---------- */

const STATUSES = [['unknown', 'Unknown'], ['incomplete', 'Incomplete'], ['complete', 'Complete']];
const statusName = Object.fromEntries(STATUSES);
const stateTag = c => `<span class="state ${c.status}">${statusName[c.status]}${c.status === 'incomplete' ? `: ${num(c.have)} of ${num(c.need)}` : ''}</span>`;

const state = { setSort: 'added', setFilter: '', setStatus: '' };

async function pageSets(isCurrent) {
  const d = await api('/api/collection');
  if (!isCurrent()) return;
  main.innerHTML = `<div class="wrap">
    <div class="row"><h1 class="grow">My sets</h1>
      <form class="add" id="add" autocomplete="off">
        <input id="setno" placeholder="Set number, e.g. 10497" aria-label="Set number or name">
        <button class="btn primary">Add set</button><div class="suggest" hidden></div></form></div>
    ${d.sets.length ? `<div class="stats"><span><b class="num">${num(d.copies)}</b>${d.copies === 1 ? 'set' : 'sets'}</span>
      <span><b class="num">${num(d.pieces)}</b>pieces${d.spares ? ` + ${num(d.spares)} spares` : ''}</span>
      <span><b class="num">${num(d.uniqueParts)}</b>different parts</span>
      <span><b class="num">${num(d.minifigs)}</b>minifigures</span><span id="value" aria-live="polite"></span></div>
    <div class="row" style="margin-bottom:16px"><input id="sf" type="search" placeholder="Filter my sets" aria-label="Filter my sets" value="${esc(state.setFilter)}">
      <label class="row" style="gap:8px">Sort by <select id="ss">
        ${[['added', 'Recently added'], ['num', 'Set number'], ['name', 'Name'], ['year', 'Newest release'], ['theme', 'Theme'], ['pieces', 'Most pieces']].map(([v, l]) => `<option value="${v}"${state.setSort === v ? ' selected' : ''}>${l}</option>`).join('')}
      </select></label><label class="row" style="gap:8px">Status <select id="st">${options([['', 'Any'], ...STATUSES], state.setStatus)}</select></label>
      <span class="grow"></span><a class="btn" href="/export/sets.csv" download>Export CSV</a></div>
    <div class="grid" id="grid"></div>`
    : `<div class="empty"><h2>Add your first set</h2><p>Type the number printed on the box or instructions. You can paste several numbers at once. Collectible minifigures work too: col03-12.</p>
      <p style="margin-top:14px">Already have a list on another device? <a href="#/settings">Import it in Settings</a>.</p></div>`}
  </div>`;
  setupAdd();
  if (!d.sets.length) return offline || $('#setno').focus();
  if (!offline) showValue(isCurrent);

  const draw = () => {
    const q = state.setFilter.toLowerCase();
    const cmp = {
      added: (a, b) => b.i - a.i, num: (a, b) => a.num.localeCompare(b.num, 'en', { numeric: true }),
      name: (a, b) => a.name.localeCompare(b.name), year: (a, b) => b.year - a.year,
      theme: (a, b) => a.theme.localeCompare(b.theme) || a.name.localeCompare(b.name), pieces: (a, b) => b.pieces - a.pieces,
    }[state.setSort];
    const list = d.sets.map((s, i) => ({ ...s, i })).filter(s => `${s.num} ${s.alt || ''} ${s.name} ${s.theme} ${s.year}`.toLowerCase().includes(q) && (!state.setStatus || s.copies.some(c => c.status === state.setStatus))).sort(cmp);
    $('#grid').innerHTML = list.map(s => `<a class="card" href="${setHref(s.num)}">${image(s.img, 'shot', 400)}
      <span class="body"><strong>${esc(s.name)}</strong><span class="dim">${setNums(s)}${s.year ? ` · ${s.year}` : ''}</span>
      <span class="dim">${esc(s.theme)}</span><span class="row" style="margin-top:auto;padding-top:6px;gap:8px"><span class="num">${plural(s.pieces, 'piece')}</span>
      ${s.qty > 1 ? `<span class="badge">×${s.qty}</span>` : ''}</span><span class="states">${s.copies.map(stateTag).join('')}</span></span></a>`).join('')
      || '<p class="dim">None of your sets match that filter.</p>';
  };
  $('#sf').oninput = e => { state.setFilter = e.target.value; draw(); };
  $('#st').onchange = e => { state.setStatus = e.target.value; draw(); };
  $('#ss').onchange = e => { state.setSort = e.target.value; draw(); };
  draw();
}

// The total price of all sets as used. Prices arrive in the background.
const PRICE_KINDS = { us: 'lowest in a US store', world: 'lowest from a store outside the US', incomplete: 'lowest for an incomplete copy' };
async function showValue(isCurrent, retry) {
  const el = $('#value');
  for (;;) {
    let v;
    try { v = await api('/api/value' + (retry ? '?retry=1' : '')); } catch { return; }
    retry = false;
    if (!isCurrent()) return;
    if (v.needsKey) { el.innerHTML = '<a href="#/settings">Set up prices</a> to see the total value'; return; }
    if (v.pending && !v.error) {
      el.innerHTML = `Getting prices: ${num(v.done)} of ${num(v.total)}`;
      await new Promise(r => setTimeout(r, 700));
      if (!isCurrent()) return;
      continue;
    }
    const priced = v.us + v.world.length + v.incomplete.length, missing = v.pending + v.none.length;
    el.innerHTML = `${priced ? `<b class="num">≈ ${usd(v.value, 0)}</b>used value on <a href="https://www.brickowl.com/">Brick Owl</a>` : 'Value not available'}
      <button class="linkish" id="why">${v.pending ? `<span class="bad">${plural(v.pending, 'set')} not checked</span>` : missing ? `${plural(missing, 'set')} without a price` : 'Details'}</button>`;
    $('#why').onclick = () => {
      const list = (title, text, sets) => sets.length ? `<h3 style="margin-top:18px">${title} (${num(sets.length)})</h3><p class="dim">${text}</p>
        ${sets.map(s => `<a class="pick" href="${setHref(s.num)}">${image(s.img, 'mini')}<span class="grow"><strong>${esc(s.name)}</strong><br><span class="dim">${setNums(s)}</span></span>${s.price ? `<span class="num">${usd(s.price)}</span>` : ''}</a>`).join('')}` : '';
      openDialog(`<h2 style="margin-top:0">How the value is worked out</h2>
        <p>The lowest price for a complete used copy in US stores on <a href="https://www.brickowl.com/">Brick Owl</a>, added up for every copy you own. ${v.us ? `${plural(v.us, 'set has', 'sets have')} such a price.` : ''}</p>
        ${v.pending ? `<p class="note bad" style="margin-top:12px">${plural(v.pending, 'set')} could not be checked: ${esc(v.error)}.</p>` : ''}
        ${list('Not in the total', 'No used copy is for sale on Brick Owl now, or it does not list the set.', v.none)}
        ${list('Priced from other countries', 'No complete used copy is for sale in the US. This is the lowest price from a store that ships there, in dollars.', v.world)}
        ${list('Priced as incomplete', 'Only incomplete used copies are for sale, so the real value is probably higher.', v.incomplete)}
        <div class="actions"><button class="btn" data-close>Close</button>${v.pending ? '<button class="btn primary" id="again">Try again</button>' : ''}</div>`);
      if ($('#again', dialog)) $('#again', dialog).onclick = () => { dialog.close(); showValue(isCurrent, true); };
    };
    return;
  }
}

// Collectible minifigure packs also have the number collectors use: 8803-12 is col03-12.
const setNums = s => esc(s.num) + (s.alt ? ` · ${esc(s.alt)}` : '');
const pickRow = s => `<button type="button" class="pick" data-num="${esc(s.num)}">${image(s.img, 'mini')}
  <span class="grow"><strong>${esc(s.name)}</strong><br><span class="dim">${setNums(s)} · ${s.year} · ${plural(s.numParts, 'piece')}</span></span></button>`;

function setupAdd() {
  const form = $('#add'), input = $('#setno'), box = $('.suggest', form);
  let timer, seq = 0, sel = -1;
  const hide = () => { seq++; clearTimeout(timer); box.hidden = true; sel = -1; };
  const add = async text => {
    if (!text.trim()) return input.focus();
    hide();
    let r;
    try { r = await api('/api/sets', { input: text }); } catch (e) { return toast(e.message); }
    if (r.added.length) {
      toast(r.added.length === 1 ? `Added ${r.added[0].num} ${r.added[0].name}` : `Added ${r.added.length} sets`);
      await route();
    }
    if (r.notFound.length && !r.ambiguous.length && $('#setno')) $('#setno').value = r.notFound.join(' ');
    if (r.ambiguous.length) return askSame(r.newFigs.concat(await choose(r)));
    if (r.notFound.length) toast(`${r.added.length ? `Added ${plural(r.added.length, 'set')}. ` : ''}No set found for: ${r.notFound.join(', ')}`);
    await askSame(r.newFigs);
    if (!offline) $('#setno')?.focus(); // on a phone this would open the keyboard
  };
  form.onsubmit = e => { e.preventDefault(); add(sel >= 0 ? $$('.pick', box)[sel].dataset.num : input.value); };
  input.oninput = () => {
    hide();
    const q = input.value.trim();
    if (q.length < 2 || /[,;]/.test(q)) return;
    const mine = seq;
    timer = setTimeout(async () => {
      const list = await api('/api/suggest?q=' + enc(q)).catch(() => []);
      if (mine !== seq || !list.length) return;
      box.innerHTML = list.map(pickRow).join('');
      box.hidden = false;
    }, 150);
  };
  input.onkeydown = e => {
    const rows = $$('.pick', box);
    if (e.key === 'Escape') hide();
    if (box.hidden || !['ArrowDown', 'ArrowUp'].includes(e.key)) return;
    e.preventDefault();
    sel = Math.max(-1, Math.min(rows.length - 1, sel + (e.key === 'ArrowDown' ? 1 : -1)));
    rows.forEach((r, i) => r.classList.toggle('on', i === sel));
  };
  box.onmousedown = e => e.preventDefault(); // keep focus in the field
  box.onclick = e => { const b = e.target.closest('.pick'); if (b) add(b.dataset.num); };
  input.onblur = () => setTimeout(() => { if (!form.contains(document.activeElement)) hide(); }, 100);
}

// Resolves with the minifigures that the chosen sets brought into the library.
function choose(r) {
  const fresh = [];
  openDialog(`<h2 style="margin-top:0">${r.ambiguous.every(a => a.series) ? 'Which minifigures do you have?' : 'Which set do you have?'}</h2>
    ${r.notFound.length ? `<p class="note bad" style="margin-bottom:12px">No set found for: ${esc(r.notFound.join(', '))}</p>` : ''}
    ${r.ambiguous.map(a => `<div class="choice"${a.series ? ' data-series' : ''}><p style="margin:14px 0 6px">${a.series ? `Choose each one you have from <strong>${esc(a.input)}</strong>:` : `LEGO used the number <strong>${esc(a.input)}</strong> more than once:`}</p>${a.options.map(pickRow).join('')}</div>`).join('')}
    <div class="actions"><button class="btn" data-close>${r.ambiguous.some(a => a.series) ? 'Done' : 'Skip'}</button></div>`);
  $$('.pick', dialog).forEach(b => b.onclick = async () => {
    b.disabled = true; // a double click must not add it twice
    try {
      const x = await api('/api/sets', { input: b.dataset.num });
      toast(`Added ${x.added[0].num} ${x.added[0].name}`);
      fresh.push(...x.newFigs);
    } catch (e) { b.disabled = false; return toast(e.message); }
    if (b.closest('[data-series]')) b.insertAdjacentHTML('beforeend', '<span class="state complete">Added</span>');
    else b.closest('.choice').remove();
    if (!$('.choice', dialog)) dialog.close();
    route();
  });
  return new Promise(done => dialog.addEventListener('close', () => done(fresh), { once: true }));
}

/* ---------- One set ---------- */

const setView = { num: '', tab: 'parts', q: '', group: 'category', copy: 0, missing: false };

async function pageSet(isCurrent, id) {
  const s = await api('/api/set?num=' + enc(id));
  if (!isCurrent()) return;
  setNames = s.names;
  if (setView.num !== id) Object.assign(setView, { num: id, tab: 'parts', q: '', copy: 0, missing: false });
  setView.copy = Math.max(0, Math.min(setView.copy, s.copies.length - 1));
  s.check = () => { const c = s.copies[setView.copy]; return c?.status === 'incomplete' ? c : null; };
  const pieces = s.parts.reduce((a, p) => a + p.qty, 0), figs = s.figs.reduce((a, f) => a + f.qty, 0);
  const tabs = [['parts', `Parts (${num(pieces)})`], ['figs', `Minifigures (${num(figs)})`], ['inst', 'Instructions']];
  main.innerHTML = `<div class="wrap"><a href="#/sets">All sets</a>
    <div class="hero">${image(s.img, 'big', 0)}<div><span class="dim">${setNums(s)}</span><h1>${esc(s.name)}</h1>
      <dl class="facts"><dt>Released</dt><dd>${s.year}</dd><dt>Theme</dt><dd>${esc(s.theme)}</dd><dt>Pieces</dt><dd>${num(s.numParts)}</dd>
      ${s.price ? `<dt>Used price</dt><dd>${s.price.kind ? `${usd(s.price.low)}, ${PRICE_KINDS[s.price.kind]}` : 'None for sale'}${s.price.item ? ` on <a href="https://www.brickowl.com/boid/${enc(s.price.item)}">Brick Owl</a>` : ' on Brick Owl'}</dd>` : ''}
      ${s.subsets.length ? `<dt>Includes</dt><dd>${s.subsets.map(x => `<a href="${setHref(x.num)}">${esc(x.num)} ${esc(x.name)}</a>${x.qty > 1 ? ` ×${x.qty}` : ''}`).join('<br>')}</dd>` : ''}</dl>
      <div class="row" style="margin-top:18px">${s.qty ? `<span>Copies owned</span><span class="stepper"><button data-d="-1" aria-label="One fewer">−</button><span>${s.qty}</span><button data-d="1" aria-label="One more">+</button></span>
        <button class="btn danger" id="rm">Remove from my sets</button>` : '<button class="btn primary" id="own">Add to my sets</button>'}</div></div></div>
    ${s.qty ? '<section class="progress" id="prog" aria-label="Completeness"></section>' : ''}
    <div class="tabs" role="tablist">${tabs.map(([k, l]) => `<button role="tab" data-t="${k}">${l}</button>`).join('')}</div>
    <div id="tab" role="tabpanel"></div></div>`;

  const setQty = async q => {
    if (q < 1 && !await confirmBox(`Remove ${s.name}?`, 'Its parts and minifigures will no longer be counted in your collection.', 'Remove set')) return;
    try { await api('/api/sets/quantity', { num: id, qty: q }); } catch (e) { return toast(e.message); }
    if (q < 1) { toast(`Removed ${s.num} ${s.name}`); location.hash = '#/sets'; } else {
      const top = main.scrollTop; await route(); main.scrollTop = top;
    }
  };
  $$('.stepper button').forEach(b => b.onclick = async () => {
    if (b.dataset.d === '1' || s.qty === 1) return setQty(s.qty + Number(b.dataset.d));
    const n = setView.copy, c = s.copies[n];
    if ((c.status !== 'unknown' || c.have) && !await confirmBox(`Remove copy ${n + 1}?`, `Its status (${statusName[c.status]}) and found pieces will be lost.`, 'Remove copy')) return;
    await queue;
    try { await api('/api/sets/remove-copy', { num: id, copy: n }); } catch (e) { return toast(e.message); }
    route();
  });
  if ($('#rm')) $('#rm').onclick = () => setQty(0);
  if ($('#own')) $('#own').onclick = async () => {
    let r;
    try { r = await api('/api/sets', { input: id }); } catch (e) { return toast(e.message); }
    toast(`Added ${s.num} ${s.name}`);
    await route();
    askSame(r.newFigs);
  };

  let queue = Promise.resolve();
  // Status and found pieces of the selected copy.
  const redraw = () => { drawProgress(); if (setView.tab !== 'inst') show(setView.tab); };
  const change = async (path, data) => {
    const n = setView.copy;
    await queue; // let earlier piece changes be saved first
    try { s.copies[n] = await api(path, { num: id, copy: n, ...data }); } catch (e) { toast(e.message); }
    if (isCurrent()) redraw();
  };
  const drawProgress = () => {
    const el = $('#prog'), c = s.copies[setView.copy];
    if (!el) return;
    const seg = (list, cur, attr) => `<span class="seg">${list.map(([v, l]) => `<button ${attr}="${v}" aria-pressed="${v === cur}">${l}</button>`).join('')}</span>`;
    el.innerHTML = `${s.qty > 1 ? `<label class="row" style="gap:8px">Copy <select id="copy">${s.copies.map((x, i) => `<option value="${i}"${i === setView.copy ? ' selected' : ''}>${i + 1}: ${statusName[x.status]}</option>`).join('')}</select></label>` : ''}
      <span class="row" style="gap:8px"><span>Status</span>${seg(STATUSES, c.status, 'data-status')}</span>
      ${c.status === 'incomplete' ? `<span class="row grow" style="gap:10px"><progress max="${c.need || 1}" value="${c.have}" aria-label="Pieces found"></progress><span class="num">${num(c.have)} of ${num(c.need)} pieces found</span></span>` : '<span class="grow dim">'
        + (c.status === 'unknown' ? 'Choose Incomplete to check off the pieces you find.' : 'All pieces are there.') + '</span>'}
      ${c.have || c.status === 'complete' ? '<button class="btn danger" id="reset">Reset found pieces</button>' : ''}`;
    if ($('#copy')) $('#copy').onchange = e => { setView.copy = Number(e.target.value); redraw(); };
    $$('[data-status]', el).forEach(b => b.onclick = () => b.dataset.status !== c.status && change('/api/sets/status', { status: b.dataset.status }));
    if ($('#reset')) $('#reset').onclick = async () => {
      if (await confirmBox('Reset found pieces?', 'Every piece will be marked as not found and the status becomes Incomplete.', 'Reset')) change('/api/sets/reset', {});
    };
  };

  // Marks pieces at once on screen and saves in order in the background.
  s.mark = items => {
    const n = setView.copy, c = s.copies[n];
    for (const [k, v] of Object.entries(items)) {
      c.have += v - (c.found[k] || 0);
      c.found[k] = v;
    }
    drawProgress();
    queue = queue.then(async () => {
      let r;
      try { r = await api('/api/sets/found', { num: id, copy: n, items }); } catch (e) {
        toast(e.message);
        if (isCurrent()) route();
        return;
      }
      if (r.status === 'complete') {
        s.copies[n] = r;
        toast(`All pieces found. ${s.name} is now complete.`);
        if (isCurrent()) redraw();
      }
    });
  };
  $('#tab').onclick = e => {
    const b = e.target.closest('.find button'), st = s.check();
    if (!b || !st) return;
    const td = b.closest('.find'), p = { key: td.dataset.key, need: Number(td.dataset.need) };
    const i = $$('button', td).indexOf(b);
    s.mark({ [p.key]: Number(b.dataset.to) });
    const row = td.parentElement;
    td.outerHTML = findCell(p, st);
    const again = $$('.find button', row)[i];
    if (again && !again.disabled) again.focus(); else $('.find .all', row).focus();
  };
  drawProgress();

  const show = t => {
    setView.tab = t;
    $$('[data-t]').forEach(b => b.setAttribute('aria-selected', b.dataset.t === t));
    ({ parts: tabParts, figs: tabFigs, inst: tabInstructions })[t]($('#tab'), s);
  };
  $$('[data-t]').forEach(b => b.onclick = () => show(b.dataset.t));
  show(setView.tab);
}

function tabParts(el, s) {
  if (!s.parts.length) { el.innerHTML = '<p class="empty">The catalogue has no part list for this set.</p>'; return; }
  el.innerHTML = `<div class="row" style="margin-bottom:12px"><input type="search" id="pf" placeholder="Filter by name, number or color" aria-label="Filter parts" style="width:300px" value="${esc(setView.q)}">
    <label class="row" style="gap:8px">Group by <select id="pg"><option value="category">Category</option><option value="color">Color</option><option value="">Nothing</option></select></label>
    <label class="row" style="gap:6px"><input type="checkbox" id="only"> Shared with my other sets</label>
    ${s.check() ? '<label class="row" style="gap:6px"><input type="checkbox" id="miss"> Still missing</label>' : ''}<span class="dim grow" id="cnt"></span>
    ${s.check() ? '<button class="btn" id="allf">Mark all shown as found</button>' : ''}</div><div id="pt"></div>`;
  $('#pg').value = setView.group;
  const st = s.check();
  let shown = [];
  const draw = () => {
    const words = setView.q.toLowerCase().split(/\s+/).filter(Boolean);
    let list = s.parts.filter(p => {
      const h = `${p.name} ${p.part} ${p.color.name} ${p.category}`.toLowerCase();
      return words.every(w => h.includes(w)) && (!$('#only').checked || p.shared.length)
        && (!st || !setView.missing || (st.found[p.key] || 0) < p.need);
    });
    shown = list;
    const g = setView.group;
    if (g) list = list.sort((a, b) => (g === 'color' ? a.color.name.localeCompare(b.color.name) : a.category.localeCompare(b.category)) || a.name.localeCompare(b.name, 'en', { numeric: true }));
    $('#cnt').textContent = plural(list.length, 'different part');
    $('#pt').innerHTML = list.length ? partTable(list, { group: g, check: st }) : '<p class="empty">No parts match.</p>';
  };
  $('#pf').oninput = e => { setView.q = e.target.value; draw(); };
  $('#pg').onchange = e => { setView.group = e.target.value; draw(); };
  $('#only').onchange = draw;
  if (st) {
    $('#miss').checked = setView.missing;
    $('#miss').onchange = e => { setView.missing = e.target.checked; draw(); };
    $('#allf').onclick = () => { const items = Object.fromEntries(shown.filter(p => p.need).map(p => [p.key, p.need])); if (Object.keys(items).length) { s.mark(items); draw(); } };
  }
  draw();
}

function tabFigs(el, s) {
  el.innerHTML = s.figs.length ? s.figs.map(f => `<details class="fig"><summary>${image(f.img, 'pic', 400)}
    <span class="grow"><strong>${esc(f.name)}</strong>${f.qty > 1 ? ` <span class="badge">×${f.qty}</span>` : ''}<br><span class="dim">${esc(f.num)} · ${plural(f.numParts, 'part')} · in ${plural(f.sets, 'LEGO set')}</span></span>
    <span>${f.shared.length ? `<span class="dim">Also in your sets</span><span class="chips">${chipList(f.shared, ([n, q]) => setChip(n, q))}</span>` : '<span class="dim">Only this set</span>'}</span></summary>
    ${s.check() ? `<div class="row" style="padding:0 14px 10px"><button class="btn" data-figall="${esc(f.num)}">${f.qty > 1 ? `Mark all ${f.qty} figures as found` : "Mark whole figure as found"}</button></div>` : ''}${partTable(f.parts, { check: s.check() })}</details>`).join('')
    : '<div class="empty"><h2>No minifigures</h2><p>This set does not include any.</p></div>';
  $$('[data-figall]', el).forEach(b => b.onclick = () => {
    const f = s.figs.find(x => x.num === b.dataset.figall), d = b.closest('details');
    s.mark(Object.fromEntries(f.parts.filter(p => p.need).map(p => [p.key, p.need])));
    $('table', d).outerHTML = partTable(f.parts, { check: s.check() });
  });
}

const bookCard = b => `<button class="card" data-pdf="${esc(b.url)}" data-title="${esc(b.title)}">${image(b.img, 'shot')}
  <span class="body"><strong>${esc(b.title)}</strong><span class="dim">${b.saved ? 'Saved for offline use' : 'PDF from LEGO.com'}</span></span></button>`;

const ownCard = p => `<div class="own"><button class="card" data-own="/pdf/attached/${p.id}" data-title="${esc(p.title)}"><span class="shot noimg">PDF</span>
  <span class="body"><strong>${esc(p.title)}</strong><span class="dim">Attached by you</span></span></button><button class="link" data-detach="${p.id}">Remove</button></div>`;

async function attach(s, kind, files) {
  let ok = 0;
  for (const f of files) {
    toast(`Attaching ${f.name}…`);
    try {
      const r = await fetch(`/api/set/pdfs?num=${enc(s.num)}&kind=${kind}&title=${enc(f.name.replace(/\.pdf$/i, ''))}`, { method: 'POST', headers: { 'X-App': '1' }, body: f });
      if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || 'The PDF could not be saved.');
      ok++;
    } catch (e) { toast(`${f.name}: ${e.message}`); return ok; }
  }
  toast(`Attached ${plural(ok, 'PDF')}`);
  return ok;
}

async function tabInstructions(el, s) {
  const base = s.num.replace(/-\d+$/, '');
  el.innerHTML = `<h2>Building instructions</h2><div id="offi"><p class="dim" style="margin:10px 0 26px">${offline ? '' : 'Looking on LEGO.com…'}</p></div>
    <h2>Alternate builds</h2><div id="alts"><p class="dim" style="margin:10px 0">${offline ? '' : 'Looking for alternate builds…'}</p></div>`;
  const offi = $('#offi', el), alts = $('#alts', el);
  const link = (u, t) => `<a class="btn" href="${u}">${t}</a>`;
  const community = `${link(`https://rebrickable.com/sets/${enc(s.num)}/#alt_builds`, 'Alternate builds on Rebrickable')}`;
  // WorldBricks groups sets by hundreds; higher numbers are grouped differently,
  // and those sets are rarely missing from LEGO.com, so they get its start page.
  const n = /^\d+$/.test(base) ? Number(base) : Infinity, lo = Math.floor(n / 100) * 100;
  const wb = 'https://www.worldbricks.com/en/' + (n < 10300 ? `instructions-number/${String(Math.floor(n / 1000) * 1000).padStart(4, '0')}/${lo}-${lo + 99}.html` : '');
  const archive = [
    `<a class="btn primary" href="${wb}">Find ${esc(base)} on WorldBricks</a>`,
    link(`https://www.lego.com/en-us/service/building-instructions/${enc(base)}`, 'LEGO.com'),
    link(`https://rebrickable.com/sets/${enc(s.num)}/`, 'Rebrickable')].join('');

  const [ins, fan, own] = await Promise.all([
    offline ? { booklets: [] } : api('/api/set/instructions?num=' + enc(s.num)).catch(e => ({ error: e.message, booklets: [] })),
    offline ? { builds: [] } : api('/api/set/alternates?num=' + enc(s.num)).catch(e => ({ error: e.message, builds: [] })),
    api('/api/set/pdfs?num=' + enc(s.num)).catch(e => { toast(e.message); return []; }),
  ]);
  if (!offi.isConnected) return;
  const kind = k => ins.booklets.filter(b => b.kind === k);
  const mains = [...kind('main'), ...kind('info')], alt = kind('alt');
  const mine = k => own.filter(p => p.kind === k).map(ownCard).join('');
  const picker = k => `<label class="btn file">Attach PDF<input type="file" accept="application/pdf,.pdf" multiple data-attach="${k}"></label>`;
  const threeIn1 = /3-in-1/.test(s.theme);

  offi.innerHTML = (ins.warning ? `<p class="note" style="margin-top:10px">Showing the saved list: ${esc(ins.warning)}.</p>` : '') + (mains.length
    ? `<div class="books">${mains.map(bookCard).join('')}${mine('main')}</div><p style="margin:-10px 0 26px">${picker('main')}</p>`
    : `${mine('main') ? `<div class="books">${mine('main')}</div>` : ''}<div class="note${ins.error ? ' bad' : ''}" style="margin:10px 0 26px"><p>${ins.error ? `The booklets could not be loaded: ${esc(ins.error)}.` : offline ? 'This app works without the internet. Attach a PDF saved on this phone to keep it with the set. The links open your web browser.' : 'LEGO.com has no instructions for this set, which is common for older sets. WorldBricks keeps scans of them: open the list and look for ' + esc(base) + '. Its name there can differ. Download the PDF and attach it here to open it in the app.'}</p>
       <div class="row" style="margin-top:10px">${ins.error ? '<button class="btn" id="again">Try again</button>' : ''}${archive}${picker('main')}</div></div>`);
  if ($('#again', el)) $('#again', el).onclick = () => tabInstructions(el, s);

  alts.innerHTML = `${threeIn1 ? '<p class="note" style="margin:10px 0">This is a 3-in-1 set. The booklets above cover all three official models.</p>' : ''}
    ${alt.length ? `<p class="dim" style="margin-top:8px">Official alternates from LEGO</p><div class="books">${alt.map(bookCard).join('')}</div>` : ''}
    ${mine('alt') ? `<p class="dim" style="margin-top:8px">Your PDFs</p><div class="books">${mine('alt')}</div>` : ''}
    ${fan.builds.length ? `<p class="dim">Fan designs using only this set’s parts</p><div class="books">${fan.builds.map(b => `<a class="card" href="${esc(/^https:/.test(b.moc_url) ? b.moc_url : 'https://rebrickable.com/')}">${image(b.moc_img_url, 'shot')}
      <span class="body"><strong>${esc(b.name)}</strong><span class="dim">by ${esc(b.designer_name)}</span><span class="dim">${plural(b.num_parts, 'piece')}</span></span></a>`).join('')}</div>` : ''}
    ${fan.error ? `<p class="note bad" style="margin:10px 0">Fan designs could not be loaded: ${esc(fan.error)}.</p>` : ''}
    ${!alt.length && !mine('alt') && !fan.builds.length && !fan.error && !fan.needsKey && !offline ? '<p class="dim" style="margin:10px 0">No alternate builds found.</p>' : ''}
    <div class="row" style="margin-top:10px">${community}${picker('alt')}${fan.needsKey ? '<span class="dim">To list fan designs here, add a free Rebrickable key in <a href="#/settings">Settings</a>.</span>' : ''}</div>`;

  const view = (title, path, online) => {
    if (window.Android) return Android.pdf(path.split('/').pop(), title);
    const keep = [...el.childNodes];
    el.replaceChildren();
    el.insertAdjacentHTML('beforeend', `<div class="row"><button class="btn" id="back">Back to booklets</button><h2 class="grow">${esc(title)}</h2>
      ${online ? `<a class="btn" href="${esc(online)}">Open in browser</a>` : ''}</div><iframe class="viewer" title="Building instructions" src="${esc(path)}"></iframe>`);
    $('#back').onclick = () => el.replaceChildren(...keep);
    el.scrollIntoView();
  };
  $$('[data-attach]', el).forEach(i => i.onchange = async () => {
    if (await attach(s, i.dataset.attach, i.files) && i.isConnected) tabInstructions(el, s);
  });
  $$('[data-own]', el).forEach(b => b.onclick = () => view(b.dataset.title, b.dataset.own));
  $$('[data-detach]', el).forEach(b => b.onclick = async () => {
    if (!await confirmBox('Remove this PDF?', 'The copy kept by this app is deleted. Your original file is not touched.', 'Remove PDF')) return;
    try { await api('/api/set/pdfs/remove', { id: b.dataset.detach }); } catch (e) { return toast(e.message); }
    tabInstructions(el, s);
  });
  $$('[data-pdf]', el).forEach(b => b.onclick = async () => {
    const tag = $('.dim', b), old = tag.textContent;
    b.disabled = true;
    tag.textContent = 'Downloading…';
    try {
      const { path } = await api('/api/pdf', { url: b.dataset.pdf });
      if (!b.isConnected) return;
      view(b.dataset.title, path, b.dataset.pdf);
      tag.textContent = 'Saved for offline use';
    } catch (e) { tag.textContent = old; toast(e.message); }
    b.disabled = false;
  });
}

/* ---------- Parts ---------- */

const blank = () => ({ scope: 'mine', q: '', colors: new Set(), cats: new Set(), rarity: '', owned: '', printed: '', trans: '', fig: '',
  minW: '', maxW: '', minL: '', maxL: '', minH: '', maxH: '' });
let pf = blank();
const order = { sort: 'name', desc: false };

function partParams(offset) {
  const p = new URLSearchParams({ sort: order.sort, desc: order.desc ? 1 : 0, offset });
  const [r0, r1] = pf.rarity.split('-'), [o0, o1] = pf.owned.split('-');
  const all = { scope: pf.scope === 'all' ? 'all' : '', q: pf.q, colors: [...pf.colors].join(), cats: [...pf.cats].join(),
    minSets: r0, maxSets: r1, minOwned: o0, maxOwned: o1, printed: pf.printed, trans: pf.trans, fig: pf.fig,
    minW: pf.minW, maxW: pf.maxW, minL: pf.minL, maxL: pf.maxL, minH: pf.minH, maxH: pf.maxH };
  for (const [k, v] of Object.entries(all)) if (v) p.set(k, v);
  return p;
}

const options = (list, cur) => list.map(([v, l]) => `<option value="${v}"${v === cur ? ' selected' : ''}>${l}</option>`).join('');

async function pageParts(isCurrent) {
  const COLS = [['name', 'Part'], ['color', 'Color'], ['category', 'Category'], ['size', 'Size'], ['qty', 'Owned'], ['owned', 'My sets'], ['rarity', 'LEGO sets']], TIP = { qty: 'Pieces you own', owned: 'How many of your sets contain it', rarity: 'How many of all LEGO sets ever made contain it' };
  main.innerHTML = `<div class="wrap split"><aside class="filters">
    <div class="row"><h2 class="grow"><button class="folder" id="fold" aria-expanded="false">Filters</button></h2><button class="link" id="clear">Clear all</button></div>
    <fieldset><legend>Size in studs</legend>
      ${[['W', 'Width'], ['L', 'Length'], ['H', 'Height']].map(([k, l]) => `<div class="range"><span>${l}</span><input data-f="min${k}" placeholder="min" aria-label="Minimum ${l}"><input data-f="max${k}" placeholder="max" aria-label="Maximum ${l}"></div>`).join('')}
      <span class="dim">Height is in bricks; a plate is 1/3.</span></fieldset>
    <label><span class="lbl">Rarity across all LEGO sets</span><select data-f="rarity">${options([['', 'Any'], ['1-1', 'Only in 1 set'], ['1-5', '5 sets or fewer'], ['1-25', '25 sets or fewer'], ['26-200', '26 to 200 sets'], ['201-', 'More than 200 sets']], pf.rarity)}</select></label>
    <label><span class="lbl">Found in my sets</span><select data-f="owned">${options([['', 'Any'], ['1-1', 'In only 1 of my sets'], ['2-', 'In 2 or more'], ['5-', 'In 5 or more']], pf.owned)}</select></label>
    <fieldset><legend>Color</legend><div class="opts" id="fc"></div></fieldset>
    <fieldset><legend>Category</legend><div class="opts" id="fk"></div></fieldset>
    <label><span class="lbl">Printed</span><select data-f="printed">${options([['', 'Any'], ['yes', 'Printed only'], ['no', 'Plain only']], pf.printed)}</select></label>
    <label><span class="lbl">Transparency</span><select data-f="trans">${options([['', 'Any'], ['yes', 'Transparent only'], ['no', 'Solid only']], pf.trans)}</select></label>
    <label><span class="lbl">Minifigure parts</span><select data-f="fig">${options([['', 'Include'], ['no', 'Hide'], ['yes', 'Only these']], pf.fig)}</select></label>
    </aside><section>
    <div class="row"><h1>Parts</h1><span class="seg"><button data-scope="mine">My parts</button><button data-scope="all">All LEGO parts</button></span>
      <input class="search" type="search" id="q" placeholder="Name, number, color or size: red brick 2x4" aria-label="Search parts" value="${esc(pf.q)}"></div>
    <div class="row" style="margin:12px 0"><span id="count" class="dim grow" role="status"></span>
      <label class="row" style="gap:8px">Sort by <select id="sort">${options([['name:0', 'Name'], ['color:0', 'Color'], ['category:0', 'Category'], ['size:0', 'Smallest first'], ['size:1', 'Largest first'], ['qty:1', 'Most owned'], ['qty:0', 'Fewest owned'], ['rarity:0', 'Rarest first'], ['rarity:1', 'Most common first'], ['owned:1', 'In most of my sets'], ['owned:0', 'In fewest of my sets'], ['num:0', 'Part number']], '')}</select></label>
      <a class="btn" id="csv" download>Export CSV</a></div>
    <table class="parts-list"><thead><tr><th></th>${COLS.map(([k, l]) => `<th data-s="${k}" class="${TIP[k] ? 'r' : ''}" title="${TIP[k] || ''}"><button>${l}</button></th>`).join('')}</tr></thead><tbody id="rows"></tbody></table>
    <div id="more" class="empty" style="padding:20px"></div></section></div>`;

  let seq = 0, loaded = 0, total = 0, busy = false;
  const row = p => `<tr class="go" data-part="${esc(p.part)}" data-color="${p.color.id}">${partCells(p)}<td class="dim">${esc(p.category)}</td>
    <td style="white-space:nowrap">${esc(p.size)}</td><td class="r num">${num(p.qty)}${p.spare ? `<div class="dim">+${num(p.spare)} spare</div>` : ''}</td>
    <td class="r num">${num(p.owned)}</td><td class="r num">${num(p.sets)}</td></tr>`;
  const facet = (el, list, chosen, sw) => {
    const top = el.scrollTop;
    el.innerHTML = list.map(c => `<label><input type="checkbox" value="${c.id}"${chosen.has(c.id) ? ' checked' : ''}>${sw ? swatch(c) : ''}<span>${esc(c.name)}</span><span class="n num">${num(c.n)}</span></label>`).join('') || '<span class="dim">None</span>';
    el.scrollTop = top;
  };

  const load = async more => {
    if (more && (busy || loaded >= total)) return;
    const mine = ++seq;
    busy = true;
    let d;
    try { d = await api('/api/parts?' + partParams(more ? loaded : 0)); } catch (e) {
      if (mine === seq) { busy = false; toast(e.message); }
      return;
    }
    if (mine !== seq || !isCurrent()) return;
    busy = false;
    total = d.total;
    if (!more) {
      loaded = 0;
      $('#rows').innerHTML = '';
      // A chosen filter stays visible even when nothing matches it any more.
      const keep = (list, old, chosen) => list.concat((old || []).filter(x => chosen.has(x.id) && !list.some(y => y.id === x.id)).map(x => ({ ...x, n: 0 })));
      load.colors = keep(d.colors, load.colors, pf.colors);
      load.cats = keep(d.cats, load.cats, pf.cats);
      facet($('#fc'), load.colors, pf.colors, true);
      facet($('#fk'), load.cats, pf.cats, false);
      $('#count').textContent = `${plural(d.total, 'part')}${pf.scope === 'mine' ? `, ${plural(d.pieces, 'piece')}` : ''}`;
      $('#csv').href = '/export/parts.csv?' + partParams(0);
      const cur = `${order.sort}:${order.desc ? 1 : 0}`;
      $('#sort').value = cur;
      $$('th[data-s]').forEach(t => {
        if (t.dataset.s === order.sort) t.setAttribute('aria-sort', order.desc ? 'descending' : 'ascending'); else t.removeAttribute('aria-sort');
        const b = $('button', t);
        b.textContent = b.textContent.replace(/ [▲▼]$/, '') + (t.dataset.s === order.sort ? (order.desc ? ' ▼' : ' ▲') : '');
      });
    }
    $('#rows').insertAdjacentHTML('beforeend', d.rows.map(row).join(''));
    loaded += d.rows.length;
    $('#more').innerHTML = total === 0
      ? (pf.scope === 'mine' && !hasFilters() ? '<h2>No parts yet</h2><p><a href="#/sets">Add a set</a> and its parts appear here.</p>' : '<h2>No parts match</h2><p>Try removing a filter or a search word.</p>')
      : loaded < total ? 'Loading more…' : '';
    fill();
  };
  const hasFilters = () => { const b = blank(); return Object.keys(b).some(k => k !== 'scope' && (pf[k] instanceof Set ? pf[k].size : pf[k])); };
  const fill = () => { if (main.scrollTop + main.clientHeight > main.scrollHeight - 900) load(true); };
  const scopes = () => $$('[data-scope]').forEach(b => b.setAttribute('aria-pressed', b.dataset.scope === pf.scope));
  let t;
  const soon = () => { clearTimeout(t); t = setTimeout(() => load(false), 200); };

  main.onscroll = fill;
  $$('[data-f]').forEach(i => { i.value = pf[i.dataset.f]; i.oninput = () => { pf[i.dataset.f] = i.value; soon(); }; });
  $('#q').oninput = e => { pf.q = e.target.value; soon(); };
  $$('[data-scope]').forEach(b => b.onclick = () => { pf.scope = b.dataset.scope; scopes(); load(false); });
  for (const [id, set] of [['#fc', 'colors'], ['#fk', 'cats']]) $(id).onchange = e => {
    const v = Number(e.target.value);
    if (e.target.checked) pf[set].add(v); else pf[set].delete(v);
    load(false);
  };
  $('#sort').onchange = e => { const [k, d] = e.target.value.split(':'); order.sort = k; order.desc = d === '1'; load(false); };
  $$('th[data-s] button').forEach(b => b.onclick = () => {
    const k = b.parentElement.dataset.s;
    if (order.sort === k) order.desc = !order.desc; else { order.sort = k; order.desc = k === 'qty' || k === 'owned'; }
    // Not every column direction has an entry in the menu; it then shows none.
    load(false);
  });
  $('#fold').onclick = e => e.target.setAttribute('aria-expanded', $('.filters').classList.toggle('open')); // only folds on narrow screens
  $('#clear').onclick = () => { const s = pf.scope; pf = blank(); pf.scope = s; pageParts(isCurrent); };
  scopes();
  await load(false);
}

/* ---------- Minifigure library ---------- */

const libView = { q: '', sort: 'name', by: 'char' };

async function pageMinifigs(isCurrent) {
  const d = await api('/api/characters');
  if (!isCurrent()) return;
  main.innerHTML = `<div class="wrap"><div class="row" style="margin-bottom:18px"><h1>Minifigure library</h1>
    ${d.characters.length ? `<span class="seg"><button data-by="char">Characters</button><button data-by="fig">All figures</button></span><span class="dim grow" id="fn"></span>
    ${d.open ? `<button class="btn" id="review">Compare possible matches (${num(d.open)})</button>` : ''}
    <input type="search" id="fq" placeholder="Filter by name, set or theme" aria-label="Filter minifigures" style="width:230px" value="${esc(libView.q)}">
    <label class="row" style="gap:8px">Sort by <select id="fs">${options([['name', 'Name'], ['rare', 'Rarest first'], ['qty', 'Most owned'], ['set', 'Set number']], libView.sort)}</select></label>` : ''}</div>
    <div class="grid tall" id="figs"></div></div>`;
  if (!d.characters.length) { $('#figs').outerHTML = '<div class="empty"><h2>No minifigures yet</h2><p><a href="#/sets">Add a set</a> and its minifigures appear here.</p></div>'; return; }
  const setsOf = figs => [...new Map(figs.flatMap(f => f.in).map(s => [s.num, s])).values()];
  const items = {
    char: d.characters.map(c => ({ ...c, img: (c.figs.find(f => f.img) || c.figs[0]).img, sets: Math.min(...c.figs.map(f => f.sets)), in: setsOf(c.figs), text: c.figs.map(f => `${f.name} ${f.num}`).join(' ') })),
    fig: d.characters.flatMap(c => c.figs.map(f => ({ ...f, text: `${f.num} ${c.name}` }))),
  };
  const draw = () => {
    const words = libView.q.toLowerCase().split(/\s+/).filter(Boolean), chars = libView.by === 'char';
    const cmp = { name: (a, b) => a.name.localeCompare(b.name), rare: (a, b) => a.sets - b.sets, qty: (a, b) => b.qty - a.qty,
      set: (a, b) => a.in[0].num.localeCompare(b.in[0].num, 'en', { numeric: true }) }[libView.sort];
    const list = items[libView.by].filter(f => { const h = `${f.name} ${f.text} ${f.in.map(s => `${s.num} ${s.name} ${s.theme}`).join(' ')}`.toLowerCase(); return words.every(w => h.includes(w)); }).sort(cmp);
    $$('[data-by]').forEach(b => b.setAttribute('aria-pressed', b.dataset.by === libView.by));
    $('#fn').textContent = `${plural(list.length, chars ? 'character' : 'different figure')}, ${plural(list.reduce((a, f) => a + f.qty, 0), 'minifigure')}`;
    $('#figs').innerHTML = list.map(f => `<button class="card" ${chars ? `data-char="${esc(f.id)}"` : `data-fig="${esc(f.num)}"`}>${image(f.img, 'shot', 400)}<span class="body"><strong>${esc(f.name)}</strong>
      <span class="dim">${esc(f.in.slice(0, 4).map(s => s.num).join(', '))}${f.in.length > 4 ? ` +${f.in.length - 4} more` : ''}</span>
      <span class="row" style="margin-top:auto;padding-top:6px;gap:8px"><span class="dim">${chars && f.figs.length > 1 ? `${f.figs.length} versions` : `In ${plural(f.sets, 'LEGO set')}`}</span>${f.qty > 1 ? `<span class="badge">×${f.qty}</span>` : ''}</span></span></button>`).join('') || '<p class="dim">No minifigures match.</p>';
  };
  $$('[data-by]').forEach(b => b.onclick = () => { libView.by = b.dataset.by; draw(); });
  $('#fq').oninput = e => { libView.q = e.target.value; draw(); };
  $('#fs').onchange = e => { libView.sort = e.target.value; draw(); };
  $('#figs').onclick = e => { const b = e.target.closest('[data-char]'); if (b) showCharacter(d.characters.find(c => c.id === b.dataset.char), d.characters); };
  if ($('#review')) $('#review').onclick = async () => { await askSame(); if (isCurrent()) route(); };
  draw();
}

const figSets = f => f.in.map(s => `<li>${image(s.img, 'mini')}<span><strong>${esc(s.num)}</strong> ${esc(s.name)}${s.n > 1 ? ` ×${s.n}` : ''}</span></li>`).join('');

function showCharacter(c, all) {
  const others = all.filter(x => x.id !== c.id).sort((a, b) => a.name.localeCompare(b.name));
  openDialog(`<div class="look"><figure id="shown"></figure><div><div class="row"><form class="row grow" id="cn" style="flex-wrap:nowrap"><input value="${esc(c.name)}" aria-label="Character name" class="grow" style="font-size:18px;font-weight:600"><button class="btn">Save name</button></form>
      <button class="btn" data-close>Close</button></div>
    <h2>${plural(c.figs.length, 'version')} in your sets</h2>
    ${c.figs.map(f => `<div class="version"><button class="pick-pic" data-view="${esc(f.num)}" aria-label="Show ${esc(f.name)} large">${image(f.img, 'pic', 400)}</button><div class="grow"><button class="pname" data-fig="${esc(f.num)}">${esc(f.name)}</button><div class="dim">${esc(f.num)} · own ${num(f.qty)}</div>
      <ul class="setlist">${figSets(f)}</ul></div>${c.figs.length > 1 ? `<button class="btn" data-split="${esc(f.num)}">Not this character</button>` : ''}</div>`).join('')}
    ${others.length ? `<h2>Same character as</h2><form class="row" id="cm"><select class="grow" aria-label="Other character" style="min-width:0">${options(others.map(o => [o.id, `${esc(o.name)} (${esc(o.figs[0].in[0].num)})`]), '')}</select><button class="btn">Combine</button></form>` : ''}</div></div>`);
  // The large picture shows the version whose small picture was clicked last.
  const view = f => {
    $('#shown').innerHTML = `${image(f.img, 'big', 0)}<figcaption class="dim">${esc(f.name)}</figcaption>`;
    $$('[data-view]', dialog).forEach(b => b.setAttribute('aria-pressed', b.dataset.view === f.num));
  };
  view(c.figs.find(f => f.img) || c.figs[0]);
  $$('[data-view]', dialog).forEach(b => b.onclick = () => {
    view(c.figs.find(f => f.num === b.dataset.view));
    if (innerWidth <= 760) dialog.scrollTop = 0; // there the picture is above the list
  });
  const edit = async (data, msg) => {
    try { await api('/api/characters/edit', { fig: c.id, ...data }); } catch (e) { return toast(e.message); }
    dialog.close();
    toast(msg);
    route();
  };
  $('#cn').onsubmit = e => { e.preventDefault(); edit({ do: 'rename', name: $('input', e.target).value }, 'Name saved'); };
  $$('[data-split]', dialog).forEach(b => b.onclick = () => edit({ do: 'separate', fig: b.dataset.split }, 'The figure is now its own character'));
  if ($('#cm')) $('#cm').onsubmit = e => { e.preventDefault(); edit({ do: 'merge', other: $('select', e.target).value }, 'Combined into one character'); };
}

// Asks, one pair at a time, whether new figures are characters already in the
// library. Without `figs` it goes through the whole library. Closing the dialog
// leaves the remaining questions for later.
async function askSame(figs) {
  if (figs && !figs.length) return;
  let answer = {}, asked = 0;
  for (;;) {
    let r;
    try { r = await api('/api/characters/match', { figs, ...answer }); } catch (e) { toast(e.message); break; }
    if (!r.question) {
      if (dialog.open) dialog.close();
      if (asked) toast('Minifigure library updated');
      break;
    }
    const q = r.question;
    asked++;
    const side = (ch, label) => `<section class="side"><h2>${label}</h2>${ch.figs.map(f => `<div class="who">${image(f.img, 'shot', 400)}
      <strong>${esc(f.name)}</strong><span class="dim">${esc(f.num)}</span><ul class="setlist">${figSets(f)}</ul></div>`).join('')}</section>`;
    const why = q.sameName && q.sameFace ? 'They share a name and a face.' : q.sameName ? 'They share a name.' : 'They share a face.';
    openDialog(`<h1 tabindex="-1" style="outline:none">Are these the same character?</h1>
      <div class="row" style="margin-top:8px;gap:10px">${q.face ? image(q.face, 'pic') : ''}<p>${why}${q.sameFace && q.faceUses > 20 ? ` <span class="dim">This face is common: LEGO used it on ${num(q.faceUses)} different figures.</span>` : ''}</p></div>
      <div class="versus">${side(q.left, figs ? 'New' : 'This figure')}${side(q.right, 'In your library')}</div>
      <div class="actions sticky"><span class="grow dim">${r.left > 1 ? `${num(r.left - 1)} more after this` : ''}</span>
        ${r.left > 1 ? '<button class="btn" data-ans="none">No to all</button>' : ''}<button class="btn" data-ans="no">No</button><button class="btn primary" data-ans="yes">Yes, same character</button></div>`);
    const choice = await new Promise(done => {
      const closed = () => done(null);
      dialog.addEventListener('close', closed, { once: true });
      $$('[data-ans]', dialog).forEach(b => b.onclick = () => { dialog.removeEventListener('close', closed); done(b.dataset.ans); });
      $('h1', dialog).focus(); // not a button: a repeated Enter must not answer
    });
    if (!choice) { toast('You can answer later under Minifigures.'); break; }
    answer = { a: q.a, b: q.b, answer: choice };
  }
}

/* ---------- Import ---------- */

async function sendFile(f, mode) {
  const r = await fetch('/api/import?mode=' + mode, { method: 'POST', headers: { 'X-App': '1' }, body: f });
  const body = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(body.error || 'The file could not be read.');
  return body;
}

async function importFile(f) {
  let x;
  toast('Reading the file…');
  try { x = await sendFile(f, 'check'); } catch (e) { return toast(e.message); }
  $('#toast').classList.remove('on');
  const when = x.exported ? new Date(x.exported) : null;
  openDialog(`<h2 style="margin-top:0">Import this list?</h2>
    <dl class="facts">${when && !isNaN(when) ? `<dt>Exported</dt><dd>${esc(when.toLocaleString())}</dd>` : ''}
      <dt>Sets</dt><dd>${num(x.sets)}${x.copies !== x.sets ? ` (${num(x.copies)} copies)` : ''}</dd>
      <dt>Minifigure characters</dt><dd>${x.characters ? `${num(x.characters)} combined or named` : 'None combined or named'}</dd>
      ${offline ? `<dt>Pictures</dt><dd>${num(x.pictures)}</dd>` : ''}</dl>
    ${x.unknown ? `<p class="note" style="margin-top:12px">${plural(x.unknown, 'set is', 'sets are')} not in this app’s parts catalogue. ${x.unknown === 1 ? 'It is' : 'They are'} kept in the list, but ${x.unknown === 1 ? 'its' : 'their'} parts are only known after a catalogue update.</p>` : ''}
    ${x.have ? `<p style="margin-top:14px"><strong>Add missing</strong> adds ${x.new ? `the ${plural(x.new, 'set')} you do not have here` : 'no sets, because you have them all'}. Your ${plural(x.have, 'set')} here and their found pieces stay as they are.</p>
      <p style="margin-top:8px"><strong>Replace everything</strong> makes this list the same as the file. You can undo it in Settings.</p>` : ''}
    <div class="actions" style="flex-wrap:wrap"><button class="btn" data-close>Cancel</button>${x.have ? '<button class="btn danger" data-mode="replace">Replace everything</button><button class="btn primary" data-mode="add">Add missing</button>' : '<button class="btn primary" data-mode="replace">Import</button>'}</div>`);
  const mode = await new Promise(done => {
    const closed = () => done(null);
    dialog.addEventListener('close', closed, { once: true });
    $$('[data-mode]', dialog).forEach(b => b.onclick = () => { dialog.removeEventListener('close', closed); done(b.dataset.mode); });
  });
  if (!mode) return;
  $$('button', dialog).forEach(b => { b.disabled = true; });
  let r;
  try { r = await sendFile(f, mode); } catch (e) { dialog.close(); return toast(e.message); }
  dialog.close();
  toast(mode === 'add' ? (r.new ? `Added ${plural(r.new, 'set')}` : 'No new sets to add') : `Imported ${plural(r.sets, 'set')}`);
  if (location.hash === '#/sets') await route(); else location.hash = '#/sets';
  if (mode === 'add') await askSame(r.newFigs);
}

/* ---------- Settings ---------- */

async function pageSettings(isCurrent) {
  const [st, s] = await Promise.all([api('/api/status'), api('/api/settings')]);
  if (!isCurrent()) return;
  main.innerHTML = `<div class="wrap settings"><h1>Settings</h1>
    <section><h2>Parts catalogue</h2><p>Dated ${esc(st.date)}, with ${num(st.sets)} sets, ${num(st.parts)} parts and ${num(st.minifigs)} minifigures. ${offline ? 'It is part of this app, so sets released later need a newer version of the app.</p></section>' : `Update it when a new set is not found. The download is about 20 MB.</p>
      <button class="btn primary" id="upd">Update catalogue</button></section>`}
    ${offline ? '' : `<section><h2>Fan-made alternate builds</h2><p>With a free Rebrickable API key, a set’s Instructions tab also lists fan designs that use only that set’s parts. Create the key in your <a href="https://rebrickable.com/api/">Rebrickable account</a>. It is stored on this PC and sent only to Rebrickable.</p>
      <form class="row" id="kf"><input id="key" type="password" aria-label="Rebrickable API key" autocomplete="off" placeholder="${s.hasKey ? 'A key is saved' : 'API key'}" class="grow"><button class="btn primary">Save key</button>${s.hasKey ? '<button type="button" class="btn danger" id="delkey">Remove key</button>' : ''}</form></section>
    <section><h2>Prices</h2><p>With a Brick Owl API key, the Sets page shows what your sets are worth used. Brick Owl is a LEGO marketplace. An ordinary account is enough: sign in, then create a key on its <a href="https://www.brickowl.com/user/api_keys">API keys page</a>. The key only needs to read the catalog. It is stored on this PC and sent only to Brick Owl.</p>
      <form class="row" id="bf"><input id="owl" type="password" aria-label="Brick Owl API key" autocomplete="off" placeholder="${s.hasBrickOwl ? 'A key is saved' : 'API key'}" class="grow"><button class="btn primary">Check and save</button>${s.hasBrickOwl ? '<button type="button" class="btn danger" id="delowl">Remove key</button>' : ''}</form></section>`}
    <section><h2>Move or back up your list</h2><p>An export is one file with your sets, their status and found pieces, and your minifigure characters. Import it in this app on another ${offline ? 'phone or PC' : 'PC or phone'}. Attached PDFs are not included.</p>
      ${offline ? '' : '<label class="row" style="gap:8px;margin-bottom:12px;flex-wrap:nowrap"><input type="checkbox" id="wpic" checked> <span>Include pictures of my sets and minifigures for the phone app, which cannot download them. A large list takes a few minutes.</span></label>'}
      <div class="row"><a class="btn primary" id="exp">Export</a><label class="btn file">Import<input type="file" accept="${offline ? '*/*' : '.zip,application/zip'}" id="imp"></label>
      ${s.undo ? '<button class="btn" id="undo">Undo last import</button>' : ''}</div></section>
    ${offline ? '' : `<section><h2>Your data</h2><p>Your collection, minifigure library and attached PDFs are saved on this PC. To back up everything, copy this folder:</p><code>${esc(s.dataDir)}</code>
      <p style="margin-top:14px">Downloaded catalogue and instructions, safe to delete:</p><code>${esc(s.cacheDir)}</code></section>`}
    <section><h2>About</h2><p style="margin-bottom:0">Set, part and minifigure data and images come from <a href="https://rebrickable.com/">Rebrickable</a>${offline ? '. This app has no internet access.' : '; instructions come from LEGO.com. Prices come from <a href="https://www.brickowl.com/">Brick Owl</a>, converted with the European Central Bank’s rates where needed.'} LEGO® is a trademark of the LEGO Group, which does not sponsor, authorize or endorse this app.</p></section></div>`;
  const now = new Date(), day = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}-${String(now.getDate()).padStart(2, '0')}`;
  const exp = $('#exp');
  exp.download = `LegoSetTracker-${day}.zip`;
  const target = () => { exp.href = '/export/all' + ($('#wpic')?.checked ? '?pictures=1' : ''); };
  target();
  if ($('#wpic')) $('#wpic').onchange = target;
  $('#imp').onchange = async e => {
    const f = e.target.files[0];
    if (f) await importFile(f);
    if (isCurrent()) e.target.value = '';
  };
  if ($('#undo')) $('#undo').onclick = async () => {
    if (!await confirmBox('Undo the last import?', `Your sets and minifigure characters go back to how they were before the import on ${new Date(s.undo).toLocaleString()}. Changes you made since then are lost.`, 'Undo import')) return;
    try { await api('/api/import/undo', {}); toast('The import was undone'); } catch (e) { toast(e.message); }
    route();
  };
  if (offline) return;
  const save = async k => {
    try { await api('/api/settings', { rebrickableKey: k }); toast(k ? 'Key saved' : 'Key removed'); route(); } catch (e) { toast(e.message); }
  };
  $('#kf').onsubmit = e => { e.preventDefault(); const k = $('#key').value.trim(); if (k) save(k); };
  const saveOwl = async (key, b) => {
    b.disabled = true;
    try { await api('/api/settings/brickowl', { key }); toast(key ? 'Brick Owl accepted the key' : 'Key removed'); route(); } catch (e) { b.disabled = false; toast(e.message); }
  };
  $('#bf').onsubmit = e => { e.preventDefault(); const k = $('#owl').value.trim(); if (k) saveOwl(k, $('.primary', e.target)); };
  if ($('#delowl')) $('#delowl').onclick = e => saveOwl('', e.target);
  if ($('#delkey')) $('#delkey').onclick = () => save('');
  $('#upd').onclick = async e => {
    const b = e.target;
    b.disabled = true;
    try {
      await api('/api/catalog/update', {});
      for (;;) {
        const x = await api('/api/status');
        if (!x.busy) { toast(x.error || 'Catalogue updated'); break; }
        b.textContent = x.downloading && x.total ? `Downloading ${Math.floor(100 * x.done / x.total)}%` : 'Updating…';
        await new Promise(r => setTimeout(r, 400));
      }
    } catch (err) { toast(err.message); }
    if (isCurrent()) route();
  };
}

/* ---------- Startup and routing ---------- */

let nav = 0;
async function route() {
  const mine = ++nav, isCurrent = () => mine === nav;
  const [page, arg] = location.hash.replace(/^#\//, '').split('/');
  const pages = { sets: pageSets, set: pageSet, parts: pageParts, minifigs: pageMinifigs, settings: pageSettings };
  const key = pages[page] ? page : 'sets';
  $$('nav a').forEach(a => {
    const on = a.dataset.tab === (key === 'set' ? 'sets' : key);
    a.classList.toggle('on', on);
    if (on) a.setAttribute('aria-current', 'page'); else a.removeAttribute('aria-current');
  });
  main.onscroll = null;
  try { await pages[key](isCurrent, arg && decodeURIComponent(arg)); } catch (e) {
    if (isCurrent()) main.innerHTML = `<div class="empty"><h2>This page could not be shown</h2><p>${esc(e.message)}</p><p style="margin-top:14px"><a class="btn" href="#/sets">Back to my sets</a></p></div>`;
  }
}

async function boot() {
  $('.top nav').hidden = true;
  for (let first = true; ; first = false) {
    let s;
    try { s = await api('/api/status'); } catch (e) { s = { error: e.message }; }
    offline = !!s.offline;
    if (s.ready) break;
    if (s.error && !s.busy) {
      main.innerHTML = `<div class="setup"><img src="icon.svg" alt=""><h1>The parts catalogue ${offline ? 'could not be opened' : 'is missing'}</h1><p>${esc(s.error)}</p><p style="margin-top:18px"><button class="btn primary" id="retry">Try again</button></p></div>`;
      await new Promise(r => { $('#retry').onclick = r; });
      await api('/api/catalog/update', {}).catch(() => {});
      first = true;
    }
    const pct = s.downloading && s.total ? s.done / s.total : null;
    if (first || !$('progress')) main.innerHTML = '<div class="setup"><img src="icon.svg" alt=""><h1 id="st"></h1><progress max="1"></progress><p class="dim" id="sd"></p></div>';
    $('#st').textContent = s.downloading ? 'Downloading the parts catalogue' : 'Opening your collection';
    $('#sd').textContent = s.downloading ? `${(s.done / 1e6).toFixed(1)} MB of ${(s.total / 1e6).toFixed(1)} MB. This happens only once.` : '';
    if (pct === null) $('progress').removeAttribute('value'); else $('progress').value = pct;
    await new Promise(r => setTimeout(r, 200));
  }
  $('.top nav').hidden = false;
  addEventListener('hashchange', () => { main.scrollTop = 0; route(); });
  route();
}
boot();
