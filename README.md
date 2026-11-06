# ⚠️ alertas

[![License: Apache 2.0](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)

A lightweight single-page app that shows the **IPMA weather warnings currently
issued for Portugal** (mainland, Madeira and the Azores), backed by the public
[IPMA open-data API](https://api.ipma.pt).

Sibling of [fogos](https://github.com/rodolfonuneslopes/fogos), built the same
way: one Go binary that serves an embedded vanilla-JS SPA and talks to the
upstream API on the browser's behalf.

> **Status:** the list, map and Telegram subscriptions work. Deployment to the
> homelab cluster is next; see [PROGRESS.md](PROGRESS.md).

## Features

- **Grouped by level**: Vermelho → Laranja → Amarelo, in collapsible groups that keep their open/closed state across refreshes.
- **Period selector**: warnings in force now, starting in the next 24h, or everything IPMA has issued (about 3 days ahead).
- **Map**: districts, Madeira and the Azores island groups coloured by the highest warning level in the selected period. Click (or Tab + Enter) an area to filter the list; click it again to clear.
- **Area filter**: the 18 districts plus the Madeira and Azores warning zones. Times are shown in local time (Azores warnings in Azores time).
- **Telegram alerts per concelho**: subscribe to one or more concelhos with a minimum level (Amarelo+, Laranja+ or only Vermelho) and get a message when IPMA issues or escalates a warning for that area. See [Telegram subscriptions](#telegram-subscriptions).
- **Extra alerts** (not IPMA's): the site's own thresholds for heat, cold and low humidity, applied to IPMA's hourly forecast for every concelho. Shown in their own, clearly labelled section and, on request, in Telegram. See [Extra alerts](#extra-alerts).
- **Good API citizenship**: a background poller fetches the feed every 5 minutes, whatever the traffic. Page views never reach IPMA.
- **Mock mode**: `IPMA_MOCK=true` serves `testdata/mock.json`, re-read on every poll and with relative times (`"now+3h"`).
- **Hardened by default**: CSP, `X-Frame-Options`, `Referrer-Policy`, `Permissions-Policy`, HSTS, and server timeouts.
- **Minimal footprint**: a static binary in a distroless, non-root image (about 16 MB).

## The map

`internal/handler/web/map.svg` is generated once by `tools/mkmap` from [Natural Earth](https://www.naturalearthdata.com/) admin-1 boundaries (public domain) and committed. Each shape is a `<path data-areas="…">` listing the IPMA areas it shows. The three Azores island groups are drawn side by side, like on IPMA's map. Madeira island is a single shape for its three warning zones (north coast, south coast, mountains), coloured with the highest of the three, because those zones have no published boundaries. The page shows one frame at a time: the mainland by default, and the Açores or Madeira inset only when an area there is selected, so the mainland stays readable on phones. A Go test checks that every IPMA area is on the map exactly once.

```bash
make map NE_ADMIN1=path/to/ne_10m_admin_1_states_provinces.geojson
```

## Telegram subscriptions

IPMA issues warnings per district (or Azores island group / Madeira zone), not per concelho. People still pick their **concelho**. Each of the 308 concelhos maps to the area(s) covering it (`internal/ipma/concelhos.go`, from INE/DGT CAOP data), and the bot says which area that is.

- **Subscribing:** use the site's "Receber avisos no Telegram" card, which deep-links to `t.me/<bot>?start=<concelho>`. Or talk to the bot directly: type a concelho's name, or use `/subscrever` for region → district/island → concelho menus.
- **Commands:** `/listar` (see and remove concelhos), `/avisos` (current warnings for your concelhos), `/extra` (turn extra alerts on or off), `/parar` (delete all your data), `/ajuda`.
- **What triggers a message:** a new warning at or above your level, or a warning escalated to a higher level. Downgrades and text edits don't. Each chat gets one message per poll, listing every new warning.
- **Duplicates:** the warnings already notified are stored in SQLite, so a restart doesn't repeat them.
- **Privacy:** only the Telegram chat id and the chosen concelhos are stored. A chat that blocks the bot is removed automatically.

To enable it, create a bot with [@BotFather](https://t.me/BotFather) (`/newbot`) and set `TELEGRAM_BOT_TOKEN`. Without a token the site works as before and the card is hidden. Run **one instance only**: Telegram allows a single `getUpdates` consumer per bot, and SQLite wants a single writer.

## Extra alerts

Besides IPMA's warnings, the site computes its **own alerts** from IPMA's hourly forecast for each concelho (about 3 days ahead). They are always labelled "não são avisos do IPMA". On the site they are listed per concelho: the visitor picks one in the section's search box (remembered on the next visit), and nothing is listed until then.

| Measure | Yellow | Orange | Red |
|---|---|---|---|
| Calor (hourly temperature) | ≥ 35 °C | ≥ 38 °C | ≥ 40 °C |
| Frio (hourly temperature) | ≤ 7 °C | ≤ 4 °C | ≤ 0 °C |
| Humidade baixa (relative humidity) | ≤ 40 % | ≤ 30 % | ≤ 20 % |

- **One alert per concelho, measure and local day**, at the highest level reached in hours that haven't passed yet, with the most extreme value and the hours involved.
- **Data:** `api.ipma.pt/public-data/forecast/aggregate/<location>.json`, the file ipma.pt's own pages use. It is **undocumented**: if it changes, the extra alerts stop and IPMA warnings carry on. Each concelho uses its seat's forecast point; the ten island concelhos IPMA has no point for use the nearest one on the same island (`internal/forecast/locations_data.go`).
- **Load on IPMA:** one sweep every `FORECAST_INTERVAL` (3h): ~300 requests, one per second, with `If-None-Match` / `If-Modified-Since` so unchanged files come back as `304`. About 2,400 small requests a day. A sweep stops after 5 failures in a row and retries with backoff.
- **Telegram:** off by default; `/extra` turns it on for the chat's concelhos, with each subscription's minimum level. A message is sent when a concelho first reaches a level on a day, and again only if the level goes up (forecast wobbles stay quiet).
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
| `PUBLIC_URL` | _(unset)_ | Site address, linked from Telegram messages |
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
      "areaId": "MRM",
      "areaName": "Madeira – Regiões Montanhosas",
      "region": "madeira",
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

The extra alerts: `{"fetchedAt", "rules": [{measure, name, unit, below, yellow, orange, red}], "alerts": [{concelho, measure, level, day, start, end, value}]}`. `503` until the first forecast sweep finishes (a few minutes after start), `404` when `FORECAST_INTERVAL=off`.

### `GET /api/areas`

The 25 IPMA warning areas (`id`, `name`, `region`, `timeZone`).

### `GET /api/concelhos`

All 308 concelhos: `id` (slug, used in deep links), `ine`, `name`, `label` (unique: "Lagoa (São Miguel)"), `district`, `region`, `areas`.

### `GET /api/config`

`{"telegramBot": "<username>"}`, or an empty string when subscriptions are off.

### `GET /healthz`

Always `200 ok` while the process is up, even if IPMA is unreachable.

## License

[Apache License 2.0](LICENSE). Weather warnings courtesy of
[IPMA](https://www.ipma.pt). Map data from [Natural Earth](https://www.naturalearthdata.com/).
Styled with [Pico CSS](https://picocss.com/).
