package main

import (
	"archive/zip"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	_ "github.com/marcboeker/go-duckdb"
)

type Importer struct {
	archivePath string
	dbPath      string
	verbose     bool
	db          *sql.DB
}

// Twitter splits large data files into numbered parts (tweets.js,
// tweets-part1.js, ...). Match on the base name so every part is picked up and
// so that deleted-tweets.js is never mistaken for tweets.js.
var (
	tweetsFileRe        = regexp.MustCompile(`^tweets(-part\d+)?\.js$`)
	deletedTweetsFileRe = regexp.MustCompile(`^deleted-tweets(-part\d+)?\.js$`)
	followerFileRe      = regexp.MustCompile(`^follower(-part\d+)?\.js$`)
	followingFileRe     = regexp.MustCompile(`^following(-part\d+)?\.js$`)
)

type Entities struct {
	Hashtags []struct {
		Text string `json:"text"`
	} `json:"hashtags"`
	UserMentions []struct {
		ScreenName string `json:"screen_name"`
	} `json:"user_mentions"`
	URLs []struct {
		ExpandedURL string `json:"expanded_url"`
	} `json:"urls"`
}

type Media struct {
	MediaURLHTTPS string `json:"media_url_https"`
	Type          string `json:"type"`
}

type Tweet struct {
	ID                  string   `json:"id_str"`
	Text                string   `json:"full_text"`
	CreatedAt           string   `json:"created_at"`
	RetweetCount        string   `json:"retweet_count"`
	FavoriteCount       string   `json:"favorite_count"`
	Retweeted           bool     `json:"retweeted"`
	Favorited           bool     `json:"favorited"`
	Source              string   `json:"source"`
	Lang                string   `json:"lang"`
	InReplyToStatusID   string   `json:"in_reply_to_status_id_str"`
	InReplyToUserID     string   `json:"in_reply_to_user_id_str"`
	InReplyToScreenName string   `json:"in_reply_to_screen_name"`
	Entities            Entities `json:"entities"`
	// Multi-photo tweets list every image only under extended_entities;
	// entities.media holds just the first one.
	ExtendedEntities struct {
		Media []Media `json:"media"`
	} `json:"extended_entities"`
}

type TweetWrapper struct {
	Tweet Tweet `json:"tweet"`
}

type FollowerWrapper struct {
	Follower struct {
		AccountID string `json:"accountId"`
		UserLink  string `json:"userLink"`
	} `json:"follower"`
}

type FollowingWrapper struct {
	Following struct {
		AccountID string `json:"accountId"`
		UserLink  string `json:"userLink"`
	} `json:"following"`
}

type TwitterArchive struct {
	Tweets        []TweetWrapper
	DeletedTweets []TweetWrapper
	Followers     []FollowerWrapper
	Following     []FollowingWrapper
}

func NewImporter(archivePath, dbPath string, verbose bool) *Importer {
	return &Importer{
		archivePath: archivePath,
		dbPath:      dbPath,
		verbose:     verbose,
	}
}

func (i *Importer) log(format string, args ...interface{}) {
	if i.verbose {
		log.Printf(format, args...)
	}
}

func (i *Importer) Import() error {
	var err error
	i.db, err = sql.Open("duckdb", i.dbPath)
	if err != nil {
		return fmt.Errorf("failed to open database: %w", err)
	}
	defer i.db.Close()

	if err := i.createTables(); err != nil {
		return fmt.Errorf("failed to create tables: %w", err)
	}

	archive, err := i.extractArchive()
	if err != nil {
		return fmt.Errorf("failed to extract archive: %w", err)
	}

	if err := i.importTweets(archive.Tweets, false); err != nil {
		return fmt.Errorf("failed to import tweets: %w", err)
	}

	if err := i.importTweets(archive.DeletedTweets, true); err != nil {
		return fmt.Errorf("failed to import deleted tweets: %w", err)
	}

	if err := i.importFollowers(archive.Followers); err != nil {
		return fmt.Errorf("failed to import followers: %w", err)
	}

	if err := i.importFollowing(archive.Following); err != nil {
		return fmt.Errorf("failed to import following: %w", err)
	}

	return nil
}

