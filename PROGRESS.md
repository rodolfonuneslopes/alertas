# PROGRESS.md — alertas

_Last updated: 2026-11-06_

## Current state

Phases 1, 2, 3 and 3b (extra alerts) are done; deployment (Phase 4) is next.
**Mainland Portugal only**: Madeira and the Azores were removed on
2026-11-06 (see Decisions log). The server polls the IPMA warnings feed every 5 minutes, drops warnings
for areas outside the 18 districts, keeps
the latest non-green, not-yet-ended warnings in memory and serves them at
`/api/warnings`. The SPA lists them grouped by level (Vermelho → Laranja →
Amarelo), with an area filter and a period selector (Agora / Próximas 24h /
3 dias). Beside the list (above it on mobile) an SVG map colours each
district by the highest level in the selected period; clicking
a shape filters the list. With `TELEGRAM_BOT_TOKEN` set, a Telegram bot takes subscriptions per
concelho (deep link from the site, name search, or menus), and the notifier
messages subscribers about new/escalated warnings after each poll.
**Extra alerts** (the owner's own thresholds on IPMA's forecast):
every 3h the forecast poller sweeps IPMA's hourly forecast for the 278
mainland concelhos (278 forecast points, 1 req/s, conditional requests) and computes
low-humidity alerts per concelho and day (heat/cold dropped 2026-11-09:
IPMA covers them). On the site they are listed and mapped together with
IPMA's warnings, one card per district and day (`/api/alerts`), and sent to
every Telegram subscriber in the same format as IPMA's warnings (no opt-in
since 2026-11-12).
Mock mode reads `testdata/mock.json` on every poll. The Docker image
builds and runs. The code is on GitHub (private repo
`rodolfonuneslopes/alertas`, initial commit 8f8894d).

## Plan

1. ~~Warnings list (parity with fogos)~~ ✅
2. ~~**Map**~~ ✅: an offline-generated SVG of the 18 mainland districts
   (`<path id="map-LSB">`), coloured by `maxLevelByArea` (already in
   `logic.js`). Clicking a district filters the list. (Until 2026-11-06 it
   also had Madeira/Azores insets.)
3. ~~**Telegram subscriptions per concelho**~~ ✅:
   - a static concelho → area table (278 mainland concelhos, from DGT
     CAOP/INE; the 30 island concelhos were dropped on 2026-11-06);
   - SQLite (`modernc.org/sqlite`) for subscribers, subscriptions and
     warning_state;
   - pure diff logic (new / escalation; seed without notifying on first run);
   - a notifier (one batched message per chat per poll, 429/403 handling);
   - a bot over raw Bot API long polling (`/start <concelho>`, `/subscrever`,
     `/listar`, `/remover`, `/avisos`, `/parar`, `/ajuda`);
   - a "Receber alertas no Telegram" deep-link button on the site.
3b. ~~**Extra (custom) alerts**~~ ✅: the owner's own thresholds on IPMA's
   hourly forecast, per concelho, on the site and in Telegram (`/extra`).
   See "Extra alerts" below.
4. **Deploy**: homelab-k3s `apps/base/alertas` + `apps/staging/alertas`
   (cloudflared, SOPS secret for the bot token, a PVC at `/data`,
   `replicas: 1`, `strategy: Recreate`), domain `alertas.nuneslopes.org`.

## Extra alerts (built 2026-11-06)

- **Thresholds (owner only):** humidade ≤40/30/20 % (yellow/orange/red), on
  **hourly** relative humidity (`hR`). Defaults in `forecast.DefaultRules`;
  `RULES_FILE` (JSON) overrides them, e.g. from a ConfigMap; `humidade` is
  the only accepted measure. Calor (≥35/38/40 °C) and frio (≤7/4/0, at
  first 10/5/0 °C) existed until 2026-11-09, when they were removed because
  they duplicated and contradicted IPMA's Tempo Quente / Tempo Frio.
