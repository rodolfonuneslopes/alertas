import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  filterByWindow, filterByArea, sortWarnings, highestLevel, periodLevels, groupByLevel, maxLevelByArea,
  formatWindow, TIME_ZONE, typeIcon, levelRank, levelForAreas, esc,
  formatNumber, alertsAsWarnings,
} from '../../internal/handler/web/logic.js';

const NOW = new Date('2026-11-06T12:00:00Z');
const at = h => new Date(NOW.getTime() + h * 3_600_000).toISOString();
const w = (areaId, level, startH, endH, extra = {}) => ({
  areaId, areaName: areaId, type: 'Vento', level,
  start: at(startH), end: at(endH), text: '', ...extra,
});

test('filterByWindow "now" keeps only warnings active right now', () => {
  const ws = [w('A', 'yellow', -1, 1), w('B', 'yellow', 1, 3), w('C', 'yellow', -3, -1)];
  assert.deepEqual(filterByWindow(ws, 'now', NOW).map(x => x.areaId), ['A']);
});

test('filterByWindow "24h" includes warnings starting within 24h', () => {
  const ws = [w('A', 'yellow', -1, 1), w('B', 'yellow', 23, 30), w('C', 'yellow', 25, 30)];
  assert.deepEqual(filterByWindow(ws, '24h', NOW).map(x => x.areaId), ['A', 'B']);
});

test('filterByWindow "all" keeps everything not yet ended', () => {
  const ws = [w('A', 'yellow', 60, 70), w('B', 'yellow', -5, -1), w('C', 'red', -1, 1)];
  assert.deepEqual(filterByWindow(ws, 'all', NOW).map(x => x.areaId), ['A', 'C']);
});

test('filterByWindow: starting exactly now is in force, ending exactly now is over', () => {
  assert.equal(filterByWindow([w('A', 'red', 0, 2)], 'now', NOW).length, 1);
  assert.equal(filterByWindow([w('A', 'red', -2, 0)], 'now', NOW).length, 0);
  assert.equal(filterByWindow([w('A', 'red', -2, 0)], 'all', NOW).length, 0);
});

test('filterByWindow treats an unknown period as "now"', () => {
  assert.deepEqual(filterByWindow([w('A', 'red', -1, 1), w('B', 'red', 1, 2)], 'semana', NOW).map(x => x.areaId), ['A']);
});

test('highestLevel picks the most severe, undefined when empty', () => {
  assert.equal(highestLevel([w('A', 'yellow', 0, 1), w('B', 'red', 0, 1), w('C', 'orange', 0, 1)]), 'red');
  assert.equal(highestLevel([]), undefined);
});

test('periodLevels colours each period by its highest level, none when empty', () => {
  const ws = [
    w('LSB', 'yellow', -1, 1), // in force
    w('LSB', 'orange', 5, 9),  // within 24h
    w('PTO', 'red', 30, 40),   // later: only "3 dias"
  ];
  assert.deepEqual(periodLevels(ws, '', NOW), { now: 'yellow', '24h': 'orange', all: 'red' });
  // A chosen district narrows it, like the list.
  assert.deepEqual(periodLevels(ws, 'PTO', NOW), { now: 'none', '24h': 'none', all: 'red' });
  assert.deepEqual(periodLevels([], '', NOW), { now: 'none', '24h': 'none', all: 'none' });
});

test('filterByArea with empty id returns everything', () => {
  const ws = [w('LSB', 'yellow', 0, 1), w('PTO', 'yellow', 0, 1)];
  assert.equal(filterByArea(ws, '').length, 2);
  assert.equal(filterByArea(ws, undefined).length, 2);
  assert.deepEqual(filterByArea(ws, 'PTO').map(x => x.areaId), ['PTO']);
});

