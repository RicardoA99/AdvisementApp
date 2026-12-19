'use strict';
const $ = s => document.querySelector(s);
const LABEL = {done: 'Done', ip: 'In progress', partial: 'Started', todo: 'Not started', available: 'Can take now', locked: 'Locked', ask: 'Ask department', retired: 'No longer offered'};
const GRADES = ['', 'A', 'A-', 'B+', 'B', 'B-', 'C+', 'C', 'C-', 'D+', 'D', 'D-', 'F', 'CR', 'NC', 'W'];
let info, audit, turn = 0, listing, shown = 0;
const sectionsOf = {};
const now = new Date();
const state = {program: '', geYear: '', transfer: false, geMet: [], report: null, taken: {}, calcReady: true, choices: {}, maxUnits: 15, picked: null,
  startTerm: now.getMonth() < 6 ? `Fall ${now.getFullYear()}` : `Spring ${now.getFullYear() + 1}`};
const FILTERS = {locks: [], earliest: 0, latest: 0, daysOff: [], marks: {}, skipFull: true, skipWaitlist: false};
try { Object.assign(state, JSON.parse(localStorage.getItem('advisor') || '{}')); } catch { /* start fresh */ }
state.timetable = {...FILTERS, ...state.timetable}; // marks: class number -> {s: full or waitlist, name}

// Builds elements with textContent only, so course names can never become markup.
function el(tag, attrs = {}, ...kids) {
  const svg = ['svg', 'g', 'rect', 'path', 'text'].includes(tag);
  const e = svg ? document.createElementNS('http://www.w3.org/2000/svg', tag) : document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
    else if (v === true) e.setAttribute(k, '');
    else if (v !== false && v != null) e.setAttribute(k, v);
  }
  e.append(...kids.flat().filter(k => k != null));
  return e;
}
const runs = id => info.courses[id].offered ? ' · ' + info.courses[id].offered.label : '';
const tag = s => el('span', {class: 'tag ' + s}, LABEL[s]);
function showError(msg) { $('#error').textContent = msg || ''; $('#error').hidden = !msg; }

async function api(path, body) {
  const r = await fetch(path, body && {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify(body)});
  const data = await r.json().catch(() => ({error: 'The server did not answer properly. Try again.'}));
  if (!r.ok) throw new Error(data.error);
  return data;
}
const request = () => {
  const [year, program] = state.program.split('/');
  return {year, program, geYear: state.geYear, transfer: state.transfer, geMet: state.geMet, calcReady: state.calcReady, choices: state.choices, maxUnits: state.maxUnits, startTerm: state.startTerm,
    taken: Object.entries(state.taken).map(([id, t]) => ({id, status: t.status, grade: t.grade, units: t.units, transfer: t.transfer, term: t.term})), timetable: {...state.timetable, marks: Object.fromEntries(Object.entries(state.timetable.marks).map(([c, m]) => [c, m.s]))},
    first: state.picked && {term: state.picked.term, courses: state.picked.items.map(i => ({id: i.id, units: i.units}))}};
};

async function refresh() {
  try { localStorage.setItem('advisor', JSON.stringify(state)); } catch { /* private mode */ }
  const mine = ++turn;
  try {
    const soft = e => ({error: e.message});
    const schedule = api('api/timetable', request()).catch(soft); // slower, so the other tabs do not wait for it
    const [a, p] = await Promise.all([api('api/audit', request()), api('api/plan', request()).catch(soft)]);
    if (mine !== turn) return;
    audit = a;
    showError('');
    drawProgress(); drawMap(); drawPlan(p);
    schedule.then(s => { if (mine === turn) drawSchedule(s); }).catch(e => showError(e.message));
  } catch (e) { if (mine === turn) showError(e.message); }
}

function bar(done, ip, need) {
  const b = el('div', {class: 'bar', role: 'img', 'aria-label': `${done} of ${need} units done, ${ip} in progress`});
  for (const [c, n] of [['d', done], ['i', ip]]) {
    const s = el('span', {class: c});
    s.style.width = Math.min(100, 100 * n / need) + '%';
    b.append(s);
  }
  return b;
}

