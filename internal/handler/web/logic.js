'use strict';

// Pure data-transform functions used by app.js, split out so they can be
// unit tested with Node's test runner without a DOM.

export const LEVELS = {
  red:    { rank: 3, label: 'Vermelho' },
  orange: { rank: 2, label: 'Laranja' },
  yellow: { rank: 1, label: 'Amarelo' },
};

export function levelRank(level) {
  return LEVELS[level]?.rank ?? 0;
}

const TYPE_ICONS = {
  'Precipitação': '🌧️',
  'Vento': '💨',
  'Agitação Marítima': '🌊',
  'Nevoeiro': '🌫️',
  'Tempo Quente': '🌡️',
  'Tempo Frio': '🥶',
  'Humidade baixa': '🏜️', // the site's own alert (see alertsAsWarnings)
  'Neve': '❄️',
  'Trovoada': '⛈️',
};

export function typeIcon(type) {
  return TYPE_ICONS[type] ?? '⚠️';
}

const HOUR = 3_600_000;

// The periods the site offers: what is in force now, plus what starts in
// the next 24 hours, or everything IPMA has issued (up to ~3 days ahead).
// A warning drops out of every period once it ends.
export const WINDOWS = {
  now: 0,           // active at this moment
  '24h': 24 * HOUR, // active now or starting within 24h
  all: Infinity,    // everything IPMA has issued (~3 days ahead)
};

export function filterByWindow(warnings, window, now) {
  const t = now.getTime();
  const span = WINDOWS[window] ?? 0;
  return warnings.filter(w => {
    const start = Date.parse(w.start);
    const end = Date.parse(w.end);
    if (end <= t) return false;
    return span === 0 ? start <= t : start < t + span;
  });
}

// Highest level among warnings, or undefined when there are none.
export function highestLevel(warnings) {
  let best;
  for (const w of warnings) {
    if (levelRank(w.level) > levelRank(best)) best = w.level;
  }
  return best;
}

// The colour of each period button: the highest level among the warnings
// that period would list for the chosen area(s) (empty: the whole
// country), or 'none' when it would list nothing (owner, 2026-11-16).
export function periodLevels(warnings, areaIds, now) {
  const out = {};
  for (const window of Object.keys(WINDOWS)) {
    out[window] = highestLevel(filterByArea(filterByWindow(warnings, window, now), areaIds)) ?? 'none';
  }
  return out;
}

// areaIds is a space-separated list of IPMA area codes (usually one, e.g.
// "LSB"); empty means everywhere.
export function parseAreaIds(areaIds) {
  return (areaIds ?? '').split(/\s+/).filter(Boolean);
}

export function filterByArea(warnings, areaIds) {
  const ids = new Set(parseAreaIds(areaIds));
  return ids.size ? warnings.filter(w => ids.has(w.areaId)) : warnings;
}

// Most severe first, then soonest, then by area and type for a stable order.
export function sortWarnings(warnings) {
  return [...warnings].sort((a, b) =>
    levelRank(b.level) - levelRank(a.level) ||
    Date.parse(a.start) - Date.parse(b.start) ||
    a.areaName.localeCompare(b.areaName, 'pt') ||
    a.type.localeCompare(b.type, 'pt')
  );
}

// Groups by level, most severe first. Levels the UI doesn't know (e.g. a
// stray green) are dropped rather than shown with no colour.
export function groupByLevel(warnings) {
  const groups = [];
  const byLevel = new Map();
  for (const w of sortWarnings(warnings)) {
    if (!LEVELS[w.level]) continue;
    let g = byLevel.get(w.level);
    if (!g) {
      g = { level: w.level, label: LEVELS[w.level].label, warnings: [] };
      byLevel.set(w.level, g);
      groups.push(g);
    }
    g.warnings.push(w);
  }
  return groups;
}

// Highest level per area, for colouring the map.
export function maxLevelByArea(warnings) {
  const out = {};
  for (const w of warnings) {
    if (levelRank(w.level) > levelRank(out[w.areaId])) out[w.areaId] = w.level;
  }
  return out;
}

