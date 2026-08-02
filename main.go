package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var (
	archivePath string
	dbPath      string
	verbose     bool
)

var rootCmd = &cobra.Command{
	Use:   "tweetduck",
	Short: "Import and search a Twitter archive with DuckDB",
	Long: `TweetDuck imports a Twitter archive ZIP into a DuckDB database and
searches it from the command line.

  tweetduck import --archive archive.zip   build the database
  tweetduck schema                         list tables and columns
  tweetduck search <keyword>               keyword and filter search
  tweetduck query "<sql>"                  arbitrary read-only SQL`,
	// Retained so the pre-subcommand form `tweetduck --archive=... --db=...`
	// keeps working; running with no arguments still prints help.
	RunE: func(cmd *cobra.Command, args []string) error {
		if archivePath == "" {
			return cmd.Help()
		}
		return runImport()
	},
}

var importCmd = &cobra.Command{
	Use:     "import",
	Short:   "Import a Twitter archive ZIP into DuckDB",
	Example: `  tweetduck import --archive twitter-archive.zip --db tweets.duckdb`,
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runImport()
	},
}

func runImport() error {
	importer := NewImporter(archivePath, dbPath, verbose)
	if err := importer.Import(); err != nil {
		return fmt.Errorf("import failed: %w", err)
	}

	fmt.Printf("Successfully imported Twitter archive to %s\n", dbPath)
	return nil
}

func init() {
	rootCmd.PersistentFlags().StringVarP(&archivePath, "archive", "a", "", "Path to Twitter archive ZIP file")
	rootCmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "Enable verbose logging")
	rootCmd.PersistentFlags().StringVarP(&dbPath, "db", "d", "tweets.duckdb", "DuckDB file path")

	importCmd.MarkFlagRequired("archive")
	rootCmd.AddCommand(importCmd)
}

func main() {
	rootCmd.SilenceUsage = true
	// Cobra prints the error itself; without this, main's own report below
	// would emit it a second time.
	rootCmd.SilenceErrors = true
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}
