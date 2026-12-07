// SPDX-License-Identifier: MIT

package routes_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prusa3d/prusa-connect/sdk/routesapi"
	"github.com/prusa3d/prusa-connect/sdk/wirerpc"

	"github.com/suhteevah/pcl-instructions/internal/dbtest"
	"github.com/suhteevah/pcl-instructions/internal/parts"
	"github.com/suhteevah/pcl-instructions/internal/routes"
	"github.com/suhteevah/pcl-instructions/internal/store"
)

var t0 = time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)

// source is a catalogue in memory that counts its calls.
type source struct {
	details map[int64]parts.PartDetail
	// hidden is the parts each person may not see.
	hidden map[string]map[int64]bool
	// partsCalls counts Parts, the one call a sync makes once.
	partsCalls atomic.Int64
	// gate, when set, holds Parts until it is closed.
	gate chan struct{}
	err  error
}

func newSource() *source {
	return &source{details: map[int64]parts.PartDetail{}, hidden: map[string]map[int64]bool{}}
}

func (s *source) put(id int64, name string, files ...string) {
	var fs []parts.File

	for i, f := range files {
		upload := "u"
		if i > 0 {
			upload = "v"
		}

		fs = append(fs, parts.File{
			Name: f, Storage: "local", Path: "parts/" + strconv.FormatInt(id, 10) + "/" + upload + "/" + f, Size: 10, SHA256: "ab",
		})
	}

	s.details[id] = parts.PartDetail{
		ID: id, Folder: 1, Name: name, Changed: t0, Versions: []parts.Version{{Number: 1, Files: fs}},
	}
}

func (s *source) Parts(_ context.Context, principal string) ([]parts.PartRow, bool, error) {
	s.partsCalls.Add(1)

	if s.gate != nil {
		<-s.gate
	}

	if s.err != nil {
		return nil, false, s.err
	}

	var rows []parts.PartRow

	for id, d := range s.details {
		if s.hidden[principal][id] {
			continue
		}

		rows = append(rows, parts.PartRow{
			ID: id, Folder: d.Folder, Name: d.Name, Changed: d.Changed, Versions: 1, Latest: &parts.Latest{Number: 1},
		})
	}

	return rows, true, nil
}

func (s *source) Part(_ context.Context, _ string, id int64) (parts.PartDetail, error) {
	d, ok := s.details[id]
	if !ok {
		return parts.PartDetail{}, parts.ErrPartNotFound
	}

	return d, nil
}

func (s *source) FolderPaths(context.Context, string) (map[int64]string, error) {
	return map[int64]string{0: "", 1: "Printers"}, nil
}

type harness struct {
	handler http.Handler
	store   *store.Store
	src     *source
	clock   *clock
}

// clock is a time the test moves by hand, so the window a sync is reused for
// passes when the test says so.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.now
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = c.now.Add(d)
}

func serve(st *store.Store, src parts.PartsSource) http.Handler {
	return serveAt(st, src, nil)
}

func serveAt(st *store.Store, src parts.PartsSource, c *clock) http.Handler {
	deps := routes.Deps{
		Store:  func() *store.Store { return st },
		Source: func() parts.PartsSource { return src },
	}

	if c != nil {
		deps.Now = c.Now
	}

	return routes.New(deps)
}

// later moves the clock past the window a sync is reused for, so the next
// request reads Parts again.
func (h harness) later() {
	h.clock.add(routes.DefaultSyncTTL + time.Second)
}

func newHarness(t *testing.T) harness {
	t.Helper()

	db, _ := dbtest.SQLite(t)
	st := store.Open(db)
	src := newSource()
	src.put(1, "Frame", "Manual.pdf")
	src.put(2, "Hotend", "Guide.pdf", "Wiring.pdf")
	src.put(3, "Bed", "Leveling.pdf")

	c := &clock{now: t0}

	return harness{handler: serveAt(st, src, c), store: st, src: src, clock: c}
}

