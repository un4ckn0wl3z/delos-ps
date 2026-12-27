'use strict';
// Everything shown comes from files and torrents, so text goes in as text, never as HTML.
const $ = s => document.querySelector(s);
function el(tag, props, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (k === 'class') e.className = v;
    else if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
    else if (k in e && k !== 'list') e[k] = v;
    else e.setAttribute(k, v);
  }
  for (const k of kids.flat()) if (k !== null && k !== undefined && k !== false) e.append(k);
  return e;
}
const size = n => { const u = ['B', 'KB', 'MB', 'GB', 'TB']; let i = 0; while (n >= 1000 && i < 4) { n /= 1000; i++; } return (i > 1 ? n.toFixed(1) : Math.round(n)) + ' ' + u[i]; };
const when = t => t ? new Date(t * 1000).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' }) : 'never';
let toastT;
function toast(m) { const t = $('#toast'); t.textContent = m; t.classList.add('on'); clearTimeout(toastT); toastT = setTimeout(() => t.classList.remove('on'), 4500); }

async function api(path, body, method) {
  const o = { method: method || (body === undefined ? 'GET' : 'POST') };
  if (body !== undefined) { o.body = JSON.stringify(body); o.headers = { 'Content-Type': 'application/json' }; }
  let r;
  try { r = await fetch(path, o); } catch (e) { throw new Error('The server can\'t be reached.'); }
  const j = await r.json().catch(() => ({}));
  if (r.status === 401 && path !== 'api/login') { me = null; login(); throw new Error('Please sign in.'); }
  if (!r.ok) throw new Error(j.error || 'HTTP ' + r.status);
  return j;
}
// Runs an action from a button: busy while it lasts, its error in a toast.
const act = (fn, done) => async ev => {
  const b = ev.currentTarget instanceof HTMLFormElement ? ev.currentTarget.querySelector('button[type=submit]') : ev.currentTarget;
  if (ev.type === 'submit') ev.preventDefault();
  b.disabled = true;
  try { const r = await fn(ev); if (done) toast(typeof done === 'function' ? done(r) : done); } catch (e) { toast(e.message); }
  b.disabled = false;
};

let me = null, page = '', timer = 0, run = 0;
const pages = {
  library: ['Library', libraryPage], consoles: ['Consoles', consolesPage], activity: ['Activity', activityPage],
  downloads: ['Downloads', downloadsPage, () => me.downloader], files: ['Files', filesPage, () => me.admin], admin: ['Admin', adminPage, () => me.admin], logs: ['Logs', logsPage, () => me.admin],
};

function login() {
  clearInterval(timer);
  $('#nav').replaceChildren(); $('#who').replaceChildren();
  const u = el('input', { autocomplete: 'username', required: true }), p = el('input', { type: 'password', autocomplete: 'current-password', required: true });
  $('#main').replaceChildren(el('form', { class: 'login', onsubmit: act(async () => { await api('api/login', { username: u.value, password: p.value }); start(); }) },
    el('h2', {}, 'Sign in'), el('label', { class: 'f' }, 'Username', u), el('label', { class: 'f' }, 'Password', p), el('button', { type: 'submit', class: 'primary' }, 'Sign in')));
  u.focus();
}

async function start() {
  try { me = await api('api/me'); } catch (e) { if (me !== null) toast(e.message); return; }
  $('#who').replaceChildren(el('span', { class: 'dim small ver', title: 'Server version' }, 'v' + me.version.replace(/^v/, '')), el('button', { onclick: () => go('account') }, me.user));
  go(location.hash.slice(1) || 'library');
}
async function go(p) {
  if (!me) return;
  if (p !== 'account' && (!pages[p] || (pages[p][2] && !pages[p][2]()))) p = 'library';
  page = p; clearInterval(timer); const mine = ++run;
  if (location.hash.slice(1) !== p) history.replaceState(null, '', '#' + p);
  $('#nav').replaceChildren(...Object.entries(pages).filter(([, v]) => !v[2] || v[2]()).map(([k, v]) => el('button', { class: k === p ? 'on' : '', 'aria-current': k === p ? 'page' : 'false', onclick: () => go(k) }, v[0])));
  const box = el('div');
  $('#main').replaceChildren(box);
  try { await (p === 'account' ? accountPage : pages[p][1])(box); } catch (e) { if (mine === run && me) box.append(el('p', { class: 'bad' }, e.message)); }
}
window.addEventListener('hashchange', () => go(location.hash.slice(1)));
const every = (ms, f) => { const mine = run; timer = setInterval(() => { if (mine === run && !document.hidden) f().catch(() => {}); }, ms); };

// A list in pages. It stays on its page when the data is refreshed.
function paged(per, row, none, cls) {
  let at = 0, items = [];
  const list = el('div'), bar = el('div', { class: 'pager' });
  const turn = d => { at += d; draw(); list.parentNode.scrollIntoView({ block: 'nearest' }); };
  const draw = () => {
    const last = Math.max(0, Math.ceil(items.length / per) - 1); at = Math.min(Math.max(at, 0), last);
    list.replaceChildren(items.length ? el('div', { class: cls || 'list' }, items.slice(at * per, (at + 1) * per).map(row)) : typeof none === 'function' ? none() : el('p', { class: 'empty' }, none));
    const pick = el('select', { 'aria-label': 'Per page', onchange: ev => { const first = at * per; per = Number(ev.target.value); at = Math.floor(first / per); draw(); } }, [...new Set([10, 25, 50, 100, per])].sort((a, b) => a - b).map(n => el('option', { value: n, selected: n === per }, n + ' per page')));
    bar.replaceChildren(...(items.length > 10 ? [el('button', { disabled: !at, onclick: () => turn(-1) }, 'Previous'), el('span', { class: 'dim small' }, (at * per + 1) + '–' + Math.min(items.length, (at + 1) * per) + ' of ' + items.length), el('button', { disabled: at === last, onclick: () => turn(1) }, 'Next'), pick] : []));
  };
  return { el: el('div', {}, list, bar), set: x => { items = x; draw(); }, first: () => { at = 0; } };
}

const warnings = { incomplete: 'incomplete', sparse: 'may still be downloading', downloading: 'still downloading', broken: 'damaged' };
const kinds = { game: 'Game', patch: 'Update', dlc: 'Add-on', other: 'Other', app: 'App folder', payload: 'Payload', rom: 'ROM' };
function group(items) {
  const m = new Map();
  for (const it of items) { const k = it.kind === 'rom' ? it.id : it.platform + (it.kind === 'app' || it.homebrew ? it.library + it.title : '') + (it.title_id || it.id); if (!m.has(k)) m.set(k, []); m.get(k).push(it); }
  return [...m.values()].map(list => ({ list, main: list.find(x => x.kind === 'game') || list[0], icon: list.find(x => x.has_icon) }));
}
const newer = (a, b) => { a = (a || '').split('.'); b = (b || '').split('.'); for (let i = 0; i < Math.max(a.length, b.length); i++) { const x = (+a[i] || 0) - (+b[i] || 0); if (x) return x > 0; } return false; };
const cover = g => g.icon ? el('img', { class: 'cover', loading: 'lazy', alt: '', src: 'api/icon/' + g.icon.id }) : el('div', { class: 'cover' });

