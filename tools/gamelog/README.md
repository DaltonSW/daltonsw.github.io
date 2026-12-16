# gamelog

A local web UI for maintaining this site's `content/games/<slug>/_index.md` playthrough log.

`go run .` serves it over `content/games`. Its home
page, **Catch up**, is the "I'm back, what's changed?" flow: one button fetches everything new
from every provider, then lists what to act on in place — unlogged play to log as a run or
session, new games to create or link, games gone quiet, runs left open. Beyond that you can pick or
create a game, edit its info, log or update playthroughs and sessions, and use Housekeeping for the
whole-library lists (backlog, ignored, achievement completion) and manual refreshes.

```
go run .                # serve the web UI (default port 8080, 127.0.0.1 only)
go run . --port 8081    # same, on another port
```

## Code layout

`main.go` + `internal/`. `main.go` only parses `--port` and starts the server; everything else
lives under `internal/`, one package per concern:

```
internal/model         domain types + storage: front matter, playthroughs.yaml, the archive,
                        plus the status vocabulary and form validation
internal/mutate        write-with-loss-check for playthroughs.yaml and front matter
internal/providers/*   one package per API client (retroachievements, steam, psn, exophase,
                        xbox, nadeo, ninjakiwi)
internal/dotenv        the tool's own minimal .env reader
internal/externalid    parses a pasted RA/Steam ID or URL into a bare ID
internal/commands      the fetch/scan/report/apply functions internal/server calls: achievements
                        capture, suggest, projection, scan/backlog/stale/close/subset/activity,
                        Trackmania and BTD6
internal/server        the local web UI
```

`server` is the only frontend, over the `model`/`mutate` layer, and `commands` holds the
operations it runs. There used to be a cobra CLI too. It was removed once the web UI covered
everything it did.

## Where things live

Three layers, deliberately separate, because they have different owners and different rules:

```
content/games/<slug>/
  _index.md          authored by hand. The tool writes it at creation, and can edit
                     select fields afterwards (see "How front matter is edited")
                     without ever touching the markdown body below it.
  playthroughs.yaml  tool-owned. Encoded whole on every write.
  stats-summary.yaml tool-owned projection of Steam's per-game stats, regenerable from archive/.

archive/
  retroachievements/4650.json      captured from the API. Merge-on-write, never
  steam/1145360.json               hand-edited, never read by Hugo.
  psn/NPWR16532_00.json            PlayStation, via Sony's own trophy API (see below).
  ubisoft/12345.json               Ubisoft Connect, mirrored via Exophase.
  xbox/1480657033.json             Xbox 360, via OpenXBL (see below).
  googleplay/588451498103.json     Google Play Games, mirrored via Exophase.
  nadeo/<account id>.json          Trackmania campaign times — not achievements (see below).
  ninjakiwi/<user id>.json         BTD6 save state — not achievements either (see below).
  ignored.yaml                     games you've decided never to log, so New games and
                                   Backlog stop offering them. Rewritten whole.
  catchup.yaml                     Catch up's state: when "Load what's new" last ran,
                                   and activity reviewed and left unlogged (by
                                   provider ID, through a day). Rewritten whole.

data/
  game-lists.yaml                  the curated lists on /games/lists/. Authored on the
                                   web UI's Lists page; rewritten whole, order is rank.
                                   See "Curated lists" below.
```

**The archive is keyed by provider ID, not by slug, and lives outside `content/`.** A slug is a
presentation decision — it's the URL. When the archive was stored under one, renaming a game
moved it and deleting a game destroyed unlock history that may be impossible to re-fetch. Provider
IDs never change. Being outside the content tree also means Hugo never parses `raw`, and never
publishes it: bundle resources are copied to the built site, so the old layout was serving every
captured API response publicly.

A game on several services gets one archive file each. Nothing in the archive links them —
`retroachievements_id`, `steam_appid`, `psn_id`, `ubisoft_id`, `xbox_id` and `googleplay_id` in front matter do (plus
`nadeo_account_id` and `ninjakiwi_user_id` for the two non-achievement providers), which is the
right place for a judgement a human made rather than something any provider reported. The same
holds for `retroachievements_subsets`, which is how one game ends up with more than one file
under `retroachievements/` — see "RetroAchievements subsets" below.

## How playthroughs are written

`playthroughs.yaml` is decoded, modified as a struct, and re-encoded whole. That's a deliberate
replacement for the line-splice editor this tool used to patch front matter with, which computed
line ranges from a `yaml.Node` tree and produced the two worst bugs in the project's history —
one deleted every field written between `started:` and `finished:`, the other reattached a
trailing field to the wrong session. Both wrote valid YAML and exited 0. Dates now live in a
slice, so neither failure has anywhere left to live.

**Every run's dates are a `sessions:` list**, even a single day: `{started, finished}` pairs, with
`finished: ""` while a session is open. The tool never writes a flat `started`/`finished` on an
entry. A flat pair typed by hand is still accepted: `LoadPlaythroughs` moves it into one session in
memory (a finish with no start becomes a one-day session on that finish date), and the next write
saves it that way. An entry with no sessions at all (an undated run, a planned placeholder) is
legal and is never an open run. When an entry has several sessions its **latest** is the one with
the greatest `started`, whatever the order in the file. That matches Hugo, which sorts by `started`
and takes the last. A run's finish date, last activity and open/closed state all read that session.

Whole-file encoding has its own way to lose data: the encoder drops any key the struct doesn't
model. Three things prevent that, and all three matter:

- **`Extra map[string]any` with `yaml:",inline"`** on both the entry and session structs captures
  unrecognised keys and re-emits them. Without it, a hand-added `mood: obsessive` disappears on
  the next write.
- **`mutate.WriteEntry` (through `VerifyNoLoss`) re-encodes the pending result and diffs it against the bytes on disk.**
  Anything present beforehand that would vanish aborts the write:

  ```
  error: refusing to write — this edit would remove
    playthroughs[0].rating: "7"
    playthroughs[0].status: "playing"
  ```

  An operation that legitimately removes a path declares it, such as a deleted session or a
  cleared field dropping its key. The one automatic allowance is a hand-typed flat date pair
  that load moved into `sessions[0]`: its flat path may vanish only if the session path holding
  the value is in the rewrite, so dropping the dates altogether is still refused. Anything else
  tripping this check means the operation is wrong; fix it rather than widening the allowlist.
- **Writes are atomic** (temp file + rename). This is the only copy of the playthrough data and
  it's rewritten whole, so a crash partway through must not be able to truncate it.

Two encoding details worth knowing before changing the structs. Dates are typed as `string`
explicitly: YAML resolves an unquoted `2026-01-04` to a timestamp, and letting that become a
`time.Time` would rewrite every date in the file on the next save. `finished` on a session is
*not* `omitempty`, so an ongoing session keeps the key rather than having the field vanish.

**Comments in `playthroughs.yaml` are not preserved** — the file says so in a banner it re-emits
on every write. Prose belongs in `_index.md`'s markdown body, which a front-matter edit never
touches (see below).

### `platform` on a playthrough

A game's front matter has a `platform:`, but that can only describe one, and the same game does
get played on more than one — Persona 5 Royal on PS4 and again on Steam when it released there,
Octopath Traveler finished on PC and dropped on Switch. Those are separate runs with separate
dates and separate outcomes, so an entry may carry its own `platform:`:

```yaml
playthroughs:
  - started: "2020-05-19"
    finished: "2020-10-17"
    status: finished
    platform: PS4
  - started: "2023-03-12"
    finished: "2023-05-14"
    status: finished
    platform: PC
```

It's `omitempty`, and **blank means "inherit the game's `platform:`"** rather than "unknown". That
is what makes every file written before the field existed still mean what it did, and it's why the
form offers the game's platform as a *label* on the blank option instead of prefilling it —
prefilling would freeze a copy, so a later correction to the game would silently fail to reach its
runs. Clearing the field in the web UI therefore declares `playthroughs[N].platform` as an allowed
removal: handing a run back to the game is the intent, not loss.

The games list and timeline render it per row, but only when a game's runs actually differ.
Labelling one run `PS4` and leaving its sibling bare would make the reader infer what the bare one
was; repeating `PC` on every row of the hundreds of single-platform games is noise. `layouts/games/term.html`
counts distinct platforms across the entries and shows the column only when there's more than one.

Note this is a *human* judgement, deliberately, and not the same thing as per-playthrough provider
attribution — which is still not implemented, because the API data genuinely can't support it (see
the suggested-dates panel). You know you played it on PS4; Steam's achievement history can't tell you.

Game directory names come from `Slugify`, which folds accents to ASCII (`Ōkami` → `okami`,
`Pokémon Red` → `pokemon-red`) and drops symbols like `™`/`®`. A title that yields no slug at all
is refused rather than written, and a slug already in use names the game holding it — distinct
titles can collide (`Hades: II` and `Hades II` both give `hades-ii`).

## How front matter is edited

`_index.md` stays conceptually hand-authored — unlike `playthroughs.yaml`, the tool doesn't own
the whole file, so there's no re-emitted banner and no attempt to reformat the file each write.
An edit is a **splice**: the bytes before the front matter and everything from the closing `---`
onward (the markdown body) are kept exactly as read, and only the front-matter block between the
delimiters is replaced. A hand-written overview paragraph below the front matter is never at risk,
because it's never reconstructed — only ever copied verbatim from the original file.

The same two safeguards as `playthroughs.yaml` apply: an `Extra map[string]any` inline field
catches `cover`, `cascade`, and anything else the struct doesn't model, so it round-trips instead
of vanishing on a rewrite; and the pending rewrite is diffed against the bytes on disk before
being allowed to land. One difference from `playthroughs.yaml`: front-matter scalar fields
(`rating`, ...) are **not** `omitempty`, so clearing one leaves the key present with a
blank/null value rather than dropping it — matching how a freshly-created file already looks
(`rating:` with nothing after the colon). That means clearing a field is never
reported as data loss; there's nothing to declare.

Re-encoding the front-matter block through `yaml.v3` won't reproduce today's hand-formatted
quoting exactly — `title: "X"` may come back as `title: X` or `title: 'X'`, and a blank field may
render as `null` instead of bare. This is cosmetic, not lossy: the loss-check compares decoded
field *presence*, not text, and the same tradeoff is already accepted for `playthroughs.yaml`.

**A game carries no dates.** Started, first finished and last played are all derived from
`playthroughs.yaml` (`gameDateRange` and `firstFinished` in `internal/model`, and the site's
`game-first-played.html`, `game-first-finished.html` and `game-last-played.html`). First finished
is the earliest finish of an entry whose status is `finished`, so a dropped run doesn't count.