test('filterByArea accepts several space-separated areas', () => {
  const ws = [w('LSB', 'yellow', 0, 1), w('STB', 'red', 0, 1), w('PTO', 'yellow', 0, 1)];
  assert.deepEqual(filterByArea(ws, 'LSB STB').map(x => x.areaId), ['LSB', 'STB']);
});

test('levelForAreas returns the highest level among the areas, or undefined', () => {
  const levels = { STB: 'yellow', FAR: 'orange', LSB: 'red' };
  assert.equal(levelForAreas(levels, 'STB FAR BJA'), 'orange');
  assert.equal(levelForAreas(levels, 'LSB'), 'red');
  assert.equal(levelForAreas(levels, 'PTO'), undefined);
  assert.equal(levelForAreas(levels, ''), undefined);
});

test('sortWarnings orders by level, then start time, then area name', () => {
  const ws = [
    w('Porto', 'yellow', 1, 2),
    w('Lisboa', 'red', 3, 4),
    w('Braga', 'yellow', 1, 2),
    w('Faro', 'yellow', 0, 2),
  ];
  assert.deepEqual(sortWarnings(ws).map(x => x.areaName), ['Lisboa', 'Faro', 'Braga', 'Porto']);
});

test('sortWarnings sorts Portuguese names with accents correctly', () => {
  const ws = [w('Viseu', 'yellow', 0, 1), w('Évora', 'yellow', 0, 1), w('Faro', 'yellow', 0, 1)];
  assert.deepEqual(sortWarnings(ws).map(x => x.areaName), ['Évora', 'Faro', 'Viseu']);
});

test('sortWarnings does not mutate its input', () => {
  const ws = [w('B', 'yellow', 0, 1), w('A', 'red', 0, 1)];
  const copy = [...ws];
  sortWarnings(ws);
  assert.deepEqual(ws, copy);
});

test('groupByLevel returns red, orange, yellow in that order and drops unknown levels', () => {
  const ws = [w('A', 'yellow', 0, 1), w('B', 'red', 0, 1), w('C', 'green', 0, 1), w('D', 'orange', 0, 1), w('E', 'yellow', 0, 1)];
  const groups = groupByLevel(ws);
  assert.deepEqual(groups.map(g => g.level), ['red', 'orange', 'yellow']);
  assert.deepEqual(groups.map(g => g.label), ['Vermelho', 'Laranja', 'Amarelo']);
  assert.equal(groups[2].warnings.length, 2);
});

test('maxLevelByArea keeps the highest level per area', () => {
  const ws = [w('LSB', 'yellow', 0, 1), w('LSB', 'orange', 0, 1), w('PTO', 'yellow', 0, 1), w('LSB', 'yellow', 0, 1)];
  assert.deepEqual(maxLevelByArea(ws), { LSB: 'orange', PTO: 'yellow' });
});

test('formatWindow shows a same-day window compactly', () => {
  assert.equal(
    formatWindow('2026-11-06T15:00:00Z', '2026-11-06T18:00:00Z', 'Europe/Lisbon'),
    'sex 06, 15:00–18:00',
  );
});

test('formatWindow shows both days when the window crosses midnight', () => {
  assert.equal(
    formatWindow('2026-11-06T15:00:00Z', '2026-11-07T00:00:00Z', 'Europe/Lisbon'),
    'sex 06, 15:00 → sáb 07, 00:00',
  );
});

test('formatWindow follows summer time in Lisbon', () => {
  assert.equal(
    formatWindow('2026-07-01T12:00:00Z', '2026-07-01T15:00:00Z', 'Europe/Lisbon'),
    'qua 01, 13:00–16:00',
  );
});

test('times default to mainland Portugal (Lisbon) time', () => {
  assert.equal(TIME_ZONE, 'Europe/Lisbon');
  assert.equal(formatWindow('2026-07-01T12:00:00Z', '2026-07-01T15:00:00Z'), 'qua 01, 13:00–16:00');
});