// do makes one request as who, the way the host hands it to a module: the path
// is already decoded.
func (h harness) do(t *testing.T, who, method, path, body string) (int, []byte) {
	t.Helper()

	target, query, _ := strings.Cut(path, "?")

	request, err := routesapi.Request{
		Method: method, Path: target, Query: query, Principal: who, Body: []byte(body),
	}.HTTP(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	h.handler.ServeHTTP(recorder, request)

	return recorder.Code, recorder.Body.Bytes()
}

type position struct {
	Page      int      `json:"page"`
	PageCount int      `json:"page_count"`
	Zoom      *float64 `json:"zoom"`
	UpdatedAt string   `json:"updated_at"`
}

type document struct {
	PartID     int64  `json:"part_id"`
	PartName   string `json:"part_name"`
	FolderPath string `json:"folder_path"`
	Version    int    `json:"version"`
	FileName   string `json:"file_name"`
	Storage    string `json:"storage"`
	Path       string `json:"path"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256"`
	Cover      *struct {
		Storage string `json:"storage"`
		Path    string `json:"path"`
	} `json:"cover"`
	Position *position `json:"position"`
}

type documents struct {
	Documents []document `json:"documents"`
	Total     int        `json:"total"`
	Next      *int       `json:"next"`
}

func (h harness) documents(t *testing.T, who, query string) documents {
	t.Helper()

	status, body := h.do(t, who, http.MethodGet, "/documents"+query, "")
	if status != http.StatusOK {
		t.Fatalf("GET /documents%s answered %d: %s", query, status, body)
	}

	var out documents
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}

	return out
}

type problem struct {
	Code      string `json:"code"`
	Title     string `json:"title"`
	Retryable bool   `json:"retryable"`
	Status    int    `json:"status"`
}

func (h harness) refused(t *testing.T, who, method, path, body string, wantStatus int, want routes.Code) {
	t.Helper()

	status, raw := h.do(t, who, method, path, body)
	if status != wantStatus {
		t.Fatalf("%s %s answered %d (%s), want %d", method, path, status, raw, wantStatus)
	}

	var p problem
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("%s %s answered a body that is not a problem: %s", method, path, raw)
	}

	if p.Code != want.Name || p.Retryable != want.Retryable || p.Title == "" {
		t.Fatalf("%s %s answered %+v, want code %s retryable %v", method, path, p, want.Name, want.Retryable)
	}
}

func TestDocumentsListsWithPositions(t *testing.T) {
	h := newHarness(t)

	if _, err := h.store.PutPosition(context.Background(), "user:alice",
		store.Position{PartID: 2, FileName: "Wiring.pdf", Page: 3, PageCount: 9}); err != nil {
		t.Fatal(err)
	}

	got := h.documents(t, "user:alice", "")
	if got.Total != 4 || len(got.Documents) != 4 || got.Next != nil {
		t.Fatalf("total %d, %d documents, next %v", got.Total, len(got.Documents), got.Next)
	}

	var seen int

	for _, d := range got.Documents {
		if d.FolderPath != "Printers" || d.Version != 1 || d.Storage != "local" || d.Path == "" || d.SHA256 == "" || d.Size != 10 {
			t.Fatalf("document %+v is missing a field", d)
		}

		if d.PartID == 2 && d.FileName == "Wiring.pdf" {
			seen++

			if d.Position == nil || d.Position.Page != 3 || d.Position.PageCount != 9 || d.Position.UpdatedAt == "" {
				t.Fatalf("position %+v", d.Position)
			}

			continue
		}

		if d.Position != nil {
			t.Fatalf("%s/%s has a position nobody saved", d.PartName, d.FileName)
		}
	}

	if seen != 1 {
		t.Fatal("the document with the position was not listed")
	}
}

