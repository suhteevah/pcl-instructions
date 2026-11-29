// SPDX-License-Identifier: MIT

package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/suhteevah/pcl-instructions/internal/dbtest"
)

// eachEngine runs the case on a fresh, migrated database of every engine the
// run can reach. Postgres is slow, so a case is one subtest per engine.
func eachEngine(t *testing.T, fn func(t *testing.T, s *Store)) {
	t.Helper()

	for _, e := range dbtest.Engines(t) {
		t.Run(string(e.Name), func(t *testing.T) {
			s := Open(dbtest.Open(t, e.Grant(t)))

			fn(t, s)
		})
	}
}

var tm = time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)

func zoom(z float64) *float64 { return &z }

func TestPutPositionUpsertsAndIsPrivate(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *Store) {
		ctx := context.Background()

		if _, err := s.PutPosition(ctx, "alice", Position{PartID: 7, FileName: "a.pdf", Page: 3, PageCount: 10}); err != nil {
			t.Fatal(err)
		}

		if _, err := s.PutPosition(ctx, "bob", Position{PartID: 7, FileName: "a.pdf", Page: 9, PageCount: 10, Zoom: zoom(2)}); err != nil {
			t.Fatal(err)
		}

		got, err := s.PutPosition(ctx, "alice", Position{PartID: 7, FileName: "a.pdf", Page: 4, PageCount: 12, Zoom: zoom(1.5)})
		if err != nil {
			t.Fatal(err)
		}

		if got.Page != 4 || got.UpdatedAt.IsZero() {
			t.Fatalf("returned %+v", got)
		}

		a, err := s.Positions(ctx, "alice", 10)
		if err != nil || len(a) != 1 {
			t.Fatalf("alice: %v %+v", err, a)
		}

		if a[0].Page != 4 || a[0].PageCount != 12 || a[0].Zoom == nil || *a[0].Zoom != 1.5 {
			t.Fatalf("alice has %+v", a[0])
		}

		b, err := s.Positions(ctx, "bob", 10)
		if err != nil || len(b) != 1 || b[0].Page != 9 {
			t.Fatalf("bob: %v %+v", err, b)
		}

		// A person's places never include another's, by part either.
		m, err := s.PositionsFor(ctx, "bob", []int64{7, 8})
		if err != nil || len(m) != 1 || m[DocKey{7, "a.pdf"}].Page != 9 {
			t.Fatalf("bob for: %v %+v", err, m)
		}

		// A null zoom stays null.
		if _, err = s.PutPosition(ctx, "alice", Position{PartID: 7, FileName: "a.pdf", Page: 1, PageCount: 12}); err != nil {
			t.Fatal(err)
		}

		if a, _ = s.Positions(ctx, "alice", 10); a[0].Zoom != nil {
			t.Fatalf("zoom is %v", *a[0].Zoom)
		}

		if err = s.DeletePosition(ctx, "alice", 7, "a.pdf"); err != nil {
			t.Fatal(err)
		}

		if err = s.DeletePosition(ctx, "alice", 7, "a.pdf"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("second delete: %v", err)
		}

		if b, _ = s.Positions(ctx, "bob", 10); len(b) != 1 {
			t.Fatal("bob's place went with alice's")
		}
	})
}

func TestPutPositionRefusesBadInput(t *testing.T) {
	cases := map[string]Position{
		"page zero":       {PartID: 1, FileName: "a.pdf", Page: 0, PageCount: 5},
		"page past count": {PartID: 1, FileName: "a.pdf", Page: 6, PageCount: 5},
		"count zero":      {PartID: 1, FileName: "a.pdf", Page: 1, PageCount: 0},
		"empty file":      {PartID: 1, FileName: "", Page: 1, PageCount: 5},
		"zoom low":        {PartID: 1, FileName: "a.pdf", Page: 1, PageCount: 5, Zoom: zoom(0.2)},
		"zoom high":       {PartID: 1, FileName: "a.pdf", Page: 1, PageCount: 5, Zoom: zoom(8.5)},
	}

	eachEngine(t, func(t *testing.T, s *Store) {
		for name, p := range cases {
			if _, err := s.PutPosition(context.Background(), "alice", p); !errors.Is(err, ErrInvalid) {
				t.Errorf("%s: %v", name, err)
			}
		}

		if _, err := s.PutPosition(context.Background(), "", Position{PartID: 1, FileName: "a", Page: 1, PageCount: 1}); !errors.Is(err, ErrInvalid) {
			t.Errorf("no principal: %v", err)
		}

		// The edges are kept.
		for _, z := range []float64{0.25, 8} {
			if _, err := s.PutPosition(context.Background(), "alice", Position{PartID: 1, FileName: "a.pdf", Page: 5, PageCount: 5, Zoom: zoom(z)}); err != nil {
				t.Errorf("zoom %v: %v", z, err)
			}
		}

		if p, _ := s.Positions(context.Background(), "alice", 5); len(p) != 1 {
			t.Errorf("a refusal left %d rows", len(p))
		}
	})
}