async function libraryPage(box) {
  const d = await api('api/library');
  const q = el('input', { type: 'search', placeholder: 'Search by name or title ID', 'aria-label': 'Search' });
  const plats = [...new Set(d.items.map(i => i.platform).filter(Boolean))].sort();
  const plat = el('select', { 'aria-label': 'Platform' }, el('option', { value: '' }, 'All systems'), plats.map(t => el('option', { value: t }, t)));
  const sortOf = i => i.kind === 'rom' ? 'r' : i.homebrew ? 'h' : 'g';
  const sort = el('select', { 'aria-label': 'Kind' }, [['', 'Everything'], ['g', 'Games'], ['h', 'Homebrew'], ['r', 'ROMs']].map(([v, t]) => el('option', { value: v }, t)));
  const lib = el('select', { 'aria-label': 'Library' }, el('option', { value: '' }, 'All libraries'), d.libraries.map(l => el('option', { value: l.id }, l.name)));
  const out = el('div'), detail = el('div', { style: 'scroll-margin-top:70px' });
  const grid = paged(50, g => el('button', { class: 'game', onclick: () => open(g) }, cover(g),
      el('div', { class: 't' }, el('b', {}, g.main.title), el('div', { class: 'small dim' }, g.main.platform && el('span', { class: 'badge' }, g.main.platform), g.main.homebrew && el('span', { class: 'badge h' }, g.main.kind === 'payload' ? 'Payload' : 'Homebrew'), size(g.list.reduce((a, i) => a + i.size, 0))),
        g.list.some(i => i.warning) && el('div', { class: 'small warn' }, warnings[g.list.find(i => i.warning).warning]))),
    () => el('p', { class: 'empty' }, d.items.length ? 'Nothing matches.' : me.admin ? 'Nothing here yet. Add a folder under Admin.' : 'Nothing here yet.'), 'games');
  out.append(grid.el);
  const draw = () => {
    const s = q.value.trim().toLowerCase();
    const gs = group(d.items.filter(i => (!plat.value || i.platform === plat.value) && (!lib.value || i.library === lib.value) && (!sort.value || sort.value === sortOf(i))))
      .filter(g => !s || g.list.some(i => (i.title + ' ' + i.title_id + ' ' + i.file).toLowerCase().includes(s)));
    grid.set(gs);
  };
  const open = g => {
    const pic = g.main.has_pic ? g.main : g.list.find(i => i.has_pic);
    detail.replaceChildren(el('section', { class: 'panel' }, el('div', { class: 'hero' + (pic ? ' pic' : '') }, pic && el('img', { class: 'back', alt: '', src: 'api/pic/' + pic.id, onerror: ev => { ev.target.parentNode.classList.remove('pic'); ev.target.remove(); } }),
      el('div', { class: 'grow' }, el('h2', {}, g.main.title), el('div', { class: 'small' }, [g.main.platform, g.main.homebrew && 'Homebrew', g.main.kind !== 'app' && g.main.kind !== 'rom' && g.main.title_id, g.main.year].filter(Boolean).join(' · '))), el('button', { onclick: () => detail.replaceChildren() }, 'Close')),
      aboutBox(g.main, () => go('library')),
      onConsoles(g),
      el('p', { class: 'small dim' }, ({ payload: 'To run it, open', app: 'To copy it to /data/homebrew, open', rom: 'To download it and choose the folder, open' }[g.main.kind] || 'To install from the console itself, open') + ' the Delos PS page of your console.')));
    detail.scrollIntoView({ block: 'start' });
  };
  [q, plat, sort, lib].forEach(x => x.addEventListener('input', () => { grid.first(); draw(); }));
  box.append(el('div', { class: 'row' }, el('div', { class: 'grow' }, Object.assign(q, { style: 'width:100%' })), plat, d.items.some(i => sortOf(i) !== 'g') && sort, d.libraries.length > 1 && lib), el('div', { style: 'margin-top:14px' }, detail), out);
  draw();
}

// A game's packages, each with a button to send it to a console and, for admins, to check it.
function onConsoles(g) {
  const packages = ['game', 'patch', 'dlc', 'other'], ids = [...new Set(g.list.filter(i => packages.includes(i.kind)).map(i => i.title_id))];
  const where = el('div'), rows = paged(25, i => el('div', {}, el('div', { class: 'grow' }, el('span', { class: 'badge' }, kinds[i.kind]), (i.kind === 'dlc' ? i.title + ' ' : '') + (i.version || ''),
    el('div', { class: 'small dim' }, i.file), notes.get(i.id) || ''), i.warning && el('span', { class: 'small ' + (i.warning === 'broken' ? 'bad' : 'warn') }, warnings[i.warning]), el('span', { class: 'dim' }, size(i.size)),
    me.admin && i.kind !== 'app' && el('button', { onclick: act(() => check(i)) }, 'Check'),
    packages.includes(i.kind) && ready.length > 0 && el('button', { class: 'primary', onclick: act(() => send(i)) }, 'Install')), '');
  const notes = new Map(), pick = el('select', { 'aria-label': 'Console' }), route = el('select', { 'aria-label': 'How to download' }, [['proxy', 'through the payload (proxy)'], ['http', 'by the system, http'], ['https', 'by the system, https']].map(([v, t]) => el('option', { value: v }, t)));
  try { route.value = localStorage.route || 'proxy'; } catch (e) { /* no storage */ }
  route.addEventListener('change', () => { try { localStorage.route = route.value; } catch (e) { /* no storage */ } });
  let ready = [];
  const send = async i => {
    const c = ready.find(x => x.id === pick.value);
    if (i.warning && !confirm('This file is ' + warnings[i.warning] + '. Install it anyway?')) return;
    if (c.state.free >= 0 && i.size > c.state.free && !confirm('This needs ' + size(i.size) + ', but only ' + size(c.state.free) + ' is free on the own storage of ' + c.name + '. Go on? That can be right when its games go to an M.2 or USB drive.')) return;
    if (i.kind === 'game' && i.title_id in c.state.have && !confirm(i.title + ' is already on ' + c.name + '. Installing it again removes the installed copy and its updates first. Go on?')) return;
    const r = await api('api/devices/' + c.id + '/install', { item: i.id, route: route.value });
    toast('Sent to ' + r.name + '. See Consoles for how it went.');
  };
  const check = async i => {
    await api('api/admin/check', { ids: [i.id] });
    const line = el('div', { class: 'small dim' }, 'Waiting to be checked…'), mine = run; notes.set(i.id, line); rows.set(g.list);
    for (;;) {
      await new Promise(r => setTimeout(r, 1000)); if (mine !== run || !line.isConnected) return;
      const d = await api('api/admin/check?id=' + i.id);
      if (d.now) line.textContent = 'Checking ' + d.now.name + (d.now.total ? ' · ' + (100 * d.now.done / d.now.total).toFixed(0) + '%' : d.now.done ? ' · ' + size(d.now.done) : '');
      else if (!d.waiting) { result(line, d.result); return; }
    }
  };
  const result = (line, x) => { line.className = 'small ' + (!x ? 'dim' : { ok: 'good', bad: 'bad', unsure: 'dim' }[x.state]); line.textContent = !x ? 'It could not be checked; the log says why.' : ({ ok: 'Checked, fine: ', bad: 'Damaged: ', unsure: 'Checked: ' })[x.state] + x.note + ' (' + when(x.t) + ')'; };
  rows.set(g.list);
  if (me.admin) g.list.slice(0, 25).forEach(async i => { const d = await api('api/admin/check?id=' + i.id).catch(() => ({})); if (d.result && !notes.has(i.id)) { const l = el('div'); result(l, d.result); notes.set(i.id, l); rows.set(g.list); } });
  if (ids.length) api('api/devices').then(d => {
    const all = d.devices.filter(x => x.kind !== 'browser' && x.state); ready = all.filter(x => x.state.online && x.state.remote);
    const best = g.list.filter(i => i.kind === 'game' || i.kind === 'patch').reduce((a, i) => newer(i.version, a) ? i.version : a, '');
    where.replaceChildren(...all.filter(x => ids.some(t => t in x.state.have)).map(x => { const v = x.state.have[ids.find(t => t in x.state.have)]; return el('p', { class: 'small', style: 'margin:0 0 6px' }, el('span', { class: 'good' }, 'On ' + x.name + (v && ': ' + v)), v && newer(best, v) && el('span', { class: 'warn' }, ' · the server has ' + best)); }));
    if (ready.length) { pick.replaceChildren(...ready.map(x => el('option', { value: x.id }, x.name + (x.state.free >= 0 ? ' (' + size(x.state.free) + ' free)' : '')))); where.append(el('div', { class: 'row', style: 'margin:8px 0 12px' }, el('label', { class: 'f' }, 'Install on', pick), el('label', { class: 'f' }, 'Download', route))); rows.set(g.list); }
  }).catch(() => {});
  return el('div', {}, where, rows.el);
}