test('typeIcon has a fallback for unknown types', () => {
  assert.equal(typeIcon('Vento'), '💨');
  assert.equal(typeIcon('Granizo'), '⚠️');
});

test('levelRank orders levels and ranks unknown as 0', () => {
  assert.ok(levelRank('red') > levelRank('orange'));
  assert.ok(levelRank('orange') > levelRank('yellow'));
  assert.equal(levelRank(undefined), 0);
});

test('esc escapes HTML special characters', () => {
  assert.equal(esc(`<b>"x" & y</b>`), '&lt;b&gt;&quot;x&quot; &amp; y&lt;/b&gt;');
});

// --- The site's own alerts, shown as warnings ---

const RULES = [
  { measure: 'humidade', name: 'Humidade baixa', unit: '%', below: true, yellow: 40, orange: 30, red: 20 },
];
const CONCELHOS = new Map([
  ['beja', { id: 'beja', label: 'Beja', areas: ['BJA'] }],
  ['serpa', { id: 'serpa', label: 'Serpa', areas: ['BJA'] }],
  ['mertola', { id: 'mertola', label: 'Mértola', areas: ['BJA'] }],
  ['guarda', { id: 'guarda', label: 'Guarda', areas: ['GDA'] }],
]);
const AREA_NAMES = { BJA: 'Beja', GDA: 'Guarda' };
const al = (concelho, level, value, startH = 0, endH = 3, day = '2026-11-06') =>
  ({ concelho, measure: 'humidade', level, value, day, start: at(startH), end: at(endH) });

test('formatNumber uses a decimal comma', () => {
  assert.equal(formatNumber(38.5), '38,5');
  assert.equal(formatNumber(40), '40');
  assert.equal(formatNumber(-2.25), '-2,2');
});

test('alertsAsWarnings merges concelhos into one warning per district and day', () => {
  const ws = alertsAsWarnings([
    al('serpa', 'orange', 26, 1, 4),
    al('beja', 'red', 18.5, 0, 3),
    al('mertola', 'yellow', 38, 2, 6),
    al('guarda', 'yellow', 39),
    al('beja', 'yellow', 35, 24, 27, '2026-11-07'),
  ], RULES, CONCELHOS, AREA_NAMES);
  assert.equal(ws.length, 3);
  const [bja, gda, bjaNext] = ws;
  assert.deepEqual(
    { ...bja },
    {
      areaId: 'BJA', areaName: 'Beja', type: 'Humidade baixa', level: 'red', start: at(0), end: at(6),
      text: 'Valores mínimos previstos: Beja 18,5 %, Serpa 26 %, Mértola 38 %.',
    },
  );
  assert.equal(gda.areaId, 'GDA');
  assert.equal(gda.level, 'yellow');
  assert.equal(bjaNext.start, at(24));
});

test('alertsAsWarnings fit the warning pipeline (filters, map levels, icon)', () => {
  const ws = alertsAsWarnings([al('beja', 'orange', 25), al('guarda', 'yellow', 39)], RULES, CONCELHOS, AREA_NAMES);
  const all = [w('LSB', 'yellow', -1, 1), ...ws];
  assert.deepEqual(filterByArea(all, 'BJA').map(x => x.type), ['Humidade baixa']);
  assert.deepEqual(maxLevelByArea(filterByWindow(all, 'now', NOW)), { LSB: 'yellow', BJA: 'orange', GDA: 'yellow' });
  assert.equal(typeIcon('Humidade baixa'), '🏜️');
});

test('alertsAsWarnings drops unknown rules and concelhos', () => {
  const ws = alertsAsWarnings([
    al('beja', 'yellow', 35),
    { ...al('beja', 'yellow', 35), measure: 'calor' },
    al('funchal', 'red', 10),
  ], RULES, CONCELHOS, AREA_NAMES);
  assert.equal(ws.length, 1);
  assert.deepEqual(alertsAsWarnings(undefined, RULES, CONCELHOS, AREA_NAMES), []);
});