func TestPositionsNewestFirstWithLimit(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *Store) {
		ctx := context.Background()
		at := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

		for i := range 5 {
			s.now = func() time.Time { return at.Add(time.Duration(i) * time.Minute) }

			if _, err := s.PutPosition(ctx, "alice", Position{PartID: int64(i), FileName: "a.pdf", Page: 1, PageCount: 2}); err != nil {
				t.Fatal(err)
			}
		}

		got, err := s.Positions(ctx, "alice", 3)
		if err != nil || len(got) != 3 {
			t.Fatalf("%v %+v", err, got)
		}

		for i, want := range []int64{4, 3, 2} {
			if got[i].PartID != want {
				t.Fatalf("order %d is %d, want %d", i, got[i].PartID, want)
			}
		}

		if !got[0].UpdatedAt.Equal(at.Add(4 * time.Minute)) {
			t.Fatalf("time %v", got[0].UpdatedAt)
		}

		if _, err = s.Positions(ctx, "alice", 0); !errors.Is(err, ErrInvalid) {
			t.Fatalf("limit 0: %v", err)
		}
	})
}

func doc(part int64, name, folder, file string) Doc {
	return Doc{
		PartID: part, PartName: name, FolderPath: folder, Version: 2, FileName: file, Storage: "main",
		Path: fmt.Sprintf("parts/%d/%s", part, file), Size: 1234, SHA256: "abc",
		PartChangedAt: time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC),
	}
}

func TestReplacePartIsAtomicAndIdempotent(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *Store) {
		ctx := context.Background()
		docs := []Doc{doc(1, "Hotend", "Printers/MK4", "a.pdf"), doc(1, "Hotend", "Printers/MK4", "b.pdf")}

		for range 2 {
			if err := s.ReplacePart(ctx, 1, 2, tm, docs); err != nil {
				t.Fatal(err)
			}
		}

		if _, total, _ := s.Docs(ctx, []int64{1}, "", 0, 10); total != 2 {
			t.Fatalf("total %d after two identical replaces", total)
		}

		idx, err := s.IndexedParts(ctx)
		if err != nil || len(idx) != 1 || idx[1].Version != 2 || !idx[1].ChangedAt.Equal(docs[0].PartChangedAt) {
			t.Fatalf("%v %+v", err, idx)
		}

		// A bad set changes nothing: the duplicate name, and the wrong part.
		bad := [][]Doc{
			{doc(1, "Hotend", "x", "c.pdf"), doc(1, "Hotend", "x", "c.pdf")},
			{doc(2, "Other", "x", "c.pdf")},
		}
		for _, b := range bad {
			if err = s.ReplacePart(ctx, 1, 2, tm, b); !errors.Is(err, ErrInvalid) {
				t.Fatalf("bad set: %v", err)
			}
		}

		// Nothing the refusals touched changed.
		if _, total, _ := s.Docs(ctx, []int64{1}, "", 0, 10); total != 2 {
			t.Fatalf("total %d after refused sets, want 2", total)
		}

		// Replacing with fewer rows removes the rest, and none is allowed.
		if err = s.ReplacePart(ctx, 1, 2, tm, docs[:1]); err != nil {
			t.Fatal(err)
		}

		if _, total, _ := s.Docs(ctx, []int64{1}, "", 0, 10); total != 1 {
			t.Fatalf("total %d, want 1", total)
		}

		if err = s.ReplacePart(ctx, 1, 3, tm, nil); err != nil {
			t.Fatal(err)
		}

		if idx, _ = s.IndexedParts(ctx); len(idx) != 1 || idx[1].Version != 3 {
			t.Fatalf("index %+v", idx)
		}
	})
}

