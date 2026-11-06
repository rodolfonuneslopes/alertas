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
  'Neve': '❄️',
  'Trovoada': '⛈️',
};

export function typeIcon(type) {
  return TYPE_ICONS[type] ?? '⚠️';
}

const HOUR = 3_600_000;

// Time windows offered by the UI. A warning is in a window when it overlaps
// it; warnings that have already ended are never shown.
export const WINDOWS = {
  now: 0,          // active at this moment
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

// areaIds is a space-separated list of IPMA area codes ("LSB", or
// "MCN MCS MRM" for the whole of Madeira island); empty means everywhere.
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

export function timeZoneFor(region) {
  return region === 'acores' ? 'Atlantic/Azores' : 'Europe/Lisbon';
}

// "sex 06, 15:00 → sáb 07, 00:00", or "sex 06, 15:00–18:00" within one day,
// in the area's own timezone (the Azores are an hour behind the mainland).
// Weekday names are fixed here because Intl's pt-PT "short" weekday differs
// between ICU versions ("sex." in some browsers, "sexta" in Node).
const WEEKDAYS = ['dom', 'seg', 'ter', 'qua', 'qui', 'sex', 'sáb'];

export function formatWindow(start, end, timeZone) {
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

// --- Extra alerts (the site's own thresholds on IPMA's forecast) ---

export const MEASURES = {
  calor:    { order: 0, icon: '🥵' },
  frio:     { order: 1, icon: '🥶' },
  humidade: { order: 2, icon: '🏜️' },
};

// "38,5" — Portuguese decimal comma, no trailing zeros.
export function formatNumber(v) {
  return String(Math.round(v * 10) / 10).replace('.', ',');
}

// "≥ 35 / 38 / 40 °C" for a rule from /api/alerts.
export function thresholdsText(rule) {
  const op = rule.below ? '≤' : '≥';
  return `${op} ${formatNumber(rule.yellow)} / ${formatNumber(rule.orange)} / ${formatNumber(rule.red)} ${rule.unit}`;
}

// The site shows extra alerts for one chosen concelho, never for the whole
// country: no concelho means no alerts.
export function filterAlertsByConcelho(alerts, concelhoId) {
  return concelhoId ? alerts.filter(a => a.concelho === concelhoId) : [];
}

// Key for matching a typed concelho name: case and surrounding spaces ignored.
export function concelhoKey(label) {
  return label.trim().toLocaleLowerCase('pt');
}

// Groups alerts by level (most severe first), then by day and measure,
// listing the concelhos with the most extreme values first:
// [{ level, label, count, cards: [{ day, measure, alerts }] }]
export function groupAlerts(alerts, rules, concelhos) {
  const below = Object.fromEntries((rules ?? []).map(r => [r.measure, r.below]));
  const label = a => concelhos.get(a.concelho)?.label ?? a.concelho;
  const groups = [];
  for (const level of Object.keys(LEVELS)) {
    const inLevel = alerts.filter(a => a.level === level);
    if (!inLevel.length) continue;
    const cards = new Map();
    for (const a of inLevel) {
      const key = `${a.day}|${a.measure}`;
      if (!cards.has(key)) cards.set(key, { day: a.day, measure: a.measure, alerts: [] });
      cards.get(key).alerts.push(a);
    }
    const list = [...cards.values()].sort((x, y) =>
      x.day.localeCompare(y.day) ||
      (MEASURES[x.measure]?.order ?? 9) - (MEASURES[y.measure]?.order ?? 9));
    for (const c of list) {
      const sign = below[c.measure] ? 1 : -1;
      c.alerts.sort((x, y) => sign * (x.value - y.value) || label(x).localeCompare(label(y), 'pt'));
    }
    groups.push({ level, label: LEVELS[level].label, count: inLevel.length, cards: list });
  }
  return groups;
}

// "sáb 07" for a YYYY-MM-DD day (already local to the concelho).
export function formatDay(day) {
  const [y, m, d] = day.split('-').map(Number);
  return `${WEEKDAYS[new Date(Date.UTC(y, m - 1, d)).getUTCDay()]} ${String(d).padStart(2, '0')}`;
}

// "13:00–18:00" in the given timezone; an end at midnight reads 24:00.
export function formatHours(start, end, timeZone) {
  const fmt = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', hourCycle: 'h23', timeZone });
  const e = fmt.format(new Date(end));
  return `${fmt.format(new Date(start))}–${e === '00:00' ? '24:00' : e}`;
}

export function esc(str) {
  return String(str)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
}
