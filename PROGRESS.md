# PROGRESS.md — alertas

_Last updated: 2026-12-10_

## Current state

**Live** at <https://alertas.nuneslopes.org> with the production bot
@alertas_nuneslopes_bot, running **v0.1.1** (tagged 2026-12-03) since
2026-12-03 (homelab-k3s PR #99: `apps/base/alertas`,
`apps/staging/alertas`). Phases 1–4 are done.
**Mainland Portugal only**: Madeira and the Azores were removed on
2026-11-06 (see Decisions log). The server polls the IPMA warnings feed every 5 minutes, drops warnings
for areas outside the 18 districts, keeps
the latest non-green, not-yet-ended warnings in memory and serves them at
`/api/warnings`. The SPA lists them grouped by level (Vermelho → Laranja →
Amarelo), with an area filter and a period selector (Agora / Próximas 24h /
3 dias). Beside the list (above it on mobile) an SVG map colours each
district by the highest level in the selected period; clicking
a shape filters the list. With `TELEGRAM_BOT_TOKEN` set, a Telegram bot takes subscriptions per
concelho (the site's "Subscrever (Telegram)" button opens the bot; name search, menus or a `?start=<concelho>` deep link), and the notifier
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
builds and runs. The code is on GitHub (`rodolfonuneslopes/alertas`,
initial commit 8f8894d), made public in December 2026.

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
   - a "Receber alertas no Telegram" deep-link card on the site (since
     2026-11-13 a "Subscrever (Telegram)" button that opens the bot).
3b. ~~**Extra (custom) alerts**~~ ✅: the owner's own thresholds on IPMA's
   hourly forecast, per concelho, on the site and in Telegram (opt-in via
   `/extra` until 2026-11-12; now sent to every subscriber). See "Extra
   alerts" below.
4. ~~**Deploy**~~ ✅ (2026-12-03) to the owner's Kubernetes cluster (manifests live in a
   separate, private repo): `replicas: 1`, `strategy: Recreate`, a PVC at
   `/data`, the bot token in an encrypted secret, public access through a
   tunnel.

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
- 2026-11-13: ~~the site and `/avisos` show only what is in force now~~
  **Reverted 2026-11-16** (owner: removing "Próximas 24h" / "3 dias" was a
  mistake). It had removed the period buttons and filtered the site and
  `/avisos` to start ≤ now < end, which, with notifications sent only on
  issue, meant a new subscriber never heard of a warning issued before
  they subscribed until it started (found in the real-data run: Beja's
  Agitação Marítima, issued Monday for Wednesday).
- 2026-11-16: **period buttons back, discreet** (Agora / Próximas 24h / 3
  dias, default Agora, remembered; `filterByWindow` restored). Styled as
  grey text with the chosen one in a thin outlined pill, not Pico's filled
  blue group. **New subscribers and `/avisos` get everything not ended**
  (in force and upcoming; `notify.Current` keeps end > now): each time line
  says which ("Em vigor até…", "Amanhã (…)…"). Headings "Avisos em vigor e
  previstos[ para os seus concelhos]"; menu "/avisos — Avisos em vigor e
  previstos para os seus concelhos".
- 2026-11-13: **old alert messages are cleaned up** (owner: the chat keeps
  stale alerts; chose "delete, or edit if too old"). Migration 3 adds
  `sent_messages` + `sent_items` (kind warning/alert, key, label, end,
  replaced). A message is done when every item has ended or a newer
  message to that chat carries the same item (escalation, or /avisos
  repeating it: also tracked). Ends follow the source (`ExtendSent` from
  every snapshot, never earlier), so an extension keeps the message; an
  early cancellation by IPMA waits for the original end. The cleanup runs
  after each warnings poll: delete if sent < 47 h ago (Telegram allows
  48 h), else edit to "✅ Terminado · Aviso amarelo · Vento / Distrito de
  Lisboa (Sintra), sex 06" ("🔁 Atualizado (ver mensagem mais recente)" if
  replaced). One try per message; a transient error (network/429/5xx)
  stops the pass until the next poll (no retry storm); other refusals are
  logged and forgotten; "message not found" (user deleted it) is fine; 403
  removes the chat. Bundled messages ("N novos avisos") go only when all
  their items are done. Not cleaned: messages sent before this deploy,
  "Sem avisos" replies, the user's own commands; after /parar the
  tracking is dropped with the chat (cascade). Assumes bots may edit their
  own messages at any age (true for private chats as far as known; to
  confirm with the real bot).