function drawProgress() {
  const a = audit, left = Math.max(0, a.totalUnits - a.earnedUnits - a.ipUnits);
  const half = Math.ceil(a.ge.length / 2);
  const groups = a.groups.map(g => el('div', {class: 'card'}, el('h3', {}, g.name), bar(g.doneUnits, g.ipUnits, g.needUnits),
    el('p', {class: 'muted'}, `${g.doneUnits} of ${g.needUnits} units done` + (g.ipUnits ? `, ${g.ipUnits} in progress` : '')),
    (g.items || []).map(i => el('div', {class: 'row'}, el('span', {}, i.option.join(' + '), el('br'), el('span', {class: 'muted'}, i.name)), tag(i.status))),
    (g.used || []).map(id => el('div', {class: 'row'}, el('span', {}, id), tag(audit.courses[id].state)))));
  const areaRow = g => el('div', {class: 'row'}, el('span', {}, (g.campus || ['UD', 'ES', 'IC', 'SUM'].includes(g.area) ? '' : g.area + ' ') + g.name, el('br'),
    el('span', {class: 'muted'}, g.courses.length ? g.courses.join(', ') : g.certified ? 'Met on your degree report' : `${g.have} of ${g.need} ${g.area === 'ES' || g.area === 'IC' ? 'course' : 'units'}`)), tag(g.status));
  const next = a.next.slice(0, 8).map(id => el('div', {class: 'row'}, el('span', {}, `${id} `, el('span', {class: 'muted'}, info.courses[id].title + runs(id))),
    el('span', {class: 'muted'}, a.courses[id].unlocks ? `opens ${a.courses[id].unlocks} later` : `${info.courses[id].units} ${info.courses[id].units === 1 ? 'unit' : 'units'}`)));
  $('#progress').replaceChildren(
    el('h2', {}, `${a.earnedUnits} of ${a.totalUnits} units earned`), bar(a.earnedUnits, a.ipUnits, a.totalUnits),
    el('p', {class: 'muted'}, `${a.ipUnits} in progress, ${left} still to schedule.`),
    ...(state.report ? [el('p', {class: 'muted'}, `Your degree report says ${state.report.earned} earned and ${state.report.inProgress} in progress. ` +
      (state.report.earned === a.earnedUnits && state.report.inProgress === a.ipUnits ? 'This matches.' : 'The numbers differ, so check My courses for anything missing or changed.'))] : []),
    ...a.warnings.map(w => el('p', {class: 'muted'}, '⚠ ' + w)),
    el('h2', {}, 'Best required courses to take next'),
    el('div', {class: 'card'}, next.length ? next : el('p', {}, a.groups.every(g => g.status === 'done' || g.status === 'ip') ? 'Every major requirement is done or in progress.' : 'No required course is open right now. Check the course map to see what is missing.')),
    el('h2', {}, 'Major requirements'), el('div', {class: 'grid'}, groups),
    el('h2', {}, `General Education (${info.ge}) and campus requirements`),
    el('div', {class: 'grid'}, el('div', {class: 'card'}, a.ge.slice(0, half).map(areaRow)), el('div', {class: 'card'}, a.ge.slice(half).map(areaRow)),
      el('div', {class: 'card'}, el('h3', {}, 'Rules across all GE courses'), a.checks.map(areaRow))),
    el('h2', {}, 'Also check'), el('ul', {}, info.program.notes.map(n => el('li', {}, n))));
}

function pickRow(id) {
  const c = info.courses[id], t = state.taken[id];
  const grade = el('select', {'aria-label': `Grade for ${id}`, hidden: !t || t.status !== 'done',
    onchange: e => { state.taken[id].grade = e.target.value; refresh(); }}, GRADES.map(g => el('option', {value: g, selected: t && t.grade === g}, g || 'Grade')));
  const status = el('select', {'aria-label': `Status of ${id}`, onchange: e => {
    if (e.target.value) state.taken[id] = {...state.taken[id], status: e.target.value, grade: e.target.value === 'done' ? grade.value : ''}; else delete state.taken[id];
    grade.hidden = e.target.value !== 'done'; refresh(); }},
    [['', 'Not taken'], ['done', 'Completed'], ['ip', 'In progress']].map(([v, l]) => el('option', {value: v, selected: (t ? t.status : '') === v}, l)));
  return el('div', {class: 'pick'}, el('span', {}, id + ' ', el('span', {class: 'muted'}, `${c.title} (${c.units})` + (c.retired ? ' · no longer offered' : c.nowUnits ? ` · now ${c.nowUnits} units` : c.added ? ' · newer than your catalog' : ''))), status, grade);
}