// Story, year and the rest, and for admins a way to correct a wrong match.
function aboutBox(it, again) {
  const box = el('div');
  if (it.kind !== 'rom' && (it.kind !== 'game' || it.homebrew)) return box;
  const load = async () => {
    const m = await api('api/meta/' + it.id);
    const facts = [m.year, m.maker, (m.genres || []).join(', '), m.score && m.score + '/100'].filter(Boolean).join(' · ');
    const fix = el('div');
    const choose = async () => {
      const q = el('input', { type: 'search', value: m.name || it.title, 'aria-label': 'Name on IGDB' }), res = el('div', { style: 'margin-top:10px' });
      const use = b => act(async () => { await api('api/admin/meta/' + it.id, b); again(); });
      fix.replaceChildren(el('form', { class: 'row', onsubmit: act(async () => {
        const r = await api('api/admin/meta/search?id=' + it.id + '&q=' + encodeURIComponent(q.value));
        res.replaceChildren(r.games.length ? el('div', { class: 'list' }, r.games.map(g => el('div', {}, el('div', { class: 'grow' }, g.name + (g.year ? ' (' + g.year + ')' : '')), el('button', { type: 'button', onclick: use({ igdb: g.igdb }) }, 'Use')))) : el('p', { class: 'dim' }, 'IGDB has nothing by that name.'));
      }) }, el('div', { class: 'grow' }, q), el('button', { type: 'submit' }, 'Search IGDB'), el('button', { type: 'button', onclick: use({ auto: true }) }, 'Look again by itself'), el('button', { type: 'button', onclick: use({ igdb: 0 }) }, 'None of them')), res);
      q.focus();
    };
    box.replaceChildren(...[facts && el('p', { class: 'dim', style: 'margin:0 0 8px' }, facts), m.summary && el('p', { style: 'margin:0 0 8px;max-width:75ch;white-space:pre-line' }, m.summary),
      m.url && el('p', { class: 'small', style: 'margin:0 0 8px' }, el('a', { href: m.url, target: '_blank', rel: 'noopener noreferrer' }, 'From IGDB')),
      me.admin && m.can && el('p', { style: 'margin:0' }, el('button', { onclick: choose }, m.igdb ? 'Wrong game?' : 'Find it on IGDB')), fix].filter(Boolean));
  };
  load().catch(() => {});
  return box;
}

async function consolesPage(box) {
  const code = el('input', { class: 'code', inputMode: 'numeric', autocomplete: 'one-time-code', maxLength: 7, required: true, 'aria-label': 'Code from the console' }), list = el('div');
  const load = async () => {
    const d = (await api('api/devices')).devices.filter(x => x.kind !== 'browser');
    list.replaceChildren(d.length ? el('div', { class: 'list' }, d.map(x => el('div', {}, el('div', { class: 'grow' }, x.name + ' ', x.kind === 'pc' && el('span', { class: 'badge' }, 'Windows app'), x.state && x.state.online && el('span', { class: 'badge' }, 'online'), x.state && el('div', { class: 'small dim' }, ['payload ' + x.state.version, x.state.free >= 0 && size(x.state.free) + ' free', Object.keys(x.state.have).length + ' games installed', !x.state.remote && 'installs from here are off'].filter(Boolean).join(' · ')),
      x.state && x.state.orders.slice(0, 5).map(o => el('div', { class: 'small ' + (o.state === 'failed' || o.state === 'expired' ? 'bad' : 'dim') }, o.title + ': ' + ({ waiting: 'waiting for the console', taken: 'on its way to the installer', done: 'handed to the installer, see Activity', failed: 'not installed', expired: 'not sent' })[o.state] + (o.note ? ', ' + o.note : '') + ' · ' + when(o.t))), el('div', { class: 'small dim' }, 'Paired ' + when(x.created) + ' · last seen ' + when(x.lastSeen))),
      el('button', { class: 'danger', onclick: act(async () => { if (!confirm('Remove ' + x.name + '? It has to pair again to use the library.')) return; await api('api/devices/' + x.id, undefined, 'DELETE'); await load(); }) }, 'Remove')))) : el('p', { class: 'empty' }, 'No console yet.'));
  };
  box.append(el('section', {}, el('h2', {}, 'Pair a console or the Windows app'), el('p', { class: 'dim' }, 'Send the delos-ps payload to the console, open its page, enter this server\'s address and press Pair. Type the code it shows here.'),
    el('form', { class: 'row', onsubmit: act(async () => { const r = await api('api/devices', { code: code.value }); code.value = ''; await load(); return r; }, r => r.name + ' is paired.') }, code, el('button', { type: 'submit', class: 'primary' }, 'Pair'))),
    el('section', {}, el('h2', {}, 'Your consoles'), list));
  await load(); every(5000, load);
}

async function activityPage(box) {
  const now = el('div'), past = paged(25, x => el('div', {}, el('div', { class: 'grow' }, x.title + ' ', el('span', { class: 'badge' }, kinds[x.kind] + ' ' + x.version), el('div', { class: 'small dim' }, when(x.t) + ' · ' + (me.admin ? x.user + ' · ' : '') + (x.console || 'console') + ' · by ' + x.route)),
    x.finished ? el('span', { class: 'good small' }, 'all sent') : el('span', { class: 'dim small' }, x.cancelled ? 'cancelled' : 'not finished')), 'No installs yet.');
  const load = async () => {
    const [t, h] = await Promise.all([api('api/transfers'), api('api/history')]);
    const live = t.transfers.filter(x => x.open || (x.got < x.size && Date.now() / 1000 - x.active < 600));
    now.replaceChildren(live.length ? el('div', { class: 'list' }, live.map(x => el('div', {}, el('div', { class: 'grow' }, x.title, el('div', { class: 'small dim' }, (me.admin ? x.user + ' · ' : '') + 'by ' + x.route + ' · ' + size(x.got) + ' of ' + size(x.size) + ' · ' + size(x.speed) + '/s · ' + x.requests + ' requests' + (x.open ? '' : ' · waiting for the console')),
      el('div', { class: 'bar' }, el('i', { style: 'width:' + (100 * x.got / x.size).toFixed(1) + '%' }))),
      el('button', { class: 'danger', onclick: act(async () => { if (!confirm('Cancel ' + x.title + '? The console may keep a failed entry under Downloads; delete it there.')) return; await api('api/transfers/' + x.key + '/cancel', {}); await load(); }) }, 'Cancel')))) : el('p', { class: 'empty' }, 'Nothing is downloading.'));
    past.set(h.history);
  };
  box.append(el('section', {}, el('h2', {}, 'Downloading now'), now), el('section', {}, el('h2', {}, 'Installs'), past.el));
  await load(); every(3000, load);
}