- 2026-12-02: **repository made public** (owner's decision, to use
  GitHub's free features). History checked first: no tokens, `.env`, DBs
  or private IPs in any commit, branch or PR ref. Kept as they are: the
  author email in early commits (rewriting merged history isn't worth it),
  PROGRESS.md and CLAUDE.md (the session protocol needs them; deploy
  details made generic). Reports go through GitHub's private
  vulnerability reporting (SECURITY.md), so no email is published.
- 2026-12-02: CI (`ci.yml`) on pushes to main and PRs: gofmt check,
  `go vet`, `go test -race`, JS tests. Dependabot monthly for gomod and
  GitHub Actions only: no docker ecosystem, because it would propose new
  `golang:1.x` build images, i.e. Go bumps, which need the owner's OK.
- 2026-12-02: IPMA responses are capped at 4 MB (`ipma.MaxResponseBytes`;
  the feeds are ~40 KB), like the Telegram client. A bigger body is cut
  and fails to decode. User-Agent now says `alertas/0.1` (was `1.0`).

## Done

- [x] Live check 2026-12-10 + fixes: site icon (`icon.svg`, no more /favicon.ico 404s), test that every file index.html links to is served, README (live URL and bot, screenshot, how it works, prerequisites, Deployment section, image size)
- [x] Phase 4: deployed 2026-12-03 (v0.1.1, homelab-k3s PR #99), ghcr.io package public

- [x] Public-release prep: README (status, map wording, known limitations, contributing, credits incl. DGT/INE/GeoAPI.pt, copyright), SECURITY.md, CI workflow, Dependabot, IPMA body cap + test, PROGRESS.md cleanup

- [x] Light/dark: follows the device, ☀️/🌙 toggle top right remembered per browser (`theme.js`); fixes the dark-map-on-white-page bug
- [x] District menu below the map (was in the header); first option reads "Escolha o distrito" (shows all districts)
- [x] ~~In force now only: period buttons removed~~ (reverted 2026-11-16: period buttons back, `/avisos` shows in force + upcoming)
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

1. Bot profile (owner, in @BotFather): the bot exists but its public
   page (t.me/alertas_nuneslopes_bot) shows the display name "Alertas"
   and Telegram's default "You can contact…" text. Set the name
   ("Alertas Meteorológicos"), description, about text and picture.
2. Repo homepage field: `gh repo edit --homepage https://alertas.nuneslopes.org`.
3. Optional: nightly SQLite backup (the PVC is local-path on one node);
   quiet hours.
4. April–October: check one warning's times against ipma.pt to settle
   the feed's time zone (`ipma.FeedLocation`, see the API contract). ("Aviso terminou": done
   as the message clean-up, silently.)

## Session log

Paths under "scratchpad" and `implementation-docs/` below were local
working files and are not in the repository.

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
- Button change committed and opened as PR #4 (`subscribe-button`).
- In force now only (branch `active-only`, from `subscribe-button`): see
  Decisions log. Verified with `go test -race`, 21 JS tests and a mock
  screenshot (6 of the mock's 10 warnings in force, Beja's humidity card,
  no period buttons; "Sem avisos em vigor em Bragança." when empty).
- District menu moved from the header to right below the map (owner's
  request), as wide as the map. If the map fails to load, only the map is
  hidden now (it used to hide the whole map panel, which would take the
  menu with it). Checked with desktop/phone screenshots and ?area=BJA.
- Subscribe button is now Pico's grey `secondary outline` (the blue looked
  odd once the period buttons, the only other blue, were gone).
- Found while checking dark mode: `<html data-theme="auto">` disables
  Pico v2's automatic dark theme (Pico only follows the system when the
  attribute is absent; "auto" was Pico v1). In dark mode the page stays
  light but styles.css darkens the map's "no warning" green: dark map on a
  white page. Present since the first commit (copied from fogos, which has
  it too). Fixed (owner chose "follow the device" plus a toggle): the
  attribute is gone, and `theme.js` (classic script in <head>, so it runs
  before the first paint; the CSP forbids inline scripts) applies a saved
  choice as data-theme=light|dark. A ☀️/🌙 button top right switches and
  saves it in localStorage; without a saved choice the page follows the
  device. Same file in fogos. Checked over CDP with emulated light/dark:
  default, click, persistence across reloads; screenshots both themes.