function uploadCard() {
  const out = el('div', {'aria-live': 'polite'});
  const file = el('input', {type: 'file', accept: 'application/pdf,.pdf', 'aria-label': 'Degree Progress Report PDF', onchange: async () => {
    const f = file.files[0];
    if (!f) return;
    out.replaceChildren(el('p', {}, 'Reading your report…'));
    try {
      const r = await fetch('api/dpr', {method: 'POST', headers: {'Content-Type': 'application/pdf'}, body: f});
      const d = await r.json().catch(() => ({error: 'The server did not answer properly. Try again.'}));
      if (!r.ok) throw new Error(d.error);
      const rep = d.report, done = rep.courses.filter(c => c.status === 'done').length;
      out.replaceChildren(
        el('p', {}, `Found ${done} completed and ${rep.courses.length - done} in-progress courses. Major catalog ${d.year}, GE catalog ${d.geYear}.`),
        ...rep.warnings.map(w => el('p', {class: 'muted'}, '⚠ ' + w)),
        el('details', {}, el('summary', {}, 'See the courses'), rep.courses.map(c => el('div', {class: 'row'},
          el('span', {}, c.id + ' ', el('span', {class: 'muted'}, c.title)), el('span', {class: 'muted'}, `${c.units} units · ${c.status === 'ip' ? 'in progress' : c.grade}`)))),
        el('p', {}, el('button', {onclick: () => useReport(d).catch(e => showError(e.message))}, 'Use this report'), ' ', el('span', {class: 'muted'}, 'Replaces the courses you entered.')));
    } catch (e) { out.replaceChildren(el('p', {}, e.message)); }
    file.value = '';
  }});
  return el('div', {class: 'card'}, el('h3', {}, 'Fill this in from your Degree Progress Report'),
    el('p', {class: 'muted'}, 'Upload the PDF. It is read once and not stored.' + (location.protocol === 'https:' ? '' : ' This site does not use a secure connection, so avoid uploading over public Wi-Fi.')), file, out);
}

async function useReport(d) {
  const rep = d.report;
  state.taken = Object.fromEntries(rep.courses.map(c => [c.id, {status: c.status, grade: c.grade, units: c.units, transfer: c.transfer, title: c.title, term: c.term}]));
  state.program = `${d.year}/${d.program || state.program.split('/')[1]}`;
  state.geYear = d.geYear; state.transfer = rep.transfer; state.geMet = rep.geMet; state.choices = {};
  state.report = {earned: rep.earned, inProgress: rep.inProgress};
  $('#program').value = state.program; $('#geyear').value = state.geYear;
  await loadProgram();
  history.replaceState(null, '', '#progress'); fromHash();
}

function drawCourses() {
  const p = info.program, inMajor = new Set(info.electives);
  const cards = p.groups.map(g => {
    const ids = g.elective ? info.electives : [...new Set(g.items.flatMap(i => i.options.flat()))];
    ids.forEach(i => inMajor.add(i));
    const rows = ids.map(pickRow);
    return g.elective ? el('details', {class: 'card'}, el('summary', {}, `${g.name} (${ids.length} to choose from)`), rows)
      : el('div', {class: 'card'}, el('h3', {}, g.name), rows);
  });
  const others = Object.values(info.courses).filter(c => !inMajor.has(c.id)).sort((a, b) => a.id.localeCompare(b.id));
  const results = el('div'), search = el('input', {type: 'search', placeholder: 'ENGL 115, ethics, Area 3A…', 'aria-label': 'Search other courses', oninput: () => find()});
  function find() {
    const q = search.value.trim().toLowerCase(), area = /^area (\w+)$/.exec(q);
    const hits = others.filter(c => !q ? state.taken[c.id] : area ? (c.areas || []).some(a => a.toLowerCase() === area[1]) : (c.id + ' ' + c.title).toLowerCase().includes(q));
    results.replaceChildren(...hits.slice(0, 40).map(c => pickRow(c.id)),
      el('p', {class: 'muted'}, hits.length > 40 ? `Showing 40 of ${hits.length}. Keep typing to narrow it down.` : hits.length ? '' : q ? 'No course matches.' : 'Search to add GE and other courses.'));
  }
  find();
  const outside = Object.entries(state.taken).filter(([id]) => !info.courses[id]).map(([id, t]) => {
    const row = el('div', {class: 'row'}, el('span', {}, id + ' ', el('span', {class: 'muted'}, `${t.title || ''} (${t.units || 0})`)),
      el('button', {'aria-label': `Remove ${id}`, onclick: () => { delete state.taken[id]; row.remove(); refresh(); }}, 'Remove'));
    return row;
  });
  $('#courses').replaceChildren(el('br'), uploadCard(),
    el('div', {class: 'tools'},
      el('label', {}, el('input', {type: 'checkbox', checked: state.calcReady, onchange: e => { state.calcReady = e.target.checked; refresh(); }}), ' I placed into calculus (MATH 150A)'),
      el('button', {onclick: () => { if (confirm('Remove every course you entered?')) { Object.assign(state, {taken: {}, geMet: [], transfer: false, report: null}); state.timetable.locks = []; state.picked = null; drawCourses(); refresh(); } }}, 'Clear all')),
    el('p', {class: 'muted'}, 'A blank grade is treated as passing with the grade required.'),
    el('div', {class: 'card'}, el('h3', {}, 'General Education and other courses'), search, results), el('br'),
    ...(outside.length ? [el('details', {class: 'card'}, el('summary', {}, `Other credit that counts only toward total units (${outside.length})`), outside), el('br')] : []),
    ...cards.flatMap(c => [c, el('br')]));
}

