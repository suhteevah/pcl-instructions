// SPDX-License-Identifier: MIT

package parts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/suhteevah/pcl-instructions/internal/store"
)

// PartsSource is what Sync reads. *Client is one.
type PartsSource interface {
	Parts(ctx context.Context, principal string) (rows []PartRow, complete bool, err error)
	Part(ctx context.Context, principal string, id int64) (PartDetail, error)
	FolderPaths(ctx context.Context, principal string) (map[int64]string, error)
}

// Sync brings the document index in step with the catalogue as the person sees
// it. It reads the parts that are new or whose newest version or change time
// differ from the index, drops the parts no longer listed, and answers the ids
// that are listed.
//
// The index stays complete: nothing is narrowed with the q parameter of
// GET /parts, which also matches a part's summary, description, tags and the
// file names of every version, not only the PDFs of the newest.
func Sync(ctx context.Context, c PartsSource, s *store.Store, principal string) (visible []int64, err error) {
	start := time.Now()

	slog.DebugContext(ctx, "parts: sync enter")

	var read, moved, dropped int

	defer func() {
		if err != nil {
			slog.WarnContext(ctx, "parts: sync failed", "error", err, "took", time.Since(start))

			return
		}

		slog.DebugContext(ctx, "parts: sync exit", "listed", len(visible), "read", read, "moved", moved, "dropped", dropped,
			"took", time.Since(start))
	}()

	rows, complete, err := c.Parts(ctx, principal)
	if err != nil {
		return nil, err
	}

	folders, err := c.FolderPaths(ctx, principal)
	if err != nil {
		return nil, err
	}

	have, err := s.IndexedParts(ctx)
	if err != nil {
		return nil, err
	}

	listed := make(map[int64]bool, len(rows))
	visible = make([]int64, 0, len(rows))

	// A part that is new or changed is read below. The rest are settled here.
	var stale []PartRow

	for _, row := range rows {
		listed[row.ID] = true

		ip, ok := have[row.ID]
		if !ok || ip.Version != row.Newest() || !ip.ChangedAt.Equal(row.Changed) {
			stale = append(stale, row)

			continue
		}

		// A renamed or moved folder changes no part in it, so the path is
		// compared on its own and rewritten without reading the part.
		if ip.FolderPath != folders[row.Folder] {
			if err = s.SetFolderPath(ctx, row.ID, folders[row.Folder]); err != nil {
				return nil, fmt.Errorf("move part %d: %w", row.ID, err)
			}

			moved++
		}

		visible = append(visible, row.ID)
	}

	details, err := readParts(ctx, c, principal, stale)
	if err != nil {
		return nil, err
	}

	for i, row := range stale {
		detail := details[i]
		if detail == nil {
			// Deleted between the list and the read: not visible, and dropped below.
			delete(listed, row.ID)

			continue
		}

		read++

		version, docs := docsOf(*detail, folders[detail.Folder], row.Changed)
		if err = s.ReplacePart(ctx, row.ID, version, row.Changed, docs); err != nil {
			return nil, fmt.Errorf("index part %d: %w", row.ID, err)
		}

		if err = s.SetFolderPath(ctx, row.ID, folders[detail.Folder]); err != nil {
			return nil, fmt.Errorf("index part %d: %w", row.ID, err)
		}

		visible = append(visible, row.ID)
	}

	var gone []int64

	if !complete {
		// A short listing may have skipped a part that still exists, and a drop
		// takes it out of everyone's list. Nothing is dropped until a full listing.
		slog.WarnContext(ctx, "parts: listing was short, dropping nothing", "listed", len(listed))
	}

	for id := range have {
		if complete && !listed[id] {
			gone = append(gone, id)
		}
	}

	if err = s.DropParts(ctx, gone); err != nil {
		return nil, err
	}

	dropped = len(gone)

	return visible, nil
}

// readWorkers is how many Part reads run at once. The first sync reads every
// part, and one after another is slow while all at once is a burst on a module
// the person is also using.
const readWorkers = 4

// readParts reads the named parts, readWorkers at a time, and answers their
// details in the same order. A part that is gone is nil. The first read that
// fails stops the rest and is the error.
func readParts(ctx context.Context, c PartsSource, principal string, rows []PartRow) ([]*PartDetail, error) {
	out := make([]*PartDetail, len(rows))

	// The group's context is cancelled by the first error, so the reads not yet
	// started do not run.
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(readWorkers)

	for i, row := range rows {
		group.Go(func() error {
			if ctx.Err() != nil {
				return ctx.Err()
			}

			detail, err := c.Part(ctx, principal, row.ID)
			if errors.Is(err, ErrPartNotFound) {
				return nil
			}

			if err != nil {
				return fmt.Errorf("read part %d: %w", row.ID, err)
			}

			out[i] = &detail

			return nil
		})
	}

	if err := group.Wait(); err != nil {
		return nil, err
	}

	return out, nil
}

// docsOf derives the index rows of a part: the PDFs of its newest version. It
// answers that version's number too, 0 for a part with none.
//
// A file name two of those PDFs share is keyed as <upload>/<name>, with the
// upload segment of the file's path (parts/<id>/<upload>/<name>), so each
// keeps its own place.
func docsOf(d PartDetail, folderPath string, changed time.Time) (int, []store.Doc) {
	newest, ok := d.Newest()
	if !ok {
		return 0, nil
	}

	var pdfs []File

	count := map[string]int{}

	for _, f := range newest.Files {
		if strings.HasSuffix(strings.ToLower(f.Name), ".pdf") {
			pdfs = append(pdfs, f)
			count[f.Name]++
		}
	}

	docs := make([]store.Doc, 0, len(pdfs))
	cover, hasCover := coverOf(d, newest)

	for _, f := range pdfs {
		key := f.Name
		if count[f.Name] > 1 {
			key = path.Base(path.Dir(f.Path)) + "/" + f.Name
		}

		doc := store.Doc{
			PartID: d.ID, PartName: d.Name, FolderPath: folderPath, Version: newest.Number, FileName: key,
			Storage: f.Storage, Path: f.Path, Size: f.Size, SHA256: f.SHA256, PartChangedAt: changed,
		}
		if hasCover {
			doc.CoverStorage, doc.CoverPath = cover.Storage, cover.Path
		}

		docs = append(docs, doc)
	}

	return newest.Number, docs
}

// coverExtensions are the image files a browser draws as they are, and so the
// only covers shown.
var coverExtensions = []string{".png", ".jpg", ".jpeg", ".webp"}

// coverOf is the file a person chose in Parts to stand for the part, when it is
// an image file of the newest version. There is no fallback: no chosen cover,
// a chosen print file or a cover no longer in the newest version is none, so a
// part never shows a picture nobody picked for it.
func coverOf(d PartDetail, newest Version) (File, bool) {
	if d.Cover == "" {
		slog.Debug("parts: no cover chosen", "part", d.ID)

		return File{}, false
	}

	for _, f := range newest.Files {
		if f.Path != d.Cover {
			continue
		}

		if !slices.Contains(coverExtensions, strings.ToLower(path.Ext(f.Name))) {
			slog.Debug("parts: chosen cover is not an image, not shown", "part", d.ID, "cover", d.Cover)

			return File{}, false
		}

		slog.Debug("parts: cover chosen", "part", d.ID, "cover", d.Cover, "storage", f.Storage)

		return f, true
	}

	slog.Debug("parts: chosen cover is not in the newest version, not shown", "part", d.ID, "cover", d.Cover,
		"version", newest.Number)

	return File{}, false
}