- Map "no warning" green is now the dark #355e38 in both themes. The pale
  #b9dcb3 was the light-mode value all along; the owner had been seeing
  the dark-mode green on a light page because of the data-theme bug, and
  preferred it.
- Subscribe button made prominent (owner chose Telegram blue + logo over
  solid dark/green/bigger outline): filled #0E7CB5, i.e. Telegram's #2AABEE
  deepened just enough for white text to pass WCAG AA (4.6:1; the original
  is 2.6:1), hover #0C6999, generic paper-plane SVG (fill: currentColor).
- Heading above the list: "Todo o país", or the chosen district's name.
- Telegram messages no longer link to the site (owner's decision): "Ver no
  mapa" at the end of every alert and "Mapa e lista de alertas" in the help
  are gone. They didn't show as links in dev anyway (Telegram drops links
  to private IPs like 192.168.x.x), and a link to a page showing only what
  is in force now was confusing for warnings issued ahead of time.
  `PUBLIC_URL` existed only for those links, so it's removed (config, env
  example, compose, README); a leftover value in a .env is ignored.
- Telegram's time line is now labelled and relative (owner asked whether
  the hours were clear: they were there, but unlabelled, as "sex 06" and
  easy to mix up with Telegram's own send time): "🕒 Hoje, das 15:00 às
  18:00", "🕒 Amanhã (sáb 07), das …", "🕒 Hoje às 22:00 até amanhã às
  06:00", "🕒 Em vigor até às 18:00" (already started; always the case in
  `/avisos`), "🕒 Dom 08, das …" further ahead. Days are Lisbon's days;
  "à/da 01:00" is singular. `FormatWarning`/`Render` take `now`; the
  notifier has an injectable clock. The site keeps "sex 06, 15:00–18:00"
  (it only shows what is in force, under a heading).
- Old alert messages are cleaned up (see the decisions log): deleted when
  everything in them has ended or was replaced, shortened to "✅
  Terminado" past 48 h. `SendMessage` now returns the message id;
  `DeleteMessage`, `IsMessageGone`, `IsTransient` added to the client;
  `Render` returns `[]Message{Text, Items}`; review sheet section J.
- Tested the clean-up on the phone (test bot, mock warnings for Castelo
  Branco; note CBO is Castelo Branco, CBR is Coimbra): a warning that
  ended was deleted at the next poll, and an escalation deleted the older
  message in the same poll. The 48 h "✅ Terminado" edit is only
  unit-tested.

### 2026-11-16

- Real-data run started by the owner (`DB_PATH=alertas-real.db make run`,
  test bot). At 14:59 IPMA had 21 warnings, none in force yet (mostly
  Agitação Marítima, rain from 18:00). It showed the gap above: Beja's
  warning, issued before subscribing and starting Wednesday, would never
  reach a new subscriber. Owner: the 13 Nov removal of the periods was a
  mistake; bring back Agora / Próximas 24h / 3 dias, discreetly, and show
  new subscribers everything. Done (see decisions); screenshots checked in
  light/dark, desktop/phone. The running real-data instance still has the
  old code: restart it to see the buttons.
- District dropdown: its first option reads "Escolha o distrito" when
  closed and "Todo o país" in the open list (owner). A native <select>
  can't label one option two ways, so app.js switches the text on
  pointerdown/focus/keydown and restores it on change/blur. Checked in
  headless Chrome over CDP (open, choose, reopen, back to all, keyboard
  focus, blur). Known quirk: on desktop, closing the menu by clicking
  outside it keeps focus on the select, so it reads "Todo o país" until
  focus moves elsewhere.