function drawMap() {
  const ids = [], chosen = new Set(audit.groups.flatMap(g => (g.items || []).flatMap(i => i.option)));
  chosen.forEach(id => ids.push(id));
  const set = new Set(ids), col = {};
  const pre = id => [...new Set((info.courses[id].prereqs || []).flatMap(c => c.any))].filter(x => set.has(x));
  // MATH 150A is listed as one way into COMP 110/L; placement covers that, so skip the arrow.
  const links = id => pre(id).filter(x => !(x === 'MATH 150A' && /^COMP 11[01]/.test(id)));
  const depth = id => col[id] ??= Math.max(-1, ...links(id).map(depth)) + 1;
  ids.forEach(depth);
  const linked = ids.filter(id => links(id).length || ids.some(x => links(x).includes(id)));
  const W = 118, H = 40, GX = 52, GY = 16, pos = {}, rows = [];
  linked.sort((a, b) => col[a] - col[b] || audit.courses[b].unlocks - audit.courses[a].unlocks || a.localeCompare(b));
  linked.forEach(id => { const r = rows[col[id]] = (rows[col[id]] || 0) + 1; pos[id] = [12 + col[id] * (W + GX), 12 + (r - 1) * (H + GY)]; });
  const svg = el('svg', {width: 24 + rows.length * (W + GX) - GX, height: 24 + Math.max(...rows) * (H + GY) - GY, role: 'group', 'aria-label': 'Prerequisite map'});
  const paths = [], nodes = {};
  linked.forEach(id => links(id).forEach(from => {
    const [x1, y1] = pos[from], [x2, y2] = pos[id], a = x1 + W, b = y1 + H / 2, d = y2 + H / 2;
    const p = el('path', {d: `M${a} ${b}C${a + GX / 2} ${b} ${x2 - GX / 2} ${d} ${x2} ${d}`});
    paths.push({from, to: id, p}); svg.append(p);
  }));
  const detail = el('div', {class: 'card detail'}, el('p', {class: 'muted'}, 'Choose a course to trace everything it needs and everything it opens.'));
  function select(id) {
    const on = new Set([id]);
    const walk = (x, a, b) => paths.forEach(l => { if (l[a] === x) { on.add(l[b]); walk(l[b], a, b); } });
    const up = new Set(), down = new Set();
    walk(id, 'to', 'from'); on.forEach(x => up.add(x)); on.clear(); walk(id, 'from', 'to'); on.forEach(x => down.add(x)); down.add(id);
    svg.classList.add('focus');
    for (const [k, n] of Object.entries(nodes)) n.classList.toggle('on', up.has(k) || down.has(k));
    paths.forEach(l => l.p.classList.toggle('on', (up.has(l.from) && up.has(l.to)) || (down.has(l.from) && down.has(l.to))));
    const c = info.courses[id], s = audit.courses[id];
    detail.replaceChildren(el('h3', {}, `${id} ${c.title} `, tag(s.state)), el('p', {}, c.description || ''),
      ...(c.offered ? [el('p', {}, `Offered: ${c.offered.label}. `, el('span', {class: 'muted'}, c.offered.history || ''))] : []),
      ...(s.missing ? [el('p', {}, 'Still needed: ' + s.missing.join('; '))] : []), ...(c.note ? [el('p', {class: 'muted'}, 'Note: ' + c.note)] : []));
  }
  linked.forEach(id => {
    const [x, y] = pos[id], s = audit.courses[id].state;
    nodes[id] = el('g', {class: 'node ' + s, tabindex: 0, role: 'button', 'aria-label': `${id}, ${LABEL[s]}`, onclick: () => select(id),
      onkeydown: e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); select(id); } }},
      el('rect', {x, y, width: W, height: H, rx: 6}), el('text', {x: x + W / 2, y: y + 25, 'text-anchor': 'middle'}, id));
    svg.append(nodes[id]);
  });
  const order = ['available', 'ip', 'done', 'locked', 'ask', 'retired'];
  const electives = info.electives.map(id => [id, audit.courses[id]]).sort((a, b) => order.indexOf(a[1].state) - order.indexOf(b[1].state));
  $('#map').replaceChildren(el('div', {class: 'tools'}, ['done', 'ip', 'available', 'locked'].map(tag)), el('div', {class: 'mapbox'}, svg), detail,
    el('h2', {}, 'Senior electives'), el('div', {class: 'card'}, electives.map(([id, s]) => el('div', {class: 'row'},
      el('span', {}, `${id} `, el('span', {class: 'muted'}, info.courses[id].title + (info.courses[id].retired ? '' : runs(id))), s.missing ? el('span', {class: 'muted'}, el('br'), 'Needs ' + s.missing.join('; ')) : null,
        info.courses[id].note ? el('span', {class: 'muted'}, el('br'), info.courses[id].note) : null), tag(s.state)))));
}