- **Data:** `GET api.ipma.pt/public-data/forecast/aggregate/{globalIdLocal}.json`
  (UNDOCUMENTED, outside `open-data`). 105 rows: hourly (idPeriodo 1, ~71 h),
  3-hourly (3) and daily (24). Only hourly rows are used (daily tMin/tMax
  equal the hourly min/max on the same days, checked 2026-11-06). Strings
  for numbers; -99 = missing. `dataPrev` has no offset: same unverified UTC
  assumption as the warnings (`ipma.FeedLocation`).
- **Locations:** `internal/forecast/locations_data.go`, generated once from
  `public-data/forecast/locations.json` (scratchpad `scripts/mkloc.py`):
  name match first. Every mainland concelho has its own point: 278
  concelhos → 278 points. (The island rows, some of which borrowed the
  nearest point on the same island, were dropped on 2026-11-06.)
- **Fetching:** a sweep every `FORECAST_INTERVAL` (3h, min 1h; `off`
  disables) at 1 req/s with ETag/Last-Modified (304 reuses the cached
  points). A failed point keeps its last forecast; 5 failures in a row abort
  the sweep (backoff 1 min, doubling). Notifications and the site update at
  the end of each sweep, so the site shows "a ler as previsões" for ~5 min
  after a start.
- **Alert identity:** concelho | measure | local day. Level = highest
  reached in hours not yet over; value = most extreme; start/end = first and
  last hour at yellow or above. State keeps the **highest level ever sent**
  until the day ends, so wobbles (orange → yellow → orange) stay quiet.
- **Telegram:** like IPMA's warnings, for every subscriber (no `/extra`
  since 2026-11-12). `notify.MatchAlerts` turns each alert into a
  warning-shaped `Matched` (area = the concelho's district, type = rule
  name, text "Valores mínimos previstos: Beja 18 %."), so `Render`, the
  "N novos avisos" header, min levels and links are shared. Per concelho:
  a chat gets it only for concelhos it follows (IPMA's are district-wide).
  `/avisos` and the list after subscribing show both together
  (`notify.Current`). `subscribers.extra` (migration 2) is no longer read.
  Until 2026-11-12: opt-in via `/extra`, with a "não são avisos do IPMA"
  header.
- **Site:** mixed into the warnings list and map, with no separate section
  or "not IPMA" label (the footer credits IPMA). `alertsAsWarnings` in
  logic.js turns concelho alerts into IPMA-shaped warnings: one per
  district, measure and day, at the highest level, start–end spanning the
  concelhos, text "Valores mínimos previstos: Beja 18 %, …" (most extreme
  first). So the period buttons, district filter, level groups and map
  colours treat them like IPMA's. (Until 2026-11-09: a separate "Alertas
  extra" section with a concelho picker.)

## Confirmed API contract

- Endpoint: `GET https://api.ipma.pt/open-data/forecast/warnings/warnings_www.json`
  (confirmed 2026-11-06, public, no auth). Sample saved at
  `testdata/warnings_www.json`.
- The response is a bare JSON array of
  `{idAreaAviso, awarenessTypeName, awarenessLevelID, startTime, endTime, text}`.
- `awarenessLevelID`: green | yellow | orange | red. Every area × type has a
  green placeholder with empty text, which we filter out.
- There are 25 areas (18 districts + MCN/MCS/MRM/MPS + AOC/ACE/AOR) and 8 types.
  The app keeps only the 18 districts (`ipma.convert` drops the rest).
- The feed includes future windows (about 3 days ahead).
- **Timezone of startTime/endTime: UNVERIFIED.** The strings have no offset;
  we assume UTC (`ipma.FeedLocation`) because IPMA's forecast pages say they use
  UTC. In winter Lisbon = UTC, so this can't be told apart until summer time.
  Check a warning against ipma.pt between April and October (mainland is
  UTC+1 then), or now with an Azores warning (UTC-1).
- Area names: `api.ipma.pt/open-data/distrits-islands.json` has `idAreaAviso`
  for most areas. MCN and MRM aren't in it and are named after IPMA's site.

## Decisions log

- 2026-11-06: **Telegram bot** is the only notification channel (user's
  choice over email/web push). Subscriptions are **per concelho** (user's
  requirement), mapped to IPMA areas, because IPMA issues nothing finer.
- 2026-11-06: a background poller + in-memory snapshot instead of fogos's
  request-driven cache + singleflight. One IPMA call per interval, whatever the
  traffic, and the notifier will need the poller anyway.
- 2026-11-06: Pico CSS **blue** theme (there's no `pico.azure.min.css` file;
  azure is the default theme), vendored like fogos's red.
- 2026-11-06: `index.html` is served `no-cache` and other assets `immutable`.
  fogos serves index.html immutable too, which means returning visitors can
  keep an old index.html (and old `?v=` links) for up to a year.
- 2026-11-06: weekday names in `formatWindow` are a fixed table, because the
  pt-PT short weekday differs between ICU builds (Node gives "sexta", browsers
  "sex.").
- 2026-11-06: the period buttons' selected state is styled from `aria-pressed`;
  Pico's `.outline` didn't apply inside `[role=group]` at desktop width.
- 2026-11-06: map source is **Natural Earth admin-1 10m** (public domain,
  v5.1.2), not DGT CAOP: it already has the 18 districts + Azores + Madeira at
  ~4,500 points, so no simplification (and no shared-border gaps) is needed.
  The Azores are split into IPMA's groups by longitude (< -30 Ocidental,
  > -26 Oriental). The Selvagens are dropped.
