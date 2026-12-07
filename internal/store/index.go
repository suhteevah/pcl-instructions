// SPDX-License-Identifier: MIT

package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Doc is one PDF of the newest version of one part.
type Doc struct {
	PartID        int64
	PartName      string
	FolderPath    string
	Version       int
	FileName      string
	Storage       string
	Path          string
	Size          int64
	SHA256        string
	PartChangedAt time.Time
	// CoverStorage and CoverPath name the picture a person chose in Parts to
	// stand for the part, an image file of the same version. Both are empty
	// when there is none.
	CoverStorage string
	CoverPath    string
}

// IndexedPart is what the index holds of a part: which version it read, and
// when the part last changed.
type IndexedPart struct {
	Version   int
	ChangedAt time.Time
	// FolderPath is the folder path the part was last read or moved under.
	FolderPath string
}

// IndexedParts is every part the index has read, including those with no PDF.
func (s *Store) IndexedParts(ctx context.Context) (out map[int64]IndexedPart, err error) {
	done := s.enter(ctx, "IndexedParts")
	defer func() { done(&err, "count", len(out)) }()

	rows, err := s.db.QueryContext(ctx, `SELECT part_id, version, part_changed_at, folder_path FROM indexed_parts`)
	if err != nil {
		return nil, fmt.Errorf("list indexed parts: %w", err)
	}
	defer rows.Close()

	out = map[int64]IndexedPart{}

	for rows.Next() {
		var (
			id int64
			ip IndexedPart
			at string
		)

		if err = rows.Scan(&id, &ip.Version, &at, &ip.FolderPath); err != nil {
			return nil, fmt.Errorf("list indexed parts: %w", err)
		}

		if ip.ChangedAt, err = parse(at); err != nil {
			return nil, fmt.Errorf("read part_changed_at %q: %w", at, err)
		}

		out[id] = ip
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("list indexed parts: %w", err)
	}

	return out, nil
}