function drawPlan(p) {
  const y = now.getFullYear(), terms = [y, y + 1, y + 2].flatMap(n => [`Spring ${n}`, `Fall ${n}`]);
  if (!terms.includes(state.startTerm)) terms.unshift(state.startTerm);
  const sel = (label, opts, value, set) => el('label', {}, label + ' ', el('select', {onchange: e => { set(e.target.value); refresh(); }},
    opts.map(([v, l]) => el('option', {value: v, selected: String(v) === String(value)}, l))));
  const pick = p.terms && p.terms[0] && p.terms[0].picked ? state.picked : null;
  const detail = e => { const i = pick && e.kind === 'picked' && pick.items.find(x => x.id === e.label); return i ? i.text : null; };
  const tools = [pick ? el('span', {}, `Starts with your ${pick.term} schedule `, el('button', {onclick: () => pickSchedule(null)}, 'Remove')) : sel('Start', terms.map(t => [t, t]), state.startTerm, v => state.startTerm = v),
    sel('Units per term', [6, 9, 12, 13, 14, 15, 16, 17, 18].map(n => [n, `up to ${n}`]), state.maxUnits, v => state.maxUnits = +v)];
  const offered = i => i.options.map((o, n) => [n, o.join(' + ')]).filter(([n]) => !i.options[n].some(id => info.courses[id].retired));
  info.program.groups.flatMap(g => g.items || []).filter(i => offered(i).length > 1).forEach(i =>
    tools.push(sel(i.name, offered(i), state.choices[i.id] ?? 0, v => state.choices[i.id] = +v)));
  const body = p.error ? [el('p', {}, p.error)] : !p.terms.length ? [el('p', {}, 'Nothing left to schedule.')] : [
    el('h2', {}, `${p.terms.length} ${p.terms.length === 1 ? 'term' : 'terms'}, finishing ${p.terms.at(-1).name}`),
    el('div', {class: 'grid'}, p.terms.map(t => el('div', {class: t.picked ? 'card picked' : 'card'}, el('h3', {}, `${t.name} · ${t.units} units`),
      t.picked ? el('p', {class: 'muted'}, 'Your picked schedule') : [],
      t.entries.length ? [] : el('p', {class: 'muted'}, 'Nothing you still need runs this term.'),
      t.entries.map(e => el('div', {class: 'row'}, el('span', {}, e.label, el('br'),
        el('span', {class: 'muted'}, detail(e) ? detail(e) : e.courses ? e.courses.map(c => info.courses[c].title).join(', ') : e.kind === 'elective' ? 'Pick from the list under Course map' : e.kind === 'ge' && e.area ? `Search "Area ${e.area}" in My courses` : '', e.note ? el('strong', {}, (e.courses ? ' · ' : '') + e.note) : null)),
        el('span', {class: 'muted'}, String(e.units))))))),
    ...p.notes.map(n => el('p', {class: 'muted'}, n)),
    el('p', {class: 'muted'}, `Terms are based on what CSUN class search listed from ${info.offerings.from} to ${info.offerings.to}, checked ${info.offerings.checked}. Offerings can change, and this plan does not check for time conflicts. The ${listing.term} schedule tab does.`)];
  $('#plan').replaceChildren(el('div', {class: 'tools'}, tools), ...body);
}

