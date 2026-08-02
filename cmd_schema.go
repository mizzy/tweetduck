package main

import (
	"os"

	"github.com/spf13/cobra"
)

var schemaCmd = &cobra.Command{
	Use:   "schema",
	Short: "Show the tables and columns available for querying",
	Long: `Print every table and column in the database, with row counts.

Run this before writing a query so column names and types do not have to be
guessed.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		db, err := openReadOnly(dbPath)
		if err != nil {
			return err
		}
		defer db.Close()

		const q = `
			SELECT table_name, column_name, data_type, is_nullable
			FROM information_schema.columns
			WHERE table_schema = 'main'
			ORDER BY table_name, ordinal_position`
		if err := runQuery(db, os.Stdout, schemaFormat, q); err != nil {
			return err
		}

		const counts = `
			SELECT 'tweets' AS table_name, count(*) AS rows FROM tweets
			UNION ALL SELECT 'followers', count(*) FROM followers
			UNION ALL SELECT 'following', count(*) FROM following`
		return runQuery(db, os.Stdout, schemaFormat, counts)
	},
}

var schemaFormat string

func init() {
	schemaCmd.Flags().StringVarP(&schemaFormat, "format", "f", "table", "Output format: jsonl, json, or table")
	rootCmd.AddCommand(schemaCmd)
}
