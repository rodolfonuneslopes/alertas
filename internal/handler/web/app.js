'use strict';

// Static files are served with a 1-year immutable Cache-Control, so bump the
// ?v= here whenever logic.js or map.svg changes, and the ?v= on app.js in
// index.html whenever this file changes.
import {
  filterByWindow, filterByArea, parseAreaIds, groupByLevel, maxLevelByArea,
  levelForAreas, typeIcon, formatWindow, timeZoneFor, LEVELS, esc,
  MEASURES, thresholdsText, filterAlertsByConcelho, concelhoKey, groupAlerts, formatDay,
  formatHours, formatNumber,
} from './logic.js?v=4';

const MAP_URL = 'map.svg?v=2';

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
const extraEl = document.getElementById('extra');
const extraRulesEl = document.getElementById('extra-rules');
const extraStatusEl = document.getElementById('extra-status');
const extraListEl = document.getElementById('extra-list');
const extraConcelhoEl = document.getElementById('extra-concelho');

const REFRESH_INTERVAL = 60_000;
const REGION_LABELS = { continente: 'Continente', madeira: 'Madeira', acores: 'Açores' };

// Madeira island is one shape on the map but three IPMA areas; this extra
// filter option is what clicking it selects.
const MADEIRA_ISLAND = { value: 'MCN MCS MRM', label: 'Ilha da Madeira (todas as zonas)' };

let snapshot = { fetchedAt: null, warnings: [] };
// Extra alerts: null until loaded; 'off' when the server has them disabled;
// 'pending' before the server's first forecast sweep.
let extra = null;
let concelhoById = new Map();
let concelhoByKey = new Map(); // concelhoKey(label) → concelho
// Extra alerts are shown for this one concelho only ('' = none chosen).
let extraConcelhoId = loadPref('extraConcelho', '');
let selectedWindow = loadPref('window', 'now');
let refreshTimer = null;
let mapShapes = [];
// The SVG has three frames (<g>): the mainland and the Açores and Madeira
// insets. Only one is shown at a time, so the mainland isn't shrunk to a
// third of the map on phones.
let mapSvg = null;
let mapFrames = [];
let mainlandFrame = null;
let fullMapView = '';
const MAP_VIEW_PAD = 3; // room for the selected shape's thicker outline

// Groups are open by default; this remembers the ones the user toggled, so
// the 60s re-render doesn't undo their choice.
const groupOpen = new Map();

// /api/concelhos is used by both the subscribe card and the extra alerts,
// which share one <datalist> of names.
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
  for (const [region, list] of Map.groupBy(areas, a => a.region)) {
    const group = document.createElement('optgroup');
    group.label = REGION_LABELS[region] ?? region;
    if (region === 'madeira') addOption(group, MADEIRA_ISLAND.value, MADEIRA_ISLAND.label);
    for (const a of list) addOption(group, a.id, a.name);
    areaEl.appendChild(group);
  }
  // A link like /?area=LSB (sent in Telegram notifications) wins over the
  // remembered filter.
  const fromURL = new URLSearchParams(location.search).get('area');
  setArea(fromURL ?? loadPref('area', ''));
}