A playthrough's `finished` is the day **the run ended**, which isn't always the day it beat the
game: a run that rolled credits and carried on into the post-game or toward mastery ends later. An
entry's optional `beaten:` records that day, and first finished reads it in place of the entry's
own finish (`Playthrough.BeatenDate`). It counts whatever the entry's status, so a run still
`playing` for mastery has already beaten the game. It must fall inside the run (on or after it
started, on or before it finished), it's set from the playthrough forms on a game's page and from
Catch up's cards, and clearing it drops the key as a declared removal. The game page shows it
beside the run's dates.

The new-game form's started/finished fields, and a scan candidate's finish, are written as the game's
**first playthrough** by `CreateGameFile`. A game with no dates gets no entry. The edit forms show
the derived dates read-only. (Stale triage once wrote a Steam last-played snapshot into front
matter as `finished:`, and it was kept for a while as an inert `legacy_last_played:`. It's gone now:
eleven of the thirteen dates were already in the Steam archive record, and the other two became
`misc_launch` entries.)

**A game's status is derived from its runs too**, wherever it can be (`model.DeriveGameStatus`):

- **Any open run:** the most recently active one's status. A replay of a finished game reads
  `playing`, and an on-hold run reads `paused`.
- **Otherwise:** `finished` if any run was finished, since a later dropped attempt or co-op session
  doesn't un-finish a game. Failing that, the status of the run that ended last.
- **Runs that don't count:** `planned`, `misc_launch`, and `endless` side modes.
- **Stays hand-set:** one-shot games (`endless`/`software`), because those describe
  the kind of game rather than an outcome (Hades is `endless` even though its run is `finished`),
  and any game with no counted runs (`backlog`, mostly).

`mutate.SyncGameStatus` writes the derived value into front matter after every playthrough write,
and Housekeeping's **Regenerate summaries** does it for every game. The site's status pages, counts and filters therefore
keep reading `status:` as before. The edit forms show a derived status read-only: change a run to
change it.

Title, platform, status (when hand-set), subgames, rating, and `draft` are editable through the "edit game
info" form on a game's page in the web UI. Provider IDs (`retroachievements_id`,
`steam_appid`, `psn_id`, `ubisoft_id`, `xbox_id`) have their own form in that page's sidebar, kept
separate because RA/Steam accept a pasted URL and because clearing one of the `omitempty` IDs is a
real key removal that has to be declared to the loss check. `retroachievements_subsets` is only
written by the subset attach on Catch up's New games (see "RetroAchievements subsets"), and `nadeo_account_id`/
`ninjakiwi_user_id` are hand-edited. The markdown body is written once, from the new-game form's
overview field, and never edited by the tool after that.

**"Mastered" is not a status.** It used to be `finished`'s stronger sibling, at both game and entry
level, which didn't work for a replay of a game already mastered. Now it's a fact about the
*game*, derived from the archive (see "Mastery milestones" below) and shown as a badge beside
whatever the status is, so a mastered game can be `playing` again. Runs that were `mastered` are
`finished`. A game with no achievement data can carry a hand-set front-matter `mastered:
"YYYY-MM-DD"`, which the site prefers over the derived date. The tool never writes it.

`status: paused` is distinct from `dropped`: it means the game is on hold, not abandoned — you
mean to come back to it eventually. Setting it never closes a playthrough, since the game isn't
finished; Catch up's Gone quiet list in particular offers it as a one-click correction on a quiet game
it otherwise would have guessed `dropped`, for exactly that "no, I'll get back to it" case.

`status: unfinished` sits between `dropped` and `paused`: like `dropped`, play has actually
stopped and it gets a closed date; unlike `dropped`, it doesn't claim to know that's permanent.
Use it for the common case where a game just trailed off with no stated intent either way — not a
deliberate "I'm done with this" (`dropped`) and not a deliberate "I'll be back" (`paused`).
Catch up's Gone quiet list offers it alongside `dropped`/`paused` as a one-click correction, and it's the
default guess when there's no achievement signal at all to guess `dropped` from.

`status: tried` is a brief sample: launched, played roughly an hour, never resumed. The other
stopped statuses say *why* play stopped; `tried` says *how much* there was, and it's preferred over
them when the run was that short. It closes like `dropped` (closed date, a done status) and, unlike
`misc_launch`, counts toward the game's derived status, because it was a real attempt. Catch up's
Gone quiet list guesses it for a game with under 90 minutes of Steam playtime unless the
achievements say `finished`. It's also offered on the Backlog list, where creating a game as `tried`
writes a run closed on its last-played day.

`status: misc_launch` (entry-level only, not a `gameStatuses` value) covers a playthrough entry
that isn't a real attempt at all — booted up just to check dates, or a launch that never got past a
broken platform port (e.g. a Linux build that wouldn't run) — as distinct from `dropped`, which
implies play was actually attempted and abandoned. Each launch is its own unrelated occasion, so
it can repeat freely, and it isn't one of the one-shot statuses below.

"Unplayed" is not a status. The site derives it (`layouts/partials/game-unplayed.html`) for any
game with no playthrough entries — logged or written, `planned` excluded — and no captured
`playtime_mins`, and shows it as an extra tag beside whatever the status is. There's nothing to set.

`endless` and `software` are the two **one-shot** statuses — an entry with no meaningful
start/finish narrative, used in an open-ended series of sessions with no state that ends play.
They're separate statuses because the *reason* differs: `endless` is a replay-loop design
(roguelike/sandbox/idle, or a competitive game with no end), and `software` isn't a game at
all — Steam sells tools alongside games and reports playtime for them identically, so they arrive
through the same new-games scan and need somewhere to go that isn't a completion state.

A one-shot entry's `sessions:` list is usually the whole record, and Catch up's guess for activity
on a one-shot game is a session on its existing run. That's a default, not a rule: there's no cap on
entries. A second `endless` entry on the same platform (a different group, a different season) is
logged like any other playthrough. An earlier version allowed only one entry per one-shot status per
platform (`mutate.OneShotConflict`), and was removed on 2026-11-26.

Since `endless` is also an entry-level status (`model.PlaythroughStatuses`), a game with
genuinely distinct modes (Hitman's story campaign and its Freelancer roguelike) carries an entry
per mode. `software` is game-level only — it describes the whole record, not a mode, so a software game's entries say
`playing` and the site reads them as software. Every other entry carries its own status and is shown
as such: Hades' finished run is drawn as finished even though the game is `endless`. (Older
endless/multiplayer entries once said `playing` and leaned on the game's status. They were rewritten
in place on 2026-11-21, which removed the special cases that resolved them. Don't write a `playing`
entry meaning endless again.)

Stale triage (`FindStaleCandidates`) only looks at game-level `playing`, so one-shot games are never
offered for finished/dropped triage, whatever their entries say.

**Adding another one-shot status means changing these together:** `model.IsOneShot` (which also
makes it hand-set, never derived), `GameStatuses`, and if it's a real per-entry mode,
`PlaythroughStatuses`, `DefaultPlaythroughStatus` and `countsForStatus` (all in
`internal/model/status.go`); `NO_CONNECTOR_CLASSES` in `assets/js/games-timeline.ts`; and the status
colour maps in `assets/scss/main.scss` and `_vars.scss`.

### Tags

**Multiplayer is a tag, not a status.** It was a third one-shot status until 2026-11-26, but
playing with other people says nothing about whether a game can be finished: Castle Crashers can,
Rocket League can't. Tags are free-form labels that sit beside the status, as many as apply:

- **On a game:** front matter `tags: [multiplayer]` (`FrontMatter.Tags`). Hugo reads it as the
  `tags` taxonomy, so each tag gets a `/tags/<tag>/` page.
- **On a run:** `tags:` on a `playthroughs.yaml` entry, for a run that differs from the rest (Portal
  2's co-op runs). A run's effective tags are the game's plus its own. A split-off entry inherits
  its source's tags.
- **Normalized** by `model.ParseTags`: comma- or newline-separated, lowercased, deduped. Every form
  that edits a game or a run has a tags field, with tags already in use as suggestions.
- **Shortening a list is a declared removal.** The loss check sees `tags[1]` vanish, so the edit
  handlers declare the dropped tail (`model.ShrunkListPaths`). The game-info form does the same for
  `subgames`.
- **Display only** lives in `data/game-tags.yaml`: an optional short label and color per tag. A
  tag with no entry still works, shown under its own name in the neutral color.

The migration turned every `multiplayer` game into `endless` + the tag, and every `multiplayer` run
into an `endless` run tagged `multiplayer`. Games that really can be finished want their runs
changed (and, where the game is hand-set `endless`, its status). `IsOneShot`, `countsForStatus` and
`DefaultPlaythroughStatus` still recognize a hand-typed `multiplayer`, but nothing offers or writes
it.

**Playthrough boundaries are confirmed by hand, never derived.** A gap in achievement unlocks marks
an activity arc, not a playthrough, so nothing splits entries automatically.

`status: backlog` is the game-level marker for "not played yet" — a game with this status and no
`playthroughs.yaml` at all. It shows in the Games page's "Game list" tab like every other game
(`layouts/partials/games-list.html`), where the sidebar's `[backlog]` status row filters to it.

## Planned replays

A `status: planned` entry in `playthroughs.yaml` is a dateless placeholder — "I intend to (re)play
this," with no sessions yet:

```yaml
playthroughs:
  - status: finished
    sessions:
      - started: "2021-05-01"
        finished: "2021-05-15"
  - status: planned
    platform: PC
    notes: Try NG+ mode this time
```

"Add a planned replay" (always offered on a game's page in the web UI) creates one; it
refuses a second placeholder for the same effective platform — two bookmarks for one intent would
just be fragmentation. `planned` isn't one of the one-shot statuses (`model.IsOneShot` returns `false` for it, and it's deliberately absent from
`model.PlaythroughStatuses` — see below).

Because an entry with no sessions has no `started`, which is what every date-based partial (`games-timeline.html`,
`games-log.html`) already guards on before turning an entry into a bar or a log event, a planned
entry is automatically invisible to both. `games-list.html` surfaces it explicitly instead: the
game gets a `[planned]` tag, and the Game list sidebar's `[backlog]` filter includes it alongside
`status: backlog` games. `layouts/games/term.html`'s generic per-entry rendering also needed no change: it already
renders any entry's `status` as a plain pill and leaves a blank meta row when dates are empty.

"Planned replays" on a game's page lists each placeholder with two forms: **Start now** graduates it
— `GraduatePlannedPlaythrough` adds its first session and fills in `Status`/etc. **in place**, at the
same array index, rather than replacing the entry — and **Save** edits its platform/subgame/notes
(`EditPlanned`) without touching status or dates. Graduating in place matters for the loss-check:
every field it sets was previously empty, so `mutate.VerifyNoLoss` sees a pure addition and no
allowed-removals declaration is needed.

`planned` is deliberately **not** in `model.PlaythroughStatuses` — that list feeds every status
dropdown on the game page (new playthrough, which requires a `started` date; update; split), none of
which should ever produce or accept a dateless entry. The only two code paths that can set or clear
`planned` are `handleAddPlanned` (creating a placeholder, `AddPlaythrough` with `status: planned`)
and `GraduatePlannedPlaythrough`.

There is deliberately no "delete a planned entry" action. Removing an entry from `playthroughs[]`
by index would shift every later entry down, and `SplitPlaythrough` (above) always appends its new
entry at the true end of the slice specifically so no existing entry's index — and therefore no
path into a later entry's own nested `sessions:` — ever moves. A stale planned placeholder can be
deleted by hand; `playthroughs.yaml`'s own generated banner already says the file is safe to edit
that way.

## Curated lists

`data/game-lists.yaml` holds hand-ordered lists (favorites, up next, achievements worth showing
off) that the site renders at `/games/lists/` (`content/games/lists.md` +
`layouts/games/lists.html`). Unlike everything else the tool writes, none of it is derived: the
order and the notes exist only because someone chose them, so the file is never sorted, and
every level carries an inline `Extra` so a hand-added key survives the rewrite.

They're edited on the web UI's **Lists** page (create, rename, reorder lists and items, notes,
remove) and from a game's page (add the game, or `+` an achievement from its achievements
panel). Each item is either a game or one of its achievements:

```yaml
lists:
  - id: favorites               # slug from the title; the page anchor; never changes on rename
    title: Favorites
    items:
      - game: hollow-knight     # a game, by slug
        note: optional, markdown on the site
      - game: hollow-knight     # an achievement: provider + record id + the provider's key
        provider: steam
        id: "367520"
        key: FK_DEFEAT
        name: Falsehood         # snapshot when added, a readable label only
```

Achievements are addressed by provider IDs, not names, because providers rename things (Exophase's
Ubisoft names were rewritten in place). `id` is part of the address because one game can link two
records from the same provider, whose keys can collide. `achievement-summary.yaml`'s `earned`
rows carry the same `id` and `key` for the site to match on.

A reference that stops resolving (a deleted game, an achievement gone from the summary) is never
pruned: the Lists page tags it "missing" for you to remove, and the Hugo build skips it with a
`warnf`. A list can only be deleted once it's empty, so one click can't discard written notes.

## Suggested dates — playtime date suggestions

Each game's own page has a **suggested dates** panel, shown for any RA- or Steam-linked game. It
queries RetroAchievements and Steam for suggested `started`/`finished` dates. **Fetching never
writes to any file.** It fetches on demand (a button, or automatically when you
arrive via a Suggest link — `/games/<slug>?suggest=1`), never on every page view, since RA throttles
to ~1.2s/request. Each provider that found dates gets pre-filled copies of the page's own forms —
**Log as new playthrough** and **Add as session** to an existing playthrough — posting to the same
handlers as the rest of the page, so nothing is written until one is submitted and every value can
be edited first. A finished date is only pre-filled when the provider actually signals a finish (an
RA award, or every Steam achievement unlocked); otherwise the field stays blank with the last
activity date as its placeholder, and the status falls back to the game's usual default. The notes
field always starts blank.

The way in is the **Suggest** button on every linked row of the games list. The whole-library
version — every game with provider activity on a day its `playthroughs.yaml` doesn't cover — is
Catch up's activity list (see "Catch up" below), which applies the same coverage rules to the
archive instead of fetching again, across every provider rather than just these two, and offers the
forms right on the list.

RetroAchievements achievement-unlock dates are close to ground truth (RA is achievement-first).
A game with a finishing award — `mastered`, `completed`, `beaten-hardcore`, or
`beaten-softcore` — reports **high** confidence and uses the award date as the suggested
finish; anything else falls back to the latest unlock at **medium** confidence.

Steam has no playtime-history API at all — its suggestion is a guess derived from achievement
*unlock* timestamps, and is only available for games that have achievements. It is always
**low** confidence.

Either provider is silently skipped (with a one-line reason) if a game has no matching ID or
credentials aren't configured — a missing provider never aborts the fetch. Steam reports two
expected cases as HTTP errors. "Profile is not public" (403) is surfaced as a plain skip reason
rather than a raw status code. "Requested app has no stats" (400) just means the game has no
achievements, so it isn't recorded as an error at all and refreshes report "no achievements". It
still sets `fetched`, so a bulk refresh skips the game until its playtime moves.

All dates are reported in `America/Chicago`, matching `timezone` in
`config/_default/hugo.toml`, so a late-evening session isn't attributed to the next day.

Because RA/Steam only expose one achievement history per game, the raw range spans every run ever
played. So before suggesting anything, each unlock day is checked against `playthroughs.yaml`
(`commands.WithCoverage`): a day inside any logged session — or a playthrough's own
started/finished when it has no sessions — is dropped, and the suggestion spans only what's left.
A span with no finish date runs until the next logged span starts, or indefinitely if none does;
planned entries cover nothing; partial dates (`2018-09`) cover their whole month. When every day is
covered, no form is offered — the panel says so, and if the newest activity sits in a playthrough
with no finish date, names it as a finish-date candidate there. An award (RA) or 100% unlock
(Steam) only pre-fills a finish if that finishing date is itself uncovered; an RA award inside a
logged run drops the leftover activity to medium confidence. The remaining days can still span
more than one run, so a game with several playthroughs still gets a cross-reference hint.

## The web UI: Catch up and Housekeeping

The web UI covers everything over `content/games`:
create/edit/delete games (the games list is at `/games`), log playthroughs and sessions, manage
planned replays, reorder or split sessions, edit provider IDs, and log suggested dates (see
"Suggested dates" above). Two pages hold the bulk flows. **Catch up** (`/`, the home page) is the
"what's changed since I last looked" queue: New games, unlogged activity, Gone quiet and Left open.
**Housekeeping** keeps the whole-library lists that aren't about what changed — Backlog, Ignored,
Incomplete — and the manual Achievements tools. Each list is described below by what it does; on
the pages themselves these are filter fields, checkboxes, and buttons.

### Catch up

One **Load what's new** button runs a background job (the same job monitor as refresh-all, which
sends the browser back to the queue when it finishes). A **load** checkbox per regular source —
Steam, RetroAchievements, Google Play and BTD6, all ticked by default — picks what the run
touches; untick one you haven't played on since the last load and it isn't contacted at all. With
nothing ticked the run is refused, since it would still be recorded and move the "since" boundary.
In order:

