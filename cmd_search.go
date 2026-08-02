package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

var (
	searchSince       string
	searchUntil       string
	searchFrom        string
	searchReplyTo     string
	searchHasMedia    bool
	searchHasURL      bool
	searchIncludeDel  bool
	searchOnlyDeleted bool
	searchExcludeRT   bool
	searchLimit       int
	searchOrderOldest bool
)

var searchCmd = &cobra.Command{
	Use:   "search [keyword...]",
	Short: "Search tweets by keyword and filters",
	Long: `Search tweets without writing SQL.

Multiple keywords are ANDed and matched case-insensitively as substrings, which
works for Japanese as well as space-delimited languages. Omit keywords entirely
to filter by date or attribute alone.

Deleted tweets are excluded by default; use --include-deleted or --only-deleted
to change that.`,
	Example: `  tweetduck search ドクペ
  tweetduck search Claude MCP --since 2026-01-01
  tweetduck search --reply-to gosukenator --limit 50
  tweetduck search --has-media --since 2025-01-01 --format table`,
	RunE: func(cmd *cobra.Command, args []string) error {
		db, err := openReadOnly(dbPath)
		if err != nil {
			return err
		}
		defer db.Close()

		var conditions []string
		var params []interface{}

		for _, keyword := range args {
			conditions = append(conditions, "text ILIKE '%' || ? || '%'")
			params = append(params, keyword)
		}

		if searchSince != "" {
			conditions = append(conditions, "created_at >= ?::TIMESTAMP")
			params = append(params, searchSince)
		}
		if searchUntil != "" {
			// Inclusive of the whole end day when a bare date is given.
			conditions = append(conditions, "created_at < ?::TIMESTAMP + INTERVAL 1 DAY")
			params = append(params, searchUntil)
		}
		if searchFrom != "" {
			conditions = append(conditions, "list_contains(mentions, ?)")
			params = append(params, strings.TrimPrefix(searchFrom, "@"))
		}
		if searchReplyTo != "" {
			conditions = append(conditions, "in_reply_to_screen_name = ?")
			params = append(params, strings.TrimPrefix(searchReplyTo, "@"))
		}
		if searchHasMedia {
			conditions = append(conditions, "len(media_urls) > 0")
		}
		if searchHasURL {
			conditions = append(conditions, "len(urls) > 0")
		}
		if searchExcludeRT {
			conditions = append(conditions, "text NOT LIKE 'RT @%'")
		}

		switch {
		case searchOnlyDeleted:
			conditions = append(conditions, "deleted")
		case !searchIncludeDel:
			conditions = append(conditions, "NOT deleted")
		}

		where := "TRUE"
		if len(conditions) > 0 {
			where = strings.Join(conditions, " AND ")
		}

		order := "DESC"
		if searchOrderOldest {
			order = "ASC"
		}

		query := fmt.Sprintf(`
			SELECT id, created_at, text, in_reply_to_screen_name,
			       favorite_count, retweet_count, urls, media_urls, deleted
			FROM tweets
			WHERE %s
			ORDER BY created_at %s
			LIMIT %d`, where, order, searchLimit)

		return runQuery(db, os.Stdout, searchFormat, query, params...)
	},
}

var searchFormat string

func init() {
	searchCmd.Flags().StringVarP(&searchFormat, "format", "f", "jsonl", "Output format: jsonl, json, or table")
	searchCmd.Flags().StringVar(&searchSince, "since", "", "Only tweets on or after this date (YYYY-MM-DD)")
	searchCmd.Flags().StringVar(&searchUntil, "until", "", "Only tweets on or before this date (YYYY-MM-DD)")
	searchCmd.Flags().StringVar(&searchFrom, "mentions", "", "Only tweets mentioning this screen name")
	searchCmd.Flags().StringVar(&searchReplyTo, "reply-to", "", "Only replies to this screen name")
	searchCmd.Flags().BoolVar(&searchHasMedia, "has-media", false, "Only tweets with attached media")
	searchCmd.Flags().BoolVar(&searchHasURL, "has-url", false, "Only tweets containing a link")
	searchCmd.Flags().BoolVar(&searchExcludeRT, "no-retweets", false, "Exclude retweets")
	searchCmd.Flags().BoolVar(&searchIncludeDel, "include-deleted", false, "Include deleted tweets")
	searchCmd.Flags().BoolVar(&searchOnlyDeleted, "only-deleted", false, "Show only deleted tweets")
	searchCmd.Flags().BoolVar(&searchOrderOldest, "oldest-first", false, "Sort oldest first (default newest first)")
	searchCmd.Flags().IntVarP(&searchLimit, "limit", "n", 20, "Maximum rows to return")
	rootCmd.AddCommand(searchCmd)
}
