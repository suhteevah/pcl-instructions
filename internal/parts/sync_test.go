// SPDX-License-Identifier: MIT

package parts

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/suhteevah/pcl-instructions/internal/dbtest"
	"github.com/suhteevah/pcl-instructions/internal/store"
)

func eachEngine(t *testing.T, fn func(t *testing.T, s *store.Store)) {
	t.Helper()

	for _, e := range dbtest.Engines(t) {
		t.Run(string(e.Name), func(t *testing.T) {
			fn(t, store.Open(dbtest.Open(t, e.Grant(t))))
		})
	}
}

// fakeSource is a catalogue in memory.
type fakeSource struct {
	parts       map[int64]*PartDetail
	changed     map[int64]time.Time
	folders     map[int64]string
	detailCalls []int64
	principals  []string
	short       bool // the listing says it is not complete
	hide        map[int64]bool

	// mu guards the fields Part writes, because Sync reads parts concurrently.
	mu       sync.Mutex
	delay    time.Duration // how long one Part call takes
	inflight int
	peak     int // the most Part calls that were running at once
}

var t0 = time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)

func newSource() *fakeSource {
	return &fakeSource{
		parts: map[int64]*PartDetail{}, changed: map[int64]time.Time{},
		folders: map[int64]string{0: "", 1: "Printers", 2: "Printers / Voron"},
	}
}

// put sets a part to the given versions (oldest first).
func (f *fakeSource) put(id, folder int64, name string, at time.Time, versions ...Version) {
	f.parts[id] = &PartDetail{
		ID: id, Folder: folder, Name: name, Changed: at, Dir: "parts/" + itoa(id), Storage: "local", Versions: versions,
	}
	f.changed[id] = at
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func file(part int64, upload, name string) File {
	return File{
		Name: name, Storage: "local", Path: "parts/" + itoa(part) + "/" + upload + "/" + name, Size: 10, SHA256: "ab" + name,
	}
}

func (f *fakeSource) Parts(_ context.Context, principal string) ([]PartRow, bool, error) {
	f.principals = append(f.principals, principal)

	var rows []PartRow

	for id, p := range f.parts {
		if f.hide[id] {
			continue
		}

		row := PartRow{ID: id, Folder: p.Folder, Name: p.Name, Changed: f.changed[id], Versions: len(p.Versions)}
		if v, ok := p.Newest(); ok {
			row.Latest = &Latest{Number: v.Number}
		}

		rows = append(rows, row)
	}

	return rows, !f.short, nil
}

func (f *fakeSource) Part(_ context.Context, principal string, id int64) (PartDetail, error) {
	f.mu.Lock()
	f.principals = append(f.principals, principal)
	f.detailCalls = append(f.detailCalls, id)
	f.inflight++
	f.peak = max(f.peak, f.inflight)
	f.mu.Unlock()

	time.Sleep(f.delay)

	f.mu.Lock()
	f.inflight--
	f.mu.Unlock()

	p, ok := f.parts[id]
	if !ok {
		return PartDetail{}, ErrPartNotFound
	}

	return *p, nil
}

func (f *fakeSource) FolderPaths(_ context.Context, principal string) (map[int64]string, error) {
	f.principals = append(f.principals, principal)

	return f.folders, nil
}

func docNames(t *testing.T, s *store.Store, ids []int64) []string {
	t.Helper()

	docs, _, err := s.Docs(context.Background(), ids, "", 0, 1000)
	if err != nil {
		t.Fatal(err)
	}

	var out []string
	for _, d := range docs {
		out = append(out, itoa(d.PartID)+":"+d.FileName)
	}

	slices.Sort(out)

	return out
}

func TestSyncIndexesPDFsOfNewestVersionOnly(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *store.Store) {
		src := newSource()
		src.put(1, 2, "Frame", t0,
			Version{Number: 1, Files: []File{file(1, "aaa", "old.pdf")}},
			Version{Number: 2, Files: []File{file(1, "bbb", "Manual.PDF"), file(1, "bbb", "frame.stl"), file(1, "bbb", "notes.txt")}})
		src.put(2, 0, "Stl only", t0, Version{Number: 1, Files: []File{file(2, "ccc", "a.stl")}})
		src.put(3, 1, "No versions", t0)

		visible, err := Sync(context.Background(), src, s, "alice")
		if err != nil {
			t.Fatal(err)
		}

		slices.Sort(visible)

		if !slices.Equal(visible, []int64{1, 2, 3}) {
			t.Fatalf("visible %v", visible)
		}

		if got := docNames(t, s, visible); !slices.Equal(got, []string{"1:Manual.PDF"}) {
			t.Fatalf("docs %v", got)
		}

		docs, _, _ := s.Docs(context.Background(), visible, "", 0, 10)
		d := docs[0]

		if d.Version != 2 || d.FolderPath != "Printers / Voron" || d.PartName != "Frame" || d.Storage != "local" ||
			d.Path != "parts/1/bbb/Manual.PDF" || d.Size != 10 || d.SHA256 != "abManual.PDF" || !d.PartChangedAt.Equal(t0) {
			t.Fatalf("doc %+v", d)
		}

		// Parts with no PDF are still known, so they are not read again.
		have, err := s.IndexedParts(context.Background())
		if err != nil || len(have) != 3 {
			t.Fatalf("indexed %v %v", have, err)
		}
	})
}