1. the new-games scan for the ticked default-scan providers (RetroAchievements, Steam), fetched
   fresh — this warms the 10-minute cache the page's New games section reads;
2. linked games' achievements on the ticked providers, through the same fetch-and-merge as
   refresh-all (unchanged Steam games skipped unless the re-fetch box is ticked), logging only the
   games that changed;
3. BTD6, a single unauthenticated request;
4. the run's start time, written to `archive/catchup.yaml`.

PSN, Xbox 360, Ubisoft and Trackmania are played too rarely for that cadence, so each has a
**load on its own** button instead (`catchupOwnButton`). One refreshes just that source's linked
games (Trackmania: the current season, since Nadeo calls run on a real player account), skips the
new-games scan, and is **not recorded as a run**: recording it would move "new since" for every
source it didn't load. It shares the run's job slot, so it can't overlap a full load.

Nothing in that run writes `playthroughs.yaml`. The page then reads everything back from disk —
it renders in a fraction of a second, and works with no credentials at all — in this order,
leaving out empty sections:

- **Problems**: archive records whose fetch failed during the last run, grouped by provider and
  error (an expired PSN npsso fails every PSN game at once), plus any BTD6/Trackmania/scan failure
  from the run itself.
- **Played since \<date\>**: logged games with provider activity on days no playthrough or session
  covers (`commands.FindUnloggedActivity`), newest first. Activity is every unlocked achievement's
  date, each record's `last_played`, and its award date, on all six achievement providers and RA
  subsets — read from the archive the run just refreshed, not fetched again. Coverage follows the
  suggest panel's rules (`loggedSpans`/`coverageOf` in `coverage.go`): sessions, or a playthrough's
  own range; an open run covers everything until the next logged span; planned entries cover
  nothing. Each card carries one pre-filled form — **log as** a new playthrough, a new session on an
  existing run, or an extension of a closed session the activity borders (one ending up to a week
  before it starts, or starting up to a week after it ends, offered only when the stretched session wouldn't run
  into another logged span; extending is a union, so it never shrinks or reopens the session) —
  started/finished/beaten/status/notes — whose guess is, in order: extending a bordering session;
  a session on a one-shot game's run; a `finished` run ending on the last activity day when there's an uncovered award (with
  the award as its `beaten:` date when it's an RA beaten award earlier than that — a mastery or
  platinum date isn't a beaten date); an `unfinished` run closed on the last
  day for activity older than the Gone quiet threshold; otherwise an open run with the game's
  default status. **Log** goes through the same helpers as the game page's forms
  (`logNewPlaythrough`/`logSession`, so the same validation and pre-write loss check),
  and an error re-renders the card with what was typed. Nothing is logged without a submit:
  playthrough boundaries stay a human call.
- **New games**: the scan rows (below), loaded after the page so it doesn't wait on the APIs. PSN, Xbox, Ubisoft and Google Play
  (`commands.OnDemandScanProviders`) are left out and fetched only when their "Load" button is clicked.
- **Gone quiet** and **Left open**: the stale and close lists (below).
- **Older unlogged activity**, collapsed: the same cards for activity before the boundary — history
  from before a game was logged, gaps between old runs.

"Since" is the run *before* the latest one (the latest is what loaded the new data), or 30 days
back before there's been a second run. **Dismiss** on a card marks each provider record on it
reviewed through its newest activity day, in `archive/catchup.yaml`'s `reviewed:` list. That's
keyed by provider ID like `ignored.yaml`, only ever raised, and touches nothing else: the card's
activity stops being offered, and anything newer on the same record comes back on its own. Delete
an entry by hand to see its activity again.

The thresholds — New games' minimum Steam hours, Gone quiet's and Left open's day counts, and
whether Left open includes `playing` games — sit in a collapsed form on the page and carry through
every action on it.

### The lists

**New games** (on Catch up) covers every achievement provider with a bulk "what has this account played" list —
RetroAchievements, Steam, PSN, Xbox, Ubisoft and Google Play, whichever have credentials — and
lists each game whose id isn't in any game's front matter yet (a `min_hours` field narrows the
Steam side, default 5), one row each with the evidence behind it and what it would do. Trackmania
and BTD6 aren't in it: neither is an achievement provider, each covers exactly one game, and
Nadeo calls run on a real player account.

A row is one of two things:

- **A link**, when a logged game already has the row's title but no id on that provider — Balatro
  logged from Steam, found again on Google Play. The primary button (*Link to Balatro*) writes the
  id onto that game, captures the provider's history and rebuilds its summary
  (`commands.LinkToGame`); it never overwrites an id already set on either side. Before this, a
  title match just hid the row, which left the second service's history uncaptured for good.
  Links sort first.
- **A create**, for everything else. If a logged game has the title but is already linked to a
  *different* id on that provider (a PS4 and a PS5 trophy set; or two games sharing a name), the
  row says so in a note rather than guessing which — create it, or *Never log this*.

Title matching folds accents and symbols the way slugs do and then ignores separators, so
`elden-ring` matches `ELDEN RING` and Exophase's `Assassins Creed Odyssey` matches the logged
`Assassin's Creed Odyssey`. Anything created is written with `draft: true`, because every field
is inferred — review it and flip the flag to publish.

Providers are scanned concurrently, and **a provider that fails is a notice on the page, not a
failed scan** — one expired PSN npsso shouldn't hide every other service's games (it used to fail
silently). Xbox titles that aren't Xbox 360 are left out with a notice, since capture only reads
the 360 endpoint. Each provider's bulk list is memoized for 10 minutes (`cachedList` in
`internal/commands/scan_providers.go`; the Exophase client memoizes its own pages the same way):
the scan is re-derived on every render and every row's click, and with six providers —
PSN's alone is an OAuth exchange plus the list — that was no longer cheap. Only the raw lists are
cached; which games are covered is re-read from `content/games` every time, so an acted-on row
drops out immediately. Catch up's **Load what's new** forgets the cache (as does Backlog's
**Re-scan**), which is how something played in the last few minutes shows up. A **RetroAchievements subset row** costs one more per-game request to
resolve its parent, memoized for the process (see "RetroAchievements subsets" below).