// The subscribe card only appears when the server has a Telegram bot.
async function loadSubscribe() {
  const { telegramBot } = await fetchJSON('/api/config');
  if (!telegramBot) return;
  await loadConcelhos();
  // Same wording as the bot: "distrito de Lisboa" on the mainland.
  const areaNames = Object.fromEntries([...areaEl.querySelectorAll('optgroup option')].map(o => [
    o.value, o.parentElement.label === REGION_LABELS.continente ? `distrito de ${o.textContent}` : o.textContent,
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
  mapSvg = mapEl.querySelector('svg');
  fullMapView = mapSvg.getAttribute('viewBox');
  mapFrames = [...mapSvg.querySelectorAll(':scope > g')];
  mainlandFrame = mapFrames.find(g => !g.querySelector('.inset-frame'));
  // Measure each frame now, while all of them are laid out (getBBox returns
  // zeros for hidden ones). A frame that can't be measured falls back to the
  // full map's viewBox.
  for (const frame of mapFrames) {
    const b = frame.getBBox();
    if (b.width > 0 && b.height > 0) {
      frame.dataset.view = [
        b.x - MAP_VIEW_PAD, b.y - MAP_VIEW_PAD, b.width + 2 * MAP_VIEW_PAD, b.height + 2 * MAP_VIEW_PAD,
      ].map(n => Math.round(n * 10) / 10).join(' ');
    }
  }
}

// The frame holding the filtered area: the Açores or Madeira inset only when
// the filter is one of their areas, otherwise the mainland.
function frameForArea(areaValue) {
  const id = parseAreaIds(areaValue)[0];
  const shape = id && mapShapes.find(s => parseAreaIds(s.dataset.areas).includes(id));
  return shape?.closest('g') ?? mainlandFrame;
}

function renderMapView() {
  if (!mapSvg) return;
  const shown = frameForArea(areaEl.value);
  for (const frame of mapFrames) frame.classList.toggle('off', frame !== shown);
  mapSvg.setAttribute('viewBox', shown?.dataset.view ?? fullMapView);
}

// Clicking a shape filters the list to it; clicking it again clears the filter.
function selectShape(shape) {
  setArea(areaEl.value === shape.dataset.areas ? '' : shape.dataset.areas);
  render();
}

function renderMap(windowed) {
  renderMapView();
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
    hour: '2-digit', minute: '2-digit', timeZone: 'Europe/Lisbon',
  }).format(new Date(snapshot.fetchedAt));
  updatedEl.textContent = `Atualizado às ${t}`;
}

function emptyMessage(now) {
  const area = areaEl.value ? ` em ${areaEl.selectedOptions[0].textContent}` : '';
  const base = selectedWindow === 'now' ? `Sem avisos em vigor${area}.` : `Sem avisos${area} neste período.`;
  if (selectedWindow !== 'now') return base;
  // "Nothing now" can hide warnings starting in an hour: say so.
  const upcoming = filterByWindow(filterByArea(snapshot.warnings, areaEl.value), 'all', now).length;
  return upcoming ? `${base} Há ${upcoming} ${upcoming === 1 ? 'aviso' : 'avisos'} nos próximos dias.` : base;
}

function render() {
  const now = new Date();
  renderWindowButtons();
  renderUpdated();

  // The map shows the mainland (or the selected area's archipelago) for the
  // selected period; the area filter narrows the list and highlights the shape.
  const windowed = filterByWindow(snapshot.warnings, selectedWindow, now);
  renderMap(windowed);

  renderExtra(now);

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
      const tz = timeZoneFor(w.region);
      const card = document.createElement('article');
      card.className = `level-${w.level}`;
      const title = singleArea ? esc(w.type) : `${esc(w.type)} — ${esc(w.areaName)}`;
      card.innerHTML = `
        <header>
          <h3><span aria-hidden="true">${typeIcon(w.type)}</span> ${title}</h3>
        </header>
        <p class="meta">${esc(formatWindow(w.start, w.end, tz))}${w.region === 'acores' ? ' (hora dos Açores)' : ''}</p>
        ${w.text ? `<p class="text">${esc(w.text)}</p>` : ''}
      `;
      list.appendChild(card);
    }
    warningsEl.appendChild(details);
  }
}

