---
name: tweetduck-search
description: Search the user's Twitter/X archive stored in a DuckDB database via the tweetduck CLI, building the database from an archive ZIP in ~/Downloads first if it does not exist yet. Use when asked about their past tweets — what they said about a topic, when they first mentioned something, who they replied to, tweet statistics over time, or links and images they posted.
---

# Searching the Twitter archive

The archive lives in a DuckDB file built by `tweetduck import`. Query it with the
`tweetduck` CLI. The database is always opened read-only, so no query can damage it.

Pass `--db <path>` if the database is not `tweets.duckdb` in the working directory.

## Setup — if the database does not exist yet

Only needed when `tweets.duckdb` is missing. Check first; if it is there, skip
straight to searching.

```bash
# 1. Build the CLI if the binary is missing
[ -x ./tweetduck ] || go build -o tweetduck .

# 2. Find the most recent archive (named twitter-YYYY-MM-DD-<hash>.zip)
ls -1 ~/Downloads/twitter-*.zip | sort | tail -1

# 3. Import it — takes ~15s for 30k tweets
./tweetduck import -a "$(ls -1 ~/Downloads/twitter-*.zip | sort | tail -1)" -d tweets.duckdb
```

The filename embeds the export date, so `sort | tail -1` picks the newest export
rather than the most recently downloaded file.

Handle these cases rather than guessing:

- **No ZIP in `~/Downloads`** — stop and tell the user; the archive has to be
  requested from X and downloaded first. Do not search other directories at random.
- **Several ZIPs** — the newest is normally right, but say which one was used, since
  an older export silently means missing recent tweets.
- **Import fails** — re-run with `--verbose`. Do not fall back to reading the ZIP
  directly.

Re-running the import against an existing database is safe: rows are inserted with
`INSERT OR IGNORE`, so a newer archive tops up the database without duplicating
anything. It does not remove tweets that were deleted upstream.

## Pick the right command

- **`tweetduck search`** — keyword and filter search. Use this by default.
- **`tweetduck query "<sql>"`** — aggregation, grouping, or anything `search` cannot express.
- **`tweetduck schema`** — run before writing SQL if unsure about columns.

Output is JSON Lines by default (`--format table` for humans, `--format json` for
a single array).

## search

```bash
tweetduck search ドクペ                          # substring, case-insensitive
tweetduck search Claude MCP                     # multiple keywords are ANDed
tweetduck search --since 2025-01-01 --has-media
tweetduck search --reply-to gosukenator -n 50
```

Flags: `--since` / `--until` (YYYY-MM-DD, both inclusive), `--mentions`,
`--reply-to`, `--has-media`, `--has-url`, `--no-retweets`, `--include-deleted`,
`--only-deleted`, `--oldest-first`, `-n/--limit` (default 20).

Keywords match as **substrings**, which is what makes Japanese work. Do not try
to use `match_bm25` or an FTS index — none is built, deliberately (see Gotchas).

## query

`SELECT`-style statements only; writes are rejected by DuckDB. A `LIMIT 100` is
appended automatically when the statement has none — pass `-n 0` to disable it
for aggregate queries that must scan everything.

```bash
# Tweets per year
tweetduck query "SELECT year(created_at) y, count(*) n FROM tweets GROUP BY y ORDER BY y" -n 0 -f table

# Most-used hashtags — array columns need unnest
tweetduck query "SELECT tag, count(*) n FROM (SELECT unnest(hashtags) tag FROM tweets) GROUP BY tag ORDER BY n DESC" -n 10

# Most-linked domains
tweetduck query "SELECT regexp_extract(u, 'https?://([^/]+)', 1) d, count(*) n FROM (SELECT unnest(urls) u FROM tweets) GROUP BY d ORDER BY n DESC" -n 15

# Reconstruct a reply thread
tweetduck query "SELECT created_at, text FROM tweets WHERE in_reply_to_status_id = '1234567890' OR id = '1234567890' ORDER BY created_at"
```

## Schema

`tweets` — one row per tweet:

| column | type | notes |
| --- | --- | --- |
| `id` | VARCHAR | primary key |
| `text` | TEXT | full text; links appear as `t.co` shortlinks |
| `created_at` | TIMESTAMP | UTC |
| `retweet_count`, `favorite_count` | INTEGER | |
| `retweeted`, `favorited` | BOOLEAN | |
| `source` | TEXT | posting app, as an HTML anchor tag |
| `lang` | VARCHAR | |
| `deleted` | BOOLEAN | true for tweets from `deleted-tweets.js` |
| `in_reply_to_status_id`, `in_reply_to_user_id`, `in_reply_to_screen_name` | VARCHAR | NULL unless a reply |
| `urls` | VARCHAR[] | expanded (non-`t.co`) URLs |
| `hashtags`, `mentions` | VARCHAR[] | without `#` / `@` |
| `media_urls`, `media_types` | VARCHAR[] | positionally aligned; type is `photo`, `video`, or `animated_gif` |

`followers` (`follower_id`, `user_link`) and `following` (`following_id`,
`user_link`) hold IDs only — the archive contains no screen names for them.

## Gotchas

- **Full-text search does not exist here.** DuckDB's `fts` extension tokenizes on
  whitespace, so it silently returns zero rows for Japanese. Use `ILIKE` /
  `search`. A full scan of ~30k tweets takes about 15ms, so this costs nothing.
- **Deleted tweets are excluded by default** in `search`, but `query` sees all
  rows — add `WHERE NOT deleted` when writing SQL, unless you want them.
- **Retweets are stored as text beginning `RT @user:`**, not as a flag. The
  `retweeted` column is almost always false and is not a reliable RT indicator.
- **Array columns need `unnest`** to group by, and `list_contains(col, 'x')` to
  filter.
- **`text` contains `t.co` shortlinks**, not the real destination. Read the
  `urls` column for the actual link.
- The archive holds only the user's own tweets. Replies *to* them are absent, so
  a thread can be reconstructed only from their side.
- One tweet has a corrupt 2002 timestamp from the source data (Twitter launched
  in 2006). Filter `created_at >= '2006-01-01'` for date-range statistics.