// Highest level among several areas (a map shape can cover more than one),
// or undefined when none of them has a warning.
export function levelForAreas(levelsByArea, areaIds) {
  let best;
  for (const id of parseAreaIds(areaIds)) {
    if (levelRank(levelsByArea[id]) > levelRank(best)) best = levelsByArea[id];
  }
  return best;
}

// Times are shown in mainland Portugal's time, the only area covered.
export const TIME_ZONE = 'Europe/Lisbon';

// "sex 06, 15:00 → sáb 07, 00:00", or "sex 06, 15:00–18:00" within one day.
// Weekday names are fixed here because Intl's pt-PT "short" weekday differs
// between ICU versions ("sex." in some browsers, "sexta" in Node).
const WEEKDAYS = ['dom', 'seg', 'ter', 'qua', 'qui', 'sex', 'sáb'];

export function formatWindow(start, end, timeZone = TIME_ZONE) {
  const fmt = new Intl.DateTimeFormat('en-CA', {
    year: 'numeric', month: '2-digit', day: '2-digit',
    hour: '2-digit', minute: '2-digit', hourCycle: 'h23', timeZone,
  });
  const parts = d => {
    const p = Object.fromEntries(fmt.formatToParts(new Date(d)).map(x => [x.type, x.value]));
    p.weekday = WEEKDAYS[new Date(Date.UTC(+p.year, +p.month - 1, +p.day)).getUTCDay()];
    return p;
  };
  const s = parts(start);
  const e = parts(end);
  const day = p => `${p.weekday} ${p.day}`;
  const time = p => `${p.hour}:${p.minute}`;
  if (day(s) === day(e)) return `${day(s)}, ${time(s)}–${time(e)}`;
  return `${day(s)}, ${time(s)} → ${day(e)}, ${time(e)}`;
}

// --- The site's own alerts (low humidity), shown like IPMA's warnings ---

// "38,5" — Portuguese decimal comma, no trailing zeros.
export function formatNumber(v) {
  return String(Math.round(v * 10) / 10).replace('.', ',');
}

// Turns /api/alerts into warning-shaped entries so they share the list and
// the map with IPMA's warnings. IPMA warns per district, so concelho alerts
// are merged per district, measure and day: the highest level, the hours
// from the earliest start to the latest end, and the concelhos with their
// values, most extreme first. Alerts with an unknown rule or concelho are
// dropped.
//   alerts: [{ concelho, measure, level, day, start, end, value }]
//   rules: [{ measure, name, unit, below }]
//   concelhos: Map id → { label, areas }; areaNames: { areaId: name }
export function alertsAsWarnings(alerts, rules, concelhos, areaNames) {
  const ruleFor = Object.fromEntries((rules ?? []).map(r => [r.measure, r]));
  const groups = new Map();
  for (const a of alerts ?? []) {
    const rule = ruleFor[a.measure];
    const c = concelhos.get(a.concelho);
    const areaId = c?.areas?.[0];
    if (!rule || !areaId) continue;
    const key = `${areaId}|${a.measure}|${a.day}`;
    if (!groups.has(key)) groups.set(key, { areaId, rule, items: [] });
    groups.get(key).items.push({ ...a, label: c.label });
  }
  return [...groups.values()].map(({ areaId, rule, items }) => {
    const sign = rule.below ? 1 : -1;
    items.sort((x, y) => sign * (x.value - y.value) || x.label.localeCompare(y.label, 'pt'));
    const level = items.reduce((best, a) => (levelRank(a.level) > levelRank(best) ? a.level : best), undefined);
    const start = items.reduce((m, a) => (new Date(a.start) < new Date(m) ? a.start : m), items[0].start);
    const end = items.reduce((m, a) => (new Date(a.end) > new Date(m) ? a.end : m), items[0].end);
    const values = items.map(a => `${a.label} ${formatNumber(a.value)} ${rule.unit}`).join(', ');
    return {
      areaId, areaName: areaNames[areaId] ?? areaId, type: rule.name, level, start, end,
      text: `${rule.below ? 'Valores mínimos' : 'Valores máximos'} previstos: ${values}.`,
    };
  });
}

export function esc(str) {
  return String(str)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
}