func (i *Importer) createTables() error {
	// The json extension supplies from_json, used to populate the VARCHAR[]
	// columns below.
	if _, err := i.db.Exec(`INSTALL json; LOAD json;`); err != nil {
		return fmt.Errorf("failed to load json extension: %w", err)
	}

	queries := []string{
		`CREATE TABLE IF NOT EXISTS tweets (
			id VARCHAR PRIMARY KEY,
			text TEXT,
			created_at TIMESTAMP,
			retweet_count INTEGER,
			favorite_count INTEGER,
			retweeted BOOLEAN,
			favorited BOOLEAN,
			source TEXT,
			lang VARCHAR(10),
			deleted BOOLEAN,
			in_reply_to_status_id VARCHAR,
			in_reply_to_user_id VARCHAR,
			in_reply_to_screen_name VARCHAR,
			urls VARCHAR[],
			hashtags VARCHAR[],
			mentions VARCHAR[],
			media_urls VARCHAR[],
			media_types VARCHAR[]
		)`,
		`CREATE TABLE IF NOT EXISTS followers (
			follower_id VARCHAR PRIMARY KEY,
			user_link TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS following (
			following_id VARCHAR PRIMARY KEY,
			user_link TEXT
		)`,
	}

	for _, query := range queries {
		if _, err := i.db.Exec(query); err != nil {
			return err
		}
	}

	i.log("Created database tables")
	return nil
}

// No full-text index is built here on purpose. DuckDB's fts extension
// tokenizes on whitespace and punctuation, so Japanese text — which has no word
// spacing — collapses into a single token per tweet and never matches a term
// query. At archive scale (~30k rows) a substring scan runs in ~15ms, so
// `search` uses ILIKE instead, which works in every language.

func (i *Importer) extractArchive() (*TwitterArchive, error) {
	reader, err := zip.OpenReader(i.archivePath)
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	archive := &TwitterArchive{}
	i.log("Scanning ZIP file contents...")

	for _, file := range reader.File {
		name := path.Base(file.Name)
		switch {
		case tweetsFileRe.MatchString(name):
			tweets, err := parseDataFile[TweetWrapper](file)
			if err != nil {
				return nil, fmt.Errorf("failed to parse %s: %w", file.Name, err)
			}
			archive.Tweets = append(archive.Tweets, tweets...)
			i.log("Parsed %d tweets from %s", len(tweets), file.Name)
		case deletedTweetsFileRe.MatchString(name):
			tweets, err := parseDataFile[TweetWrapper](file)
			if err != nil {
				return nil, fmt.Errorf("failed to parse %s: %w", file.Name, err)
			}
			archive.DeletedTweets = append(archive.DeletedTweets, tweets...)
			i.log("Parsed %d deleted tweets from %s", len(tweets), file.Name)
		case followerFileRe.MatchString(name):
			followers, err := parseDataFile[FollowerWrapper](file)
			if err != nil {
				return nil, fmt.Errorf("failed to parse %s: %w", file.Name, err)
			}
			archive.Followers = append(archive.Followers, followers...)
			i.log("Parsed %d followers from %s", len(followers), file.Name)
		case followingFileRe.MatchString(name):
			following, err := parseDataFile[FollowingWrapper](file)
			if err != nil {
				return nil, fmt.Errorf("failed to parse %s: %w", file.Name, err)
			}
			archive.Following = append(archive.Following, following...)
			i.log("Parsed %d following from %s", len(following), file.Name)
		}
	}

	i.log("Extracted archive: %d tweets, %d deleted tweets, %d followers, %d following",
		len(archive.Tweets), len(archive.DeletedTweets), len(archive.Followers), len(archive.Following))

	return archive, nil
}

// parseDataFile reads one of the archive's .js data files. They are not JSON:
// each starts with a `window.YTD.<name>.partN = ` assignment followed by a JSON
// array, so the prefix is stripped before unmarshalling.
func parseDataFile[T any](file *zip.File) ([]T, error) {
	rc, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	content, err := io.ReadAll(rc)
	if err != nil {
		return nil, err
	}

	contentStr := string(content)
	jsonStart := strings.Index(contentStr, "[")
	if jsonStart == -1 {
		return nil, fmt.Errorf("invalid %s format: no JSON array found", file.Name)
	}

	var records []T
	if err := json.Unmarshal([]byte(contentStr[jsonStart:]), &records); err != nil {
		return nil, err
	}
	return records, nil
}

// duckList renders a Go slice as a JSON array for binding to a VARCHAR[]
// column. The driver cannot bind []string directly, and CAST(json AS VARCHAR[])
// is not a valid conversion — it keeps the quotes as part of each element — so
// the INSERT wraps these in from_json(?::JSON, '["VARCHAR"]') instead.
func duckList(values []string) string {
	if values == nil {
		values = []string{}
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		return "[]"
	}
	return string(encoded)
}