- 2026-11-06: Madeira island is one map shape for MCN+MCS+MRM (no boundary
  data exists for those zones); the filter offers "Ilha da Madeira (todas as
  zonas)" for it. The area filter value is a space-separated list of codes.
- 2026-11-06: the map border colour is its own variable (`--map-border`),
  resolved on `:root`: Pico redefines `--pico-background-color` on every
  `[role=button]`, which turned the borders blue.
- 2026-11-06: concelho list from GeoAPI.pt (`/distritos/municipios`, built on
  DGT CAOP): 308 rows, INE codes, district or island. The INE prefix decides
  the area (01–18 districts, 31 Madeira, 32 Porto Santo, 41–49 Azores
  islands). Names fixed: "-a-velha" style casing, "Das/Dos", "Lagoa
  (açores)" → Lagoa, "Calheta de São Jorge" → Calheta. Shared names (Calheta,
  Lagoa) get the island/district in id and label.
- 2026-11-06: Madeira concelhos map to their coast(s) + MRM. Machico gets
  both coasts (Porto da Cruz is on the north coast).
- 2026-11-06: **Go 1.26** (user's decision), so `modernc.org/sqlite` can be
  kept current (v1.61.1 needs Go 1.26). fogos stays on 1.25 for now. Docker
  build image: `golang:1.26-alpine`.
- 2026-11-06: warning identity = area | type | start time. Notify on new keys
  and on level increases only. State is saved after sending
  (at-least-once). Entries are kept until the warning's end time, even if
  IPMA drops it early.
- 2026-11-06: no special "silent first run" (removed at the user's request).
  A brand-new DB has no subscribers, so nothing is sent anyway, and someone
  who subscribed before the first successful poll still gets notified.
- 2026-11-06: one Telegram message per chat per poll (all new warnings
  together), split at ~3800 chars. Paced at 25 msg/s, 429 → wait
  retry_after, 403/"chat not found" → delete the chat.
- 2026-11-06: new subscriptions default to Amarelo+, with buttons to change.
  Plain text = concelho search in private chats only (not groups).
- 2026-11-06: the mock's relative times resolve against server start, not
  each poll; otherwise every poll looked like new warnings.
- 2026-11-06: extra alerts on **Telegram + website** (the owner switched back
  from Telegram-only after weighing the IPMA load: ~2,400 small requests a
  day, mostly 304s, is negligible). Thresholds 35/38/40 °C, 10/5/0 °C,
  40/30/20 %. Hourly data only, 3 days. Requests go at 1/s in a ~5-min
  sweep (not spread over 3h) so each sweep notifies once.
- 2026-11-06: the CI workflow runs `make test` before publishing the image
  (fogos publishes without testing).
- 2026-11-06: frio thresholds lowered from 10/5/0 to **7/4/0 °C** (owner's
  decision): 10 °C would alert almost every winter night.
- 2026-11-06: the map shows only the mainland by default; the Açores and
  Madeira insets appear only when one of their areas is selected (owner's
  request, for small screens). Done client-side so `map.svg` (and `mkmap`)
  stay as they are; the map hint tells users the islands are in the menu.
  (Superseded the same day: the islands were removed, see below.)
- 2026-11-06: the site lists extra alerts only for one concelho the visitor
  picks (owner's request); the country-wide list was too long to be useful.
  Replaces the area-based filter (`filterAlertsByArea` removed). Alternatives
  turned down: show them only with a district selected, or drop them from
  the site.
- 2026-11-06: **Madeira and the Azores removed; the app covers mainland
  Portugal only** (owner's decision). IPMA's feed still carries island
  areas: `ipma.convert` drops any area not in `ipma.Areas`, quietly (they
  arrive every poll). `Region` and per-area time zones are gone; all times
  are Lisbon time (`ipma.TimeZone`, `TIME_ZONE` in logic.js). Kept on
  purpose: `Concelho.Areas` stays a list and the area filter still accepts
  several codes (generic, cheap). Lagoa (Faro)'s id became `lagoa` (no
  other Lagoa left); not deployed yet, so no saved subscriptions or links
  break. Stale island subscriptions, should any exist, are already ignored
  by the notifier and removable via `/listar`, so no store migration. Old
  `reg:…` buttons in chats open the district list. Old `?area=AOR` links
  and saved filters fall back to all districts.
- 2026-11-09: **heat and cold extra alerts removed; low humidity mixed
  into the site's warning list** (owner's decision). Checked first: IPMA's
  Tempo Quente / Tempo Frio criteria (ipma.pt criteria page) use
  per-district thresholds (heat yellow from 31 °C in Aveiro/Guarda/Leiria to
  38 °C in Santarém; cold red from < -1 °C in Lisboa to < -10 °C in
  Bragança) and ≥ 48 h duration, so the owner's flat 35/38/40 and 7/4/0
  would often disagree (e.g. Évora 40 °C: ours red, IPMA yellow; Bragança
  0 °C: ours red, IPMA nothing). IPMA has no humidity warning, so no
  overlap there. Site: no "não são avisos do IPMA" label any more (the
  footer credits IPMA); CLAUDE.md updated. Telegram `/extra` messages keep
  the note. Grouped per district (like IPMA) rather than per concelho, so a
  dry summer day can't flood the list. Measures `calor`/`frio` and
  `Point.Temp` deleted, so RULES_FILE can't bring them back.
- 2026-11-12: **the site's alerts are treated exactly like IPMA's warnings
  in Telegram too** (owner's decision): `/extra`, its opt-in and the "não
  são avisos do IPMA" note are gone; every subscriber gets low-humidity
  alerts for their concelhos in the warning format. Texts that can cover
  both must not attribute them to IPMA ("N novos avisos", no longer "N
  novos avisos do IPMA"; the site's subscribe card now says "quando houver
  um aviso novo ou agravado"). CLAUDE.md updated. Kept per concelho rather
  than per district (the data is per concelho; alerting Beja because
  Mértola is dry would be noise). No migration: `subscribers.extra` stays
  but is unused; old `ext:` buttons open `/listar`.
- 2026-11-13: the site's Telegram card (concelho box with deep link,
  hints, privacy note) replaced by one "Subscrever (Telegram)" button right
  under the title (owner's request: too big, wrong place, too many
  elements). It opens `t.me/<bot>`; the bot asks for the concelho. The
  `?start=<concelho>` deep link still works in the bot but the site no
  longer builds it. The privacy note lives on in the bot's help.

## Done

- [x] Site: Telegram card replaced by a "Subscrever (Telegram)" button under the title (hidden without a bot); `concelhoKey` and the concelho datalist removed
- [x] `/extra` removed: low-humidity alerts go to every subscriber in the warning format (`MatchAlerts` → `Matched`, `notify.Current` for /avisos), store opt-in functions and disclaimer removed, docs + CLAUDE.md, E2E against a fake Bot API
- [x] Extra alerts: low humidity only (heat/cold removed), mixed into the site's warning list and map per district and day (`alertsAsWarnings`), separate section and picker removed, forecast mock dries Beja/Évora/Faro/Setúbal/Santarém, docs + CLAUDE.md rule updated, 24 JS tests
- [x] Extra alerts on the site only for a chosen concelho (superseded 2026-11-09) (search box in the section, shared `<datalist>` with the subscribe card), 27 JS tests
- [x] Madeira and the Azores removed: 18 areas, 278 concelhos and forecast points, feed filter, `Region`/per-area timezones gone (Lisbon time everywhere), bot menu straight to districts, mainland-only `map.svg` (306×600, regenerated with `tools/mkmap`), docs. Replaces the earlier one-frame-at-a-time map view.

- [x] Phase 3b: extra alerts. `internal/forecast` (rules, Evaluate, Diff, ETag client, sweeping poller, mock), store migration 2, notifier `ProcessAlerts` (shares a send lock with warnings), bot `/extra`, `/api/alerts`, site section
- [x] Tests: forecast (rules, decode, evaluate incl. Azores days, diff, 304s, sweep failure/abort, mock), store (extra, alert state, v1→v2 upgrade), notify, bot flows, handler, 6 new JS tests (26 total)
- [x] E2E (scratchpad `scripts/e2e-extra.sh`, fake Bot API + mock): opt-in shows current alerts with disclaimer, restart repeats nothing, token never logged

- [x] Phase 3: concelho table (308, from GeoAPI.pt/CAOP, names fixed), SQLite store, Diff, notifier, bot, site card, `?area=` links
- [x] Tests for all of it (store on temp DBs, bot + notifier with fake Telegram APIs), all passing with `-race`
- [x] End-to-end run against a fake Bot API (14/14 checks: deep link, level buttons, new + escalated notifications, no duplicates after restart, /parar)

- [x] Phase 2: `tools/mkmap` (Natural Earth → `web/map.svg`, 53 KB, 23 shapes), map colouring, click/keyboard filter, legend, `make map`
- [x] Map test: every IPMA area on exactly one shape, no unknown areas

- [x] Repo scaffold, Makefile (`run`, `run-mock`, `build`, `test`), `.env.example`
- [x] `internal/ipma`: client, feed decoder (bad rows skipped), 25 areas, mock with relative times
- [x] `internal/warnings`: poller with backoff, atomic snapshot, `Relevant` filter
- [x] `internal/handler`: `/api/warnings`, `/api/areas`, `/healthz`, static SPA, security headers
- [x] SPA list: level groups, area filter, period selector, Azores local time, saved preferences
- [x] Tests: Go (client, mock, poller, handlers) + Node (18 logic tests)
- [x] Dockerfile (distroless, 15.6 MB), GHCR workflow, LICENSE

## Next up

0. Watch the first real sweeps: log line "forecast: N extra alerts from 278
   locations", and how many 304s IPMA gives (ETag behaviour unverified: the
   file's Last-Modified changed between two fetches with identical content).

1. Try the bot for real: create a bot with @BotFather, run
   `TELEGRAM_BOT_TOKEN=… make run-mock`, subscribe, edit testdata/mock.json.
2. Phase 4: homelab-k3s manifests (`apps/base/alertas`, `apps/staging/alertas`):
   1 replica, `strategy: Recreate`, PVC at /data, SOPS secret with the token,
   `PUBLIC_URL=https://alertas.nuneslopes.org`, cloudflared tunnel.
3. Optional: nightly SQLite backup; "aviso terminou" messages; quiet hours.

## Session log

### 2026-11-06
- Did: analysed fogos and wrote the plan; built Phase 1 end to end; verified
  with the mock and the live feed (36 warnings: 28 yellow, 8 orange), headless
  Chrome screenshots (desktop + mobile), and a Docker build + run.
- Phase 2 (same day): map generated and wired up; verified with screenshots
  and a CDP click test (click filters, second click clears, Enter works,
  Madeira selects all three zones).
- Phase 3 (same day): concelhos, store, diff, notifier, bot, site card.
  Verified with unit tests, an end-to-end script against a fake Bot API
  (scratchpad `faketg.mjs`), a CDP test of the site card, and the Docker image
  in bot mode against the live IPMA feed.
- Gotchas: `pkill -f <pattern>` / `pgrep -f` also match the shell running the
  command; use `pgrep -x <name>`. Local `docker build` fails with the default config
  (`docker-credential-secretservice` missing); `DOCKER_CONFIG=<empty dir>`
  works around it.
- Extra alerts (same day): forecast endpoint probed (hourly rows match the
  daily min/max), concelho → forecast point table generated, `internal/forecast`
  built, wired into store/notify/bot/site. Verified with unit tests (-race),
  26 JS tests, screenshots (desktop + mobile filtered to Beja) and an E2E run
  against the fake Bot API. Dead-end: the fake API logs only the method for
  setMyCommands, so the menu's contents aren't checked end-to-end (the
  Commands map is).
- Frio thresholds changed to 7/4/0 °C (`forecast.DefaultRules`, tests,
  README, .env.example).
- Map view (same day): small screens showed the mainland at ~a third of the
  map's width. Now only the selected area's frame is shown (mainland by
  default), height capped at 70vh. Verified with headless screenshots
  (375x800, 1366x800) and a CDP script (dropdown, clicks, clearing the filter
  returns to the mainland; no console errors).
- Extra alerts per concelho (same day): the section now needs a concelho
  before it lists anything. Verified with a CDP script (prompt on first
  visit, partial names show nothing, case/space-insensitive match, period
  buttons, remembered after reload, area menu has no effect, clearing
  resets) and the subscribe card against a local fake Bot API (308 names in
  the shared list, deep link and hint still right). No console errors.
- Islands removed (same day): ipma (areas, concelhos, feed filter),
  forecast (locations, Lisbon days), notify (always "distrito de", no
  "hora dos Açores"), bot (district menu), frontend (flat area menu, no
  map frames, Lisbon time), `tools/mkmap` + regenerated `map.svg` (the old
  generator was first checked to reproduce the committed map byte for byte
  from Natural Earth v5.1.2), mock data, tests, docs.

### 2026-11-09
- Checked the extra alerts against IPMA's Tempo Quente / Tempo Frio
  criteria (see Decisions log): heat and cold overlapped and clashed, so
  they were removed; low humidity now sits in the main list and map, one
  card per district and day. Verified with `go test -race`, 24 JS tests and
  a headless-Chrome run of the mock (humidity cards in the level groups
  next to IPMA's, map coloured, no separate section or "não são" text, no
  console errors).
- Dead-end: one bulk edit script failed half-way on a non-unique emoji
  match in bot.go; fixed by replacing that emoji everywhere in the file.
- Site polish (same branch): name is now "Alertas Meteorológicos" (title +
  header); map legend and the hint under the map removed; "Em caso de
  emergência ligue 112" removed from the footer and the bot's help (which
  now opens with "Alertas Meteorológicos no Telegram");
  the area menu's first option reads "Portugal".

### 2026-11-12
- Telegram texts: wrote a local review sheet for the owner
  (`implementation-docs/bot-texts.md`, git-ignored): every user-visible
  text, where it is, current wording, a column for the new one. Waiting
  for the owner's wording; then apply and update the tests.
- Removed `/extra` (see Decisions log). Verified with `go test -race`, the
  JS tests, and an end-to-end run: mock server + a fake Bot API that sends
  "/start beja" and logs every message. The subscriber got "4 novos avisos"
  with Beja's humidity alerts in the warning format, no disclaimer; the
  token never appeared in the log.
- Owner's first text edits applied (B1 title without "no Telegram.", B2
  without the Sintra example, C1 "Escolha o distrito:", C5 "Escreva mais
  letras do nome completo"). The owner edits the "Current text" column of
  bot-texts.md directly; `bot-texts.orig.md` is the baseline to diff against
  (refresh it after applying each round).
- Merged as PR #3.

### 2026-11-13
- Subscribe card → one button under the title. Dead-end worth knowing:
  Pico gives every `nav li` a zero-width `::before` (float trick) and nav
  buttons negative margins; in a vertical title+button stack they added an
  empty line and pulled the button up. Fixed in styles.css
  (`header .brand::before { content: none }`, margin reset). Verified with
  headless screenshots (desktop, 390 px phone) and a CDP measurement.