const DAYS = {Mo: 'Mon', Tu: 'Tue', We: 'Wed', Th: 'Thu', Fr: 'Fri', Sa: 'Sat', Su: 'Sun'};
const clock = m => `${Math.floor(m / 60 + 11) % 12 + 1}:${String(m % 60).padStart(2, '0')}${m < 720 ? 'am' : 'pm'}`;
const date = d => `${Math.floor(d / 100) % 100}/${d % 100}`;
// Meetings of one section, without repeats that differ only by date.
const meetings = p => [...new Map((p.meets || []).map(m => [m.days.join('') + m.start + '-' + m.end, m])).values()];
const when = p => meetings(p).map(m => `${m.days.map(d => DAYS[d]).join('/')} ${clock(m.start)}-${clock(m.end)}${m.from ? ` (${(p.meets || []).filter(x => x.start === m.start && x.days.join() === m.days.join()).map(x => x.from === x.to ? date(x.from) : `${date(x.from)}-${date(x.to)}`).join(', ')})` : ''}`).join(' and ')
  || (p.tba ? 'Time not set yet' : p.mode.includes('Online') ? 'Online, no set time' : 'By arrangement');
const mark = p => { const m = state.timetable.marks[p.class]; return m ? `, you marked it ${m.s}` : ''; };
const choiceText = c => c.parts.map(p => `${p.name.endsWith('L') && c.parts.length > 1 ? 'Lab' : 'Sec ' + p.n}: ${when(p)}${mark(p)}`).join('; ');

function setLock(id, key) {
  const locks = state.timetable.locks = state.timetable.locks.filter(l => l.id !== id);
  if (key != null) locks.push({id, key});
  shown = 0;
  refresh();
}

function setMark(cls, name, s) {
  if (s) state.timetable.marks[cls] = {s, name}; else delete state.timetable.marks[cls];
  shown = 0;
  refresh();
}
const markPick = (cls, name) => {
  const now = (state.timetable.marks[cls] || {}).s || '';
  return el('select', {class: 'mark', 'aria-label': `Seats in ${name}`, onchange: e => setMark(cls, name, e.target.value)},
    [['', 'Open or unknown'], ['waitlist', 'Waitlist'], ['full', 'Full']].map(([v, l]) => el('option', {value: v, selected: v === now}, l)));
};

// Using an option makes it the first term of the semester plan.
const samePick = o => state.picked && state.picked.items.map(i => i.key).sort().join() === o.items.map(i => i.key).sort().join();
function pickSchedule(o, term) {
  state.picked = o && {term, items: o.items.map(i => ({id: i.id, key: i.key, units: i.units, why: i.why, classes: i.parts.map(p => p.class), text: i.parts.map(p => `${p.name} sec ${p.n}: ${when(p)}`).join('; ')}))};
  refresh();
}
function pickedCard() {
  const p = state.picked;
  if (!p) return [];
  const gone = p.items.filter(i => i.classes.some(c => state.timetable.marks[c]));
  return [el('div', {class: 'card picked'}, el('h3', {}, 'In your semester plan'),
    el('p', {}, p.items.map(i => i.id).join(', ') + ` (${p.items.reduce((n, i) => n + i.units, 0)} units)`),
    gone.length ? el('p', {class: 'warn'}, `You marked a section of ${gone.map(i => i.id).join(', ')} full or waitlisted. Use another option if you want to replace it.`) : null,
    el('button', {onclick: () => pickSchedule(null)}, 'Remove from plan'))];
}

function lockRow(l) {
  const pick = el('select', {'aria-label': `Section of ${l.id}`, onchange: e => setLock(l.id, e.target.value)}, el('option', {value: ''}, 'Any section that fits'));
  const fill = list => { pick.append(...list.map(c => el('option', {value: c.key}, choiceText(c)))); pick.value = list.some(c => c.key === l.key) ? l.key : ''; };
  if (sectionsOf[l.id]) fill(sectionsOf[l.id]);
  else api('api/sections?course=' + encodeURIComponent(l.id)).then(list => fill(sectionsOf[l.id] = list)).catch(e => showError(e.message));
  return el('div', {class: 'lock'}, el('strong', {}, l.id), pick,
    l.report ? el('span', {class: 'muted'}, 'On your degree report') : el('button', {'aria-label': `Unlock ${l.id}`, onclick: () => setLock(l.id, null)}, 'Unlock'));
}