Finish signals differ by provider. PSN's platinum, or every achievement on Xbox/Ubisoft/Google
Play, is suggested as `status: finished` (the row still names the award) — with Exophase's completion date when it has one, and
no date otherwise (the bulk lists don't carry one; the archive gets the real date at creation). The bulk endpoints carry no start dates; create the entry, then use the game's
**Suggest** button for the precise range. A RetroAchievements game counts as finished when it carries
a real award — the row names which one, since `12/189 achievements → finished` only makes sense
once you can see it was `beaten-hardcore` rather than a mastery. A `mastered`/`completed` award is
still suggested as `finished`. The mastery itself is read from the archive, not stored as a
status. **Steam games are never auto-marked finished**: playtime alone says nothing
about completion.

**Every guessed row follows the same three-part shape as the Gone quiet list**, which is the
paradigm to keep reaching for here: the guess as the primary button (*Correct — create finished*),
the other plausible answers beside it as *Create as* + a dropdown (which includes `software`, for
the tools Steam reports playtime for identically), and a way out that isn't "create it and fix it
later" (*Never log this*). The alternatives are a dropdown rather than a button each — unlike
Gone quiet, which shows a handful of cards, this is a row per unlogged game, and five buttons apiece
was most of the page. **The dropdown only counts when its own button was clicked**: a `<select>`
submits its value whichever button sent the form, so the primary button would otherwise create
whatever the dropdown was left showing — hence the `use_status` flag its button carries.

Overriding to a status that doesn't assert the game is over drops the inferred finish date with it
— the date only existed to justify the guess, and keeping it under `status: playing` would write a
self-contradicting entry. A submitted status is validated against `model.GameStatuses` before it
reaches front matter.

**A RetroAchievements subset gets a different primary button** — *Attach to \<base game\>* rather
than *create* — because creating it would make a second entry for a game that already has one.
See "RetroAchievements subsets" below for what attaching writes and how the parent link is
verified; the row is otherwise identical, alternatives dropdown and *Never log this* included.

Scan-created games land as `draft: true`; the games list has a drafts-only filter, a **Draft?**
column with an **Undraft** button per row, and each game's page has a Draft checkbox in its info
form and a **Delete game** button — the latter only offered when the game has no logged playthroughs *and* no archive record for either linked
provider ID, since once either exists it isn't a plausible false-positive scan match anymore and
deleting it would risk real data.

**Backlog** (on Housekeeping) is the same Steam scan against the other side of `min_hours`: games you own but have
played for less than that and never logged. Scan and Backlog partition the library at one shared
line — the threshold itself counts as played — so a game is always in exactly one of the two
lists, and moving the field moves games between them rather than duplicating them. Creating one
writes `status: backlog` (see above: the game-level marker for "not played yet") with no
`finished` date and, by definition, no `playthroughs.yaml`; it's still a draft like everything
scan creates. RetroAchievements is skipped here entirely — it has no concept of ownership, and
`GetUserCompletionProgress` only returns games with at least one achievement already earned, so
nothing it reports could be backlog. Each creation also captures the game's achievement list (0
of N — the denominator is the point), which is one Steam request per game, so work through these
in batches rather than the whole library at once. Its alternatives are a deliberately smaller set
than Scan's — everything in this list is under the playtime threshold, so any status claiming real
history would be contradicted by the evidence that put it here.

**Ignored** is the escape hatch for games you're never going to log — a demo, a bundle leftover, a
tool that registers as a game. It's the escape hatch on every Scan and Backlog row — **Never log
this** — and writes an entry to `archive/ignored.yaml` that both lists skip from then on. The list is keyed by provider ID only (never by title, unlike the already-logged check — a
title match there recovers pre-ID entries, but here it could silently hide a *different* game that
happens to share a name), so the same game can be ignored on Steam and still offered on
RetroAchievements. Nothing is deleted or hidden anywhere else: an ignored game keeps whatever
archive records it has, and the Ignored section lists every entry with an **Un-ignore** button
that puts it straight back in the next scan. The Ignore buttons post the provider and ID rather
than a row index, so an ignore doesn't depend on the re-run scan coming back identical the way the
Create buttons do.

**Incomplete** ranks logged games by how close they are to having every achievement, closest
first. (Not to be confused with `status: unfinished` above — this tab is about achievement
completion, not play status.) It reads only what's already in `archive/<provider>/<id>.json` — no
API calls, nothing written — so it renders with no credentials configured at all, and it's a
reading list rather than an action queue: each row links to the game's own page. An
`incomplete_pct` field (default 50) hides games that were opened once rather than nearly finished; those belong in
Backlog above. One row per provider, not per game: a game linked to both Steam and
RetroAchievements has two unrelated denominators, and merging them would invent a number that's
true of neither. A RetroAchievements subset is another such denominator, so it gets its own row
too, named (`retroachievements · Mouse Alley`) rather than repeating the bare provider on two rows
with different numbers. The one-shot statuses (`endless`, `software`) never appear
— there's no completion for them to be short of — and `finished`/`dropped`/`unfinished`
games are opt-in via a checkbox (`incomplete_all`), since leaving achievements on a game you've called finished (or
unfinished) is a decision, not an oversight. `paused` and `backlog` games *are* listed: both mean
"not now", not "not ever".