func TestDropPartsRemovesDocsAndKeepsPositions(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *Store) {
		ctx := context.Background()

		for _, id := range []int64{1, 2, 3} {
			if err := s.ReplacePart(ctx, id, 2, tm, []Doc{doc(id, "P", "F", "a.pdf")}); err != nil {
				t.Fatal(err)
			}

			for _, who := range []string{"alice", "bob"} {
				if _, err := s.PutPosition(ctx, who, Position{PartID: id, FileName: "a.pdf", Page: 1, PageCount: 2}); err != nil {
					t.Fatal(err)
				}
			}
		}

		if err := s.DropParts(ctx, []int64{1, 2}); err != nil {
			t.Fatal(err)
		}

		if err := s.DropParts(ctx, nil); err != nil {
			t.Fatal(err)
		}

		idx, _ := s.IndexedParts(ctx)
		if len(idx) != 1 || idx[3].Version == 0 {
			t.Fatalf("index %+v", idx)
		}

		for _, who := range []string{"alice", "bob"} {
			p, _ := s.Positions(ctx, who, 10)
			if len(p) != 3 {
				t.Fatalf("%s has %+v, want all 3 places kept", who, p)
			}
		}
	})
}

// A place is its person's own. A drop may be one person's narrower listing, so
// it hides the place with the document and the place returns with the part.
func TestDropPartsKeepsPositionsHiddenUntilPartReturns(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *Store) {
		ctx := context.Background()
		d := doc(1, "P", "F", "a.pdf")

		if err := s.ReplacePart(ctx, 1, 1, tm, []Doc{d}); err != nil {
			t.Fatal(err)
		}

		if _, err := s.PutPosition(ctx, "alice", Position{PartID: 1, FileName: "a.pdf", Page: 2, PageCount: 5}); err != nil {
			t.Fatal(err)
		}

		if err := s.DropParts(ctx, []int64{1}); err != nil {
			t.Fatal(err)
		}

		docs, _, err := s.Docs(ctx, []int64{1}, "", 0, 10)
		if err != nil || len(docs) != 0 {
			t.Fatalf("the dropped part still has docs %v (%v)", docs, err)
		}

		if err = s.ReplacePart(ctx, 1, 1, tm, []Doc{d}); err != nil {
			t.Fatal(err)
		}

		got, err := s.PositionsFor(ctx, "alice", []int64{1})
		if err != nil || got[DocKey{PartID: 1, FileName: "a.pdf"}].Page != 2 {
			t.Fatalf("alice's place did not come back with the part: %+v (%v)", got, err)
		}
	})
}

