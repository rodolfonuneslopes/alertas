'use strict';

// Static files are served with a 1-year immutable Cache-Control, so bump the
// ?v= here whenever logic.js or map.svg changes, and the ?v= on app.js in
// index.html whenever this file changes.
import {
  filterByWindow, filterByArea, parseAreaIds, groupByLevel, maxLevelByArea,
  levelForAreas, typeIcon, formatWindow, TIME_ZONE, LEVELS, esc,
  concelhoKey, alertsAsWarnings,
} from './logic.js?v=6';

const MAP_URL = 'map.svg?v=3';

const areaEl = document.getElementById('area');
const windowEl = document.getElementById('window');
const updatedEl = document.getElementById('updated');
const statusEl = document.getElementById('status');
const warningsEl = document.getElementById('warnings');
const mapEl = document.getElementById('map');
const subscribeEl = document.getElementById('subscribe');
const concelhoEl = document.getElementById('concelho');
const subscribeLinkEl = document.getElementById('subscribe-link');
const subscribeHintEl = document.getElementById('subscribe-hint');

const REFRESH_INTERVAL = 60_000;

let snapshot = { fetchedAt: null, warnings: [] };
// The site's own alerts (/api/alerts): null until loaded; 'off' when the
// server has them disabled; 'pending' before its first forecast sweep. Once
// loaded they are listed and mapped together with IPMA's warnings.
let extra = null;
let concelhoById = new Map();
let concelhoByKey = new Map(); // concelhoKey(label) → concelho
let areaNames = {}; // area id → name, from /api/areas
let selectedWindow = loadPref('window', 'now');
let refreshTimer = null;
let mapShapes = [];

// Groups are open by default; this remembers the ones the user toggled, so
// the 60s re-render doesn't undo their choice.
const groupOpen = new Map();

// /api/concelhos feeds the subscribe card's <datalist> of names and tells
// which district each of the site's own alerts belongs to.
let concelhosPromise = null;
function loadConcelhos() {
  concelhosPromise ??= fetchJSON('/api/concelhos').then(list => {
    concelhoById = new Map(list.map(c => [c.id, c]));
    concelhoByKey = new Map(list.map(c => [concelhoKey(c.label), c]));
    const datalist = document.getElementById('concelhos');
    for (const c of list) addOption(datalist, c.label, '');
    return list;
  });
  return concelhosPromise;
}

// localStorage can throw (private mode, blocked storage): the page must work
// without it, so preferences are best-effort.
function loadPref(key, def) {
  try { return localStorage.getItem(key) ?? def; } catch { return def; }
}
function savePref(key, value) {
  try { localStorage.setItem(key, value); } catch { /* ignore */ }
}

async function fetchJSON(url) {
  const res = await fetch(url);
  if (!res.ok) throw new Error(`${url}: ${res.status}`);
  return res.json();
}

function addOption(parent, value, label) {
  const opt = document.createElement('option');
  opt.value = value;
  opt.textContent = label;
  parent.appendChild(opt);
}

async function loadAreas() {
  const areas = await fetchJSON('/api/areas');
  for (const a of areas) addOption(areaEl, a.id, a.name);
  areaNames = Object.fromEntries(areas.map(a => [a.id, a.name]));
  // A link like /?area=LSB (sent in Telegram notifications) wins over the
  // remembered filter. Codes no longer listed (old Madeira/Azores links or
  // saved choices) fall back to the whole mainland in setArea.
  const fromURL = new URLSearchParams(location.search).get('area');
  setArea(fromURL ?? loadPref('area', ''));
}

// The subscribe card only appears when the server has a Telegram bot.
async function loadSubscribe() {
  const { telegramBot } = await fetchJSON('/api/config');
  if (!telegramBot) return;
  await loadConcelhos();
  // Same wording as the bot: "distrito de Lisboa".
  const areaNames = Object.fromEntries([...areaEl.options].filter(o => o.value).map(o => [
    o.value, `distrito de ${o.textContent}`,
  ]));
  const base = `https://t.me/${encodeURIComponent(telegramBot)}`;
  const defaultHint = subscribeHintEl.textContent;
  const update = () => {
    const c = concelhoByKey.get(concelhoKey(concelhoEl.value));
    // Deep link: the bot subscribes to the concelho straight away.
    subscribeLinkEl.href = c ? `${base}?start=${encodeURIComponent(c.id)}` : base;
    subscribeHintEl.textContent = c
      ? `${c.label}: vai receber os avisos para ${c.areas.map(a => areaNames[a] ?? a).join(' e ')}.`
      : defaultHint;
  };
  concelhoEl.addEventListener('input', update);
  update();
  subscribeEl.hidden = false;
}