func TestDocumentsSearchAndPaging(t *testing.T) {
	h := newHarness(t)

	if got := h.documents(t, "user:alice", "?q=wiring"); got.Total != 1 || got.Documents[0].FileName != "Wiring.pdf" {
		t.Fatalf("q=wiring answered %+v", got)
	}

	page := h.documents(t, "user:alice", "?limit=3")
	if len(page.Documents) != 3 || page.Total != 4 || page.Next == nil || *page.Next != 3 {
		t.Fatalf("first page %+v next %v", page, page.Next)
	}

	rest := h.documents(t, "user:alice", "?limit=3&offset=3")
	if len(rest.Documents) != 1 || rest.Next != nil {
		t.Fatalf("last page %+v", rest)
	}

	if all := h.documents(t, "user:alice", "?limit=100"); len(all.Documents) != 4 {
		t.Fatalf("limit=100 answered %d", len(all.Documents))
	}

	for _, bad := range []string{"?limit=101", "?limit=0", "?limit=x", "?offset=-1", "?offset=x"} {
		h.refused(t, "user:alice", http.MethodGet, "/documents"+bad, "", http.StatusUnprocessableEntity, routes.Invalid)
	}
}

func TestDocumentsWithoutPartsAnswersPartsUnavailable(t *testing.T) {
	h := newHarness(t)

	// No Parts client at all.
	h.handler = serve(h.store, nil)
	h.refused(t, "user:alice", http.MethodGet, "/documents", "", http.StatusServiceUnavailable, routes.PartsUnavailable)

	// A Parts that answers the sentinel.
	h.src.err = parts.ErrPartsUnavailable
	h.handler = serve(h.store, h.src)
	h.refused(t, "user:alice", http.MethodGet, "/documents", "", http.StatusServiceUnavailable, routes.PartsUnavailable)
}

// callerStatus is a routes.call that answers every call with one status, as
// the host does for a call it refuses or a module that is down.
type callerStatus int

func (c callerStatus) Call(context.Context, wirerpc.Method, any) (json.RawMessage, error) {
	return json.Marshal(routesapi.Response{Status: int(c)})
}

// Parts has no per-person visibility today, so a person the host refuses view
// on it meets the client's mapping: a 403 from Parts is PARTS_UNAVAILABLE, and
// this module does not pass the host's 403 on. The pair is pinned here so a
// change to either side is seen.
func TestPersonWithoutViewOnPartsGetsPartsUnavailable(t *testing.T) {
	h := newHarness(t)

	for _, status := range []int{http.StatusForbidden, http.StatusNotFound, http.StatusBadGateway} {
		h.handler = serve(h.store, parts.NewClient(callerStatus(status), nil))

		h.refused(t, "user:alice", http.MethodGet, "/documents", "", http.StatusServiceUnavailable, routes.PartsUnavailable)
	}
}

func TestPositionRoundTrip(t *testing.T) {
	h := newHarness(t)
	h.documents(t, "user:alice", "")

	status, body := h.do(t, "user:alice", http.MethodPut, "/positions/1/Manual.pdf", `{"page":4,"page_count":10,"zoom":1.5}`)
	if status != http.StatusOK {
		t.Fatalf("PUT answered %d: %s", status, body)
	}

	var put position
	if err := json.Unmarshal(body, &put); err != nil {
		t.Fatal(err)
	}

	if put.Page != 4 || put.PageCount != 10 || put.Zoom == nil || *put.Zoom != 1.5 || put.UpdatedAt == "" {
		t.Fatalf("PUT answered %+v", put)
	}

	status, body = h.do(t, "user:alice", http.MethodGet, "/positions", "")
	if status != http.StatusOK {
		t.Fatalf("GET /positions answered %d: %s", status, body)
	}

	var list struct {
		Positions []struct {
			PartID     int64  `json:"part_id"`
			FileName   string `json:"file_name"`
			Page       int    `json:"page"`
			PageCount  int    `json:"page_count"`
			PartName   string `json:"part_name"`
			FolderPath string `json:"folder_path"`
		} `json:"positions"`
	}

	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}

	if len(list.Positions) != 1 || list.Positions[0].PartID != 1 || list.Positions[0].FileName != "Manual.pdf" ||
		list.Positions[0].Page != 4 || list.Positions[0].PartName != "Frame" || list.Positions[0].FolderPath != "Printers" {
		t.Fatalf("GET /positions answered %s", body)
	}

	if status, _ = h.do(t, "user:alice", http.MethodDelete, "/positions/1/Manual.pdf", ""); status != http.StatusNoContent {
		t.Fatalf("DELETE answered %d", status)
	}

	if _, body = h.do(t, "user:alice", http.MethodGet, "/positions", ""); !strings.Contains(string(body), `"positions":[]`) {
		t.Fatalf("a deleted position is still listed: %s", body)
	}

	// A second delete finds nothing to forget.
	h.refused(t, "user:alice", http.MethodDelete, "/positions/1/Manual.pdf", "", http.StatusNotFound, routes.NotFound)
}