async function downloadsPage(box) {
  const T = await api('api/downloads/targets'), libName = id => (T.libraries.find(l => l.id === id) || {}).name || '';
  const lib = el('select', {}, el('option', { value: '' }, 'By the file\'s name'), T.libraries.map(l => el('option', { value: l.id }, l.name)));
  const folder = el('input', { placeholder: 'optional, e.g. snes', autocomplete: 'off', list: 'systems' }), link = el('input', { placeholder: 'https://… or magnet:?…', autocomplete: 'off' }), file = el('input', { type: 'file', accept: '.torrent' });
  const go = (x, action, url) => act(async () => { await api('api/downloads/' + x.id, { action, url }); await load(); });
  const brs = el('div'), code = el('input', { class: 'code', inputMode: 'numeric', autocomplete: 'one-time-code', maxLength: 7, required: true, 'aria-label': 'Code from the browser' });
  const inIt = el('label', { class: 'f', hidden: true }, 'Folder in it', folder); lib.addEventListener('change', () => { inIt.hidden = !lib.value; });
  let torErr = '';
  const list = paged(10, x => el('div', {}, el('div', { class: 'grow' }, x.name || 'From ' + x.host,
      el('div', { class: 'small dim' }, [states[x.state], x.state === 'done' ? size(x.size) : x.size ? size(x.done) + ' of ' + size(x.size) : x.done && size(x.done), x.speed && size(x.speed) + '/s', [libName(x.library), x.folder].filter(Boolean).join('/'), x.host, me.admin && x.user].filter(Boolean).join(' · ')),
      x.note && el('div', { class: 'small ' + (x.state === 'failed' ? 'bad' : 'dim') }, x.note),
      x.state !== 'done' && x.size > 0 && el('div', { class: 'bar' }, el('i', { style: 'width:' + (100 * x.done / x.size).toFixed(1) + '%' }))),
      x.mine && (x.state === 'running' || x.state === 'queued') && el('button', { onclick: go(x, 'pause') }, 'Pause'),
      x.mine && (x.state === 'paused' || x.state === 'failed') && el('button', { onclick: go(x, 'resume') }, x.state === 'failed' ? 'Try again' : 'Resume'),
      x.mine && x.state === 'failed' && el('button', { onclick: ev => { const u = prompt('A fresh link to the same file. What has arrived is kept if the site says it is the same.'); if (u) go(x, 'resume', u)(ev); } }, 'New link'),
      x.mine && el('button', { class: 'danger', onclick: ev => { if (x.state === 'done' || confirm('Remove ' + (x.name || 'this download') + '? What has arrived is deleted.')) go(x, 'remove')(ev); } }, x.state === 'done' ? 'Clear' : 'Remove')), 'Nothing yet.');
  const tors = paged(10, t => el('div', {}, el('div', { class: 'grow' }, t.name,
      el('div', { class: 'small dim' }, t.status + ' · ' + size(t.done) + ' of ' + size(t.size) + ' · ↓ ' + size(t.down) + '/s ↑ ' + size(t.up) + '/s · ratio ' + t.ratio.toFixed(2)), t.message && el('div', { class: 'small warn' }, t.message),
      t.done < t.size && el('div', { class: 'bar' }, el('i', { style: 'width:' + (100 * t.done / t.size).toFixed(1) + '%' }))),
      me.admin && [[t.status === 'stopped' || t.status === 'finished' ? 'start' : 'stop'], ['remove', 'Take “' + t.name + '” off rtorrent\'s list? Its files stay on the disk, but it stops seeding.']].map(([a, ask]) =>
        el('button', { class: a === 'remove' ? 'danger' : '', onclick: act(async () => { if (ask && !confirm(ask)) return; await api('api/admin/torrents/' + t.hash, { action: a }); await loadT(); }) }, a[0].toUpperCase() + a.slice(1)))), () => el('p', { class: torErr ? 'warn' : 'empty' }, torErr || 'No torrents in your libraries.'));
  const states = { queued: 'waiting', running: 'downloading', paused: 'paused', done: 'done', failed: 'failed' };
  const load = async () => {
    const d = (await api('api/downloads')).downloads;
    list.set(d);
  };
  const loadT = async () => {
    const d = await api('api/torrents');
    torErr = d.error; tors.set(d.torrents);
  };
  const loadB = async () => {
    const d = (await api('api/devices')).devices.filter(x => x.kind === 'browser');
    brs.replaceChildren(d.length ? el('div', { class: 'list' }, d.map(x => el('div', {}, el('div', { class: 'grow' }, x.name, el('div', { class: 'small dim' }, 'Connected ' + when(x.created) + ' · last seen ' + when(x.lastSeen))),
      el('button', { class: 'danger', onclick: act(async () => { if (!confirm('Disconnect ' + x.name + '?')) return; await api('api/devices/' + x.id, undefined, 'DELETE'); await loadB(); }) }, 'Remove')))) : '');
  };
  const b64 = f => new Promise((ok, no) => { const r = new FileReader(); r.onload = () => ok(r.result.split(',')[1]); r.onerror = () => no(new Error('The file can\'t be read.')); r.readAsDataURL(f); });
  box.append(el('section', {}, el('h2', {}, 'Add a download'), el('form', { class: 'row', onsubmit: act(async () => {
    const r = await api('api/downloads', { library: lib.value, folder: lib.value ? folder.value : '', url: link.value, file: !link.value && file.files[0] ? await b64(file.files[0]) : '' });
    link.value = ''; file.value = ''; await (r.torrent ? loadT() : load()); return r;
  }, r => 'Added to ' + r.library + (r.folder ? '/' + r.folder : '') + '.') }, el('label', { class: 'f' }, 'Into', lib), inIt, el('label', { class: 'f grow' }, 'Link', link), el('label', { class: 'f' }, 'or a .torrent file', file), el('button', { type: 'submit', class: 'primary' }, 'Add')),
    el('datalist', { id: 'systems' }, T.systems.map(s => el('option', { value: s.id }, s.name)))),
    el('section', {}, el('h2', {}, 'Downloads'), list.el), el('section', {}, el('h2', {}, 'Torrents in the libraries'), tors.el),
    el('section', {}, el('h2', {}, 'Send from your browser'), el('p', { class: 'dim', style: 'margin-top:0' }, 'The extension (Chrome, Edge, Brave) takes over downloads you start in the browser. The userscript (Tampermonkey) does it for links you click. Press Connect in it, then type its code here.'),
      el('p', {}, el('a', { href: 'https://github.com/un4ckn0wl3z/delos-ps/releases/latest/download/delos-ps-extension.zip', rel: 'noopener' }, 'Extension (.zip)'), ' · ', el('a', { href: 'delos-ps.user.js' }, 'Userscript')),
      el('form', { class: 'row', style: 'margin-bottom:14px', onsubmit: act(async () => { const r = await api('api/devices', { code: code.value, kind: 'browser' }); code.value = ''; await loadB(); return r; }, r => r.name + ' is connected.') }, code, el('button', { type: 'submit', class: 'primary' }, 'Connect')), brs));
  await Promise.all([load(), loadT(), loadB()]); every(3000, () => Promise.all([load(), loadT()]));
}