- Period buttons coloured (owner): each shows a dot in the highest level
  that period would list (for the chosen district, else the whole
  country), the map's dark green when it would list nothing; the chosen
  period's outline takes the same colour. `highestLevel`/`periodLevels`
  in logic.js (tested); aria-label/title say "nível mais alto …" / "sem
  avisos". Owner chose highest (not most common or average), green for
  none, and following the dropdown. In dark mode the "none" dot uses a
  lighter #5a9e5e (5.5:1 on Pico's dark background; the map's #355e38 is
  2.4:1); the map keeps its green. Checked all four device × toggle cases
  over CDP.
- Map tap brings the district's warnings into view (owner: on a phone the
  list is below the map, so a tap seemed to only highlight the district).
  `selectShape` → `showList()`: scrolls the list heading to the top when it
  isn't already in the upper half of the screen (so desktop, list beside
  the map, doesn't move); only when selecting, not when a second tap
  clears; instant with prefers-reduced-motion. Checked with real clicks
  over CDP at 390×844 (scrolled to the page end: Leiria's heading and card
  fully visible) and 1280×900 (no scroll). The dropdown doesn't scroll:
  the list starts right under it.
- Committed on `site-and-telegram-polish` (renamed from `active-only`:
  the in-force-only change it was named after was reverted) and opened a
  PR to main. It sits on top of PR #4 (subscribe button), so merge #4
  first, or merge this one, which includes #4's commit.
- STOP POINT: next phase. Merge the PRs, then the production bot
  (@BotFather; token only in the cluster's SOPS secret) and Phase 4.

### 2026-12-02

- Reviewed the repo for going public (code, docs, full git history incl.
  PR refs): nothing secret; list of polish items agreed with the owner and
  done on branch `public-release-prep` (see the Done list and the
  decisions log). Found PROGRESS.md behind: v0.1.0 had already been tagged
  and published on 2026-11-17; reconciled.
- GitHub side done: topics added, "delete head branches on merge" on.
  PR #6 opened; its CI run passed.
- PR #6 merged; the owner deleted the 5 merged branches. Then, at the
  owner's go-ahead: repo made **public**; secret scanning + push
  protection, Dependabot alerts + security updates and private
  vulnerability reporting on; ruleset "main" (no deletion, no force push,
  PR required with 0 approvals, CI check `test` required). Verified via
  the API.
- Dependabot opened PR #7 at once (modernc.org/sqlite 1.61.1 → 1.63.0):
  checked, it leaves the `go` line at 1.26.0.
- Still the owner's: make the ghcr.io package public (package settings
  page only; no `gh` command for it), if the cluster pulls anonymously.

### 2026-12-10

- Reconciled: PROGRESS.md said deployment was next; the site has been
  live since 2026-12-03 (v0.1.1, homelab-k3s PR #99, deployed by another
  agent from a brief in the owner's sandbox).
- Checked the live site from outside: every route answers; security
  headers, HTTP→HTTPS redirect, brotli, immutable assets all in place;
  `/api/config` names the bot. IPMA's feed had only Azores warnings, so
  the empty mainland list was right. The one humidity alert (Pampilhosa
  da Serra, 39.7 % on the 10th, 35.6 % on the 11th, hours 11–13 and
  11–14) matched IPMA's aggregate file for 1061200 exactly. Warnings 4
  min old, forecast sweep under 2 h old: both pollers running.
- Headless Chrome over CDP (the Chrome extension wasn't connected):
  desktop 1366×900 and phone 390×844, light and dark, no horizontal
  overflow, period buttons, map click → "Coimbra". Only problem:
  /favicon.ico 404 on every visit. Fixed with `icon.svg` + a test.
- Not checked: the Telegram side end to end (needs the token or a phone).
- Changes on branch `site-live-docs`, uncommitted, for the owner to review.