function setArea(value) {
  areaEl.value = value;
  if (areaEl.selectedIndex < 0) areaEl.value = '';
  savePref('area', areaEl.value);
}

async function loadMap() {
  const res = await fetch(MAP_URL);
  if (!res.ok) throw new Error(`${MAP_URL}: ${res.status}`);
  // Same-origin file we generate ourselves (tools/mkmap), so inserting it as
  // markup is safe; inline SVG is what lets CSS classes colour each shape.
  mapEl.innerHTML = await res.text();
  mapShapes = [...mapEl.querySelectorAll('path.area')];
  for (const shape of mapShapes) {
    shape.dataset.name = shape.getAttribute('aria-label');
    shape.addEventListener('click', () => selectShape(shape));
    shape.addEventListener('keydown', e => {
      if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault();
        selectShape(shape);
      }
    });
  }
}

// Clicking a shape filters the list to it; clicking it again clears the filter.
function selectShape(shape) {
  setArea(areaEl.value === shape.dataset.areas ? '' : shape.dataset.areas);
  render();
}

function renderMap(windowed) {
  const levels = maxLevelByArea(windowed);
  for (const shape of mapShapes) {
    const level = levelForAreas(levels, shape.dataset.areas);
    const selected = areaEl.value !== '' && areaEl.value === shape.dataset.areas;
    shape.setAttribute('class', `area lvl-${level ?? 'none'}${selected ? ' selected' : ''}`);
    shape.setAttribute('aria-pressed', String(selected));
    const status = level ? `aviso ${LEVELS[level].label.toLowerCase()}` : 'sem avisos';
    shape.querySelector('title').textContent = `${shape.dataset.name}: ${status}`;
    shape.setAttribute('aria-label', `${shape.dataset.name}: ${status}`);
    // SVG has no z-index: move the selected shape last so its outline isn't
    // hidden under its neighbours' strokes.
    if (selected) shape.parentNode.appendChild(shape);
  }
}

function renderWindowButtons() {
  for (const btn of windowEl.querySelectorAll('button')) {
    btn.setAttribute('aria-pressed', String(btn.dataset.window === selectedWindow));
  }
}

function renderUpdated() {
  if (!snapshot.fetchedAt) { updatedEl.textContent = ''; return; }
  const t = new Intl.DateTimeFormat('pt-PT', {
    hour: '2-digit', minute: '2-digit', timeZone: TIME_ZONE,
  }).format(new Date(snapshot.fetchedAt));
  updatedEl.textContent = `Atualizado às ${t}`;
}

function emptyMessage(now) {
  const area = areaEl.value ? ` em ${areaEl.selectedOptions[0].textContent}` : '';
  const base = selectedWindow === 'now' ? `Sem avisos em vigor${area}.` : `Sem avisos${area} neste período.`;
  if (selectedWindow !== 'now') return base;
  // "Nothing now" can hide warnings starting in an hour: say so.
  const upcoming = filterByWindow(filterByArea(allWarnings(), areaEl.value), 'all', now).length;
  return upcoming ? `${base} Há ${upcoming} ${upcoming === 1 ? 'aviso' : 'avisos'} nos próximos dias.` : base;
}

// IPMA's warnings plus the site's own alerts, in the same shape.
function allWarnings() {
  if (extra === null || typeof extra !== 'object') return snapshot.warnings;
  return [...snapshot.warnings, ...alertsAsWarnings(extra.alerts, extra.rules, concelhoById, areaNames)];
}

