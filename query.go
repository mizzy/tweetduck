package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	_ "github.com/marcboeker/go-duckdb"
)

// openReadOnly opens the database in read-only mode. Every command in this file
// is a reader; opening read-only means a malformed or hostile query cannot
// modify the archive, and it allows concurrent readers.
func openReadOnly(dbPath string) (*sql.DB, error) {
	db, err := sql.Open("duckdb", dbPath+"?access_mode=read_only")
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to open %s: %w", dbPath, err)
	}
	return db, nil
}

// runQuery executes sql and writes the rows to w in the requested format.
func runQuery(db *sql.DB, w io.Writer, format string, query string, args ...interface{}) error {
	rows, err := db.Query(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return err
	}

	records := make([]map[string]interface{}, 0)
	for rows.Next() {
		values := make([]interface{}, len(cols))
		pointers := make([]interface{}, len(cols))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			return err
		}

		record := make(map[string]interface{}, len(cols))
		for i, col := range cols {
			record[col] = normalizeValue(values[i])
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	switch format {
	case "jsonl":
		return writeJSONL(w, records)
	case "json":
		return writeJSON(w, records)
	case "table":
		return writeTable(w, cols, records)
	default:
		return fmt.Errorf("unknown format %q (want jsonl, json, or table)", format)
	}
}

// normalizeValue converts driver values into shapes that encode cleanly as
// JSON: []byte becomes a string, timestamps become RFC3339, and DuckDB lists
// (returned as []interface{}) have their elements normalized recursively.
func normalizeValue(v interface{}) interface{} {
	switch value := v.(type) {
	case nil:
		return nil
	case []byte:
		return string(value)
	case time.Time:
		return value.Format(time.RFC3339)
	case []interface{}:
		out := make([]interface{}, len(value))
		for i, elem := range value {
			out[i] = normalizeValue(elem)
		}
		return out
	default:
		return value
	}
}

func writeJSONL(w io.Writer, records []map[string]interface{}) error {
	encoder := json.NewEncoder(w)
	for _, record := range records {
		if err := encoder.Encode(record); err != nil {
			return err
		}
	}
	return nil
}

func writeJSON(w io.Writer, records []map[string]interface{}) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(records)
}

func writeTable(w io.Writer, cols []string, records []map[string]interface{}) error {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, strings.Join(cols, "\t"))

	separators := make([]string, len(cols))
	for i, col := range cols {
		separators[i] = strings.Repeat("-", len(col))
	}
	fmt.Fprintln(tw, strings.Join(separators, "\t"))

	for _, record := range records {
		cells := make([]string, len(cols))
		for i, col := range cols {
			cells[i] = formatCell(record[col])
		}
		fmt.Fprintln(tw, strings.Join(cells, "\t"))
	}
	return tw.Flush()
}

func formatCell(v interface{}) string {
	if v == nil {
		return ""
	}
	s := fmt.Sprintf("%v", v)
	// Newlines would break the row alignment, so collapse them.
	return strings.ReplaceAll(s, "\n", " ")
}