async function accountPage(box) {
  const a = el('input', { type: 'password', autocomplete: 'current-password', required: true }), b = el('input', { type: 'password', autocomplete: 'new-password', minLength: 6, required: true });
  box.append(el('section', {}, el('h2', {}, me.user), el('form', { class: 'row', onsubmit: act(async () => { await api('api/me/password', { old: a.value, new: b.value }); a.value = b.value = ''; }, 'Password changed. Other browsers were signed out.') },
    el('label', { class: 'f' }, 'Current password', a), el('label', { class: 'f' }, 'New password', b), el('button', { type: 'submit' }, 'Change')),
    el('p', {}, el('button', { onclick: act(async () => { await api('api/logout', {}); me = null; login(); }) }, 'Sign out')), el('p', { class: 'small dim' }, 'Delos PS ' + me.version)));
}

async function filesPage(box) {
  const libs = (await api('api/library')).libraries;
  if (!libs.length) { box.append(el('p', { class: 'empty' }, 'No library yet. Add one under Admin.')); return; }
  let at = libs[0].id, binDays = 0, entries = [], ticked = new Set(), watching = false;
  const nameOf = id => (libs.find(l => l.id === id) || {}).name || id;
  const lib = el('select', { 'aria-label': 'Library', onchange: act(() => open(lib.value)) }, libs.map(l => el('option', { value: l.id }, l.name)));
  const q = el('input', { type: 'search', placeholder: 'Search in this folder', 'aria-label': 'Search' }), crumbs = el('div', { class: 'crumbs' }), tools = el('div', { class: 'row', style: 'margin:12px 0' }), state = el('div');
  const all = el('input', { type: 'checkbox', 'aria-label': 'Tick all', onchange: () => { for (const e of seen()) if (all.checked) ticked.add(e.name); else ticked.delete(e.name); draw(); } });
  const list = paged(25, e => el('div', {}, el('input', { type: 'checkbox', checked: ticked.has(e.name), 'aria-label': e.name, onchange: ev => { if (ev.target.checked) ticked.add(e.name); else ticked.delete(e.name); bar(); } }),
    el('div', { class: 'grow' }, e.dir ? el('button', { class: 'link', onclick: act(() => open(at + '/' + e.name)) }, e.name + '/') : e.name,
      el('div', { class: 'small dim' }, [e.title, e.items && e.items + (e.items === 1 ? ' item' : ' items'), when(e.modified), e.torrent && 'torrent'].filter(Boolean).join(' · '))), el('span', { class: 'dim' }, e.size || !e.dir ? size(e.size) : '')), () => el('p', { class: 'empty' }, entries.length ? 'Nothing matches.' : 'This folder is empty.'));
  const seen = () => entries.filter(e => (e.name + ' ' + (e.title || '')).toLowerCase().includes(q.value.trim().toLowerCase()));
  const paths = () => [...ticked].map(n => at + '/' + n);
  const what = () => ticked.size === 1 ? '“' + [...ticked][0] + '”' : ticked.size + ' files and folders';
  const draw = () => { list.set(seen()); bar(); };
  const bar = () => {
    const n = ticked.size; all.checked = n > 0 && seen().every(e => ticked.has(e.name));
    tools.replaceChildren(el('label', { class: 'c' }, all, n ? n + ' ticked' : 'All'), el('button', { disabled: !n, onclick: act(chooseDest) }, 'Move…'),
      el('button', { disabled: n !== 1, onclick: act(async () => { const old = [...ticked][0], name = prompt('New name', old); if (!name || name === old) return; await api('api/admin/files/rename', { paths: paths(), name }); await open(at); }) }, 'Rename'),
      el('button', { class: 'danger', disabled: !n, onclick: act(async () => {
        const t = entries.some(e => ticked.has(e.name) && e.torrent);
        if (!confirm('Delete ' + what() + '?' + (t ? ' The torrents they belong to are taken off rtorrent\'s list.' : '') + (binDays ? ' You can get it back from the bin for ' + binDays + (binDays === 1 ? ' day.' : ' days. The room is only free after that.') : ' This can\'t be undone.'))) return;
        try { await api('api/admin/files/delete', { paths: paths() }); } finally { await open(at); }
      }, 'Done.') }, 'Delete'),
      el('button', { hidden: !entries.some(e => ticked.has(e.name) && e.archive), onclick: act(async () => { const password = prompt('Its password. Leave this empty when it has none.', ''); if (password === null) return; await api('api/admin/unpack', { paths: [...ticked].filter(n => entries.some(e => e.name === n && e.archive)).map(n => at + '/' + n), password }); await open(at); }) }, 'Unpack'),
      el('span', { class: 'sp' }), el('button', { onclick: act(async () => { const name = prompt('Name of the new folder'); if (!name) return; await api('api/admin/files/mkdir', { to: at, name }); await open(at); }) }, 'New folder'), el('button', { onclick: act(bin) }, 'Bin'));
  };
  const trail = (path, go) => path.split('/').map((p, i, a) => [i > 0 && ' / ', i < a.length - 1 ? el('button', { class: 'link', type: 'button', onclick: act(() => go(a.slice(0, i + 1).join('/'))) }, i ? p : nameOf(p)) : el('b', {}, i ? p : nameOf(p))]).flat();
  const get = dir => api('api/admin/files?dir=' + encodeURIComponent(dir));
  async function open(dir) {
    const d = await get(dir);
    at = dir; binDays = d.trashDays; entries = d.entries; ticked = new Set(); lib.value = dir.split('/')[0]; if (d.dir !== open.last) { q.value = ''; list.first(); } open.last = d.dir;
    crumbs.replaceChildren(...trail(at, open).filter(Boolean), el('span', { class: 'dim small' }, ' · ' + size(d.free) + ' free')); draw(); job(d);
  }
  let hid = new Set();
  const job = d => {
    const j = d.job, jobs = d.unpack.filter(x => !hid.has(x.id)).slice(0, 8), active = j.running || d.unpack.some(x => x.state === 'waiting' || x.state === 'running');
    const line = (t, x) => el('div', {}, el('p', { style: 'margin:0 0 4px' }, t + (x.total ? ' · ' + size(x.done) + ' of ' + size(x.total) : x.done ? ' · ' + size(x.done) : '')), x.total > 0 && el('div', { class: 'bar', style: 'margin-bottom:12px' }, el('i', { style: 'width:' + Math.min(100, 100 * x.done / x.total).toFixed(1) + '%' })));
    state.replaceChildren(...[j.running && line('Moving ' + (j.current || ''), j), ...j.notes.map(n => el('p', { class: 'warn small' }, n)),
      ...jobs.map(x => x.state === 'running' ? line('Unpacking ' + x.name, x) : el('p', { class: 'small ' + (x.state === 'failed' ? 'bad' : 'dim') }, x.name + ': ' + ({ waiting: 'waiting to be unpacked', done: 'unpacked ', failed: 'not unpacked, ' })[x.state] + x.note + ' ', x.state !== 'waiting' && el('button', { class: 'link', onclick: () => { hid.add(x.id); job(d); } }, 'Hide')))].filter(Boolean));
    if (active && !watching) { watching = true; const mine = run, t = setInterval(async () => { if (mine !== run) { clearInterval(t); return; } const e = await get(at).catch(() => null); if (!e) return; if (!e.job.running && !e.unpack.some(x => x.state === 'waiting' || x.state === 'running')) { clearInterval(t); watching = false; await open(at).catch(() => {}); } else job(e); }, 1000); }
  };
  async function bin() {
    const dlg = el('dialog', {}), top = el('p', { class: 'dim' }), empty = el('button', { class: 'danger', onclick: act(async () => { if (!confirm('Delete everything in the bin for good?')) return; await api('api/admin/trash', { action: 'delete' }); await see(); }) }, 'Empty the bin');
    const one = (x, action) => act(async () => { if (action === 'delete' && !confirm('Delete “' + x.name + '” for good?')) return; await api('api/admin/trash', { action, ids: [x.id] }); await see(); });
    const items = paged(10, x => el('div', {}, el('div', { class: 'grow' }, x.name, el('div', { class: 'small dim' }, 'from ' + x.from + ' · ' + size(x.size) + ' · ' + x.user + ', ' + when(x.t) + ' · goes on ' + when(x.ends))), el('button', { onclick: one(x, 'restore') }, 'Put back'), el('button', { class: 'danger', onclick: one(x, 'delete') }, 'Delete')), 'The bin is empty.');
    const see = async () => { const d = await api('api/admin/trash'); top.textContent = d.items.length ? size(d.size) + ' in it' : ''; empty.hidden = !d.items.length; items.set(d.items); };
    dlg.append(el('h2', {}, 'Bin'), top, items.el, el('div', { class: 'row', style: 'margin-top:14px' }, el('button', { class: 'primary', onclick: () => dlg.close() }, 'Close'), empty));
    dlg.addEventListener('close', () => { dlg.remove(); open(at).catch(() => {}); }); await see(); document.body.append(dlg); dlg.showModal();
  }
  async function chooseDest() {
    const moving = paths(), names = new Set(ticked), from = at, where = el('div', { class: 'crumbs' }), dirs = el('div', { style: 'max-height:45vh;overflow:auto;margin:12px 0' }), dlg = el('dialog', {});
    let to = at;
    const see = async dir => {
      const d = await get(dir); to = dir; where.replaceChildren(...trail(dir, see).filter(Boolean));
      const l = d.entries.filter(e => e.dir && !(dir === from && names.has(e.name)) && !e.title);
      dirs.replaceChildren(l.length ? el('div', { class: 'list' }, l.map(e => el('div', {}, el('button', { class: 'link', type: 'button', onclick: act(() => see(dir + '/' + e.name)) }, e.name + '/')))) : el('p', { class: 'dim' }, 'No folders in here.'));
    };
    const pick = el('select', { 'aria-label': 'Library', onchange: act(() => see(pick.value)) }, libs.map(l => el('option', { value: l.id, selected: l.id === at.split('/')[0] }, l.name)));
    dlg.append(el('h2', {}, 'Move ' + what() + ' to'), el('div', { class: 'row' }, pick, el('button', { onclick: act(async () => { const name = prompt('Name of the new folder'); if (!name) return; await api('api/admin/files/mkdir', { to, name }); await see(to); }) }, 'New folder')), el('div', { style: 'margin-top:12px' }, where), dirs,
      el('div', { class: 'row' }, el('button', { class: 'primary', onclick: act(async () => { if (to === from) throw new Error('They are in that folder already.'); await api('api/admin/files/move', { paths: moving, to }); dlg.close(); await open(from); }) }, 'Move here'), el('button', { onclick: () => dlg.close() }, 'Cancel')));
    dlg.addEventListener('close', () => dlg.remove()); await see(at); document.body.append(dlg); dlg.showModal();
  }
  q.addEventListener('input', () => { list.first(); draw(); });
  box.append(el('section', {}, el('div', { class: 'row' }, libs.length > 1 && lib, el('div', { class: 'grow' }, Object.assign(q, { style: 'width:100%' }))), el('div', { style: 'margin-top:12px' }, crumbs), tools, state, list.el));
  await open(at);
}

