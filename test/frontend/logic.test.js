import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  filterByWindow, filterByArea, sortWarnings, groupByLevel, maxLevelByArea,
  formatWindow, timeZoneFor, typeIcon, levelRank, levelForAreas, esc,
  formatNumber, thresholdsText, filterAlertsByConcelho, concelhoKey, groupAlerts, formatDay, formatHours,
} from '../../internal/handler/web/logic.js';

const NOW = new Date('2026-11-06T12:00:00Z');
const at = h => new Date(NOW.getTime() + h * 3_600_000).toISOString();
const w = (areaId, level, startH, endH, extra = {}) => ({
  areaId, areaName: areaId, region: 'continente', type: 'Vento', level,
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
  const ws = [w('A', 'yellow', 60, 70), w('B', 'yellow', -5, -1)];
  assert.deepEqual(filterByWindow(ws, 'all', NOW).map(x => x.areaId), ['A']);
});

test('filterByWindow treats a warning ending exactly now as over', () => {
  assert.equal(filterByWindow([w('A', 'red', -2, 0)], 'now', NOW).length, 0);
});

test('filterByArea with empty id returns everything', () => {
  const ws = [w('LSB', 'yellow', 0, 1), w('PTO', 'yellow', 0, 1)];
  assert.equal(filterByArea(ws, '').length, 2);
  assert.equal(filterByArea(ws, undefined).length, 2);
  assert.deepEqual(filterByArea(ws, 'PTO').map(x => x.areaId), ['PTO']);
});

test('filterByArea accepts several space-separated areas (Madeira island)', () => {
  const ws = [w('MCN', 'yellow', 0, 1), w('MRM', 'red', 0, 1), w('MPS', 'yellow', 0, 1), w('LSB', 'yellow', 0, 1)];
  assert.deepEqual(filterByArea(ws, 'MCN MCS MRM').map(x => x.areaId), ['MCN', 'MRM']);
});

test('levelForAreas returns the highest level among the areas, or undefined', () => {
  const levels = { MCN: 'yellow', MRM: 'orange', LSB: 'red' };
  assert.equal(levelForAreas(levels, 'MCN MCS MRM'), 'orange');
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

test('formatWindow uses the given timezone (Azores are UTC-1 in winter)', () => {
  assert.equal(
    formatWindow('2026-11-06T15:00:00Z', '2026-11-06T18:00:00Z', 'Atlantic/Azores'),
    'sex 06, 14:00–17:00',
  );
});

test('formatWindow follows summer time in Lisbon', () => {
  assert.equal(
    formatWindow('2026-07-01T12:00:00Z', '2026-07-01T15:00:00Z', 'Europe/Lisbon'),
    'qua 01, 13:00–16:00',
  );
});

test('timeZoneFor maps the Azores and defaults to Lisbon', () => {
  assert.equal(timeZoneFor('acores'), 'Atlantic/Azores');
  assert.equal(timeZoneFor('madeira'), 'Europe/Lisbon');
  assert.equal(timeZoneFor('continente'), 'Europe/Lisbon');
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

// --- Extra alerts ---

const RULES = [
  { measure: 'calor', name: 'Calor', unit: '°C', below: false, yellow: 35, orange: 38, red: 40 },
  { measure: 'frio', name: 'Frio', unit: '°C', below: true, yellow: 7, orange: 4, red: 0 },
  { measure: 'humidade', name: 'Humidade baixa', unit: '%', below: true, yellow: 40, orange: 30, red: 20 },
];
const CONCELHOS = new Map([
  ['beja', { id: 'beja', label: 'Beja', areas: ['BJA'], region: 'continente' }],
  ['serpa', { id: 'serpa', label: 'Serpa', areas: ['BJA'], region: 'continente' }],
  ['guarda', { id: 'guarda', label: 'Guarda', areas: ['GDA'], region: 'continente' }],
  ['funchal', { id: 'funchal', label: 'Funchal', areas: ['MCS', 'MRM'], region: 'madeira' }],
]);
const al = (concelho, measure, level, value, day = '2026-11-06') => ({ concelho, measure, level, value, day, start: at(0), end: at(3) });

test('formatNumber uses a decimal comma', () => {
  assert.equal(formatNumber(38.5), '38,5');
  assert.equal(formatNumber(40), '40');
  assert.equal(formatNumber(-2.25), '-2,2');
});

test('thresholdsText shows the direction and unit', () => {
  assert.equal(thresholdsText(RULES[0]), '≥ 35 / 38 / 40 °C');
  assert.equal(thresholdsText(RULES[1]), '≤ 7 / 4 / 0 °C');
});

test('filterAlertsByConcelho keeps one concelho and shows nothing without one', () => {
  const alerts = [al('beja', 'calor', 'yellow', 36), al('serpa', 'calor', 'yellow', 37), al('beja', 'humidade', 'yellow', 38)];
  assert.deepEqual(filterAlertsByConcelho(alerts, 'beja').map(a => a.measure), ['calor', 'humidade']);
  assert.equal(filterAlertsByConcelho(alerts, 'guarda').length, 0);
  assert.equal(filterAlertsByConcelho(alerts, '').length, 0);
  assert.equal(filterAlertsByConcelho(alerts, null).length, 0);
});

test('concelhoKey ignores case and surrounding spaces', () => {
  assert.equal(concelhoKey('  Évora '), concelhoKey('ÉVORA'));
  assert.notEqual(concelhoKey('Évora'), concelhoKey('Evora'));
});

test('groupAlerts: levels, then day/measure cards, most extreme first', () => {
  const groups = groupAlerts([
    al('beja', 'calor', 'yellow', 36),
    al('serpa', 'calor', 'yellow', 37.5),
    al('guarda', 'frio', 'yellow', 8),
    al('guarda', 'frio', 'red', -1, '2026-11-07'),
    al('beja', 'calor', 'yellow', 35, '2026-11-07'),
  ], RULES, CONCELHOS);
  assert.deepEqual(groups.map(g => [g.level, g.count]), [['red', 1], ['yellow', 4]]);
  const yellow = groups[1].cards;
  assert.deepEqual(yellow.map(c => `${c.day} ${c.measure}`), ['2026-11-06 calor', '2026-11-06 frio', '2026-11-07 calor']);
  // Heat: hottest first.
  assert.deepEqual(yellow[0].alerts.map(a => a.concelho), ['serpa', 'beja']);
});

test('groupAlerts sorts "below" measures lowest first', () => {
  const [g] = groupAlerts([al('beja', 'frio', 'yellow', 9), al('guarda', 'frio', 'yellow', 6)], RULES, CONCELHOS);
  assert.deepEqual(g.cards[0].alerts.map(a => a.concelho), ['guarda', 'beja']);
});

test('formatDay and formatHours', () => {
  assert.equal(formatDay('2026-11-07'), 'sáb 07');
  assert.equal(formatHours('2026-11-06T13:00:00Z', '2026-11-06T18:00:00Z', 'Europe/Lisbon'), '13:00–18:00');
  assert.equal(formatHours('2026-11-06T22:00:00Z', '2026-11-07T00:00:00Z', 'Europe/Lisbon'), '22:00–24:00');
  assert.equal(formatHours('2026-11-06T13:00:00Z', '2026-11-06T18:00:00Z', 'Atlantic/Azores'), '12:00–17:00');
});
