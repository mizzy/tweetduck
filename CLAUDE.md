# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Overview

TweetDuck imports a Twitter archive ZIP into a DuckDB file and searches it from the CLI. It is built for driving from an AI agent, so search output defaults to JSON Lines. See README.md for user-facing flags and the full schema.

To search an existing archive, use the `tweetduck-search` skill in `.claude/skills/` rather than reading this file — it documents the query surface and its pitfalls.

## Commands

```bash
go build -o tweetduck .        # go-duckdb uses cgo; first build is slow
go vet ./...
gofmt -l .

./tweetduck import -a archive.zip -d tweets.duckdb --verbose
./tweetduck schema -d tweets.duckdb
./tweetduck search <keyword> -d tweets.duckdb
./tweetduck query "<sql>" -d tweets.duckdb
```

There are no tests. When adding them: `go test ./...`, single test with `go test -run TestName ./...`.

## Architecture

`package main`, split by responsibility:

- `main.go` — cobra root, shared persistent flags (`--db`, `--archive`, `--verbose`), and the `import` subcommand. The root command also still accepts `--archive` directly so the pre-subcommand invocation keeps working.
- `importer.go` — ZIP → DuckDB. `Importer.Import()` is the pipeline: open DB → `createTables()` → `extractArchive()` (whole archive into memory) → `importTweets()` ×2 (live, then deleted) → followers → following.
- `query.go` — shared read path: `openReadOnly()` and `runQuery()`, plus the jsonl/json/table writers.
- `cmd_query.go`, `cmd_schema.go`, `cmd_search.go` — one subcommand each.

## Non-obvious constraints

Things that will bite when changing this code:

- **`.js` data files are not JSON.** Each starts with `window.YTD.<name>.partN = ` followed by a JSON array. `parseDataFile` strips it by slicing from the first `[`.
- **File matching is anchored regex on the base name**, not `strings.Contains`. This is load-bearing: `Contains("tweets.js")` also matches `deleted-tweets.js`, and an earlier version assigned rather than appended, so one silently overwrote the other. Results are appended so multi-part archives (`tweets-part1.js`) import fully.
- **`[]string` cannot be bound to a `VARCHAR[]` column.** Values go through `from_json(?::JSON, '["VARCHAR"]')` with `duckList()` producing the JSON. `CAST(? AS VARCHAR[])` looks like it works and does **not** error — it keeps the quotes as part of each element, silently corrupting the data. The `json` extension is loaded in `createTables()` for this.
- **No FTS index, deliberately.** DuckDB's `fts` tokenizes on whitespace, so Japanese collapses to one token per tweet and term queries return zero rows. Measured: `ILIKE` over ~30k rows is ~15ms. Do not "optimize" search by adding `create_fts_index`.
- **Each subcommand owns its own format variable** (`queryFormat`, `schemaFormat`, `searchFormat`). A single shared global gets bound by all three `init()` functions and the last one wins, which silently overrides the other commands' defaults.
- **`applyDefaultLimit` only appends to SELECT-shaped statements.** Appending `LIMIT` to a rejected `DELETE` replaces DuckDB's real read-only error with a bogus syntax error.
- **Read-only mode is the write barrier.** Verified that DELETE/DROP/UPDATE/CREATE/ATTACH and multi-statement smuggling are all rejected; there is no SQL parsing/allowlist, and none is needed.
- **Row-level import failures are logged and skipped**, not returned. The count is reported to stdout when non-zero, but details need `--verbose`.

## Archive data quirks

Verified against a real 29k-tweet archive:

- `full_text` is always present; `in_reply_to_*` only on replies (~23%).
- Media lives under `extended_entities.media` — `entities.media` holds only the first image of a multi-photo tweet.
- Counts (`retweet_count`, `favorite_count`) are JSON **strings**, and `created_at` uses the layout `"Mon Jan 02 15:04:05 -0700 2006"`.
- Retweets are stored as text prefixed `RT @user:`; the `retweeted` boolean is not a reliable indicator.
- Timestamps can be corrupt in the source data (one tweet dated 2002, before Twitter existed). Not a parsing bug — do not "fix" it in the importer.