async function adminPage(box) {
  const parts = await Promise.all([api('api/admin/overview'), api('api/admin/libraries'), api('api/admin/users'), api('api/admin/settings'), api('api/admin/tls'), api('api/admin/meta')]);
  const [o, L, U, S, T, M] = parts, again = () => go('admin');
  const card = (k, v, s) => el('div', { class: 'card' }, el('span', { class: 'small dim' }, k), el('b', {}, v), s && el('span', { class: 'small dim' }, s));
  box.append(el('div', { class: 'cards' }, card('Items', o.packages, size(o.bytes)), card('Consoles', o.consoles), card('Users', o.users), ...o.disks.map(d => card('Free, ' + d.name, size(d.free), 'of ' + size(d.total))), card('Version', o.version, 'up since ' + when(o.started))));

  const up = o.update;
  box.append(el('section', {}, el('h2', {}, 'Updates'), el('div', { class: 'row' }, el('div', { class: 'grow' }, up.available ? 'Version ' + up.latest.version + ' is out.' : up.error ? 'Last check failed: ' + up.error : up.lastCheck ? 'Up to date, checked ' + when(up.lastCheck) + '.' : 'Not checked yet.'),
    el('button', { onclick: act(async () => { await api('api/admin/update/check', {}); again(); }) }, 'Check now'), up.available && up.docker && el('span', { class: 'dim' }, 'Runs in Docker: docker compose pull && docker compose up -d'), up.available && !up.docker && el('button', { class: 'primary', onclick: act(async () => { await api('api/admin/update/install', {}); }, 'Installing. The server restarts by itself.') }, 'Install'),
    el('button', { onclick: act(async () => { if (confirm('Restart the server? Installs running now resume by themselves only on the proxy route.')) await api('api/admin/restart', {}); }) }, 'Restart'))));

  const lh = el('select', {}, el('option', { value: '' }, 'Games'), el('option', { value: 'homebrew' }, 'Homebrew'), el('option', { value: 'roms' }, 'ROMs'));
  const ln = el('input', { required: true, placeholder: 'Games' }), lp = el('input', { required: true, placeholder: '/home/you/torrents/rtorrent' });
  box.append(el('section', {}, el('h2', {}, 'Libraries'), L.libraries.length ? el('div', { class: 'list' }, L.libraries.map(l => el('div', {}, el('div', { class: 'grow' }, l.name, el('div', { class: 'small dim' }, l.path)),
    el('select', { 'aria-label': 'What ' + l.name + ' holds', onchange: act(async ev => { const t = ev.target.value; if (t === 'homebrew' && !confirm('Mark ' + l.name + ' as homebrew? Payloads and app folders in it can then be run on every console that sees this library.')) { again(); return; } await api('api/admin/libraries/' + l.id, { type: t }); again(); }) }, [['', 'Games'], ['homebrew', 'Homebrew'], ['roms', 'ROMs']].map(([v, t]) => el('option', { value: v, selected: v === l.type }, t))),
    el('button', { class: 'danger', onclick: act(async () => { if (!confirm('Take ' + l.name + ' off the list? The files stay.')) return; await api('api/admin/libraries/' + l.id, undefined, 'DELETE'); again(); }) }, 'Remove')))) : el('p', { class: 'empty' }, 'No folder yet.'),
    el('form', { class: 'row', style: 'margin-top:12px', onsubmit: act(async () => { await api('api/admin/libraries', { name: ln.value, path: lp.value, type: lh.value }); again(); }) }, el('label', { class: 'f' }, 'Name', ln), el('label', { class: 'f' }, 'Holds', lh), el('label', { class: 'f grow' }, 'Folder on the server', lp), el('button', { type: 'submit', class: 'primary' }, 'Add'),
      el('button', { type: 'button', onclick: act(async () => { await api('api/admin/rescan', {}); again(); }) }, 'Scan again')),
    L.skipped.length > 0 && el('details', { style: 'margin-top:12px' }, el('summary', {}, L.skipped.length + ' files could not be read'), (() => { const p = paged(25, s => el('div', { class: 'small dim' }, el('div', { class: 'grow' }, s.file + ': ' + s.reason)), ''); p.set(L.skipped); return p.el; })())));

  const un = el('input', { required: true, autocomplete: 'off' }), upw = el('input', { type: 'password', autocomplete: 'new-password', placeholder: 'empty = made up for you' });
  const shown = el('p', { class: 'good' });
  const user = u => {
    const set = b => act(async () => { const r = await api('api/admin/users/' + encodeURIComponent(u.name), b()); if (r.password) { shown.textContent = 'New password for ' + u.name + ': ' + r.password; return; } again(); });
    const boxes = L.libraries.map(l => el('label', { class: 'c' }, el('input', { type: 'checkbox', value: l.id, checked: !u.libraries || u.libraries.includes(l.id) }), l.name));
    return el('div', {}, el('div', { class: 'grow' }, u.name + ' ', u.admin && el('span', { class: 'badge' }, 'admin'), u.downloader && !u.admin && el('span', { class: 'badge' }, 'may add downloads'), el('div', { class: 'small dim' }, 'last seen ' + when(u.lastSeen) + ' · ' + U.devices.filter(d => d.user === u.name && d.kind !== 'browser').length + (U.devices.filter(d => d.user === u.name && d.kind !== 'browser').length === 1 ? ' console' : ' consoles')),
      !u.admin && L.libraries.length > 1 && el('details', {}, el('summary', { class: 'small' }, 'Libraries'), boxes, el('button', { onclick: set(() => { const ids = boxes.map(b => b.firstChild).filter(b => b.checked).map(b => b.value); return ids.length === boxes.length ? { allLibraries: true } : { libraries: ids }; }) }, 'Save'))),
      !u.admin && el('button', { onclick: set(() => ({ downloader: !u.downloader })) }, u.downloader ? 'No downloads' : 'Allow downloads'),
      el('button', { onclick: set(() => ({ admin: !u.admin })) }, u.admin ? 'Not admin' : 'Make admin'),
      el('button', { onclick: ev => { if (confirm('Make a new password for ' + u.name + '? They are signed out everywhere; consoles stay paired.')) set(() => ({ password: '' }))(ev); } }, 'New password'),
      u.name !== me.user && el('button', { class: 'danger', onclick: act(async () => { if (!confirm('Delete ' + u.name + ' and their consoles?')) return; await api('api/admin/users/' + encodeURIComponent(u.name), undefined, 'DELETE'); again(); }) }, 'Delete'));
  };
  box.append(el('section', {}, el('h2', {}, 'Users'), shown, (() => { const p = paged(10, user, ''); p.set(U.users); return p.el; })(), el('form', { class: 'row', style: 'margin-top:12px', onsubmit: act(async () => {
    const n = un.value, r = await api('api/admin/users', { name: n, password: upw.value }); if (r.password) alert('Password for ' + n + ' (shown once): ' + r.password); again();
  }) }, el('label', { class: 'f' }, 'New user', un), el('label', { class: 'f' }, 'Password', upw), el('button', { type: 'submit', class: 'primary' }, 'Add'))));

  const num = (k, t) => { const i = el('input', { type: 'number', value: S[k], style: 'width:8em' }); i.dataset.k = k; return el('label', { class: 'f' }, t, i); };
  const chk = (k, t) => { const i = el('input', { type: 'checkbox', checked: S[k] }); i.dataset.k = k; return el('label', { class: 'c' }, i, t); };
  const rt = el('input', { value: S.rtorrent, placeholder: 'empty = find it, off = none' }); rt.dataset.k = 'rtorrent';
  box.append(el('section', {}, el('h2', {}, 'Settings'), el('form', { onsubmit: act(async ev => {
    const v = {}; for (const i of ev.target.querySelectorAll('[data-k]')) v[i.dataset.k] = i.type === 'checkbox' ? i.checked : i.type === 'number' ? Number(i.value) : i.value;
    await api('api/admin/settings', v);
  }, 'Saved.') }, el('div', { class: 'row' }, num('rescanMins', 'Scan every (minutes, 0 = by hand)'), num('linkHours', 'Install links last (hours)'), num('logKeepDays', 'Keep logs (days)'), num('trashDays', 'Keep deleted files (days, 0 = no bin)'), el('label', { class: 'f grow' }, 'rtorrent address', rt)),
    el('p', {}, chk('autoUpdate', 'Install updates by itself when nothing is downloading'), chk('backgrounds', 'Show the packages\' large background pictures'), chk('logRequests', 'Log each download request a console makes'), chk('unpack', 'Unpack .zip, .rar and .7z after downloading (not in ROM libraries)'), chk('unpackDelete', 'Then delete the archive'), chk('checkNew', 'Check packages for damage after downloading')), el('button', { type: 'submit', class: 'primary' }, 'Save'))));

  const gi = el('input', { value: S.igdbId, autocomplete: 'off', spellcheck: false }), gs = el('input', { type: 'password', autocomplete: 'off', placeholder: S.igdbSet ? 'saved' : '' }), ra = el('input', { type: 'checkbox', checked: S.romArt });
  const rtBox = el('div', {}, el('p', { class: 'dim' }, 'Looking…'));
  const rtDo = (action, ask, done) => act(async () => { if (ask && !confirm(ask)) return; rtBox.append(el('p', { class: 'dim' }, action === 'setup' ? 'Downloading and starting it…' : 'One moment…')); try { await api('api/admin/rtorrent', { action }); if (done) toast(done); } finally { await rtShow(); } });
  const rtShow = async again => {
    const d = await api('api/admin/rtorrent' + (again ? '?again=1' : ''));
    const setup = 'Set up a small rtorrent here? Version ' + d.ownVersion + ' (jesec/rtorrent) is downloaded from GitHub, checked against a known checksum and run as your user, without root. Check first that your provider lets you run one of your own.';
    const button = !d.cannot && !d.own && el('button', { class: 'primary', onclick: rtDo('setup', setup, 'rtorrent is running.') }, 'Set it up for me');
    rtBox.replaceChildren(...[
      d.state === 'ok' && el('p', {}, el('span', { class: 'good' }, 'Connected'), ' to rtorrent ' + d.version + (d.torrents !== undefined ? ' · ' + d.torrents + (d.torrents === 1 ? ' torrent' : ' torrents') : ''), el('span', { class: 'dim' }, ' · ' + (d.ownRunning ? 'set up by Delos PS' : d.address))),
      d.state === 'off' && el('p', { class: 'dim' }, 'Switched off: the address under Settings is “off”. Empty it to look for one.'),
      d.state === 'silent' && el('p', { class: 'warn' }, d.own ? 'The rtorrent set up here is not running.' : 'Nothing answers at ' + d.address + ' (' + d.error + ').'),
      d.state === 'missing' && el('p', { class: 'warn' }, 'No running rtorrent was found. Without one, http downloads work, magnets and .torrent files don\'t.'),
      !d.own && (d.state === 'missing' || d.state === 'silent') && el('ol', { class: 'dim', style: 'padding-left:20px' },
        d.program ? el('li', {}, 'The program is there (' + d.program + ') but seems not to run. Start it from your provider\'s panel, or in a screen: ', el('code', {}, 'screen -dmS rtorrent rtorrent')) : el('li', {}, 'Most seedboxes have rtorrent or ruTorrent in the provider\'s panel, under installers or apps. Install or start it there, then press Look again.'),
        el('li', {}, 'It has to open a socket. If it runs but isn\'t found, add this to ', el('code', {}, '~/.rtorrent.rc'), ' and restart it: ', el('code', {}, 'network.scgi.open_local = ~/.rtorrent/rpc.sock'), '. Or enter its address under Settings.'),
        el('li', {}, d.cannot ? 'Delos PS can\'t set one up here: ' + d.cannot + '.' : 'Or have Delos PS set up one of its own, without root.')),
      el('div', { class: 'row' }, d.state !== 'ok' && d.state !== 'off' && button, el('button', { onclick: act(() => rtShow(true)) }, 'Look again'), d.own && !d.ownRunning && el('button', { class: 'primary', onclick: rtDo('start', '', 'rtorrent is running.') }, 'Start'), d.ownRunning && el('button', { onclick: rtDo('stop', 'Stop rtorrent? Downloads and seeding stop.') }, 'Stop'),
        d.own && el('button', { class: 'danger', onclick: rtDo('remove', 'Remove the rtorrent that Delos PS set up? The files and its list of torrents stay.') }, 'Remove'))].filter(Boolean));
  };
  box.append(el('section', {}, el('h2', {}, 'rtorrent'), rtBox)); rtShow().catch(e => { rtBox.textContent = e.message; });

  const secret = (set, ph) => el('input', { type: 'password', autocomplete: 'off', placeholder: set ? 'saved' : ph });
  const dh = secret(S.discordSet, 'https://discord.com/api/webhooks/…'), tt = secret(S.telegramSet, '123456:ABC…'), tc = el('input', { value: S.telegramChat, placeholder: '123456789 or @channel', autocomplete: 'off' }), nd = el('input', { type: 'checkbox', checked: S.notifyDone }), np = el('input', { type: 'checkbox', checked: S.notifyProblems });
  box.append(el('section', {}, el('h2', {}, 'Notifications'), el('p', { class: 'dim' }, 'Discord: in a channel\'s settings, Integrations → Webhooks → New webhook, copy its address. Telegram: make a bot with @BotFather, send it a message, and enter its token and your chat\'s number.'),
    el('form', { onsubmit: act(async () => { await api('api/admin/settings', { discordHook: dh.value, telegramToken: tt.value, telegramChat: tc.value, notifyDone: nd.checked, notifyProblems: np.checked }); again(); }, 'Saved.') }, el('div', { class: 'row' }, el('label', { class: 'f grow' }, 'Discord webhook', dh), el('label', { class: 'f grow' }, 'Telegram bot token', tt), el('label', { class: 'f' }, 'Telegram chat', tc)),
      el('p', {}, el('label', { class: 'c' }, nd, 'When a download, torrent, unpacking or install is done'), el('label', { class: 'c' }, np, 'When something fails or a file is damaged')),
      el('div', { class: 'row' }, el('button', { type: 'submit', class: 'primary' }, 'Save'), (S.discordSet || S.telegramSet) && el('button', { type: 'button', onclick: act(async () => { await api('api/admin/notify/test', {}); }, 'Sent.') }, 'Send a test'),
        S.discordSet && el('button', { type: 'button', class: 'danger', onclick: act(async () => { await api('api/admin/settings', { discordHook: '-' }); again(); }) }, 'Remove Discord'), S.telegramSet && el('button', { type: 'button', class: 'danger', onclick: act(async () => { await api('api/admin/settings', { telegramToken: '-', telegramChat: '' }); again(); }) }, 'Remove Telegram')))));

  box.append(el('section', {}, el('h2', {}, 'Game information'), el('p', { class: 'dim' }, 'Story, year, genres, score and pictures come from IGDB, with a free key: at dev.twitch.tv/console, register an application (any name, OAuth redirect http://localhost, type Confidential) and copy its Client ID and a new secret here. What is found is kept on this server.'),
    el('form', { onsubmit: act(async () => { await api('api/admin/settings', { igdbId: gi.value, igdbSecret: gs.value, romArt: ra.checked }); again(); }, 'Saved. Looking games up in the background.') }, el('div', { class: 'row' }, el('label', { class: 'f grow' }, 'Client ID', gi), el('label', { class: 'f grow' }, 'Client secret', gs)),
      el('p', {}, el('label', { class: 'c' }, ra, 'Box art for ROMs from libretro-thumbnails on GitHub (no key; sends the game\'s file name)')), el('button', { type: 'submit', class: 'primary' }, 'Save')),
    el('p', { class: M.error ? 'bad' : 'dim small' }, M.found + ' games found' + (M.left ? ', ' + M.left + ' still to look up' : '') + (M.error ? '. Last problem: ' + M.error : '.'))));

  const ac = T.acme || {}, dom = el('input', { value: (ac.domains || []).join(', '), placeholder: 'ps.example.com' }), em = el('input', { type: 'email', value: ac.email || '' }), tok = el('input', { type: 'password', autocomplete: 'off', placeholder: ac.hasToken ? 'saved' : 'Cloudflare API token' });
  box.append(el('section', {}, el('h2', {}, 'HTTPS'), el('p', { class: 'dim' }, { off: 'HTTPS is off.', custom: 'Using your own certificate files, valid until ' + (T.expires || '').slice(0, 10) + '.', builtin: 'http and https answer on the same port. Without a Let\'s Encrypt certificate, browsers warn and consoles can\'t check who they talk to.' }[T.mode]),
    T.mode === 'builtin' && el('form', { class: 'row', onsubmit: act(async () => { await api('api/admin/tls/acme', { domains: dom.value.split(/[\s,]+/).filter(Boolean), email: em.value, token: tok.value }); again(); }, 'Saved. Getting the certificate takes a few minutes.') },
      el('label', { class: 'f grow' }, 'Let\'s Encrypt for', dom), el('label', { class: 'f' }, 'Email', em), el('label', { class: 'f' }, 'Cloudflare API token (Edit zone DNS)', tok), el('button', { type: 'submit', class: 'primary' }, 'Save')),
    T.mode === 'builtin' && el('p', { class: ac.error ? 'bad' : 'dim' }, ac.busy ? 'Working: ' + (ac.step || 'starting') + '…' : ac.error ? 'Last try failed: ' + ac.error : ac.expires ? 'Certificate for ' + (ac.names || []).join(', ') + ', valid until ' + when(Date.parse(ac.expires) / 1000) + '.' : 'No Let\'s Encrypt certificate yet.')));
}