func (i *Importer) importTweets(tweets []TweetWrapper, deleted bool) error {
	if len(tweets) == 0 {
		return nil
	}

	stmt, err := i.db.Prepare(`INSERT OR IGNORE INTO tweets
		(id, text, created_at, retweet_count, favorite_count, retweeted, favorited,
		 source, lang, deleted, in_reply_to_status_id, in_reply_to_user_id,
		 in_reply_to_screen_name, urls, hashtags, mentions, media_urls, media_types)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?,
		        from_json(?::JSON, '["VARCHAR"]'), from_json(?::JSON, '["VARCHAR"]'),
		        from_json(?::JSON, '["VARCHAR"]'), from_json(?::JSON, '["VARCHAR"]'),
		        from_json(?::JSON, '["VARCHAR"]'))`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	label := "tweets"
	if deleted {
		label = "deleted tweets"
	}

	imported, skipped := 0, 0
	for _, tweetWrapper := range tweets {
		tweet := tweetWrapper.Tweet
		if tweet.CreatedAt == "" {
			i.log("Skipping tweet %s: empty created_at", tweet.ID)
			skipped++
			continue
		}

		createdAt, err := time.Parse("Mon Jan 02 15:04:05 -0700 2006", tweet.CreatedAt)
		if err != nil {
			i.log("Failed to parse date for tweet %s: %v", tweet.ID, err)
			skipped++
			continue
		}

		urls := make([]string, 0, len(tweet.Entities.URLs))
		for _, u := range tweet.Entities.URLs {
			if u.ExpandedURL != "" {
				urls = append(urls, u.ExpandedURL)
			}
		}

		hashtags := make([]string, 0, len(tweet.Entities.Hashtags))
		for _, h := range tweet.Entities.Hashtags {
			hashtags = append(hashtags, h.Text)
		}

		mentions := make([]string, 0, len(tweet.Entities.UserMentions))
		for _, m := range tweet.Entities.UserMentions {
			mentions = append(mentions, m.ScreenName)
		}

		mediaURLs := make([]string, 0, len(tweet.ExtendedEntities.Media))
		mediaTypes := make([]string, 0, len(tweet.ExtendedEntities.Media))
		for _, m := range tweet.ExtendedEntities.Media {
			mediaURLs = append(mediaURLs, m.MediaURLHTTPS)
			mediaTypes = append(mediaTypes, m.Type)
		}

		_, err = stmt.Exec(
			tweet.ID,
			tweet.Text,
			createdAt,
			parseCount(tweet.RetweetCount),
			parseCount(tweet.FavoriteCount),
			tweet.Retweeted,
			tweet.Favorited,
			tweet.Source,
			tweet.Lang,
			deleted,
			nullIfEmpty(tweet.InReplyToStatusID),
			nullIfEmpty(tweet.InReplyToUserID),
			nullIfEmpty(tweet.InReplyToScreenName),
			duckList(urls),
			duckList(hashtags),
			duckList(mentions),
			duckList(mediaURLs),
			duckList(mediaTypes),
		)
		if err != nil {
			i.log("Failed to insert tweet %s: %v", tweet.ID, err)
			skipped++
		} else {
			imported++
		}
	}

	i.log("Imported %d %s (%d skipped)", imported, label, skipped)
	if skipped > 0 {
		fmt.Printf("Warning: skipped %d of %d %s (run with --verbose for details)\n",
			skipped, len(tweets), label)
	}
	return nil
}

// parseCount converts the string-encoded counters used by the archive format.
func parseCount(s string) int {
	if s == "" {
		return 0
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

func nullIfEmpty(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

func (i *Importer) importFollowers(followers []FollowerWrapper) error {
	stmt, err := i.db.Prepare(`INSERT OR IGNORE INTO followers
		(follower_id, user_link) VALUES (?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	imported := 0
	for _, followerWrapper := range followers {
		follower := followerWrapper.Follower
		_, err = stmt.Exec(follower.AccountID, follower.UserLink)
		if err != nil {
			i.log("Failed to insert follower %s: %v", follower.AccountID, err)
		} else {
			imported++
		}
	}

	i.log("Imported %d followers", imported)
	return nil
}

func (i *Importer) importFollowing(following []FollowingWrapper) error {
	stmt, err := i.db.Prepare(`INSERT OR IGNORE INTO following
		(following_id, user_link) VALUES (?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	imported := 0
	for _, followingWrapper := range following {
		follow := followingWrapper.Following
		_, err = stmt.Exec(follow.AccountID, follow.UserLink)
		if err != nil {
			i.log("Failed to insert following %s: %v", follow.AccountID, err)
		} else {
			imported++
		}
	}

	i.log("Imported %d following", imported)
	return nil
}