func TestSyncFetchesOnlyChangedParts(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *store.Store) {
		src := newSource()
		src.put(1, 0, "A", t0, Version{Number: 1, Files: []File{file(1, "a", "a.pdf")}})
		src.put(2, 0, "B", t0, Version{Number: 1, Files: []File{file(2, "b", "b.pdf")}})
		src.put(3, 0, "C", t0)

		if _, err := Sync(context.Background(), src, s, "alice"); err != nil {
			t.Fatal(err)
		}

		if len(src.detailCalls) != 3 {
			t.Fatalf("first sync read %v", src.detailCalls)
		}

		src.detailCalls = nil

		if _, err := Sync(context.Background(), src, s, "bob"); err != nil {
			t.Fatal(err)
		}

		if len(src.detailCalls) != 0 {
			t.Fatalf("a second sync with nothing changed read %v", src.detailCalls)
		}

		// One part changes: only it is read.
		src.put(2, 0, "B", t0.Add(time.Hour), Version{Number: 1, Files: []File{file(2, "b", "b.pdf")}})

		if _, err := Sync(context.Background(), src, s, "alice"); err != nil {
			t.Fatal(err)
		}

		if !slices.Equal(src.detailCalls, []int64{2}) {
			t.Fatalf("read %v", src.detailCalls)
		}
	})
}

func TestSyncPicksUpRenameMoveNewVersionAndDelete(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *store.Store) {
		ctx := context.Background()
		src := newSource()
		src.put(1, 0, "Old name", t0, Version{Number: 1, Files: []File{file(1, "a", "a.pdf")}})
		src.put(2, 0, "Versioned", t0, Version{Number: 1, Files: []File{file(2, "b", "b.pdf")}})
		src.put(3, 0, "Doomed", t0, Version{Number: 1, Files: []File{file(3, "c", "c.pdf")}})

		if _, err := Sync(ctx, src, s, "alice"); err != nil {
			t.Fatal(err)
		}

		// A place in a file of part 2 that the new version drops, and one in part 3.
		for _, pos := range []store.Position{{PartID: 2, FileName: "b.pdf", Page: 2, PageCount: 5}, {PartID: 3, FileName: "c.pdf", Page: 1, PageCount: 5}} {
			if _, err := s.PutPosition(ctx, "alice", pos); err != nil {
				t.Fatal(err)
			}
		}

		src.put(1, 2, "New name", t0.Add(time.Hour), Version{Number: 1, Files: []File{file(1, "a", "a.pdf")}})
		src.put(2, 0, "Versioned", t0.Add(time.Hour), Version{Number: 1, Files: []File{file(2, "b", "b.pdf")}},
			Version{Number: 2, Files: []File{file(2, "b2", "b2.pdf")}})
		delete(src.parts, 3)

		visible, err := Sync(ctx, src, s, "alice")
		if err != nil {
			t.Fatal(err)
		}

		slices.Sort(visible)

		if !slices.Equal(visible, []int64{1, 2}) {
			t.Fatalf("visible %v", visible)
		}

		docs, _, err := s.Docs(ctx, []int64{1, 2, 3}, "", 0, 10)
		if err != nil || len(docs) != 2 {
			t.Fatalf("docs %v %v", docs, err)
		}

		for _, d := range docs {
			switch d.PartID {
			case 1:
				if d.PartName != "New name" || d.FolderPath != "Printers / Voron" {
					t.Fatalf("rename or move was missed: %+v", d)
				}
			case 2:
				if d.FileName != "b2.pdf" || d.Version != 2 {
					t.Fatalf("new version was missed: %+v", d)
				}
			}
		}

		have, _ := s.IndexedParts(ctx)
		if _, ok := have[3]; ok || len(have) != 2 {
			t.Fatalf("indexed %v", have)
		}

		places, err := s.Positions(ctx, "alice", 10)
		// The place in the file the new version dropped is forgotten. The place in
		// the dropped part is kept, hidden until the part returns: a drop is one
		// person's listing.
		if err != nil || len(places) != 1 || places[0].PartID != 3 {
			t.Fatalf("places %v %v", places, err)
		}
	})
}