func TestDocsFiltersToVisibleAndSearches(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *Store) {
		ctx := context.Background()
		all := map[int64][]Doc{
			1: {doc(1, "Hotend", "Printers/MK4", "assembly.pdf"), doc(1, "Hotend", "Printers/MK4", "manual.pdf")},
			2: {doc(2, "Nozzle", "Printers/MK4", "spec.pdf")},
			3: {doc(3, "Bearing", "Hardware/100% bolts", "datasheet.pdf")},
			4: {doc(4, "Secret", "Private", "secret.pdf")},
		}

		for id, d := range all {
			if err := s.ReplacePart(ctx, id, 2, tm, d); err != nil {
				t.Fatal(err)
			}
		}

		visible := []int64{1, 2, 3}

		got, total, err := s.Docs(ctx, visible, "", 0, 100)
		if err != nil || total != 4 || len(got) != 4 {
			t.Fatalf("%v total %d %+v", err, total, got)
		}

		// folder_path, part_name, file_name
		want := []string{"Hardware/100% bolts|Bearing|datasheet.pdf", "Printers/MK4|Hotend|assembly.pdf",
			"Printers/MK4|Hotend|manual.pdf", "Printers/MK4|Nozzle|spec.pdf"}
		for i, w := range want {
			if g := got[i].FolderPath + "|" + got[i].PartName + "|" + got[i].FileName; g != w {
				t.Fatalf("row %d is %s, want %s", i, g, w)
			}
		}

		if got[0].PartChangedAt.IsZero() || got[0].Size != 1234 || got[0].Storage != "main" {
			t.Fatalf("row %+v", got[0])
		}

		for _, d := range got {
			if d.PartID == 4 {
				t.Fatal("a part that was not passed came back")
			}
		}

		// Each field is searched, whatever the case.
		for q, n := range map[string]int{"HOTEND": 2, "mk4": 3, "SPEC": 1, "datasheet": 1, "secret": 0, "zzz": 0} {
			if _, total, err = s.Docs(ctx, visible, q, 0, 100); err != nil || total != n {
				t.Fatalf("q %q: %v total %d, want %d", q, err, total, n)
			}
		}

		// A wildcard is text.
		for q, n := range map[string]int{"%": 1, "100%": 1, "_": 0} {
			if _, total, err = s.Docs(ctx, visible, q, 0, 100); err != nil || total != n {
				t.Fatalf("q %q: %v total %d, want %d", q, err, total, n)
			}
		}

		// Paging: the total stays, the rows move.
		page, total, err := s.Docs(ctx, visible, "", 3, 2)
		if err != nil || total != 4 || len(page) != 1 {
			t.Fatalf("%v total %d %d rows", err, total, len(page))
		}

		page, total, _ = s.Docs(ctx, visible, "mk4", 0, 2)
		if total != 3 || len(page) != 2 {
			t.Fatalf("total %d %d rows", total, len(page))
		}

		if got, total, err = s.Docs(ctx, nil, "", 0, 10); err != nil || total != 0 || len(got) != 0 {
			t.Fatalf("no parts: %v %d", err, total)
		}

		if _, _, err = s.Docs(ctx, visible, "", -1, 10); !errors.Is(err, ErrInvalid) {
			t.Fatalf("offset -1: %v", err)
		}
	})
}

func TestEmptyPartStaysIndexedAndCanBeDropped(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *Store) {
		ctx := context.Background()

		if err := s.ReplacePart(ctx, 9, 4, tm, nil); err != nil {
			t.Fatal(err)
		}

		idx, err := s.IndexedParts(ctx)
		if err != nil || idx[9].Version != 4 || !idx[9].ChangedAt.Equal(tm) {
			t.Fatalf("%v %+v", err, idx)
		}

		if err = s.DropParts(ctx, []int64{9}); err != nil {
			t.Fatal(err)
		}

		if idx, _ = s.IndexedParts(ctx); len(idx) != 0 {
			t.Fatalf("still indexed: %+v", idx)
		}
	})
}

func TestReplacePartForgetsPlacesOfRemovedFiles(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *Store) {
		ctx := context.Background()

		if err := s.ReplacePart(ctx, 1, 1, tm, []Doc{doc(1, "P", "F", "a.pdf"), doc(1, "P", "F", "b.pdf")}); err != nil {
			t.Fatal(err)
		}

		for _, f := range []string{"a.pdf", "b.pdf"} {
			if _, err := s.PutPosition(ctx, "alice", Position{PartID: 1, FileName: f, Page: 1, PageCount: 2}); err != nil {
				t.Fatal(err)
			}
		}

		if _, err := s.PutPosition(ctx, "alice", Position{PartID: 2, FileName: "b.pdf", Page: 1, PageCount: 2}); err != nil {
			t.Fatal(err)
		}

		if err := s.ReplacePart(ctx, 1, 2, tm, []Doc{doc(1, "P", "F", "a.pdf")}); err != nil {
			t.Fatal(err)
		}

		m, _ := s.PositionsFor(ctx, "alice", []int64{1, 2})
		if len(m) != 2 || m[DocKey{1, "b.pdf"}].Page != 0 || m[DocKey{1, "a.pdf"}].Page != 1 || m[DocKey{2, "b.pdf"}].Page != 1 {
			t.Fatalf("places %+v", m)
		}

		// No PDF left: every place in the part goes, other parts keep theirs.
		if err := s.ReplacePart(ctx, 1, 3, tm, nil); err != nil {
			t.Fatal(err)
		}

		if m, _ = s.PositionsFor(ctx, "alice", []int64{1, 2}); len(m) != 1 {
			t.Fatalf("places %+v", m)
		}
	})
}

