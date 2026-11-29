// SPDX-License-Identifier: MIT

// Package store keeps what this module owns in its own database: each
// person's reading position in a PDF, and an index of the PDFs Parts holds so
// a list can be searched without walking the catalogue. It never holds PDF
// bytes, and no function here logs them.
//
// Every function logs entry, exit and failure at debug level. Times are RFC
// 3339 text in UTC with a fixed width, so they sort as text on both engines.
package store

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

// The two refusals this package makes. Callers test them with errors.Is.
var (
	// ErrInvalid is a value the store will not keep.
	ErrInvalid = errors.New("invalid value")
	// ErrNotFound is a row that is not there.
	ErrNotFound = errors.New("not found")
)

// stamp is the fixed-width layout every stored time uses.
const stamp = "2006-01-02T15:04:05.000000000Z"

// Store is the module's database.
type Store struct {
	db  *sql.DB
	log *slog.Logger
	now func() time.Time
}

// Open wraps a migrated database.
func Open(db *sql.DB) *Store {
	return &Store{db: db, log: slog.Default(), now: time.Now}
}

// WithLogger sets the logger the store writes its debug lines to.
func (s *Store) WithLogger(l *slog.Logger) *Store {
	if l != nil {
		s.log = l
	}

	return s
}

// enter logs the start of a call and returns what logs its end. The error is
// read through the pointer so a deferred call sees the final value.
func (s *Store) enter(ctx context.Context, op string, args ...any) func(err *error, results ...any) {
	start := time.Now()

	s.log.DebugContext(ctx, "store: "+op+" enter", args...)

	return func(err *error, results ...any) {
		took := time.Since(start)
		if err != nil && *err != nil {
			s.log.DebugContext(ctx, "store: "+op+" failed", append(append([]any{}, args...), "error", *err, "took", took)...)

			return
		}

		all := append(append([]any{}, args...), results...)
		s.log.DebugContext(ctx, "store: "+op+" exit", append(all, "took", took)...)
	}
}

func format(t time.Time) string { return t.UTC().Format(stamp) }

func parse(s string) (time.Time, error) { return time.Parse(stamp, s) }

// maxInList is the most values one IN list carries. SQLite refuses a
// statement with more than 32,766 parameters and Postgres one with more than
// 65,535, and a catalogue can name more parts than that, so a longer list is
// split into chunks of this size, or not sent at all.
const maxInList = 500

// chunks splits ids into runs of at most maxInList.
func chunks(partIDs []int64) [][]int64 {
	var out [][]int64

	for len(partIDs) > maxInList {
		out = append(out, partIDs[:maxInList])
		partIDs = partIDs[maxInList:]
	}

	if len(partIDs) > 0 {
		out = append(out, partIDs)
	}

	return out
}

// placeholders renders $from, $from+1, ... for n values.
func placeholders(from, n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = "$" + strconv.Itoa(from+i)
	}

	return strings.Join(parts, ", ")
}

func ids(partIDs []int64) []any {
	out := make([]any, len(partIDs))
	for i, id := range partIDs {
		out[i] = id
	}

	return out
}