func TestSyncSkipsAPartDeletedBetweenListAndRead(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *store.Store) {
		src := newSource()
		src.put(1, 0, "A", t0, Version{Number: 1, Files: []File{file(1, "a", "a.pdf")}})

		listing := &vanishing{fakeSource: src}

		visible, err := Sync(context.Background(), listing, s, "alice")
		if err != nil || len(visible) != 0 {
			t.Fatalf("%v %v", visible, err)
		}
	})
}

// vanishing lists a part its detail call then reports gone.
type vanishing struct{ *fakeSource }

func (v *vanishing) Part(context.Context, string, int64) (PartDetail, error) {
	return PartDetail{}, ErrPartNotFound
}

func TestSyncDuplicateFileNamesGetUploadPrefix(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *store.Store) {
		src := newSource()
		src.put(1, 0, "Twice", t0, Version{Number: 1, Files: []File{
			file(1, "up1", "guide.pdf"), file(1, "up2", "guide.pdf"), file(1, "up1", "other.pdf"),
		}})

		visible, err := Sync(context.Background(), src, s, "alice")
		if err != nil {
			t.Fatal(err)
		}

		want := []string{"1:other.pdf", "1:up1/guide.pdf", "1:up2/guide.pdf"}
		if got := docNames(t, s, visible); !slices.Equal(got, want) {
			t.Fatalf("docs %v want %v", got, want)
		}
	})
}

func TestSyncReadsAsThePerson(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *store.Store) {
		src := newSource()
		src.put(1, 0, "A", t0, Version{Number: 1, Files: []File{file(1, "a", "a.pdf")}})

		if _, err := Sync(context.Background(), src, s, "carol"); err != nil {
			t.Fatal(err)
		}

		if len(src.principals) == 0 {
			t.Fatal("no calls")
		}

		for _, p := range src.principals {
			if p != "carol" {
				t.Fatalf("called as %q", p)
			}
		}
	})
}

func TestSyncFollowsFolderRenameWithoutDetailCalls(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *store.Store) {
		ctx := context.Background()
		src := newSource()
		src.put(1, 2, "Frame", t0, Version{Number: 1, Files: []File{file(1, "a", "a.pdf")}})
		src.put(2, 2, "No pdf", t0, Version{Number: 1, Files: []File{file(2, "b", "b.stl")}})

		if _, err := Sync(ctx, src, s, "alice"); err != nil {
			t.Fatal(err)
		}

		src.detailCalls = nil
		src.folders[2] = "Machines / Voron"

		if _, err := Sync(ctx, src, s, "alice"); err != nil {
			t.Fatal(err)
		}

		if len(src.detailCalls) != 0 {
			t.Fatalf("a folder rename read %v", src.detailCalls)
		}

		docs, _, err := s.Docs(ctx, []int64{1}, "machines", 0, 10)
		if err != nil || len(docs) != 1 || docs[0].FolderPath != "Machines / Voron" {
			t.Fatalf("docs %+v %v", docs, err)
		}

		have, _ := s.IndexedParts(ctx)
		if have[2].FolderPath != "Machines / Voron" {
			t.Fatalf("a part with no PDF kept %q", have[2].FolderPath)
		}
	})
}