**Gone quiet** (on Catch up) uses Steam's `GetOwnedGames rtime_last_played` (captured into every Steam archive record
as `last_played`) to find games you've probably stopped playing but never marked as such —
currently `status: playing`, Steam-linked, and untouched for a while (`stale_days` field, default
30) — draft or published; draft ones are tagged `[draft]` so accepting a suggestion is clearly not
the same as publishing. For each one it computes a guess — **finished** at ≥90% achievement
completion (100% included: mastery isn't a status), **dropped** otherwise, or **unfinished at low confidence** when
the game has no achievements to go on at all (playtime alone doesn't prove completion, and with
nothing to go on there's no basis to guess `dropped` over `paused` either, so `unfinished` is the
honest default, not a claim) — alongside the last-played date, achievement count, and playtime.
Nothing is ever written automatically. Accepting applies the verdict to the game's most recently
active open run (`CloseLatestOpenRun`), closing it on the last-played date unless the verdict is
`paused`. The game's status then follows from its runs. Only a game with no open run gets its
front-matter status set directly. You can accept the guess, pick one of the other statuses it might
have guessed instead, open the game's page (**Edit before applying**) to change it by hand, or
leave it and it'll
surface again next time it's still `playing` and still quiet. Neither of the one-shot statuses
(`endless`, `software`) ever shows up here — they aren't `status: playing` by
definition (see above), and something used in indefinite session bursts has no "done" to detect
from staleness alone.

**Left open** (on Catch up) finds every playthrough whose trailing date is blank and offers to cap it at the last
day it was actually played — **never changing a status**, only writing a date. This is a different
question from what Gone quiet asks: Gone quiet looks at games still marked `playing` and guesses a
*terminal status* from achievement completion; the entries Close targets are mostly one-shot games
whose status is already correct, where the only thing wrong is a trailing `finished: ""` that
renders as "ongoing" forever. A sandbox last touched in 2017 isn't mid-playthrough, but it isn't
"finished" either — closing the date and picking a status are separate decisions. The whole list
is presented pre-selected (`close_days` field, default 30; `close_all` checkbox to include
`playing` games too — `paused` games are excluded either way, since that status means on hold, not
abandoned, and an open-ended bar is the honest render for something meant to be resumed), so the
cheap interaction is deselecting the exceptions rather than confirming each one. The closing date
comes from the archive's `last_played` when there is one, falling back to the open session's own
`started` date — the fallback is the right answer more often than it looks, since a party game
played on one evening has a start date and nothing else, and that evening *is* when it stopped.
Each row shows which source it used, so a wrong date is visible before confirming. Anything with
no date anywhere is left alone; inventing one would be worse than leaving it open. Writes go
through the same pre-write proof as every other playthrough write: the pending rewrite is diffed
against what's on disk and refused if a field would vanish, and an entry closed between building
the list and confirming it is left alone rather than overwritten.

**Achievements** (on Housekeeping) has two buttons. **Refresh all** runs the achievements fetch-and-merge (below)
across every game with a provider link, in the background — the page redirects to a job status
view while it runs. **Regenerate summaries** is the projection step (see "Projections" below): no
API calls, just rebuilding every summary from what's already archived.

## Achievements — full unlock history

An achievements refresh writes every achievement, with its unlock timestamp, to
`archive/<provider>/<id>.json` — one file per linked provider, resolved from the game's
provider IDs (see "Linking a game to external IDs"). New games and Backlog do this
automatically for each entry they create, and a game's page has a **Refresh achievements from
providers** button for refreshing a game or backfilling one that predates them.

Refresh all (Catch up's "Load what's new", or Housekeeping → Achievements) is the same
fetch-and-merge call as the single-game path, just looped over every game `ListGames` returns that
has a provider link — it inherits the merge-only guarantees below rather than needing its own.

A refresh-all skips Steam games that haven't moved: the library listing is fetched once per run anyway, and
if a game's `playtime_forever` and last-played day match the archive (and its last fetch succeeded),
the per-game achievements/schema requests are left out. Anything uncertain — nothing archived, no
successful fetch yet, a failed last attempt, the game missing from the listing — is fetched as
usual. Offline unlocks can sync later without moving either value, so the re-fetch box on Catch up
or Housekeeping → Achievements forces everything; worth
doing now and then. Single-game refreshes and Scan/Backlog always fetch. Other providers aren't
skipped yet.

### Closing the gap with the timeline

Everything above only touches `archive/` and `achievement-summary.yaml` — never
`playthroughs.yaml`. That matters because the timeline's visible bars are built from
`playthroughs.yaml` alone (see `layouts/partials/playthrough-entries.html`); `achievement-summary.yaml`
only feeds counts, the earned-achievement lists, and a game's `last_played`. Refreshing a game's achievements can therefore leave the
archive fully up to date while the timeline shows nothing new — the fix isn't a rebuild, it's that
nobody logged a session for the activity that just got captured. Catch up's unlogged-activity list
is where that gap shows up, with forms to log it.

The archive itself is deliberately not reachable from templates — see "Projections" below for
how a slice of it (counts and the earned-achievement list) reaches the site without that
changing.

### The two rules that shape this file

**1. A refresh can never lose data.** Providers fail in ways that look like success — a profile
goes private, a game is delisted, a key is revoked, a rate limit returns an empty body. Any of
those would otherwise overwrite years of history with nothing. So writes **merge**: an unlock
recorded once is never retracted, its original date wins over a later one, and a fetch that
returns no usable achievements updates only `last_attempt`/`last_error` and the activity fields
(playtime, last played, total, platform, icon, completion, which come from a separate listing and
merge only upward), leaving the achievement data alone.
A refresh reports `(existing data kept)` when that happens.

**2. Keep everything the API gave us.** Locked achievements are kept (they're the denominator,
and a game gaining achievements later is itself a fact worth having). So are badges, points,
hardcore flags, per-device playtime, and the provider's **verbatim response** under `raw` — so a
field nobody normalised is still recoverable without re-fetching, which may be impossible if
access is lost.

### Shape

One record per file, at `archive/<provider>/<id>.json`:

```
provider                  "retroachievements" | "steam" | "psn" | "ubisoft" | "xbox" | "googleplay"
title                     the provider's own name for the game, so an orphaned
                          record stays identifiable on its own
updated
id, fetched, last_attempt, last_error
unlocked / total          earned vs. existing — locked ones are in the list too
first / last              YYYY-MM-DD of earliest and latest unlock
award_kind / award_date   the completion award, when there is one
mastery[]                 scope, date, unlocked, basis — every mastery milestone ever
                          observed (see below); only ever added to
platform, icon, completion
source                    set when the data was relayed by a third party (e.g. "exophase")
playtime_mins, playtime{windows,mac,linux,deck,disconnected}, last_played
achievements[]            key, name, description, unlocked, date, points, hardcore, icon,
                          tier (PSN trophy grade), hidden, group (PSN trophy group)
raw                       the provider's verbatim response
```

**Steam hidden achievements.** `GetPlayerAchievements` and `GetSchemaForGame` both return hidden
achievements with a blank description, even ones the player has unlocked. Each fetch therefore
also calls `IPlayerService/GetGameAchievements/v1?appid=…&language=english`, the endpoint the
Steam store itself uses. It needs no key, isn't documented by Valve, and returns `localized_desc`
for hidden achievements whether locked or unlocked. Checked live on 2026-12-16: it filled all
1,128 hidden descriptions then blank in the archive (89 games), and matched every description
previously taken from the Steam client's local cache. Only blanks are filled (and a name that fell
back to the API key); API text is never overwritten. A failed call is best-effort, like the
schema: the record keeps the API's values, and descriptions already archived are kept by the
merge. Refresh-all's unchanged-game skip doesn't apply to a record with a blank hidden
description fetched before this call existed, so the next run backfills it.

A Steam record's `raw` holds both verbatim bodies, `{"player_achievements": …,
"game_achievements": …}` (`steam.RecordRaw`). `game_achievements` also carries fields not modelled
yet: `archived`, `groupid` with a `groups` list naming each group's `dlcappid`, `progress_type`
and min/max progress, and `player_percent_unlocked`. Archived and grouped achievements are a
recent Steam addition. Nothing here reads them yet, so "Mastery milestones" below still treats
Steam as having only an `all` scope. `raw` is only written when both calls succeeded, so a failed one never
replaces a complete pair. Records fetched earlier hold the older shape, `GetPlayerAchievements`'
body alone, until their next refresh.

**Steam per-game stats.** Steam games can define stats beside (or instead of) achievements: Don't
Starve's `furlongs_travelled`, Stardew's `crops`, Team Fortress 2's 247 per-class counters. Each
Steam fetch also calls `GetUserStatsForGame` and `GetSchemaForGame` and stores the result as
`stats` on the record: `key`, the game's `name` (often blank), the player's `value`, and the
schema's `default`. Verified against live responses: Steam leaves out any stat still at its
default, so a stat the schema defines but the player has no reading for keeps a `null` value —
"not reported", never zero. The merge (`mergeStats`) unions by key and never drops a key or
blanks a value, but a reported value is the *latest reading*, even a lower one, since games reset
and spend stats. Only reported values are projected to `stats-summary.yaml`, which
`layouts/partials/game-stats.html` shows; it is written by `WriteAchievementSummary` alongside
`achievement-summary.yaml` and carries no achievement counts.

**A game with stats but no achievements answers `GetPlayerAchievements` with a bare HTTP 500**
(`{"error":"Internal server error"}`), not the 400 "Requested app has no stats" a game with neither
gets. Don't Starve and Totally Accurate Battlegrounds did this, and the tool recorded every refresh
as `unexpected status 500`. `FetchRecord` now takes a 500 as "no achievements" only when the stats
call succeeded and listed none; with no such evidence a 500 is still an error. TABG reports no
stat values at all for this account, so its stats are on record but nothing is projected or shown.

Trackmania and BTD6 records (`archive/nadeo/`, `archive/ninjakiwi/`) have their own shapes — see
their sections below.

Unlocked achievements sort first in date order, locked ones last. Dates are RFC3339 with the
site's UTC offset (DST-correct), which is what Hugo's `time` function expects — no conversion
needed in templates.

`last_played` is a *played* date, not an unlock date, and every provider that can report one does:
Steam's `rtime_last_played`, PSN's, and — since it needs a second endpoint —
RetroAchievements' `API_GetUserRecentlyPlayedGames`. RA's progress endpoint has no such field, so
before that list was walked an RA game's most recent date was whatever it last unlocked, which
sits still for as long as a playthrough is stuck on one achievement. That list is user-level, not
per game, so it's fetched **once per run** and cached for 10 minutes or until Load what's new
(`raRecentlyPlayed` in `internal/commands/achievements.go`) — at RA's ~1 request/1.2s throttle,
re-walking its pages for every game would cost more than the refresh itself. A failure to fetch it
is warned about once per run and ignored: `last_played` falls back to the newest unlock.

This is why history is kept per-achievement rather than collapsed to a start/finish pair: a game
returned to over years (Spelunky's unlocks run 2013 → 2020 with multi-year gaps) has a shape two
dates can't express. It's also why every provider's record is kept separately — the records
genuinely differ, and merging them is a presentation decision, not a storage one.

### Mastery milestones

`mastery[]` records each time a set of achievements was completed, so base-game and DLC mastery
get separate dates. `model.DeriveMastery` reads them off the record, and `Summarize` unions them
into what's already stored:

- **`base`**: the base game. Comes from a PSN platinum (its unlock date), a PSN `default` trophy
  group at 100% when there's no platinum, or a RetroAchievements `mastered`/`completed` award
  (`award_date`). A `beaten-*` award isn't mastery.
- **a PSN group id** (`"001"`, …): that DLC pack's trophy group at 100%. `group` is PSN's
  `trophyGroupId`. Records captured before the field existed were backfilled from their `raw`.
- **`all`**: every achievement the provider listed at the time, on any provider, dated to the
  newest unlock. Steam, Xbox 360 and Exophase don't say which achievements are DLC, so for them
  this is the only scope. A DLC that raises the total and is later cleared shows up as a *second*
  `all` milestone with a larger `unlocked`.

Milestones are **persisted, not just derived**, because they can stop being derivable: a DLC turns
an old 50/50 into 50/60, and an RA set revision can demote `award_kind`. `mergeProvider` folds in
whatever the *old* record qualified for before applying a fetch, and `unionMastery` keeps the
earliest date per milestone (`base` keyed by scope alone, others by scope + size). So nothing a
refresh brings in can remove one.

### Linking a game to external IDs

Add any of these to a game's front matter (blank/omitted is fine — that provider is just
skipped):

```yaml
retroachievements_id: 4650      # numeric ID from the game's retroachievements.org URL
steam_appid: 1145360            # numeric appid from the game's Steam store URL
psn_id: "NPWR16532_00"          # PlayStation trophy-set ID (see below)
ubisoft_id: "12345"             # Ubisoft Connect canonical ID, via Exophase (see below)
xbox_id: 1480657033             # Xbox titleId, via OpenXBL (see below)
googleplay_id: 588451498103     # Google Play Games application id, via Exophase (see below)
```

Set them from the web UI: the new-game form takes RA/Steam IDs, and the provider-IDs form in a
game page's sidebar takes all six. RA/Steam fields accept either the bare number or the full URL
you copied it from (`retroachievements.org/game/4650`, `store.steampowered.com/app/1145360/Hades/`)
and store the bare ID. The suggest panel accepts a pasted URL in front matter too. To find an ID,
Catch up's **New games** list shows every unlinked game on each provider's library with its ID, and
can link it to an existing game in one click.

Everything that walks a game's archive takes `[]model.ProviderLink` (from `Doc.ProviderLinks` or
`GameSummary.ProviderLinks`) rather than a positional `(raID, steamAppID)` pair, and ids are
passed around as a provider-keyed map (`ProviderIDs`), so another achievement provider is a client
package, a row in `providerTable` (`model/archive.go`: key, label, front-matter key, and the
provider-IDs form's label and placeholder, which also fixes `ProviderOrder`), the matching field
in `FrontMatter` and its case in `Doc.providerField`, an entry in `data/providers.yaml` for Hugo
(`TestProvidersYAMLMatchesTable` fails if it differs from the table), a case in
`SaveAchievements`, and a scan function in `commands.Scan`. `GameSummary`, `NewGameFields`, the
provider-IDs form and the new-game file all read the table and carry ids as a provider-keyed `IDs`
map, so they need no edit. Nadeo and Ninja Kiwi are deliberately *not* in that list
(see their sections).

### RetroAchievements subsets

RetroAchievements publishes a bonus achievement set as a **separate game id**, titled
`<base game> [Subset - <name>]` — Professor Layton and the Last Specter's "Mouse Alley" is one.
Left alone every subset shows up in Scan as an unlogged game, and creating it makes a second
entry for a game that already has one. So a subset is *attached* to the game it belongs to
instead, as a second RA id on that game:

```yaml
retroachievements_id: 7601
retroachievements_subsets:
  - 25709                       # Professor Layton … [Subset - Mouse Alley]