func TestPositionsLeavesOutADocumentGoneFromTheIndex(t *testing.T) {
	h := newHarness(t)
	h.documents(t, "user:alice", "")

	for _, path := range []string{"/positions/1/Manual.pdf", "/positions/3/Leveling.pdf"} {
		if status, body := h.do(t, "user:alice", http.MethodPut, path, `{"page":1,"page_count":2}`); status != http.StatusOK {
			t.Fatalf("PUT %s answered %d: %s", path, status, body)
		}
	}

	delete(h.src.details, 3)
	h.later()
	h.documents(t, "user:alice", "") // the sync drops part 3

	_, body := h.do(t, "user:alice", http.MethodGet, "/positions", "")
	if strings.Contains(string(body), "Leveling.pdf") || !strings.Contains(string(body), "Manual.pdf") {
		t.Fatalf("GET /positions answered %s", body)
	}
}

func TestPositionsLimit(t *testing.T) {
	h := newHarness(t)
	h.documents(t, "user:alice", "")

	for _, d := range [][2]string{{"1", "Manual.pdf"}, {"2", "Guide.pdf"}, {"2", "Wiring.pdf"}, {"3", "Leveling.pdf"}} {
		path := "/positions/" + d[0] + "/" + d[1]
		if status, body := h.do(t, "user:alice", http.MethodPut, path, `{"page":1,"page_count":2}`); status != http.StatusOK {
			t.Fatalf("PUT answered %d: %s", status, body)
		}
	}

	count := func(query string) int {
		_, body := h.do(t, "user:alice", http.MethodGet, "/positions"+query, "")

		var list struct {
			Positions []json.RawMessage `json:"positions"`
		}
		if err := json.Unmarshal(body, &list); err != nil {
			t.Fatal(err)
		}

		return len(list.Positions)
	}

	if got := count(""); got != 4 {
		t.Fatalf("the default listed %d of 4", got)
	}

	if got := count("?limit=2"); got != 2 {
		t.Fatalf("limit=2 listed %d", got)
	}

	h.refused(t, "user:alice", http.MethodGet, "/positions?limit=11", "", http.StatusUnprocessableEntity, routes.Invalid)
	h.refused(t, "user:alice", http.MethodGet, "/positions?limit=0", "", http.StatusUnprocessableEntity, routes.Invalid)
}