function render() {
  const now = new Date();
  renderWindowButtons();
  renderUpdated();

  // The map always shows every district for the selected period; the area
  // filter only narrows the list (and highlights the shape).
  const windowed = filterByWindow(allWarnings(), selectedWindow, now);
  renderMap(windowed);

  const visible = filterByArea(windowed, areaEl.value);
  statusEl.hidden = true;
  statusEl.removeAttribute('aria-busy');
  warningsEl.innerHTML = '';

  if (visible.length === 0) {
    statusEl.textContent = emptyMessage(now);
    statusEl.hidden = false;
    return;
  }

  // With one area selected the area name is redundant on every card.
  const singleArea = parseAreaIds(areaEl.value).length === 1;

  for (const group of groupByLevel(visible)) {
    const count = group.warnings.length;
    const details = document.createElement('details');
    details.className = `level-group level-${group.level}`;
    details.open = groupOpen.get(group.level) ?? true;
    details.addEventListener('toggle', () => groupOpen.set(group.level, details.open));
    details.innerHTML = `
      <summary>
        <span class="level-badge level-${group.level}">${esc(group.label)}</span>
        <span class="level-count">${count} ${count === 1 ? 'aviso' : 'avisos'}</span>
      </summary>
      <div class="level-warnings"></div>
    `;

    const list = details.querySelector('.level-warnings');
    for (const w of group.warnings) {
      const card = document.createElement('article');
      card.className = `level-${w.level}`;
      const title = singleArea ? esc(w.type) : `${esc(w.type)} — ${esc(w.areaName)}`;
      card.innerHTML = `
        <header>
          <h3><span aria-hidden="true">${typeIcon(w.type)}</span> ${title}</h3>
        </header>
        <p class="meta">${esc(formatWindow(w.start, w.end))}</p>
        ${w.text ? `<p class="text">${esc(w.text)}</p>` : ''}
      `;
      list.appendChild(card);
    }
    warningsEl.appendChild(details);
  }
}

function showLoading() {
  statusEl.setAttribute('aria-busy', 'true');
  statusEl.textContent = 'A carregar...';
  statusEl.hidden = false;
}

function showError(msg) {
  warningsEl.innerHTML = '';
  statusEl.removeAttribute('aria-busy');
  statusEl.textContent = msg;
  statusEl.hidden = false;
}

// The site's own alerts are optional: any failure keeps the last ones.
async function refreshExtra() {
  if (extra === 'off') return;
  try {
    const res = await fetch('/api/alerts');
    if (res.status === 404) { extra = 'off'; return; }
    if (res.status === 503) { extra ??= 'pending'; return; }
    if (!res.ok) throw new Error(`/api/alerts: ${res.status}`);
    const data = await res.json();
    await loadConcelhos(); // to place each concelho in its district
    extra = data;
  } catch (err) {
    console.error(err);
  }
}

async function refresh() {
  const extraDone = refreshExtra(); // never rejects
  try {
    snapshot = await fetchJSON('/api/warnings');
    await extraDone;
    render();
  } catch (err) {
    // Keep showing the last good data if there is any; it is at most a few
    // minutes old, which beats an error screen.
    if (!snapshot.fetchedAt) showError('Erro ao obter avisos. Tente novamente.');
    console.error(err);
  }
}

function scheduleRefresh() {
  clearInterval(refreshTimer);
  if (!document.hidden) refreshTimer = setInterval(refresh, REFRESH_INTERVAL);
}

document.addEventListener('visibilitychange', () => {
  if (document.hidden) {
    clearInterval(refreshTimer);
  } else {
    refresh();
    scheduleRefresh();
  }
});

async function init() {
  showLoading();
  windowEl.addEventListener('click', e => {
    const btn = e.target.closest('button[data-window]');
    if (!btn) return;
    selectedWindow = btn.dataset.window;
    savePref('window', selectedWindow);
    render();
  });
  areaEl.addEventListener('change', () => {
    setArea(areaEl.value);
    render();
  });
  // Areas and map are independent of each other and of the warnings: a
  // failure in one shouldn't block the rest.
  const [areas, map] = await Promise.allSettled([loadAreas(), loadMap()]);
  if (areas.status === 'rejected') console.error(areas.reason);
  loadSubscribe().catch(err => console.error(err));
  if (map.status === 'rejected') {
    console.error(map.reason);
    mapEl.closest('.map-panel').hidden = true;
  }
  await refresh();
  scheduleRefresh();
}

init();