```

That's the only place in the schema where one game has two ids on one provider.
`BuildProviderLinks` emits each subset as its own `ProviderLink` with `Subset: true`,
immediately behind the base RA link, so **capture, refresh and projection all pick subsets up
for free** — a game's achievements refresh fetches and merges each set into its own
`archive/retroachievements/<id>.json`, and refresh-all inherits that without knowing subsets exist.
The archive needed no change at all: a subset was always just another game id to it.

**Only the counts are kept apart.** `achievement-summary.yaml` puts a subset on its own
`subsets:` line and leaves it out of the headline `unlocked`/`total` and the `providers:`
breakdown:

```yaml
unlocked: 16          # the game's own set — not 22
total: 40             # not 92
providers:
  - provider: retroachievements
    platform: Nintendo DS
    unlocked: 16
    total: 40
subsets:
  - name: Mouse Alley
    provider: retroachievements
    id: "25709"
    platform: Nintendo DS
    unlocked: 6
    total: 52
    playtime_mins: 202
```

A subset is a bonus set for the same game, not a second copy of it: adding Mouse Alley's 52 to
Last Specter's 40 would restate a 40%-complete game as 24% complete and describe a 92-achievement
set that exists nowhere. Playtime is kept on the subset's line for the same reason — RA reports it
per game id, and the same hours would otherwise be counted twice. `last_played` *is* folded in,
because playing the bonus set is playing the game.

The unlocks themselves stay in the one flat `earned:` list, each tagged `subset: Mouse Alley` —
they were genuinely earned, and the site-wide achievement feed would otherwise silently drop
them. `layouts/partials/game-achievements.html` renders a **Subsets** section under the game's
meter, and both achievement feeds label a tagged row.

**The link is never inferred from the title.** The bulk endpoint Scan runs on carries no parent
field at all, so the `[Subset - …]` convention is only used to *spot* a candidate; the per-game
endpoint's `ParentGameID` is what actually links one, and `commands.AttachSubset` re-checks it
against the target game's own `retroachievements_id` before writing anything — a submitted form
value must not be able to put another game's achievements on this game's page. That costs one
extra RA request per subset row, memoized per process (`raParentCache`), since the New games
list re-derives its scan on every render and RA throttles to ~1.2s a call.

In New games a subset row keeps the usual three parts but swaps the primary button:
**Attach to \<base game\>** when the base game is logged, **Create \<base game\> + attach** when it
isn't (which creates the base game from RA's own report of *it*, as a draft, like everything else
Scan creates), and an ordinary *Correct — create …* only when the parent couldn't be resolved at
all. *Create as* and *Never log this* stay put either way. Attaching a subset also takes it out
of future scans, and the game's page in the web UI lists what's attached to it.

Subsets are display-and-capture only: nothing about them touches `playthroughs.yaml`. They're
deliberately *not* wired into the `subgames:` roster either — a subset is a second achievement
set for one game, not a distinct campaign that could carry its own playthrough.

### PlayStation, via Sony's own trophy API

PSN trophy history is read from **Sony's own trophy API (v2)** — the same one the PS App itself
uses — documented unofficially at
[andshrew's PlayStation-Trophies docs](https://andshrew.github.io/PlayStation-Trophies/#/APIv2)
(reverse-engineered; Sony has never published one). This replaced an earlier version that mirrored
the data through a public Exophase profile; `Source` on `ProviderRecord` exists specifically so a
record fetched the old, mirrored way is distinguishable from one fetched first-party — see
`internal/model/archive.go`. `psn_id` is the `NPWR…` trophy-set ID (`npCommunicationId`), Sony's
own and permanent, and both the old and new clients key the archive on it, so no migration of the
front-matter field was needed.

**Auth is an npsso session cookie, exchanged for a short-lived bearer token — not a stable API
key.** Get one by logging into `store.playstation.com`, then in the same browser visiting
`https://ca.account.sony.com/api/v1/ssocookie`; the response is `{"npsso":"<value>"}`. That value
goes in `PSN_NPSSO` (a real secret, unlike `EXOPHASE_USER` below) and is good for ~2 months. Each
`PSNClient` exchanges it for an OAuth access token (valid ~60 minutes) on first use and reuses it.
The client is shared for the process (`psnClient` in `internal/commands/clients.go`), so a 401
drops the token and exchanges again once; nothing is persisted across runs.

Three calls make up a fetch, all under `/api/trophy/v1` on `m.np.playstation.com`:

1. `users/me/trophyTitles` — every title on the account, including each one's `npServiceName`
   (`"trophy"` for PS3/PS4/Vita, `"trophy2"` for PS5/PC — **required** on the other two calls for
   a `"trophy"` title). Fetched once per run through the scan cache and passed to `FetchRecord`; this is also what
   Catch up's New games scan lists.
2. `npCommunicationIds/{id}/trophyGroups/all/trophies` — each trophy's static metadata: name,
   description, icon, tier (bronze/silver/gold/platinum).
3. `users/me/npCommunicationIds/{id}/trophyGroups/all/trophies` — the account's earned status per
   trophy: unlocked or not, and when.

The client joins 2 and 3 on `trophyId` client-side — no single Sony response carries both, so
`raw` holds both verbatim bodies as `{"definitions": …, "earned": …}`. A
platinum unlock sets `AwardKind`/`AwardDate` on the record, matching how Steam reports "all
achievements". Trophy tier (bronze/silver/gold/platinum) is stored in each achievement's `Tier`
field — a real API field, not a derived guess, and one no other provider has an equivalent for.

There's no lookup UI for `npCommunicationId` in Sony's own apps. Catch up's New games list shows
every unlinked trophy title on the account with its ID, and links it from there.

Records are merged by exactly the same never-lose rules as every other provider — a bad fetch (an
expired `npsso`, a title never launched on this account) updates `last_attempt`/`last_error` and
leaves history alone. Sony's documented rate limit is ~300 requests per 15 minutes (unconfirmed by
Sony itself); `PSNClient` paces requests the same way `RAClient` does.

### Ubisoft, via Exophase

