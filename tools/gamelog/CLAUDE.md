# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

This is the gamelog tool. The repo-root `CLAUDE.md` holds the GameLog intent, the storage split and
the "don't undo these" rules, and all of it applies here. `README.md` is the long-form reference:
read the section for whatever you're touching, and always a provider's section before editing its
client.

## Commands

Run these from `tools/gamelog/`. CI (`.github/workflows/gamelog-test.yaml`) runs the same vet and test.

```
go run .                    # web UI at http://127.0.0.1:8080 (127.0.0.1 only)
go run . --port 8081
go vet ./...
go test ./...
go test ./internal/model -run TestMergeProvider    # a single test
```

## How it fits together

- `main.go` only parses `--port`. `server.Run` resolves `content/games` by walking up from the
  working directory (`model.FindGamesDir`), and every other path (`archive/`, `data/`) is relative
  to that repo root.
- Layers: `internal/server` (the only frontend: HTML templates + htmx) → `internal/commands`
  (fetch/scan/project/apply operations) → `internal/model` (types, storage, merge rules) and
  `internal/mutate` (loss-checked writes). `internal/providers/*` are the API clients, one package
  per service, and only `commands` calls them, through the shared clients in `commands/clients.go`.
- Long operations (Catch up, refresh-all, Regenerate summaries) run as in-memory background jobs
  (`server_jobs.go`) with a progress page. A second Catch up or Trackmania submit joins the run in
  flight instead of starting another one.
- Templates and static files are embedded with `go:embed`. **Dev mode:** when
  `internal/server/web/templates` exists relative to the working directory (that is, `go run .`
  from here), they're served live from disk, so template and CSS edits only need a browser
  refresh. Go changes need a restart.
- Provider fixtures live in each provider's `testdata/` and were corrected against live
  responses. Don't edit them to match documentation.