function week(items) {
  const blocks = items.flatMap((it, n) => it.parts.flatMap(p => meetings(p).flatMap(m => m.days.map(d => ({d, m, n, p})))));
  if (!blocks.length) return null;
  const from = Math.floor(Math.min(...blocks.map(b => b.m.start)) / 60), to = Math.ceil(Math.max(...blocks.map(b => b.m.end)) / 60), hour = 52;
  const days = Object.keys(DAYS).filter((d, i) => i < 5 || blocks.some(b => b.d === d));
  const col = d => {
    const c = el('div', {class: 'day'});
    c.style.height = (to - from) * hour + 'px';
    c.append(...blocks.filter(b => b.d === d).map(b => {
      const e = el('div', {class: 'block c' + b.n % 6}, el('b', {}, b.p.name), el('span', {}, clock(b.m.start)));
      e.style.top = (b.m.start / 60 - from) * hour + 'px';
      e.style.height = (b.m.end - b.m.start) / 60 * hour - 2 + 'px';
      return e;
    }));
    return c;
  };
  const hours = el('div', {class: 'hours'}, Array.from({length: to - from}, (_, i) => { const h = el('span', {}, clock((from + i) * 60).replace(':00', '')); h.style.top = i * hour + 'px'; return h; }));
  const w = el('div', {class: 'week', 'aria-hidden': 'true'}, el('span'), days.map(d => el('span', {class: 'muted'}, DAYS[d])), hours, days.map(col));
  w.style.gridTemplateColumns = `44px repeat(${days.length}, minmax(64px, 1fr))`;
  return el('div', {class: 'mapbox'}, w);
}

function drawSchedule(s) {
  const t = state.timetable;
  const sel = (label, opts, value, set) => el('label', {}, label + ' ', el('select', {onchange: e => { set(+e.target.value); shown = 0; refresh(); }},
    opts.map(([v, l]) => el('option', {value: v, selected: v === value}, l))));
  const box = (label, on, set) => el('label', {}, el('input', {type: 'checkbox', checked: on, onchange: e => { set(e.target.checked); shown = 0; refresh(); }}), ' ' + label);
  const hours = (a, b) => Array.from({length: b - a + 1}, (_, i) => [(a + i) * 60, clock((a + i) * 60)]);
  const tools = el('div', {class: 'tools'},
    sel('Units', [3, 6, 9, 12, 13, 14, 15, 16, 17, 18].map(n => [n, `up to ${n}`]), state.maxUnits, v => state.maxUnits = v),
    sel('Start no earlier than', [[0, 'any time'], ...hours(8, 17)], t.earliest, v => t.earliest = v),
    sel('End no later than', [[0, 'any time'], ...hours(12, 21)], t.latest, v => t.latest = v),
    el('span', {class: 'days'}, 'Days off ', ['Mo', 'Tu', 'We', 'Th', 'Fr'].map(d => box(DAYS[d], t.daysOff.includes(d), on => t.daysOff = on ? [...t.daysOff, d] : t.daysOff.filter(x => x !== d)))),
    box('Skip sections I marked full', t.skipFull, on => t.skipFull = on),
    box('Skip sections I marked waitlist', t.skipWaitlist, on => t.skipWaitlist = on));

  const input = el('input', {list: 'allcourses', placeholder: 'Course, such as COMP 310', 'aria-label': 'Course to lock in'});
  const add = e => {
    e.preventDefault();
    const q = input.value.split(' - ')[0].trim().toUpperCase().replace(/\s+/g, ' ').replace(/^([A-Z/]+)(\d)/, '$1 $2');
    const hit = listing.courses.find(c => c.id === q) || listing.courses.find(c => c.id === q + '/L');
    if (hit) setLock(hit.id, ''); else showError(`${q || 'That course'} is not in the ${listing.term} class search.`);
  };
  const locks = s.locks || t.locks;
  const locked = el('div', {class: 'card'}, el('h3', {}, 'Locked courses'),
    el('p', {class: 'muted'}, locks.length ? 'Every schedule below is built around these.' : 'Lock in a course you know you want, and the schedules are built around it.'),
    locks.map(lockRow),
    el('form', {class: 'tools', onsubmit: add}, input, el('button', {}, 'Lock in'), el('datalist', {id: 'allcourses'}, listing.courses.map(c => el('option', {value: `${c.id} - ${c.title}`})))));

  const body = [];
  if (s.error) body.push(el('p', {class: 'warn', role: 'status'}, s.error));
  else {
    body.push(...s.warnings.map(w => el('p', {class: 'warn'}, w)));
    if (!s.options.length) body.push(el('p', {}, 'No course you still need fits these settings. Try more units, later hours or fewer days off.'));
    else {
      shown = Math.min(shown, s.options.length - 1);
      const o = s.options[shown], units = `${o.units} ${o.units === 1 ? 'unit' : 'units'}`;
      body.push(el('h2', {}, 'Recommended schedules'),
        el('div', {class: 'tools choices'}, s.options.map((x, i) => el('button', {'aria-pressed': String(i === shown), onclick: () => { shown = i; drawSchedule(s); }}, `Option ${i + 1}: ${x.units} units, ${x.days} ${x.days === 1 ? 'day' : 'days'}`))),
        week(o.items) || '',
        el('div', {class: 'card items'}, el('div', {class: 'itemhead'}, el('h3', {}, units), samePick(o) ? el('span', {class: 'tag done'}, 'In your semester plan') : el('button', {class: 'use', onclick: () => pickSchedule(o, s.term)}, 'Use in my semester plan')), o.items.map((it, n) => el('div', {class: 'row'},
          el('span', {}, el('i', {class: 'dot c' + n % 6}), el('strong', {}, it.id), ' ', it.title, el('br'),
            it.parts.map(p => [el('span', {class: 'muted'}, `${p.name} sec ${p.n}, class ${p.class}: ${when(p)}, ${[...new Set((p.meets || []).map(m => m.room))].join(', ') || 'no room'}${p.instructor ? ', ' + p.instructor : ''}${p.consent ? ', needs permission' : ''} `), markPick(p.class, `${p.name} sec ${p.n}`), el('br')]).flat(),
            el('span', {class: 'muted'}, `${it.units} ${it.units === 1 ? 'unit' : 'units'}. ${it.why}. ${it.note || ''}`)),
          it.locked && locks.some(l => l.id === it.id && l.key) ? el('span', {class: 'tag ip'}, 'Locked') : el('button', {'aria-label': `Lock this section of ${it.id}`, onclick: () => setLock(it.id, it.key)}, 'Lock section')))));
      if (o.leftOut.length) body.push(el('p', {class: 'muted'}, `You could also take these this term, but they are not in this option: ${[...new Set(o.leftOut)].join('; ')}.`));
    }
  }
  const marks = Object.entries(t.marks);
  const marked = marks.length ? [el('details', {class: 'card marks'}, el('summary', {}, `Sections you marked (${marks.length})`),
    marks.map(([c, m]) => el('div', {class: 'row'}, el('span', {}, `${m.name}, class ${c}`), markPick(c, m.name))))] : [];
  $('#schedule').replaceChildren(tools, locked, ...pickedCard(), ...body, ...marked, el('p', {class: 'muted'}, `Class times were copied from CSUN class search on ${listing.checked} and can change. This page does not track seats: look up a section in the live class search, then mark it here if it is full or has a waitlist.`));
}

