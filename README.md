# TweetDuck

Twitter Archive to DuckDB Importer & Search CLI

TweetDuckは、TwitterアーカイブのZIPファイルからデータを抽出してDuckDBデータベースにインポートし、コマンドラインから検索するGoプログラムです。2025年以降の形式のTwitterアーカイブに対応しています。

生成AIエージェント（Claude Codeなど）から過去のツイートを検索させる用途を想定しており、出力はデフォルトでJSON Linesです。

## 機能

- **最新形式対応**: TwitterアーカイブZIPファイルの自動解析
- **包括的データ抽出**: ツイート、削除済みツイート、リプライ、URL、ハッシュタグ、メンション、メディア、フォロワー、フォロイング
- **分割ファイル対応**: `tweets-part1.js` のようにパート分割されたアーカイブも全件取り込み
- **検索CLI**: キーワード・期間・属性でのフィルタ検索と、任意のSQLクエリ
- **読み取り専用**: 検索系コマンドはDB を read-only で開くため、クエリでデータが壊れない
- **重複データ処理**: INSERT OR IGNOREによる重複データの自動処理

## 必要要件

- Go 1.21以上
- DuckDBライブラリ（自動取得）

## インストール

```bash
git clone <repository-url>
cd tweetduck
go mod tidy
go build -o tweetduck
```

## 使用方法

### インポート

```bash
./tweetduck import --archive="path/to/twitter-archive.zip" --db="tweets.duckdb"
./tweetduck import -a archive.zip -d tweets.duckdb --verbose   # 詳細ログ
```

3万件程度のアーカイブで15秒ほどで完了します。同じDBに再実行しても重複は追加されません。

### 検索

```bash
./tweetduck search ドクペ                            # キーワード検索
./tweetduck search Claude MCP                       # 複数キーワードはAND
./tweetduck search --since 2025-01-01 --has-media
./tweetduck search --reply-to gosukenator -n 50
./tweetduck search ドクペ --format table              # 人が読む用
```

キーワードは大文字小文字を区別しない部分一致です。日本語もそのまま検索できます。

主なオプション:

- `--since` / `--until`: 期間指定（YYYY-MM-DD、両端を含む）
- `--mentions` / `--reply-to`: メンション先・リプライ先のスクリーンネーム
- `--has-media` / `--has-url` / `--no-retweets`
- `--include-deleted` / `--only-deleted`: 削除済みツイートの扱い（デフォルトは除外）
- `--oldest-first`: 古い順（デフォルトは新しい順）
- `-n`, `--limit`: 最大件数（デフォルト20）
- `-f`, `--format`: `jsonl`（デフォルト）/ `json` / `table`

### SQLクエリ

```bash
./tweetduck query "SELECT text, created_at FROM tweets WHERE lang = 'ja'" -n 5

# 年ごとのツイート数（集計時は -n 0 で自動LIMITを無効化）
./tweetduck query "SELECT year(created_at) y, count(*) n FROM tweets GROUP BY y ORDER BY y" -n 0 -f table

# よく使うハッシュタグ（配列カラムはunnestで展開）
./tweetduck query "SELECT tag, count(*) n FROM (SELECT unnest(hashtags) tag FROM tweets) GROUP BY tag ORDER BY n DESC" -n 10
```

DBは read-only で開かれるため、`DELETE` や `DROP` はDuckDB側で拒否されます。`LIMIT` を書かなかった場合は自動で `LIMIT 100` が付きます（`-n 0` で無効化）。

### スキーマの確認

```bash
./tweetduck schema
```

## データベーススキーマ

### tweets テーブル

| カラム | 型 | 説明 |
| --- | --- | --- |
| `id` | VARCHAR | ツイートID（主キー） |
| `text` | TEXT | ツイート本文。リンクは `t.co` の短縮URLのまま |
| `created_at` | TIMESTAMP | 作成日時（UTC） |
| `retweet_count` | INTEGER | リツイート数 |
| `favorite_count` | INTEGER | お気に入り数 |
| `retweeted` | BOOLEAN | リツイート済みフラグ |
| `favorited` | BOOLEAN | お気に入り済みフラグ |
| `source` | TEXT | 投稿元アプリケーション（HTMLのanchorタグ形式） |
| `lang` | VARCHAR(10) | 言語コード |
| `deleted` | BOOLEAN | 削除済みツイートなら true |
| `in_reply_to_status_id` | VARCHAR | リプライ先ツイートID |
| `in_reply_to_user_id` | VARCHAR | リプライ先ユーザーID |
| `in_reply_to_screen_name` | VARCHAR | リプライ先スクリーンネーム |
| `urls` | VARCHAR[] | 展開後のURL（`t.co` ではない実URL） |
| `hashtags` | VARCHAR[] | ハッシュタグ（`#` なし） |
| `mentions` | VARCHAR[] | メンション先（`@` なし） |
| `media_urls` | VARCHAR[] | 画像・動画URL |
| `media_types` | VARCHAR[] | `photo` / `video` / `animated_gif`。`media_urls` と同じ並び |

### followers / following テーブル

- `follower_id` / `following_id` (VARCHAR): ユーザーID（主キー）
- `user_link` (TEXT): Twitterへのリンク

アーカイブにはスクリーンネームが含まれないため、IDとリンクのみです。

## 注意点

- **全文検索インデックスは作っていません。** DuckDBの `fts` 拡張は空白区切りでトークン化するため、日本語では1ツイートが1トークンになり検索がヒットしません。3万件規模なら部分一致でも15ms程度なので、`ILIKE` ベースの検索にしています。
- **リツイートは本文が `RT @user:` で始まる形で保存されます。** `retweeted` カラムはほぼ常に false で、RTの判定には使えません。
- **アーカイブに含まれるのは自分のツイートのみです。** 相手からのリプライは入っていないため、スレッドは自分側からしか復元できません。
- `deleted-tweets.js` のツイートも `deleted = true` として同じテーブルに入ります。`search` はデフォルトで除外しますが、`query` では明示的に `WHERE NOT deleted` が必要です。

## 対応アーカイブ形式

- `data/tweets.js` および `data/deleted-tweets.js`（`tweets-part1.js` 等の分割にも対応）
- `data/follower.js` および `data/following.js`
- JavaScript形式データファイル（`window.YTD.*` 形式）

## ライセンス

MIT License