func TestPositionFileNameWithEncodedSlash(t *testing.T) {
	h := newHarness(t)
	h.src.put(5, "Twin", "a.pdf", "a.pdf") // two files of one name are keyed <upload>/<name>
	h.documents(t, "user:alice", "")

	// The host hands a module the decoded path, so the slash arrives as one.
	for _, path := range []string{"/positions/5/u/a.pdf", "/positions/5/v/a.pdf"} {
		if status, body := h.do(t, "user:alice", http.MethodPut, path, `{"page":2,"page_count":3}`); status != http.StatusOK {
			t.Fatalf("PUT %s answered %d: %s", path, status, body)
		}
	}

	_, body := h.do(t, "user:alice", http.MethodGet, "/positions", "")
	if !strings.Contains(string(body), `"file_name":"u/a.pdf"`) || !strings.Contains(string(body), `"file_name":"v/a.pdf"`) {
		t.Fatalf("the positions are not under u/a.pdf and v/a.pdf: %s", body)
	}

	if status, _ := h.do(t, "user:alice", http.MethodDelete, "/positions/5/u/a.pdf", ""); status != http.StatusNoContent {
		t.Fatalf("DELETE of u/a.pdf answered %d", status)
	}

	// A request that did not pass through the host carries the slash as %2F.
	request := httptest.NewRequest(http.MethodPut, "/positions/5/"+url.PathEscape("v/a.pdf"),
		strings.NewReader(`{"page":1,"page_count":3}`)).WithContext(withPrincipal(t, "user:alice"))

	recorder := httptest.NewRecorder()
	h.handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"page":1`) {
		t.Fatalf("an escaped request answered %d: %s", recorder.Code, recorder.Body)
	}

}

// withPrincipal is a context the host would have attached the person to.
func withPrincipal(t *testing.T, who string) context.Context {
	t.Helper()

	request, err := routesapi.Request{Method: http.MethodGet, Path: "/", Principal: who}.HTTP(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	return request.Context()
}

func TestPositionRefusesInvalid(t *testing.T) {
	h := newHarness(t)
	h.documents(t, "user:alice", "")

	for name, c := range map[string]struct{ path, body string }{
		"page below 1":         {"/positions/1/Manual.pdf", `{"page":0,"page_count":3}`},
		"page past the count":  {"/positions/1/Manual.pdf", `{"page":4,"page_count":3}`},
		"no page count":        {"/positions/1/Manual.pdf", `{"page":1}`},
		"zoom out of range":    {"/positions/1/Manual.pdf", `{"page":1,"page_count":3,"zoom":99}`},
		"not JSON":             {"/positions/1/Manual.pdf", `page 3`},
		"an unknown field":     {"/positions/1/Manual.pdf", `{"page":1,"page_count":3,"principal":"user:bob"}`},
		"an empty body":        {"/positions/1/Manual.pdf", ``},
		"part id not a number": {"/positions/x/Manual.pdf", `{"page":1,"page_count":3}`},
	} {
		t.Run(name, func(t *testing.T) {
			h.refused(t, "user:alice", http.MethodPut, c.path, c.body, http.StatusUnprocessableEntity, routes.Invalid)
		})
	}

	h.refused(t, "user:alice", http.MethodDelete, "/positions/x/Manual.pdf", "", http.StatusUnprocessableEntity, routes.Invalid)

	if _, body := h.do(t, "user:alice", http.MethodGet, "/positions", ""); !strings.Contains(string(body), `"positions":[]`) {
		t.Fatalf("a refused PUT kept a position: %s", body)
	}
}

func TestRoutesNeedAPrincipal(t *testing.T) {
	h := newHarness(t)

	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, "/documents", ""},
		{http.MethodGet, "/positions", ""},
		{http.MethodPut, "/positions/1/Manual.pdf", `{"page":1,"page_count":2}`},
		{http.MethodDelete, "/positions/1/Manual.pdf", ""},
	} {
		h.refused(t, "", c.method, c.path, c.body, http.StatusUnauthorized, routes.NoPrincipal)
		h.refused(t, "  ", c.method, c.path, c.body, http.StatusUnauthorized, routes.NoPrincipal)
	}

	if h.src.partsCalls.Load() != 0 {
		t.Fatal("a request with no person still called Parts")
	}
}

func TestPositionsAreNeverAnotherPersons(t *testing.T) {
	h := newHarness(t)
	h.documents(t, "user:alice", "")

	if status, body := h.do(t, "user:alice", http.MethodPut, "/positions/1/Manual.pdf", `{"page":2,"page_count":5}`); status != http.StatusOK {
		t.Fatalf("PUT answered %d: %s", status, body)
	}

	if _, body := h.do(t, "user:bob", http.MethodGet, "/positions", ""); !strings.Contains(string(body), `"positions":[]`) {
		t.Fatalf("bob read alice's positions: %s", body)
	}

	for _, d := range h.documents(t, "user:bob", "").Documents {
		if d.Position != nil {
			t.Fatalf("bob's listing carries alice's position on %s", d.FileName)
		}
	}

	// Bob's delete cannot forget alice's place, and his write is his own.
	h.refused(t, "user:bob", http.MethodDelete, "/positions/1/Manual.pdf", "", http.StatusNotFound, routes.NotFound)

	if status, _ := h.do(t, "user:bob", http.MethodPut, "/positions/1/Manual.pdf", `{"page":5,"page_count":5}`); status != http.StatusOK {
		t.Fatal("bob could not save his own place")
	}

	var alice *position

	for _, d := range h.documents(t, "user:alice", "").Documents {
		if d.PartID == 1 {
			alice = d.Position
		}
	}

	if alice == nil || alice.Page != 2 {
		t.Fatalf("alice's place is %+v after bob wrote his own", alice)
	}
}

// The index is shared, since Parts has no per-person visibility today, and the
// positions are each person's own.
func TestDocumentsTwoPeopleSeeTheSameIndexButOwnPositions(t *testing.T) {
	h := newHarness(t)

	h.documents(t, "user:alice", "")

	if status, body := h.do(t, "user:alice", http.MethodPut, "/positions/2/Guide.pdf", `{"page":7,"page_count":8}`); status != http.StatusOK {
		t.Fatalf("PUT answered %d: %s", status, body)
	}

	alice, bob := h.documents(t, "user:alice", ""), h.documents(t, "user:bob", "")
	if alice.Total != bob.Total || len(alice.Documents) != len(bob.Documents) {
		t.Fatalf("alice sees %d documents and bob %d", alice.Total, bob.Total)
	}

	for i := range alice.Documents {
		a, b := alice.Documents[i], bob.Documents[i]
		if a.PartID != b.PartID || a.FileName != b.FileName || a.Path != b.Path {
			t.Fatalf("the two lists differ at %d: %+v and %+v", i, a, b)
		}

		mine := a.PartID == 2 && a.FileName == "Guide.pdf"
		if (a.Position != nil) != mine || b.Position != nil {
			t.Fatalf("positions on %s: alice %v, bob %v", a.FileName, a.Position, b.Position)
		}
	}
}

// The listing is narrowed to what Parts lists for the person, so a part Parts
// hides from one person is hidden from that person's list. The index itself is
// shared.
func TestDocumentsAreNarrowedToWhatPartsListsForThePerson(t *testing.T) {
	h := newHarness(t)
	h.src.hidden["user:bob"] = map[int64]bool{2: true}

	if got := h.documents(t, "user:alice", ""); got.Total != 4 {
		t.Fatalf("alice sees %d", got.Total)
	}

	if got := h.documents(t, "user:bob", ""); got.Total != 2 {
		t.Fatalf("bob sees %d, want 2", got.Total)
	}
}

func TestConcurrentDocumentsShareOneSync(t *testing.T) {
	h := newHarness(t)
	h.src.gate = make(chan struct{})

	const callers = 8

	var (
		group sync.WaitGroup
		bad   atomic.Int64
	)

	for range callers {
		group.Go(func() {
			status, _ := h.do(t, "user:alice", http.MethodGet, "/documents", "")
			if status != http.StatusOK {
				bad.Add(1)
			}
		})
	}

	// Parts is held, so every caller is waiting on the one sync in flight.
	deadline := time.Now().Add(5 * time.Second)
	for h.src.partsCalls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}

	time.Sleep(200 * time.Millisecond)
	close(h.src.gate)
	group.Wait()

	if bad.Load() != 0 {
		t.Fatalf("%d of %d callers failed", bad.Load(), callers)
	}

	if got := h.src.partsCalls.Load(); got != 1 {
		t.Fatalf("%d concurrent requests made %d Parts listings, want 1", callers, got)
	}

	// A request after it finished, once the reuse window has passed, is a
	// sync of its own.
	h.later()
	h.documents(t, "user:alice", "")

	if got := h.src.partsCalls.Load(); got != 2 {
		t.Fatalf("a later request made %d listings in all, want 2", got)
	}
}

// Another person's sync is not shared with alice's: it reads as that person.
func TestSyncsOfTwoPeopleStayApart(t *testing.T) {
	h := newHarness(t)
	h.documents(t, "user:alice", "")
	h.documents(t, "user:bob", "")

	if got := h.src.partsCalls.Load(); got != 2 {
		t.Fatalf("two people made %d listings, want 2", got)
	}
}

func TestAPathThisModuleDoesNotServeIsNotFound(t *testing.T) {
	h := newHarness(t)

	h.refused(t, "user:alice", http.MethodGet, "/nothing-here", "", http.StatusNotFound, routes.NotFound)
}

func TestAStoreThatIsNotOpenIsStoreFailed(t *testing.T) {
	h := newHarness(t)
	h.handler = serve(nil, h.src)

	h.refused(t, "user:alice", http.MethodGet, "/documents", "", http.StatusInternalServerError, routes.StoreFailed)
	h.refused(t, "user:alice", http.MethodGet, "/positions", "", http.StatusInternalServerError, routes.StoreFailed)
}

func TestPutPositionForUnknownDocIsNotFound(t *testing.T) {
	h := newHarness(t)
	h.documents(t, "user:alice", "")

	body := `{"page":1,"page_count":2}`

	// A part the index does not hold, and a file the part does not have.
	h.refused(t, "user:alice", http.MethodPut, "/positions/99/Manual.pdf", body, http.StatusNotFound, routes.NotFound)
	h.refused(t, "user:alice", http.MethodPut, "/positions/1/Other.pdf", body, http.StatusNotFound, routes.NotFound)

	if _, raw := h.do(t, "user:alice", http.MethodGet, "/positions", ""); !strings.Contains(string(raw), `"positions":[]`) {
		t.Fatalf("a refused PUT kept a position: %s", raw)
	}
}

// A place in a part Parts no longer lists for the person is not shown, with
// the part's name or without it, and it is shown again when the part returns.
func TestPositionsHidePartsNoLongerVisible(t *testing.T) {
	h := newHarness(t)
	h.documents(t, "user:bob", "")

	for _, who := range []string{"user:alice", "user:bob"} {
		if status, body := h.do(t, who, http.MethodPut, "/positions/2/Guide.pdf", `{"page":1,"page_count":2}`); status != http.StatusOK {
			t.Fatalf("PUT answered %d: %s", status, body)
		}
	}

	h.src.hidden["user:alice"] = map[int64]bool{2: true}
	h.later()

	if _, raw := h.do(t, "user:alice", http.MethodGet, "/positions", ""); strings.Contains(string(raw), "Hotend") ||
		strings.Contains(string(raw), "Guide.pdf") {
		t.Fatalf("alice is shown a part she cannot see: %s", raw)
	}

	// Another person's narrower listing took nothing from bob.
	if _, raw := h.do(t, "user:bob", http.MethodGet, "/positions", ""); !strings.Contains(string(raw), "Guide.pdf") {
		t.Fatalf("bob lost his place: %s", raw)
	}

	delete(h.src.hidden, "user:alice")
	h.later()

	if _, raw := h.do(t, "user:alice", http.MethodGet, "/positions", ""); !strings.Contains(string(raw), "Guide.pdf") {
		t.Fatalf("alice's place did not come back with the part: %s", raw)
	}
}

func TestPositionsNeedParts(t *testing.T) {
	h := newHarness(t)
	h.src.err = parts.ErrPartsUnavailable

	h.refused(t, "user:alice", http.MethodGet, "/positions", "", http.StatusServiceUnavailable, routes.PartsUnavailable)
}

// No answer carries the text of an error: the store's and Parts' own words
// name an engine, a statement, a path.
func TestARefusalNeverCarriesAnErrorsText(t *testing.T) {
	h := newHarness(t)
	h.src.err = errors.New("secret: SELECT * FROM docs WHERE pg_hba")
	h.handler = serve(h.store, h.src)

	status, raw := h.do(t, "user:alice", http.MethodGet, "/documents", "")
	if status != http.StatusInternalServerError || strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "SELECT") {
		t.Fatalf("answered %d: %s", status, raw)
	}
}

// A caller that goes away is not a failure of this module: nothing is written
// but the status, and the sync it waited on goes on for the others.
func TestACallerThatGoesAwayIsNotAFailure(t *testing.T) {
	h := newHarness(t)
	h.src.gate = make(chan struct{})

	defer close(h.src.gate)

	ctx, cancel := context.WithCancel(withPrincipal(t, "user:alice"))
	request := httptest.NewRequest(http.MethodGet, "/documents", nil).WithContext(ctx)
	recorder := httptest.NewRecorder()

	done := make(chan struct{})

	go func() {
		h.handler.ServeHTTP(recorder, request)
		close(done)
	}()

	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done

	if recorder.Code != 499 || recorder.Body.Len() != 0 {
		t.Fatalf("answered %d with %q", recorder.Code, recorder.Body)
	}
}

// A person's sync is reused for the window: a burst of listings, a search, a
// page, the card's /positions and the viewer's lookup reads Parts once. Once
// the window has passed the next request reads it again, and another person
// never gets alice's.
func TestDocumentsWithinTTLReuseOneSync(t *testing.T) {
	h := newHarness(t)

	h.documents(t, "user:alice", "")
	h.documents(t, "user:alice", "?q=guide")
	h.documents(t, "user:alice", "?offset=1&limit=1")

	if status, raw := h.do(t, "user:alice", http.MethodGet, "/positions", ""); status != http.StatusOK {
		t.Fatalf("GET /positions answered %d: %s", status, raw)
	}

	h.clock.add(routes.DefaultSyncTTL - time.Second)
	h.documents(t, "user:alice", "")

	if got := h.src.partsCalls.Load(); got != 1 {
		t.Fatalf("five requests inside the window made %d Parts listings, want 1", got)
	}

	// Bob's first request is his own sync, never alice's.
	h.documents(t, "user:bob", "")

	if got := h.src.partsCalls.Load(); got != 2 {
		t.Fatalf("bob's first request made %d listings in all, want 2", got)
	}

	// The window passes and a part is added: alice's next request sees it.
	h.src.put(4, "Extruder", "Extruder.pdf")
	h.clock.add(2 * time.Second)

	if got := h.documents(t, "user:alice", ""); got.Total != 5 {
		t.Fatalf("after the window alice sees %d documents, want 5", got.Total)
	}

	if got := h.src.partsCalls.Load(); got != 3 {
		t.Fatalf("a request after the window made %d listings in all, want 3", got)
	}
}

// A failed sync is not reused: the next request tries Parts again.
func TestAFailedSyncIsNotReused(t *testing.T) {
	h := newHarness(t)
	h.src.err = parts.ErrPartsUnavailable

	h.refused(t, "user:alice", http.MethodGet, "/documents", "", http.StatusServiceUnavailable, routes.PartsUnavailable)

	h.src.err = nil
	h.documents(t, "user:alice", "")

	if got := h.src.partsCalls.Load(); got != 2 {
		t.Fatalf("made %d listings, want 2", got)
	}
}

func TestDocumentsCarryTheChosenCoverOnly(t *testing.T) {
	h := newHarness(t)

	// Part 2 has a chosen image cover; part 3 holds an image nobody chose.
	d := h.src.details[2]
	d.Versions[0].Files = append(d.Versions[0].Files, parts.File{
		Name: "built.png", Storage: "local", Path: "parts/2/w/built.png", Size: 5, SHA256: "cd",
	})
	d.Cover = "parts/2/w/built.png"
	h.src.details[2] = d

	e := h.src.details[3]
	e.Versions[0].Files = append(e.Versions[0].Files, parts.File{
		Name: "photo.jpg", Storage: "local", Path: "parts/3/w/photo.jpg", Size: 5, SHA256: "ef",
	})
	h.src.details[3] = e

	got := h.documents(t, "user:alice", "")
	if len(got.Documents) != 4 {
		t.Fatalf("%d documents", len(got.Documents))
	}

	for _, doc := range got.Documents {
		switch doc.PartID {
		case 2:
			if doc.Cover == nil || doc.Cover.Storage != "local" || doc.Cover.Path != "parts/2/w/built.png" {
				t.Fatalf("%s: cover %+v", doc.FileName, doc.Cover)
			}
		default:
			if doc.Cover != nil {
				t.Fatalf("part %d has cover %+v nobody chose", doc.PartID, doc.Cover)
			}
		}
	}

	// The field is left out, not sent empty, when there is no cover.
	_, raw := h.do(t, "user:alice", http.MethodGet, "/documents?q=leveling", "")
	if strings.Contains(string(raw), `"cover"`) {
		t.Fatalf("a document with no cover sent the field: %s", raw)
	}
}
