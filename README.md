# ⚠️ alertas

[![License: Apache 2.0](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)

A lightweight single-page app that shows the **IPMA weather warnings currently
issued for mainland Portugal** (Madeira and the Azores are not covered),
backed by the public
[IPMA open-data API](https://api.ipma.pt).

Sibling of [fogos](https://github.com/rodolfonuneslopes/fogos), built the same
way: one Go binary that serves an embedded vanilla-JS SPA and talks to the
upstream API on the browser's behalf.

> **Status:** v0.1.0. The list, map, Telegram subscriptions and low-humidity
> alerts work. See [PROGRESS.md](PROGRESS.md) for what's next.

## Features

- **Grouped by level**: Vermelho → Laranja → Amarelo, in collapsible groups that keep their open/closed state across refreshes.
- **Period**: Agora (in force now, the default), Próximas 24h, or 3 dias (everything IPMA has issued, up to about 3 days ahead), remembered in the browser. The list and the map follow it; a warning disappears once it ends. Each button has a dot in the highest level that period would show (green: none).
- **Light and dark**: follows the device's setting; the ☀️/🌙 button (top right) switches and is remembered in the browser.
- **Map**: the 18 mainland districts, coloured by the highest warning level in the chosen period. Click (or Tab + Enter) a district to filter the list; click it again to clear.
- **Area filter**: the 18 districts. Times are shown in Lisbon time.
- **Telegram alerts per concelho**: subscribe to one or more concelhos with a minimum level (Amarelo+, Laranja+ or only Vermelho) and get a message when a warning is issued or escalated for it. Once a warning ends (or a newer message replaces it), the bot deletes its message, so the chat doesn't fill up with stale ones; past Telegram's 48-hour limit it shortens it to "✅ Terminado" instead. See [Telegram subscriptions](#telegram-subscriptions).
- **Low-humidity alerts**: the site's own thresholds, applied to IPMA's hourly forecast for every concelho (IPMA has no humidity warning). Treated exactly like IPMA's warnings: listed and mapped together on the site (one card per district and day), and sent to Telegram subscribers in the same format. See [Extra alerts](#extra-alerts).
- **Good API citizenship**: a background poller fetches the feed every 5 minutes, whatever the traffic. Page views never reach IPMA.
- **Mock mode**: `IPMA_MOCK=true` serves `testdata/mock.json`, re-read on every poll and with relative times (`"now+3h"`).
- **Hardened by default**: CSP, `X-Frame-Options`, `Referrer-Policy`, `Permissions-Policy`, HSTS, and server timeouts.
- **Minimal footprint**: a static binary in a distroless, non-root image (about 16 MB).

## The map

`internal/handler/web/map.svg` is generated once by `tools/mkmap` from [Natural Earth](https://www.naturalearthdata.com/) admin-1 boundaries (public domain) and committed. It shows mainland Portugal only; each district is a `<path data-areas="…">` naming its IPMA warning area. A Go test checks that every warning area is on the map exactly once.

```bash
make map NE_ADMIN1=path/to/ne_10m_admin_1_states_provinces.geojson
```

## Telegram subscriptions

IPMA issues warnings per district, not per concelho. People still pick their **concelho**. Each of the 278 mainland concelhos maps to its district's warning area (`internal/ipma/concelhos.go`, from INE/DGT CAOP data), and the bot says which district that is.

- **Subscribing:** the "Subscrever (Telegram)" button under the site's title opens the bot (`t.me/<bot>`); there you type a concelho's name, or use `/subscrever` for district → concelho menus. A link like `t.me/<bot>?start=<concelho>` still subscribes straight to that concelho.
- **Commands:** `/listar` (see and remove concelhos), `/avisos` (current warnings for your concelhos, low humidity included), `/parar` (delete all your data), `/ajuda`.
- **What triggers a message:** a new warning at or above your level, or a warning escalated to a higher level. Downgrades and text edits don't. Each chat gets one message per poll, listing every new warning. Low-humidity alerts come the same way (see below).
- **Duplicates:** the warnings already notified are stored in SQLite, so a restart doesn't repeat them.
- **Privacy:** only the Telegram chat id and the chosen concelhos are stored. A chat that blocks the bot is removed automatically.

To enable it, create a bot with [@BotFather](https://t.me/BotFather) (`/newbot`) and set `TELEGRAM_BOT_TOKEN`. Without a token the site works as before and the button is hidden. Run **one instance only**: Telegram allows a single `getUpdates` consumer per bot, and SQLite wants a single writer.

## Extra alerts

Besides IPMA's warnings, the site computes its **own alerts** for low relative humidity from IPMA's hourly forecast for each concelho (about 3 days ahead). IPMA issues no humidity warnings. Heat and cold are deliberately not covered: IPMA's Tempo Quente and Tempo Frio warnings handle them, with per-district thresholds and 48-hour persistence.

| Measure | Yellow | Orange | Red |
|---|---|---|---|
| Humidade baixa (relative humidity) | ≤ 40 % | ≤ 30 % | ≤ 20 % |

- **On the site** they appear in the same list and map as IPMA's warnings. Like IPMA's warnings, they are shown per district: one "Humidade baixa" card per district and day, at the highest level among its concelhos, naming each concelho with its lowest forecast value. The footer credits IPMA as the data source.

- **One alert per concelho, measure and local day**, at the highest level reached in hours that haven't passed yet, with the most extreme value and the hours involved.
- **Data:** `api.ipma.pt/public-data/forecast/aggregate/<location>.json`, the file ipma.pt's own pages use. It is **undocumented**: if it changes, the extra alerts stop and IPMA warnings carry on. Each concelho uses its seat's forecast point (`internal/forecast/locations_data.go`).
- **Load on IPMA:** one sweep every `FORECAST_INTERVAL` (3h): 278 requests, one per second, with `If-None-Match` / `If-Modified-Since` so unchanged files come back as `304`. About 2,200 small requests a day. A sweep stops after 5 failures in a row and retries with backoff.
- **Telegram:** every subscriber gets them for the concelhos they follow (an alert is for one concelho, unlike IPMA's district-wide warnings), at or above each subscription's minimum level, in the same format as IPMA's warnings ("Aviso laranja · Humidade baixa"). A message is sent when a concelho first reaches a level on a day, and again only if the level goes up (forecast wobbles stay quiet).
- **Thresholds** live in `forecast.DefaultRules`; `RULES_FILE` overrides them without a release.

## Getting started

```bash
make run        # real IPMA API on :8888
make run-mock   # testdata/mock.json instead of IPMA
make test       # Go + Node tests
```

Or with Docker:

```bash
docker build -t alertas:local .
docker run --rm -p 8888:8888 -v alertas-data:/data alertas:local
```

## Configuration

All configuration is via environment variables; see [.env.example](.env.example).

| Variable | Default | Description |
|---|---|---|
| `LISTEN_ADDR` | `:8888` | Address the server listens on |
| `IPMA_BASE_URL` | `https://api.ipma.pt` | Base URL of the IPMA open-data API |
| `POLL_INTERVAL` | `5m` | How often to fetch the feed (minimum `1m`) |
| `IPMA_MOCK` | `false` | `true` serves `IPMA_MOCK_FILE` instead of calling IPMA |
| `IPMA_MOCK_FILE` | `testdata/mock.json` | Mock feed, in IPMA's format; times may be `now±<duration>` (relative to server start) |
| `TELEGRAM_BOT_TOKEN` | _(unset)_ | Bot token from @BotFather; enables subscriptions |
| `DB_PATH` | `alertas.db` (`/data/alertas.db` in Docker) | SQLite database, used only with a bot token |
| `TELEGRAM_API_URL` | `https://api.telegram.org` | Bot API base URL; override only for tests |
| `FORECAST_INTERVAL` | `3h` | How often to fetch every concelho's forecast for extra alerts (minimum `1h`); `off` disables them |
| `RULES_FILE` | _(empty)_ | JSON file with extra-alert thresholds, overriding the defaults |
| `IPMA_MOCK_FORECAST_FILE` | `testdata/forecast_aggregate.json` | Sample forecast used for every concelho in mock mode |

## API reference

### `GET /api/warnings`

The latest snapshot: warnings that are not green and have not ended yet
(`Cache-Control: public, max-age=60`). Returns `503` with `Retry-After` only
before the first successful poll.

```json
{
  "fetchedAt": "2026-11-06T10:53:27Z",
  "warnings": [
    {
      "areaId": "LRA",
      "areaName": "Leiria",
      "type": "Vento",
      "level": "orange",
      "start": "2026-11-07T18:00:00Z",
      "end": "2026-11-08T00:00:00Z",
      "text": "Rajadas até 130 km/h."
    }
  ]
}
```

### `GET /api/alerts`

The low-humidity alerts, per concelho (the site groups them per district): `{"fetchedAt", "rules": [{measure, name, unit, below, yellow, orange, red}], "alerts": [{concelho, measure, level, day, start, end, value}]}`. `503` until the first forecast sweep finishes (a few minutes after start), `404` when `FORECAST_INTERVAL=off`.

### `GET /api/areas`

The 18 mainland IPMA warning areas, one per district (`id`, `name`). IPMA's warnings for Madeira and the Azores are dropped when the feed is read.

### `GET /api/concelhos`

The 278 mainland concelhos: `id` (slug, used in deep links), `ine`, `name`, `label` (display name), `district`, `areas`.

### `GET /api/config`

`{"telegramBot": "<username>"}`, or an empty string when subscriptions are off.

### `GET /healthz`

Always `200 ok` while the process is up, even if IPMA is unreachable.

## Known limitations

- **Time zone of IPMA's warnings is unverified.** The feed's times carry no
  offset; they are read as UTC, which IPMA's forecast pages use. Lisbon is on
  UTC in winter, so this can only be confirmed during summer time (UTC+1). If
  it turns out wrong, warning times would be off by an hour from April to
  October.
- **The humidity alerts rely on an undocumented IPMA file**
  (`public-data/forecast/aggregate`). If IPMA changes it, those alerts stop;
  IPMA's own warnings are unaffected.
- **Mainland Portugal only.** Madeira and the Azores are deliberately not
  covered.
- **One instance only**, because of Telegram's `getUpdates` and SQLite.

## Contributing and security

Bug reports and suggestions are welcome as
[issues](https://github.com/rodolfonuneslopes/alertas/issues). This is a small
personal project, so please open an issue before starting on a pull request.
To report a security problem, see [SECURITY.md](SECURITY.md).

## License

Copyright 2026 Rodolfo Lopes. Licensed under the
[Apache License 2.0](LICENSE).

- Weather warnings and forecasts: [IPMA](https://www.ipma.pt).
- Map: [Natural Earth](https://www.naturalearthdata.com/) (public domain).
- Concelhos and their districts: [DGT](https://www.dgterritorio.gov.pt/)'s
  CAOP and [INE](https://www.ine.pt/) codes, via [GeoAPI.pt](https://geoapi.pt/).
- Styled with [Pico CSS](https://picocss.com/) (MIT).