func TestSetFolderPathUpdatesPartAndDocs(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *Store) {
		ctx := context.Background()

		if err := s.SetFolderPath(ctx, 1, "X"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("unknown part: %v", err)
		}

		if err := s.ReplacePart(ctx, 1, 2, tm, []Doc{doc(1, "P", "F", "a.pdf")}); err != nil {
			t.Fatal(err)
		}

		if err := s.ReplacePart(ctx, 2, 1, tm, nil); err != nil {
			t.Fatal(err)
		}

		if err := s.SetFolderPath(ctx, 1, "A / B"); err != nil {
			t.Fatal(err)
		}

		idx, _ := s.IndexedParts(ctx)
		if idx[1].FolderPath != "A / B" || idx[2].FolderPath != "" {
			t.Fatalf("indexed %+v", idx)
		}

		docs, _, _ := s.Docs(ctx, []int64{1}, "", 0, 10)
		if len(docs) != 1 || docs[0].FolderPath != "A / B" {
			t.Fatalf("docs %+v", docs)
		}
	})
}

// A visible set far longer than any engine takes as parameters of one
// statement is still listed, searched, paged and dropped: the store never
// sends one IN list longer than maxInList.
func TestDocsWithMoreVisibleIdsThanOneStatementTakes(t *testing.T) {
	db, _ := dbtest.SQLite(t)
	s := Open(db)
	ctx := context.Background()

	const indexed = 1200

	for id := int64(1); id <= indexed; id++ {
		d := doc(id, fmt.Sprintf("Part %04d", id), "F", fmt.Sprintf("p%04d.pdf", id))
		if err := s.ReplacePart(ctx, id, 1, tm, []Doc{d}); err != nil {
			t.Fatal(err)
		}
	}

	// More ids than SQLite's 32,766 parameters, most of them parts the index
	// has never read. Part 1 is left out, so the filter is seen to apply.
	visible := make([]int64, 0, 40000)
	for id := int64(2); id <= 40001; id++ {
		visible = append(visible, id)
	}

	got, total, err := s.Docs(ctx, visible, "", 0, 50)
	if err != nil {
		t.Fatal(err)
	}

	if total != indexed-1 || len(got) != 50 || got[0].PartID != 2 || got[49].PartID != 51 {
		t.Fatalf("total %d, %d docs, first %d, last %d", total, len(got), got[0].PartID, got[len(got)-1].PartID)
	}

	// The long form pages the way the short one does.
	page, _, err := s.Docs(ctx, visible, "", indexed-10, 50)
	if err != nil || len(page) != 9 || page[8].PartID != indexed {
		t.Fatalf("last page: %v, %d docs", err, len(page))
	}

	short, shortTotal, err := s.Docs(ctx, visible[:400], "", 10, 20)
	if err != nil {
		t.Fatal(err)
	}

	long, _, err := s.Docs(ctx, visible, "", 10, 20)
	if err != nil || shortTotal != 400 || short[0] != long[0] || short[19] != long[19] {
		t.Fatalf("short and long forms disagree: %v %+v %+v", err, short[0], long[0])
	}

	found, total, err := s.Docs(ctx, visible, "p0777", 0, 50)
	if err != nil || total != 1 || found[0].PartID != 777 {
		t.Fatalf("search: %v, total %d", err, total)
	}

	if _, err = s.PutPosition(ctx, "alice", Position{PartID: 900, FileName: "p0900.pdf", Page: 2, PageCount: 3}); err != nil {
		t.Fatal(err)
	}

	places, err := s.PositionsFor(ctx, "alice", visible)
	if err != nil || len(places) != 1 {
		t.Fatalf("positions for: %v, %d", err, len(places))
	}

	if err = s.DropParts(ctx, visible); err != nil {
		t.Fatal(err)
	}

	left, err := s.IndexedParts(ctx)
	if err != nil || len(left) != 1 {
		t.Fatalf("after the drop %d parts are indexed: %v", len(left), err)
	}
}