function showTab(name) {
  document.querySelectorAll('main section').forEach(s => s.hidden = s.id !== name);
  document.querySelectorAll('nav button').forEach(b => b.dataset.tab === name ? b.setAttribute('aria-current', 'page') : b.removeAttribute('aria-current'));
}
const fromHash = () => showTab(['progress', 'courses', 'map', 'schedule', 'plan'].find(t => '#' + t === location.hash + '') || 'progress');

async function loadProgram() {
  info = await api(`api/programs/${state.program}?ge=${encodeURIComponent(state.geYear)}`);
  $('#source').href = info.program.source; $('#roadmap').href = info.program.roadMap;
  drawCourses();
  await refresh();
}

(async () => {
  document.querySelectorAll('nav button').forEach(b => b.addEventListener('click', () => { history.replaceState(null, '', '#' + b.dataset.tab); fromHash(); }));
  fromHash();
  try {
    const [list, terms] = await Promise.all([api('api/programs'), api('api/sections')]);
    listing = terms;
    if (state.picked && state.picked.term !== listing.term) state.picked = null;
    $('[data-tab=schedule]').textContent = listing.term + ' schedule';
    if (!list.some(p => `${p.year}/${p.id}` === state.program)) state.program = `${list[0].year}/${list[0].id}`;
    const s = $('#program');
    s.append(...list.map(p => el('option', {value: `${p.year}/${p.id}`, selected: `${p.year}/${p.id}` === state.program}, `${p.name} (${p.year} catalog)`)));
    s.addEventListener('change', () => { state.program = s.value; state.geYear = g.value = s.value.split('/')[0]; state.choices = {}; state.geMet = []; loadProgram().catch(e => showError(e.message)); });
    const years = [...new Set(list.map(p => p.year))], g = $('#geyear');
    if (!years.includes(state.geYear)) state.geYear = state.program.split('/')[0];
    g.append(...years.map(y => el('option', {value: y, selected: y === state.geYear}, y)));
    g.addEventListener('change', () => { state.geYear = g.value; state.geMet = []; loadProgram().catch(e => showError(e.message)); });
    await loadProgram();
  } catch (e) { showError(e.message); }
})();