// ReplacePart records that the part was read at version and changedAt, and
// swaps its rows for docs, in one transaction. An empty docs leaves the part
// with no PDF but still indexed. The places of files no longer in docs are
// removed. Two docs of one file name are refused, as is a doc of another part.
func (s *Store) ReplacePart(ctx context.Context, partID int64, version int, changedAt time.Time, docs []Doc) (err error) {
	done := s.enter(ctx, "ReplacePart", "part", partID, "version", version, "docs", len(docs))
	defer func() { done(&err) }()

	seen := map[string]bool{}

	for _, d := range docs {
		switch {
		case d.PartID != partID:
			return fmt.Errorf("%w: doc %q belongs to part %d, not %d", ErrInvalid, d.FileName, d.PartID, partID)
		case d.FileName == "":
			return fmt.Errorf("%w: file name is empty", ErrInvalid)
		case seen[d.FileName]:
			return fmt.Errorf("%w: file name %q is twice in part %d", ErrInvalid, d.FileName, partID)
		}

		seen[d.FileName] = true
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("replace part: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	if _, err = tx.ExecContext(ctx, `DELETE FROM docs WHERE part_id = $1`, partID); err != nil {
		return fmt.Errorf("replace part: %w", err)
	}

	// A place in a file the part no longer holds is forgotten, for everyone.
	keep := make([]any, 0, len(docs)+1)
	keep = append(keep, partID)

	for _, d := range docs {
		keep = append(keep, d.FileName)
	}

	prune := `DELETE FROM positions WHERE part_id = $1`
	if len(docs) > 0 {
		prune += ` AND file_name NOT IN (` + placeholders(2, len(docs)) + `)`
	}

	if _, err = tx.ExecContext(ctx, prune, keep...); err != nil {
		return fmt.Errorf("replace part: %w", err)
	}

	if _, err = tx.ExecContext(ctx, `INSERT INTO indexed_parts (part_id, version, part_changed_at)
		VALUES ($1, $2, $3)
		ON CONFLICT (part_id) DO UPDATE SET version = excluded.version, part_changed_at = excluded.part_changed_at`,
		partID, version, format(changedAt)); err != nil {
		return fmt.Errorf("replace part: %w", err)
	}

	for _, d := range docs {
		if _, err = tx.ExecContext(ctx, `INSERT INTO docs
			(part_id, file_name, part_name, folder_path, version, storage, path, size, sha256, part_changed_at,
			 cover_storage, cover_path)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
			d.PartID, d.FileName, d.PartName, d.FolderPath, d.Version, d.Storage, d.Path, d.Size, d.SHA256,
			format(d.PartChangedAt), d.CoverStorage, d.CoverPath); err != nil {
			return fmt.Errorf("replace part: %w", err)
		}
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("replace part: %w", err)
	}

	return nil
}

// SetFolderPath records the folder path a part now sits under, on the part and
// on its docs, without reading the part again. A part the index has not read is
// ErrNotFound.
func (s *Store) SetFolderPath(ctx context.Context, partID int64, folderPath string) (err error) {
	done := s.enter(ctx, "SetFolderPath", "part", partID, "path", folderPath)
	defer func() { done(&err) }()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("set folder path: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `UPDATE indexed_parts SET folder_path = $1 WHERE part_id = $2`, folderPath, partID)
	if err != nil {
		return fmt.Errorf("set folder path: %w", err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: part %d is not indexed", ErrNotFound, partID)
	}

	if _, err = tx.ExecContext(ctx, `UPDATE docs SET folder_path = $1 WHERE part_id = $2`, folderPath, partID); err != nil {
		return fmt.Errorf("set folder path: %w", err)
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("set folder path: %w", err)
	}

	return nil
}

// DropParts removes the parts' docs and index rows. It leaves every person's
// places alone: a part missing from one listing may be missing only for that
// person, and a place is the person's own. A place whose document is not in
// the index is hidden by the routes, and it is shown again if the part returns.
func (s *Store) DropParts(ctx context.Context, partIDs []int64) (err error) {
	done := s.enter(ctx, "DropParts", "parts", len(partIDs))
	defer func() { done(&err) }()

	if len(partIDs) == 0 {
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("drop parts: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	for _, chunk := range chunks(partIDs) {
		in := ` WHERE part_id IN (` + placeholders(1, len(chunk)) + `)`

		for _, table := range []string{"docs", "indexed_parts"} {
			if _, err = tx.ExecContext(ctx, `DELETE FROM `+table+in, ids(chunk)...); err != nil {
				return fmt.Errorf("drop parts: %w", err)
			}
		}
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("drop parts: %w", err)
	}

	return nil
}

// docColumns and docOrder are what every listing of docs selects, and in what
// order.
const (
	docColumns = `part_id, part_name, folder_path, version, file_name, storage, path, size, sha256, part_changed_at,
		cover_storage, cover_path`
	docOrder = `folder_path, part_name, file_name, part_id`
	// docMatch keeps the docs whose part name, folder path or file name holds
	// the pattern in parameter $N.
	docMatch = `(LOWER(part_name) LIKE LOWER($%[1]d) ESCAPE '\'
			OR LOWER(folder_path) LIKE LOWER($%[1]d) ESCAPE '\'
			OR LOWER(file_name) LIKE LOWER($%[1]d) ESCAPE '\')`
)

func scanDoc(rows *sql.Rows) (Doc, error) {
	var (
		d  Doc
		at string
	)

	if err := rows.Scan(&d.PartID, &d.PartName, &d.FolderPath, &d.Version, &d.FileName, &d.Storage, &d.Path,
		&d.Size, &d.SHA256, &at, &d.CoverStorage, &d.CoverPath); err != nil {
		return Doc{}, fmt.Errorf("list docs: %w", err)
	}

	changed, err := parse(at)
	if err != nil {
		return Doc{}, fmt.Errorf("read part_changed_at %q: %w", at, err)
	}

	d.PartChangedAt = changed

	return d, nil
}

// docsOfMany is Docs for more parts than one IN list may name. It sends no
// list at all: the docs matching q are read in the listing's order and those
// of other parts are skipped here, so the order and the count are the ones the
// short form gives on the same engine.
func (s *Store) docsOfMany(ctx context.Context, partIDs []int64, q string, offset, limit int) (out []Doc, total int, err error) {
	done := s.enter(ctx, "docsOfMany", "parts", len(partIDs), "q", q, "offset", offset, "limit", limit)
	defer func() { done(&err, "count", len(out), "total", total) }()

	wanted := make(map[int64]bool, len(partIDs))
	for _, id := range partIDs {
		wanted[id] = true
	}

	where := ""

	var args []any

	if q != "" {
		where = ` WHERE ` + fmt.Sprintf(docMatch, 1)
		args = append(args, like(q))
	}

	rows, err := s.db.QueryContext(ctx, `SELECT `+docColumns+` FROM docs`+where+` ORDER BY `+docOrder, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list docs: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var d Doc

		if d, err = scanDoc(rows); err != nil {
			return nil, 0, err
		}

		if !wanted[d.PartID] {
			continue
		}

		if total >= offset && len(out) < limit {
			out = append(out, d)
		}

		total++
	}

	if err = rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("list docs: %w", err)
	}

	return out, total, nil
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// like escapes the wildcards in q so it matches as plain text.
func like(q string) string { return "%" + likeEscaper.Replace(q) + "%" }

// Docs lists the indexed PDFs of the named parts, in folder, part and file
// order, and how many match in all. A q that is not empty keeps the docs whose
// part name, folder path or file name holds it, ignoring case (ASCII only on
// SQLite).
func (s *Store) Docs(ctx context.Context, partIDs []int64, q string, offset, limit int) (out []Doc, total int, err error) {
	done := s.enter(ctx, "Docs", "parts", len(partIDs), "q", q, "offset", offset, "limit", limit)
	defer func() { done(&err, "count", len(out), "total", total) }()

	if offset < 0 || limit < 1 {
		return nil, 0, fmt.Errorf("%w: offset %d, limit %d", ErrInvalid, offset, limit)
	}

	if len(partIDs) == 0 {
		return nil, 0, nil
	}

	if len(partIDs) > maxInList {
		return s.docsOfMany(ctx, partIDs, q, offset, limit)
	}

	where := ` WHERE part_id IN (` + placeholders(1, len(partIDs)) + `)`
	args := ids(partIDs)

	if q != "" {
		n := len(args) + 1
		where += ` AND ` + fmt.Sprintf(docMatch, n)
		args = append(args, like(q))
	}

	if err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM docs`+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count docs: %w", err)
	}

	n := len(args)

	rows, err := s.db.QueryContext(ctx, `SELECT `+docColumns+` FROM docs`+where+
		fmt.Sprintf(` ORDER BY `+docOrder+` LIMIT $%d OFFSET $%d`, n+1, n+2),
		append(args, limit, offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("list docs: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var d Doc

		if d, err = scanDoc(rows); err != nil {
			return nil, 0, err
		}

		out = append(out, d)
	}

	if err = rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("list docs: %w", err)
	}

	return out, total, nil
}