func TestSyncDoesNotDropWhenListingIsShort(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *store.Store) {
		ctx := context.Background()
		src := newSource()
		src.put(1, 0, "A", t0, Version{Number: 1, Files: []File{file(1, "a", "a.pdf")}})
		src.put(2, 0, "B", t0, Version{Number: 1, Files: []File{file(2, "b", "b.pdf")}})

		if _, err := Sync(ctx, src, s, "alice"); err != nil {
			t.Fatal(err)
		}

		if _, err := s.PutPosition(ctx, "alice", store.Position{PartID: 2, FileName: "b.pdf", Page: 3, PageCount: 9}); err != nil {
			t.Fatal(err)
		}

		// The listing skipped part 2, and says it is short. Part 1 changed.
		src.short, src.hide = true, map[int64]bool{2: true}
		src.put(1, 0, "A2", t0.Add(time.Hour), Version{Number: 1, Files: []File{file(1, "a", "a.pdf")}})

		visible, err := Sync(ctx, src, s, "alice")
		if err != nil || !slices.Equal(visible, []int64{1}) {
			t.Fatalf("%v %v", visible, err)
		}

		have, _ := s.IndexedParts(ctx)
		if _, ok := have[2]; !ok {
			t.Fatal("part 2 was dropped on a short listing")
		}

		if places, _ := s.Positions(ctx, "alice", 10); len(places) != 1 {
			t.Fatalf("places %v", places)
		}

		docs, _, _ := s.Docs(ctx, []int64{1}, "", 0, 10)
		if len(docs) != 1 || docs[0].PartName != "A2" {
			t.Fatalf("changed part was not replaced: %+v", docs)
		}

		// A full listing without part 2 drops it.
		src.short = false

		if _, err = Sync(ctx, src, s, "alice"); err != nil {
			t.Fatal(err)
		}

		if have, _ = s.IndexedParts(ctx); len(have) != 1 {
			t.Fatalf("indexed %v", have)
		}
	})
}

// The first sync reads every part, so it reads them a few at a time: not one
// after another, and not all at once against a Parts module a person is also
// using.
func TestSyncReadsPartsFourAtATime(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *store.Store) {
		src := newSource()
		src.delay = 30 * time.Millisecond

		for id := int64(1); id <= 16; id++ {
			src.put(id, 1, "Part "+itoa(id), t0, Version{Number: 1, Files: []File{file(id, "u", "m.pdf")}})
		}

		visible, err := Sync(context.Background(), src, s, "alice")
		if err != nil {
			t.Fatal(err)
		}

		if len(visible) != 16 || len(docNames(t, s, visible)) != 16 {
			t.Fatalf("indexed %d of 16 parts", len(visible))
		}

		if src.peak < 2 || src.peak > 4 {
			t.Fatalf("up to %d Part calls ran at once, want between 2 and 4", src.peak)
		}
	})
}

// failing answers one part's read with an error that is not "gone".
type failing struct {
	*fakeSource
	id int64
}

func (f *failing) Part(ctx context.Context, principal string, id int64) (PartDetail, error) {
	if id == f.id {
		return PartDetail{}, ErrPartsUnavailable
	}

	return f.fakeSource.Part(ctx, principal, id)
}

// A part read that fails stops the sync with that error.
func TestSyncPoolStopsOnAReadThatFails(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *store.Store) {
		src := newSource()
		for id := int64(1); id <= 9; id++ {
			src.put(id, 1, "Part "+itoa(id), t0, Version{Number: 1, Files: []File{file(id, "u", "m.pdf")}})
		}

		if _, err := Sync(context.Background(), &failing{fakeSource: src, id: 5}, s, "alice"); !errors.Is(err, ErrPartsUnavailable) {
			t.Fatalf("sync answered %v, want ErrPartsUnavailable", err)
		}
	})
}