async function logsPage(box) {
  let seq = 0;
  const pre = el('pre'), q = el('input', { type: 'search', placeholder: 'Only lines with…', 'aria-label': 'Filter' });
  let lines = [];
  const load = async () => {
    const d = await api('api/admin/logs?after=' + seq); seq = d.seq;
    lines = lines.concat(d.lines.map(l => l.text)).slice(-3000); if (d.lines.length) draw();
  };
  const draw = () => { const low = pre.scrollHeight - pre.scrollTop - pre.clientHeight < 40, s = q.value.toLowerCase(); pre.textContent = lines.filter(l => l.toLowerCase().includes(s)).join('\n'); if (low) pre.scrollTop = pre.scrollHeight; };
  q.addEventListener('input', draw);
  box.append(el('div', { class: 'row', style: 'margin-bottom:12px' }, q, el('a', { href: 'api/admin/logs/download?all=1' }, 'Download all'), el('button', { class: 'danger', onclick: act(async () => { if (!confirm('Delete all logs, the earlier days too? This can\'t be undone.')) return; await api('api/admin/logs', undefined, 'DELETE'); lines = []; await load(); draw(); }) }, 'Clear logs')), pre);
  await load(); pre.scrollTop = pre.scrollHeight; every(2000, load);
}

start().then(() => { if (!me) login(); });
