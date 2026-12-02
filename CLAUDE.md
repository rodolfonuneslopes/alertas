# CLAUDE.md

This project is built a little at a time across many sessions. Continuity is a
first-class requirement.

## Session protocol (every time)

**Start:** read this file, then `PROGRESS.md` (source of truth for what's done
and what's next), then `git log --oneline -15` and `git status`. If
`PROGRESS.md` and the code disagree, the code is reality: tell the user and
reconcile before writing new code.

**End (or before a risky change):** update `PROGRESS.md` (Done / In progress /
Next up, plus a dated Session log entry with decisions and dead-ends), make sure
`make build` and `make test` pass, and leave a STOP POINT note if stopping
mid-task. Commit only when the user asks.

## What this project is

`alertas` shows **IPMA weather warnings for mainland Portugal** (list + coloured
map; Madeira and the Azores are deliberately not covered) and
sends new warnings to **Telegram subscribers who pick a concelho**. It is the
sibling of [`fogos`](https://github.com/rodolfonuneslopes/fogos), and follows the same conventions.
The full plan lives in `PROGRESS.md` → "Plan".

Non-commercial, public-interest. Be a polite API citizen.

## Tech stack & conventions

- **Go** (version pinned in `go.mod`; don't bump without asking), standard
  library `net/http` first. No web framework. Any new module needs approval and
  a line in the PROGRESS.md decisions log. Approved so far:
  `modernc.org/sqlite`. Watch `go get`: it can silently raise the `go` line
  in go.mod when a dependency needs a newer Go.
- **Frontend:** vanilla JS (ES modules) + Pico CSS v2 (blue theme, served from
  the binary). No build step, no framework. Pure logic goes in `logic.js` so
  Node can test it; DOM code goes in `app.js`.
- **Static assets** are embedded (`internal/handler/web`) and served
  `immutable`, so bump the `?v=` query in `index.html` / `app.js` whenever a
  referenced file changes. `index.html` itself is served `no-cache`.
- **CSP** is `default-src 'self'`: no inline styles or scripts, no CDNs. Colour
  things with CSS classes.
- **Config** comes from environment variables only (see `.env.example`). Secrets
  (the Telegram bot token) never reach the browser or the repo.
- Idiomatic Go: `gofmt`/`go vet` clean, wrap errors with `%w`, comment the *why*.

## Layout

```
cmd/server/          entrypoint: env parsing, poller + HTTP server, graceful shutdown
internal/ipma/       IPMA client, mock, warning areas
internal/ipma/       (also) the 278 mainland concelhos → warning areas table
internal/warnings/   background poller + snapshot, Diff (new/escalated events)
internal/forecast/   extra alerts (low humidity): rules, hourly forecast client (ETag), sweeping poller, Diff
internal/store/      SQLite: subscriptions, notified-warning state, sent messages, meta
internal/telegram/   minimal Bot API client (token redacted from errors)
internal/notify/     events × subscriptions → messages, paced sending
internal/bot/        commands, menus, search, deep links
internal/handler/    routes, security headers; web/ holds the embedded SPA
tools/mkmap/         one-off generator for web/map.svg
testdata/            captured IPMA feed + mock.json (relative times allowed)
test/frontend/       node --test suites for logic.js
```

## IPMA API etiquette (non-negotiable)

- All IPMA traffic goes through the pollers: warnings (default every 5 min,
  minimum 1 min) and forecasts (one sweep of 278 files at 1 req/s every
  3h, minimum 1h, conditional requests). Page views never cause upstream calls.
- Extra alerts are the owner's thresholds on IPMA's forecast, and cover
  **low humidity only**: IPMA has no warning for it. Don't add heat or cold
  extra alerts: IPMA's Tempo Quente / Tempo Frio warnings cover those, with
  per-district thresholds the owner's would contradict.
- Extra alerts are treated **exactly like IPMA's warnings**, on the site
  and in Telegram: same lists, map and message format, sent to every
  subscriber (no opt-in, no `/extra`), no "not IPMA" label (the site's
  footer credits IPMA as the data source).
- Treating them alike doesn't make them IPMA's: a text that can cover the
  site's own alerts must not attribute them to IPMA (e.g. "novos avisos",
  not "novos avisos do IPMA").
- Send the identifiable User-Agent. Back off on errors, never retry-storm.
- Unit tests never touch the network: use `testdata/` and `httptest`.

## Do-not

- Don't commit secrets; `.env` and `*.db` are ignored. Never log the bot
  token: Bot API URLs contain it, so errors go through `telegram.redact`.
- Don't add dependencies or change the Go version silently.
- Don't run more than one replica: Telegram `getUpdates` and SQLite both need a
  single instance.
- Don't declare work finished without updating `PROGRESS.md` and a green
  `make test`.