function renderExtra(now) {
  if (extra === null || extra === 'off') { extraEl.hidden = true; return; }
  extraEl.hidden = false;
  extraListEl.innerHTML = '';
  extraStatusEl.hidden = true;
  if (extra === 'pending') {
    extraStatusEl.textContent = 'A ler as previsões do IPMA para todos os concelhos (demora uns minutos depois de o servidor arrancar)…';
    extraStatusEl.hidden = false;
    return;
  }

  extraRulesEl.innerHTML = extra.rules.map(r =>
    `<li>${MEASURES[r.measure]?.icon ?? ''} ${esc(r.name)}: ${esc(thresholdsText(r))}</li>`).join('') +
    '<li class="extra-legend">amarelo / laranja / vermelho</li>';

  // Only for a chosen concelho: the whole country's list was too long to be
  // useful (cold nights alone can cover most of it).
  const concelho = concelhoById.get(extraConcelhoId);
  if (!concelho) {
    extraStatusEl.textContent = 'Escolha um concelho para ver os alertas extra.';
    extraStatusEl.hidden = false;
    return;
  }
  const windowed = filterByWindow(extra.alerts, selectedWindow, now);
  const visible = filterAlertsByConcelho(windowed, concelho.id);
  if (visible.length === 0) {
    extraStatusEl.textContent = selectedWindow === 'now'
      ? `Sem alertas extra em ${concelho.label} neste momento.`
      : `Sem alertas extra em ${concelho.label} neste período.`;
    extraStatusEl.hidden = false;
    return;
  }

  const ruleFor = Object.fromEntries(extra.rules.map(r => [r.measure, r]));
  for (const group of groupAlerts(visible, extra.rules, concelhoById)) {
    const key = `extra-${group.level}`;
    const details = document.createElement('details');
    details.className = `level-group level-${group.level}`;
    details.open = groupOpen.get(key) ?? true;
    details.addEventListener('toggle', () => groupOpen.set(key, details.open));
    details.innerHTML = `
      <summary>
        <span class="level-badge level-${group.level}">${esc(group.label)}</span>
        <span class="level-count">${group.count} ${group.count === 1 ? 'alerta' : 'alertas'}</span>
      </summary>
      <div class="level-warnings"></div>
    `;
    const list = details.querySelector('.level-warnings');
    for (const card of group.cards) {
      const rule = ruleFor[card.measure] ?? { name: card.measure, unit: '' };
      const places = card.alerts.map(a => {
        const c = concelhoById.get(a.concelho);
        const tz = timeZoneFor(c?.region);
        return `<li><strong>${esc(c?.label ?? a.concelho)}</strong> ${esc(formatNumber(a.value))} ${esc(rule.unit)}` +
          ` <span class="hours">${esc(formatHours(a.start, a.end, tz))}</span></li>`;
      }).join('');
      const article = document.createElement('article');
      article.className = `level-${group.level}`;
      article.innerHTML = `
        <header>
          <h3><span aria-hidden="true">${MEASURES[card.measure]?.icon ?? '⚠️'}</span> ${esc(rule.name)} · ${esc(formatDay(card.day))}</h3>
        </header>
        <p class="meta">${rule.below ? 'Mínimo' : 'Máximo'} previsto · horas em alerta</p>
        <ul class="extra-places">${places}</ul>
      `;
      list.appendChild(article);
    }
    extraListEl.appendChild(details);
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

// Extra alerts are optional: any failure just leaves the section as it was.
async function refreshExtra() {
  if (extra === 'off') return;
  try {
    const res = await fetch('/api/alerts');
    if (res.status === 404) { extra = 'off'; return; }
    if (res.status === 503) { extra ??= 'pending'; return; }
    if (!res.ok) throw new Error(`/api/alerts: ${res.status}`);
    const data = await res.json();
    await loadConcelhos();
    extra = data;
    // Show the remembered concelho once its name is known.
    if (!extraConcelhoEl.value && extraConcelhoId) {
      extraConcelhoEl.value = concelhoById.get(extraConcelhoId)?.label ?? '';
    }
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
  // Typing a partial name clears the choice until it matches a concelho.
  extraConcelhoEl.addEventListener('input', () => {
    extraConcelhoId = concelhoByKey.get(concelhoKey(extraConcelhoEl.value))?.id ?? '';
    savePref('extraConcelho', extraConcelhoId);
    renderExtra(new Date());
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