// coverOfDoc syncs and answers the one doc of part 1, failing unless there is
// exactly one.
func coverOfDoc(t *testing.T, s *store.Store, src *fakeSource) store.Doc {
	t.Helper()

	visible, err := Sync(context.Background(), src, s, "alice")
	if err != nil {
		t.Fatal(err)
	}

	docs, _, err := s.Docs(context.Background(), visible, "", 0, 10)
	if err != nil || len(docs) != 1 {
		t.Fatalf("docs %+v, %v", docs, err)
	}

	return docs[0]
}

func TestSyncKeepsAChosenImageCover(t *testing.T) {
	for _, name := range []string{"finished.png", "Finished.JPG", "a.jpeg", "b.webp"} {
		t.Run(name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, s *store.Store) {
				src := newSource()
				src.put(1, 0, "Lamp", t0, Version{Number: 1, Files: []File{
					file(1, "aaa", "Manual.pdf"), file(1, "aaa", "body.3mf"), file(1, "ccc", name),
				}})
				src.parts[1].Cover = "parts/1/ccc/" + name

				d := coverOfDoc(t, s, src)
				if d.CoverStorage != "local" || d.CoverPath != "parts/1/ccc/"+name {
					t.Fatalf("cover %q %q", d.CoverStorage, d.CoverPath)
				}
			})
		})
	}
}

func TestSyncIgnoresAChosenCoverThatIsNotAnImage(t *testing.T) {
	for _, name := range []string{"body.3mf", "body.gcode", "body.bgcode", "Manual.pdf"} {
		t.Run(name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, s *store.Store) {
				src := newSource()
				files := []File{file(1, "aaa", "Manual.pdf"), file(1, "aaa", "photo.png")}
				if name != "Manual.pdf" {
					files = append(files, file(1, "aaa", name))
				}

				src.put(1, 0, "Lamp", t0, Version{Number: 1, Files: files})
				src.parts[1].Cover = "parts/1/aaa/" + name

				if d := coverOfDoc(t, s, src); d.CoverStorage != "" || d.CoverPath != "" {
					t.Fatalf("a %s cover was kept: %q %q", name, d.CoverStorage, d.CoverPath)
				}
			})
		})
	}
}

func TestSyncHasNoCoverWhenNoneWasChosen(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *store.Store) {
		src := newSource()
		// Image files are there, but nobody chose one: Parts would fall back to
		// the first of them, and this module must not.
		src.put(1, 0, "Lamp", t0, Version{Number: 1, Files: []File{
			file(1, "aaa", "photo.png"), file(1, "aaa", "Manual.pdf"), file(1, "aaa", "shot.jpg"),
		}})

		if d := coverOfDoc(t, s, src); d.CoverStorage != "" || d.CoverPath != "" {
			t.Fatalf("cover %q %q with none chosen", d.CoverStorage, d.CoverPath)
		}
	})
}

func TestSyncDropsACoverNotInTheNewestVersion(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *store.Store) {
		src := newSource()
		src.put(1, 0, "Lamp", t0,
			Version{Number: 1, Files: []File{file(1, "aaa", "old.png")}},
			Version{Number: 2, Files: []File{file(1, "bbb", "Manual.pdf")}})
		src.parts[1].Cover = "parts/1/aaa/old.png"

		if d := coverOfDoc(t, s, src); d.CoverPath != "" {
			t.Fatalf("cover %q from an older version", d.CoverPath)
		}
	})
}

func TestSyncPicksUpACoverChosenLater(t *testing.T) {
	eachEngine(t, func(t *testing.T, s *store.Store) {
		src := newSource()
		src.put(1, 0, "Lamp", t0, Version{Number: 1, Files: []File{
			file(1, "aaa", "Manual.pdf"), file(1, "aaa", "photo.png"),
		}})

		if d := coverOfDoc(t, s, src); d.CoverPath != "" {
			t.Fatalf("cover %q before one was chosen", d.CoverPath)
		}

		// Choosing a cover changes the part, and that is what makes it read again.
		src.parts[1].Cover = "parts/1/aaa/photo.png"
		src.changed[1] = t0.Add(time.Minute)

		if d := coverOfDoc(t, s, src); d.CoverPath != "parts/1/aaa/photo.png" {
			t.Fatalf("cover %q after one was chosen", d.CoverPath)
		}
	})
}
