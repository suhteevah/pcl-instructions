// SPDX-License-Identifier: MIT

package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Zoom is kept between these two, as a factor of the page's natural size.
const (
	minZoom = 0.25
	maxZoom = 8
)

// Position is where one person stopped reading one file of one part.
type Position struct {
	PartID    int64
	FileName  string
	Page      int
	PageCount int
	Zoom      *float64
	UpdatedAt time.Time
}

// DocKey names one file of one part.
type DocKey struct {
	PartID   int64
	FileName string
}

func (p Position) validate() error {
	switch {
	case p.FileName == "":
		return fmt.Errorf("%w: file name is empty", ErrInvalid)
	case p.PageCount < 1:
		return fmt.Errorf("%w: page count %d is below 1", ErrInvalid, p.PageCount)
	case p.Page < 1:
		return fmt.Errorf("%w: page %d is below 1", ErrInvalid, p.Page)
	case p.Page > p.PageCount:
		return fmt.Errorf("%w: page %d is past page count %d", ErrInvalid, p.Page, p.PageCount)
	case p.Zoom != nil && !(*p.Zoom >= minZoom && *p.Zoom <= maxZoom): // also refuses NaN
		return fmt.Errorf("%w: zoom %v is outside %v to %v", ErrInvalid, *p.Zoom, minZoom, maxZoom)
	}

	return nil
}

// PutPosition saves the person's place, replacing the one under the same key,
// and answers what it kept.
func (s *Store) PutPosition(ctx context.Context, principal string, p Position) (_ Position, err error) {
	done := s.enter(ctx, "PutPosition", "principal", principal, "part", p.PartID, "file", p.FileName, "page", p.Page)
	defer func() { done(&err) }()

	if principal == "" {
		return Position{}, fmt.Errorf("%w: principal is empty", ErrInvalid)
	}

	if err = p.validate(); err != nil {
		return Position{}, err
	}

	p.UpdatedAt = s.now().UTC()

	_, err = s.db.ExecContext(ctx, `INSERT INTO positions
		(principal, part_id, file_name, page, page_count, zoom, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (principal, part_id, file_name) DO UPDATE SET
		page = excluded.page, page_count = excluded.page_count,
		zoom = excluded.zoom, updated_at = excluded.updated_at`,
		principal, p.PartID, p.FileName, p.Page, p.PageCount, p.Zoom, format(p.UpdatedAt))
	if err != nil {
		return Position{}, fmt.Errorf("save position: %w", err)
	}

	return p, nil
}

// DeletePosition forgets the person's place. A place not kept is ErrNotFound.
func (s *Store) DeletePosition(ctx context.Context, principal string, partID int64, fileName string) (err error) {
	done := s.enter(ctx, "DeletePosition", "principal", principal, "part", partID, "file", fileName)
	defer func() { done(&err) }()

	res, err := s.db.ExecContext(ctx,
		`DELETE FROM positions WHERE principal = $1 AND part_id = $2 AND file_name = $3`,
		principal, partID, fileName)
	if err != nil {
		return fmt.Errorf("delete position: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete position: %w", err)
	}

	if n == 0 {
		return ErrNotFound
	}

	return nil
}

const positionColumns = `part_id, file_name, page, page_count, zoom, updated_at`

func scanPosition(row interface{ Scan(...any) error }) (Position, error) {
	var (
		p    Position
		zoom sql.NullFloat64
		at   string
	)

	if err := row.Scan(&p.PartID, &p.FileName, &p.Page, &p.PageCount, &zoom, &at); err != nil {
		return Position{}, err
	}

	if zoom.Valid {
		z := zoom.Float64
		p.Zoom = &z
	}

	t, err := parse(at)
	if err != nil {
		return Position{}, fmt.Errorf("read updated_at %q: %w", at, err)
	}

	p.UpdatedAt = t

	return p, nil
}

// Positions is the person's most recent places, newest first.
func (s *Store) Positions(ctx context.Context, principal string, limit int) (out []Position, err error) {
	done := s.enter(ctx, "Positions", "principal", principal, "limit", limit)
	defer func() { done(&err, "count", len(out)) }()

	if limit < 1 {
		return nil, fmt.Errorf("%w: limit %d is below 1", ErrInvalid, limit)
	}

	rows, err := s.db.QueryContext(ctx, `SELECT `+positionColumns+` FROM positions
		WHERE principal = $1 ORDER BY updated_at DESC, part_id, file_name LIMIT $2`, principal, limit)
	if err != nil {
		return nil, fmt.Errorf("list positions: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		p, serr := scanPosition(rows)
		if serr != nil {
			return nil, fmt.Errorf("list positions: %w", serr)
		}

		out = append(out, p)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("list positions: %w", err)
	}

	return out, nil
}

// PositionsFor is the person's places in the named parts, by file.
func (s *Store) PositionsFor(ctx context.Context, principal string, partIDs []int64) (out map[DocKey]Position, err error) {
	done := s.enter(ctx, "PositionsFor", "principal", principal, "parts", len(partIDs))
	defer func() { done(&err, "count", len(out)) }()

	out = map[DocKey]Position{}
	if len(partIDs) == 0 {
		return out, nil
	}

	for _, chunk := range chunks(partIDs) {
		if err = s.positionsIn(ctx, principal, chunk, out); err != nil {
			return nil, err
		}
	}

	return out, nil
}

// positionsIn adds the person's places in at most maxInList parts to out.
func (s *Store) positionsIn(ctx context.Context, principal string, partIDs []int64, out map[DocKey]Position) error {
	args := append([]any{principal}, ids(partIDs)...)

	rows, err := s.db.QueryContext(ctx, `SELECT `+positionColumns+` FROM positions
		WHERE principal = $1 AND part_id IN (`+placeholders(2, len(partIDs))+`)`, args...)
	if err != nil {
		return fmt.Errorf("positions for parts: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		p, serr := scanPosition(rows)
		if serr != nil {
			return fmt.Errorf("positions for parts: %w", serr)
		}

		out[DocKey{PartID: p.PartID, FileName: p.FileName}] = p
	}

	if err = rows.Err(); err != nil {
		return fmt.Errorf("positions for parts: %w", err)
	}

	return nil
}