**Ubisoft has no public achievements API at all**, so Ubisoft Connect history is read from a
public [Exophase](https://www.exophase.com) profile instead, which mirrors it including
per-unlock timestamps — the part actually worth archiving. This is the same mechanism PSN used to
use; see git history / the section above if you're wondering why PSN isn't here anymore.

`ubisoft_id` is the canonical ID Exophase reports for the `uplay` environment, from Exophase's own
`canonical_id` field — the archive keys on that rather than on anything Exophase owns, so records
survive the mirror going away.

The ID isn't shown anywhere in Exophase's own UI — `canonical_id` only exists in a JS payload
embedded in the profile page's HTML (see `ExophaseClient.canonicalIDs`). Rather than view-source-diving for
it, use Catch up's New games list: it shows every unlinked game on the configured `EXOPHASE_USER`
profile with its canonical ID, and links it from there.

There are no secrets involved: `EXOPHASE_USER` (`EXOPHASE_PSN_USER` still works as an alias, from
when this also covered PSN) is a public profile name, and the profile just has to be public, with
Ubisoft Connect linked to it. Records are written with `source: exophase` and are merged by
exactly the same never-lose rules as every other provider — a private profile or a failed fetch
updates `last_attempt`/`last_error` and leaves the history alone.

Names, descriptions and locked awards come from the game's page of every award, the same way as
Google Play (see below), except that Ubisoft awards live under `/challenge/` and the page is
`/game/<slug>/challenges/`; `/achievements/` redirects away. Unlike Google Play, **locked Ubisoft
awards are archived**: Ubisoft keys on the award slug, and the tail of each row's link
(`/challenge/<game>/<n>-<slug>`) is that slug, checked live against every earned Far Cry 6 award.
So a locked award and its later unlock merge into one entry. A game with nothing earned has no
award endpoint to find its page from, and gets no locked awards until its first unlock.

Three quirks, all found against live responses:

- Cloudflare serves an interstitial to Go's default `Go-http-client/1.1` User-Agent. Requests
  must send a browser one (`exophaseUserAgent`) — the same class of trap as RA's 403.
- **The JSON API's per-game `meta` omits `canonical_id`.** The real ID only appears in the
  `window.playerGames` payload embedded in the profile HTML, so the client reads both and joins
  them on Exophase's own `master_id`.
- Only the **account** page (`/user/<name>/`) carries the widgets naming each linked service's
  player id; the per-service pages don't, and their usernames differ from the account name
  anyway (Nintendo's is an opaque hash). So the account page is read first and its own
  `data-endpoint` links are followed.

A game linked to more than one provider keeps **both** figures in `achievement-summary.yaml`:
the combined total, and a `providers:` breakdown of the numbers before they were added. The
games list renders the breakdown, because achievement sets don't combine across platforms —
Persona 5 Royal is 53/53 on PS4 and 53/53 on Steam, and "106/106" describes a set that doesn't
exist:

```yaml
unlocked: 106          # still recorded: "how many in all" is a real question,
total: 106             # it just isn't the one the games list asks
providers:
  - provider: steam
    platform: PC
    unlocked: 53
    total: 53
  - provider: psn
    platform: PS4
    unlocked: 53
    total: 53
```

The breakdown is labelled by `platform`, not by provider — `PS4` is what a reader recognises;
`psn` is plumbing. A game on one provider renders the combined figure as before, which is the
same number either way.

### Google Play, via Exophase

**Google's Play Games API answers per app, not per player.** A game's own OAuth client can read
its players' achievements, but nothing lists one player's achievements across games, so — like
Ubisoft — Google Play history is read from the public Exophase profile, where it's linked as the
`android` environment. Same client, same `EXOPHASE_USER`, same never-lose merge, `source:
exophase` on the record.

`googleplay_id` is the **Play Games application id** — a 12-digit number (Balatro is
`588451498103`), Google's own and permanent. Catch up's New games scan offers every unlinked one
with its id. Achievements are keyed on Google's own achievement
id (`CgkI…`) rather than Exophase's slug. The earned feed has only the slug (same as Ubisoft), so
each refresh also reads the game's `/game/<slug>/achievements/` page (`GameAwards`; the game slug
is in each award's `endpoint`) and joins its rows on `masterAwardId` for the real name,
description, points and rarity (`data-average`: the share of Exophase's players tracking the game
who earned it). The page lists locked awards too, but only earned ones are archived — a locked one
has no `CgkI…` key to file it under. Neither the game page nor an award's own page carries Google's
id (checked live). It's best effort: if the page fetch fails the slug
stays as the name, `mergeAchievement` won't let a description-less entry replace a described
one's name, and the next refresh tries again. Parsing is by regexp against live markup
(`testdata/game_achievements.html`), so a layout change shows up as slug names, not lost data.
There's no playtime and no first-played date; there is a
last-played date and Exophase's completion date.

Two quirks, both found against live responses:

- **The games list answers `{"success":false}` for Google Play unless `?environment=android` is
  sent.** Ubisoft's comes back identical either way, so the client always sends it.
- **The profile page's embedded payload — the only place `canonical_id` appears — stops at 50
  games**, and `?page=2` doesn't change that. Google Play gets past it because each achievement id
  is unpadded base64 of a small protobuf whose first field holds the app id
  (`exophase.GooglePlayAppIDFromAchievement`); a game past the 50 is keyed from its first earned
  award, one request each. Checked live against the payload's own ids on a sample of games. Every
  game Exophase lists has at least one unlock, so in practice none are skipped.

### Xbox 360, via OpenXBL

**Microsoft has no public achievements API either.** Unlike Ubisoft, there's no Exophase-style
public mirror for Xbox, so this goes through [OpenXBL](https://xbl.io) instead — an unofficial API
that requires signing in with the actual Microsoft account and creating a personal key on your
xbl.io profile page (`XBLIO_API_KEY`). That key is a real secret, not a public profile name like
`EXOPHASE_USER` — OpenXBL only ever reads the key owner's own account.

Two quirks, found against live responses:

- **The modern per-title achievement endpoint returns an empty list for legacy Xbox 360 titles.**
  A separate endpoint (`/achievements/x360/{xuid}/title/{titleId}`) exists specifically for them,
  and `xbox.FetchRecord` always uses it — there's no non-360 Xbox title in this archive yet.
- **That endpoint only reports achievements that are actually unlocked**, the same shape as
  Exophase's earned list. The total-possible count and last-played date come from a separate
  `player/titleHistory` call instead, which lists every title on the account in one response.

A handful of `archive/xbox/*.json` records were first seeded from a one-time pasted OpenXBL export,
before `XBLIO_API_KEY` existed. Those were summary-only — `unlocked`/`total` set directly, no
per-achievement list — and were written straight to `archive/` rather than through `SaveRecord`,
because `mergeProvider`'s `Summarize` step would silently zero `unlocked` for a record with no list.
Every one has since been refreshed through the live client and now carries real per-achievement data
and a `raw` response. Don't hand-seed a summary-only record again without the same care.

Some of the oldest 360 unlocks come back without a usable date; they're kept as unlocked-but-undated
rather than dropped.

### Trackmania, via Nadeo's own web services

**This is the one provider that doesn't record achievements.** Trackmania's real history is a
personal best time on every track of every official campaign — 625 tracks across the 25 official
campaigns archived so far — and there is no way to express that as unlocked/total. So it has its own record type
(`model.NadeoRecord`), its own merge, its own projection (`campaigns.yaml`), and it is deliberately
**not** part of `ProviderLinks`/`ProviderOrder`. Folding it in would restate Trackmania's headline
meter as hundreds of "achievements" from a set that doesn't exist.

`nadeo_account_id` is the account the service account acts as; it's also the name of the archive
file, `archive/nadeo/<accountId>.json`. The Trackmania game page has a **trackmania seasons**
panel that lists every official campaign next to how much of it is archived, and fetches the
ticked ones as a background job. Only "Current season" is ticked by default. The list is read from
the archive's `raw.campaigns` (every fetch captures the whole campaign list, even a one-season
fetch), so opening the page makes no request. A season newer than the last fetch only appears
after a fetch, which is what the "Current season" box is for. Catch up's Trackmania button fetches
the current season only.

The API is documented (unofficially, by the community) at <https://webservices.openplanet.dev>.
Things worth knowing before touching `providers/nadeo`:

- **Auth is the service-account flow** — a login/password created at trackmania.com, exchanged at
  `/v2/authentication/token/basic` via HTTP basic auth. The older Ubisoft-ticket flow stopped
  working in April 2026; don't implement it. The login is the *service account's*, which is a
  different string from the Ubisoft username.
- **A service account inherits the Ubisoft account it was created on**, and it must be created on
  the account whose times you want. Both record endpoints return the *authenticated account's*
  data; a throwaway account returns an empty archive.

  Openplanet's docs generally recommend *against* binding to a primary account, since a ban would
  affect play — but they carve out an explicit exception for "when your use case requires one
  specific player's authentication information to access their own data", which is this. The
  alternative (`/v2/mapRecords/by-account/`, which reads any account with any token) accepts only
  **one map per request**, so avoiding the binding would mean ~625 requests per capture instead of
  ~2, and a separate account is no protection against an IP ban anyway.

  Because the credentials are a real player's, `nadeoMinInterval` is 500ms and `fetch` defaults to
  the current season only. A full backfill across all 25 official campaigns is ~15 requests and is
  meant to be rare.
- **There are two audiences and their tokens are not interchangeable.** The Live API (campaigns,
  leaderboards) needs `NadeoLiveServices`; the Core API (map metadata, medal times) needs
  `NadeoServices`. Both are fetched and cached separately, in memory only — never persisted, the
  same standing decision as PSN.
- **The account id comes out of the JWT payload**, not a separate call.
- **`mapUid` and `mapId` are different identifiers and are not interchangeable.** The UID is
  generated when a map is saved in the editor, the ID when it's uploaded. Leaderboard calls take
  UIDs; the Core record endpoints take IDs. Both are captured, and the map-metadata call is what
  translates between them — which is why it runs before records on either path.
- **Times are captured at two scopes, and neither can be derived from the other.** A record is
  filed under one leaderboard or another:
  - `scopeType: "Season"` — the best time set *while that campaign was open*. Frozen when the
    season closes. Fetched with `seasonIdList`, one request for every season at once. This is
    what matches the hand-written notes in `playthroughs.yaml`.
  - `scopeType: "PersonalBest"` — the all-time best on the map, which keeps moving when an old
    track is revisited to clean up a medal. Fetched with `mapIdList`, ~150 maps per request. This
    is what the game itself shows, and what the campaign grids display.

  They must be two passes: `mapIdList` and `seasonIdList` both filter every result, so sending
  them together intersects rather than unions. **The response must also be filtered on
  `scopeType`** — a `mapIdList` request carries no season filter, so season-scoped entries come
  back alongside the all-time ones and would otherwise be mistaken for them.

  The gap between the two is the record of having gone back to a track;
  `NadeoTrack.ImprovedSinceSeason` reports when the *medal* (not merely the time) got better, and
  the grid marks those cells.

- **The Live `leaderboard/group/map` is the fallback for the season pass only.** It needs a
  request per 50 maps and reports no dates, but does return zone rankings, which the Core endpoint
  omits. There is no fallback for the all-time pass — the Live leaderboard is season-scoped by
  construction — so if that pass fails the season figure stands in for display and the archive
  keeps whatever all-time value it already had.
  - The Core endpoint works **only for the authenticated account** — others get a 403 — which is
    also why it can't be used from a throwaway service account.
  - `mapIdList` and `seasonIdList` must not both be sent: both filter every result, so together
    they intersect rather than union.
  - It returns at most the **1,000 most recent records**, and that's a ceiling, not a page. Fine
    against 625 campaign tracks, but four more years of campaigns reaches it — and it's worth
    remembering if TOTDs are ever added.
  - `gameMode` is documented as recommended but the client omits it — no filter returns
    everything, which is harmless since results are indexed by `mapId`. Campaign Race maps come
    back as `"TimeAttack"`, confirmed live, if it's ever needed.
  - `medal` is Nadeo's own grade: 0 none, 1 bronze, 2 silver, 3 gold, 4 author. On the first live
    capture it agreed with the medal derived from the map's thresholds on all 25 tracks, which is
    what licenses `NadeoTrack.Medal()` computing it rather than trusting the integer.
- **A `recordScore.time` of `4294967295` is a sentinel, not a time.** It's `math.MaxUint32`, used
  when a map author has set a secret threshold score. `AccountRecord.Usable` filters it, along
  with `removed` entries.
- **The leaderboard endpoint hard-caps at 50 maps per request and silently truncates past that** —
  exceeding it loses data rather than erroring.
- **The map-info endpoint has no item cap but 414s at a request URI of 8220 characters** (~300
  UIDs). Batches are 150.
- **Responses are not 1:1 with requests.** An invalid or unknown `(mapUid, groupUid)` pair is
  omitted from the response rather than returned empty, so results are matched by id — never
  zipped with the request by position.
- **The leaderboard endpoint intermittently returns `[]` for valid parameters.** `recordBatch`
  retries once before concluding a batch has no times.
- Medal thresholds (`authorScore`/`goldScore`/`silverScore`/`bronzeScore`) come from the *map*,
  not the player, which is what lets `NadeoTrack.Medal()` score a time without a second fetch.
  They're captured for undriven tracks too.
- `seasonUid` and `groupUid` are the same identifier for official campaigns. They are not for
  club campaigns, which this doesn't capture.

The `testdata/` fixtures are verbatim response bodies from one scoped season, saved by hand and
trimmed. Re-capture one the same way rather than editing it.

### BTD6, via Ninja Kiwi's data API

Another provider that doesn't record achievements — BTD6's Steam achievement pair already exists
in `achievement-summary.yaml` via `steam_appid`, so this captures the rest of the save instead:
XP/rank, trophies, tower mastery, hero unlocks, map completion across every difficulty and mode,
insta-monkey inventory, knowledge, skins, and claimed achievements (kept for completeness, not
folded into the Steam count — they're a different namespace). It has its own record type
(`model.BTD6Record`), its own merge, its own projection (`btd6-summary.yaml`), and is deliberately
**not** part of `ProviderLinks`/`ProviderOrder`, for the same reason Nadeo isn't.

The API is `https://data.ninjakiwi.com/btd6/save/<oak>` — an unauthenticated GET, keyed entirely by
the OAK token in the URL. There's no discovery call: the stable id this tool keys the archive on
(`ninjakiwi_user_id` in front matter) is a Ninja Kiwi player id obtained separately, not derived
from the OAK token itself — the token is a rotating credential, not an identifier.

The BTD6 game page's refresh button and Catch up's BTD6 button capture it. Things worth knowing:

- **Almost every field is a full snapshot, not an event log.** One response is the player's entire
  current save state, which is why the merge is per-field rather than a union of new entries the
  way achievements or campaign tracks are.
- **Field semantics vary, and blindly taking the max is wrong for some of them.** Cumulative
  counters (XP, lifetime trophies, highest round seen, games played, tracked totals) only grow, so
  those merge by max. But `monkeyMoney` and current `trophies` are spendable/losable, and insta-monkey
  and power quantities are consumable inventory — all of those are point-in-time and take the fresh
  value whenever a fetch succeeds, the same "check field semantics case by case" lesson Nadeo's lap
  times taught (see `mergeNinjaKiwiRecord`'s doc comment).
- **Boolean unlock maps merge by OR** — a tower/hero/upgrade/skin/map-mode once unlocked stays
  unlocked even if a fetch's response is somehow missing it.
- The full response body is also kept verbatim (`Raw`), same reasoning as `NadeoRaw` — this payload
  has far more fields than are modeled/displayed yet.

### Credentials

Copy `.env.example` to `.env` (gitignored) and fill it in. The tool finds that file whether it's
run from this directory or the repo root. Real environment variables always take precedence, so
`RA_API_KEY=... go run .` still overrides the file.

| Variable | What it is |
|---|---|
| `RA_USERNAME` | Your RetroAchievements username |
| `RA_API_KEY` | RetroAchievements API key, from your account settings on retroachievements.org |
| `STEAM_API_KEY` | Steam Web API key, from steamcommunity.com/dev/apikey |
| `STEAM_ID` | Your SteamID64 **or** the vanity name from your profile URL — a vanity name is resolved automatically. `STEAM_USER_ID` is accepted as an alias. |
| `EXOPHASE_USER` | Your Exophase profile name, for Ubisoft Connect and Google Play achievements. **Not a secret** — it's a public profile, which just has to be public. `EXOPHASE_PSN_USER` is accepted as an alias, from when this also covered PSN. |
| `PSN_NPSSO` | npsso session value, for PSN trophies via Sony's own trophy API. **This is a real secret**, and it expires after ~2 months — see "PlayStation, via Sony's own trophy API" above for how to get one. |
| `XBLIO_API_KEY` | Personal API key from xbl.io/console, for Xbox 360 achievements. **This one is a real secret** — it's scoped to your own Microsoft account, unlike `EXOPHASE_USER` above. |
| `NADEO_SERVICE_LOGIN`, `NADEO_SERVICE_PASSWORD` | Trackmania service account, from trackmania.com's service account page, for campaign times. **Both are real secrets**, and the password is shown exactly once at creation. Must be created on the Ubisoft account you actually play on — see "Trackmania, via Nadeo's own web services" above for why. |
| `NINJA_KIWI_OAK` | BTD6 save export token, from in-game Settings > Data > Export Save. **A real secret**, and expires roughly every 90 days — see "BTD6, via Ninja Kiwi's data API" above. |

Steam's achievement/playtime endpoints only return data for a public profile, or your own
profile when the key you're using belongs to that account. Note that per-game achievement
privacy is separate from profile privacy, so an otherwise-public account can still return
"profile is not public" for one game.

### Notes for future maintenance

Every one of these APIs has sharp edges that aren't obvious from their docs, and each one silently
produced wrong or missing output before it was found by running against live data:

- RetroAchievements returns **403 for Go's default `Go-http-client/1.1` User-Agent.** Requests
  must send a descriptive one (`raUserAgent`).
- `API_GetGameInfoAndUserProgress` omits `HighestAwardKind`/`HighestAwardDate` unless **`a=1`**
  is passed — without it every suggestion silently degrades to medium confidence.
- That award date is **RFC3339**, while the per-achievement `DateEarned` fields are zoneless
  SQL datetimes. They need separate parsers (`retroachievements.ParseRAAwardDate` vs `retroachievements.ParseRADate`).
- An unknown RA game ID returns **HTTP 200 with a bare `[]`**, not a 404.
- **`ParentGameID` — the only real link from a subset to its base game — exists on
  `API_GetGameInfoAndUserProgress` and on no bulk endpoint.** `API_GetUserCompletionProgress`
  reports a subset exactly like any other game, distinguishable only by its
  `[Subset - …]` title. A base game answers with an explicit `null` there, which decodes as 0.
- `API_GetUserRecentlyPlayedGames` **caps `c` at 50** whatever you ask for, so a library with more
  than 50 played games needs `o` paging — without it the last-played lookup silently truncates to
  the 50 most recent. Despite the name it returns the user's whole client-tracked history, so a
  game absent from it was never seen by an RA client at all.
- Steam returns **400/401/403 with a useful JSON body** for its expected "no data" cases, so
  the body matters more than the status.
- Steam's API only accepts a 17-digit SteamID64; a vanity name must go through
  `ISteamUser/ResolveVanityURL` first.
- Steam's documented achievement endpoints blank hidden achievements' descriptions; only the
  undocumented `IPlayerService/GetGameAchievements` has them. See "Steam hidden achievements".
- Exophase 403s Go's default User-Agent (Cloudflare), omits `canonical_id` from its JSON API,
  and only exposes per-service player ids on the account page. See "Ubisoft, via Exophase". Its
  games list needs `?environment=` for Google Play, and the HTML payload holding `canonical_id`
  stops at 50 games. See "Google Play, via Exophase".
- PSN's OAuth authorize step hands back its authorization code as a query parameter on a **302
  redirect to a non-resolvable app-scheme URI** (`com.scee.psxandroid.scecompcall://redirect`) —
  the client must not follow it, only read `code` off the `Location` header. And a title whose
  service is `"trophy"` (PS3/PS4/Vita) **requires** `npServiceName=trophy` on every per-title call
  or the API answers as if the title doesn't exist; `"trophy2"` (PS5/PC) titles work with or
  without it. See "PlayStation, via Sony's own trophy API".

The committed `testdata/*.json` fixtures were corrected against live responses — keep them that
way, since a fixture written from the documentation is what let all of the above pass tests
while being broken in practice.

## Projections — achievement counts for the site

The archive lives outside `content/` on purpose (see above), so Hugo can never read it directly.
Housekeeping's **Regenerate summaries** (`commands.Project`) is the projection step: it walks every game with a provider link, sums that
game's `unlocked`/`total` across whichever providers it's linked to (RA 12/40 + Steam 46/54 →
58/94) while also recording each provider separately under `providers:` (and each RA subset under
`subsets:`), plus total playtime summed across whichever providers report it (Steam always has; RA
added `UserTotalPlaytime` in late 2025, so older archived RA records may predate it and simply have
none), and `last_played`. Subset playtime is left out, since RA reports it per game id and summing
it double-counts; a subset's `last_played` *is* folded in. It also flattens every *unlocked* achievement across those providers into
an `earned:` list (name, description, date, points, hardcore, icon, provider, platform, hidden,
subset), oldest first. Each provider and subset carries its `mastery:` milestones, and the top-level
`mastered:` is the earliest `base` or `all` milestone across the game's providers (subsets
excluded). That date is what makes a game "mastered" on the site
(`layouts/partials/game-mastery.html`). The
result is written to `content/games/<slug>/achievement-summary.yaml` — no `raw` and no locked
achievements, only what the site displays: the games list's meters, each game's achievements
section (`layouts/partials/game-achievements.html`), and the site-wide feed
(`games-achievements.html`).

It also re-derives every game's `status:` from its playthroughs (`mutate.SyncGameStatus`, see "How
front matter is edited"). That's how a hand edit to a `playthroughs.yaml` reaches the game's status.

Trackmania and BTD6 have projections of their own (`campaigns.yaml`, `btd6-summary.yaml`), written
by their own fetches. Regenerate summaries also rebuilds `campaigns.yaml`.

It only ever reads what's already in `archive/` — **no API calls**, so it's safe and fast to
re-run any time the projection needs rebuilding (after the summary's shape changes) without
touching credentials or rate limits. New games/Backlog, the per-game refresh button, and
refresh-all already call the same write for whichever game they just touched, so a full run is
only needed after a change to what a summary contains, or to pick up an archive or
`playthroughs.yaml` edited by hand.

A game with nothing archived for any provider gets no file — not a `0/0` one — and any stale
file left over from a cleared or relinked provider ID is removed rather than shown. A Steam game
with playtime but no achievements at all still gets one, just without the achievement line. The games list
(`layouts/games/taxonomy.html`) reads the file via `.Resources.Get`, which is silently absent for
those games, so the achievement count just doesn't render rather than showing a wrong or empty
count. Like `playthroughs.yaml`, the file is covered by `content/games/_index.md`'s
`_build.publishResources: false` cascade — Hugo can read it at build time, but it's never copied
to the public site.

### Not implemented (by design)

No editing the markdown body from within the tool after creation, no
per-playthrough attribution (see above — the API data doesn't support it), and no direct reads of `archive/` from Hugo (everything the site shows goes through a
projection). The rules not to undo are in the repo's `CLAUDE.md`.

### Known gaps

Things that don't exist yet, as distinct from things left out on purpose:

- **Ubisoft games past Exophase's first 50 are skipped.** The `window.playerGames` payload that
  carries `canonical_id` isn't paginated, and Ubisoft has no fallback (Google Play decodes the app
  id out of its award ids). A game whose canonical id can't be resolved is skipped, never guessed.
- **Nintendo is on the Exophase profile but not archived.** Switch has no achievements, only
  playtime and last-played, so it needs a record shape that doesn't pretend otherwise (as Nadeo and
  Ninja Kiwi each got) before it's added.
- **Only Xbox 360 titles are captured.** Scan leaves other Xbox titles out with a notice, because
  the x360 endpoint would archive an empty record that looks like a real 0/N. Modern titles need a
  second fetch path in `providers/xbox`, verified against a live modern title first.
- **Nothing detaches a subset.** Attaching is a button on Catch up's New games; undoing it means
  deleting the id from `retroachievements_subsets:` by hand. The archive record survives either way.
- **Planned replays have no delete path.** Removing one is a hand edit, which the file's generated
  banner allows. (It stays that way because nothing removes an entry from `playthroughs[]` by index.)
- **`raParentCache` (a subset's parent lookup) is memoized per process, not persisted.** Every
  server restart pays the ~1.2s RA call again per unattached subset row. Fine at one subset; it
  needs a persisted cache before the count grows much.
- **First-finished is computed twice**, in `firstFinished` (Go) and
  `layouts/partials/game-first-finished.html`, kept in step by hand.

### Rules that live on the Hugo side

- The per-entry "last activity" rule (the latest session's finish or start, otherwise the entry's
  own) lives only in `layouts/partials/entry-last-activity.html`. `game-last-played.html`,
  `games-timeline.html` and `games-log.html` all call it; don't inline it again.
- Only `game-last-played.html` maxes `achievement-summary.yaml`'s `last_played` against logged
  playthroughs, on purpose: a refreshed archive can be more recent than any logged session. The
  timeline and year rows stay on logged activity only, because stretching a bar to an archive date
  would draw play with no session behind it.

### Tests

Tests never reach the internet. Every package that makes HTTP calls runs through
`testutil.RunOffline` (`main_test.go`), which refuses non-loopback requests and fails the run even
if the code swallowed the error. If it fires, stub the endpoint it names; don't loosen the guard.
Live checks belong outside `go test ./...`.
