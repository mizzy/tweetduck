package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
)

// Each command owns its own format variable. A single shared one would be
// bound by all three init() functions, and the last registration would decide
// every command's default.
var (
	queryFormat string
	queryLimit  int
)

// defaultQueryLimit caps result size so an unbounded SELECT cannot flood the
// caller (typically an LLM's context window) with tens of thousands of rows.
const defaultQueryLimit = 100

var queryCmd = &cobra.Command{
	Use:   "query <sql>",
	Short: "Run a read-only SQL query against the database",
	Long: `Run a read-only SQL query against the DuckDB database.

The database is opened in read-only mode, so statements that would modify it
are rejected by DuckDB itself. If the query has no LIMIT clause, one is added
automatically (see --limit) to keep result sets manageable.

Run 'tweetduck schema' first to see the available tables and columns.`,
	Example: `  tweetduck query "SELECT text, created_at FROM tweets WHERE lang = 'ja' LIMIT 5"
  tweetduck query "SELECT tag, count(*) n FROM (SELECT unnest(hashtags) tag FROM tweets) GROUP BY tag ORDER BY n DESC" --limit 10`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		db, err := openReadOnly(dbPath)
		if err != nil {
			return err
		}
		defer db.Close()

		sqlText := applyDefaultLimit(args[0], queryLimit)
		return runQuery(db, os.Stdout, queryFormat, sqlText)
	},
}

// trailingLimitRe reports whether the statement already ends in its own LIMIT
// clause. A LIMIT inside a subquery or CTE does not bound the outer result, so
// only a trailing one counts.
var trailingLimitRe = regexp.MustCompile(`(?is)\blimit\s+\d+\s*(offset\s+\d+\s*)?;?\s*$`)

// selectStatementRe matches the statements that can carry a LIMIT. Appending
// one to anything else (a rejected DELETE, a PRAGMA) would turn DuckDB's real
// complaint into a confusing syntax error pointing at a clause the user never
// wrote.
var selectStatementRe = regexp.MustCompile(`(?is)^\s*(select|with|table|values|from)\b`)

func applyDefaultLimit(sqlText string, limit int) string {
	trimmed := strings.TrimRight(strings.TrimSpace(sqlText), ";")
	if limit <= 0 || !selectStatementRe.MatchString(trimmed) || trailingLimitRe.MatchString(trimmed) {
		return trimmed
	}
	return fmt.Sprintf("%s LIMIT %d", trimmed, limit)
}

func init() {
	queryCmd.Flags().StringVarP(&queryFormat, "format", "f", "jsonl", "Output format: jsonl, json, or table")
	queryCmd.Flags().IntVarP(&queryLimit, "limit", "n", defaultQueryLimit, "Row limit applied when the query has no LIMIT clause (0 disables)")
	rootCmd.AddCommand(queryCmd)
}
