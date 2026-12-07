// SPDX-License-Identifier: MIT

// Package routes is the HTTP surface of this module: the handlers, and the
// errors they answer with.
//
// A module opens no port. The host receives the request, works out who is
// calling, and decides whether that person may call this module: view_resource
// on the instance for a read, operate_resource for a write. Only then does it
// hand the request over. So a handler here acts as the person the host named
// and checks no permission of its own, and it refuses a request attributed to
// nobody, because it then has nobody to act as.
//
// The document index is shared by everyone and positions are each person's
// own: every position is read and written under the principal the host named,
// and no route takes a principal from the request.
//
// Every route logs its entry, exit and failure with its duration, at debug for
// the first two and warn or error for a refusal. Names of parts and files are
// not in the route's own lines: the log carries the route pattern, not the path.
package routes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/prusa3d/prusa-connect/sdk/routesapi"

	"github.com/suhteevah/pcl-instructions/internal/parts"
	"github.com/suhteevah/pcl-instructions/internal/store"
)

// The bounds of the two listings and of a body.
const (
	defaultDocuments = 50
	maxDocuments     = 100
	defaultPositions = 5
	maxPositions     = 10
	// positionPool is how many of a person's places are read to fill a listing
	// of at most maxPositions, since places whose document has left the index
	// are left out.
	positionPool = 50
	// positionDocs is the most documents read to place those positionPool
	// places: each may be in a part holding up to maxDocuments files.
	positionDocs = positionPool * maxDocuments
	// partDocs is the most documents of one part that are read to check a file
	// is in the index.
	partDocs = 1000
	maxBody  = 4 << 10
	// statusClientClosed is the status for a caller that closed the request
	// before it was answered.
	statusClientClosed = 499
	// syncTimeout bounds one sync, which runs on its own context so that the
	// request that started it going away does not fail the ones waiting on it.
	syncTimeout = 5 * time.Minute
	// DefaultSyncTTL is how long a person's last sync answers for them. A
	// search keystroke, a page of the list, the viewer's lookup and the card
	// all ask within seconds of each other, and each would read the whole
	// catalogue again without it.
	DefaultSyncTTL = 30 * time.Second
)

// Deps is what the routes read. Both are read at each request, because the
// database is opened by plugin.configure after the routes are built.
type Deps struct {
	// Store answers the open store, nil before plugin.configure has run.
	Store func() *store.Store
	// Source answers what Sync reads, nil when there is no Parts client.
	Source func() parts.PartsSource
	// Log is where the routes write. The default logger when nil.
	Log *slog.Logger
	// SyncTTL is how long a person's last sync is reused. DefaultSyncTTL when
	// zero; a negative value syncs on every request.
	SyncTTL time.Duration
	// Now is the clock the reuse window is read on. time.Now when nil.
	Now func() time.Time
}

// synced is one person's last sync: the part ids they could see, and when.
type synced struct {
	visible []int64
	at      time.Time
}

type server struct {
	deps  Deps
	log   *slog.Logger
	syncs singleflight.Group
	ttl   time.Duration
	now   func() time.Time

	mu   sync.Mutex
	last map[string]synced
}

// New is the whole HTTP surface of this module. Every path is relative to the
// mount the host assigned.
func New(deps Deps) http.Handler {
	s := &server{deps: deps, log: deps.Log, ttl: deps.SyncTTL, now: deps.Now, last: map[string]synced{}}
	if s.log == nil {
		s.log = slog.Default()
	}

	if s.ttl == 0 {
		s.ttl = DefaultSyncTTL
	}

	if s.now == nil {
		s.now = time.Now
	}

	mux := http.NewServeMux()

	mux.HandleFunc("GET /documents", s.acting(s.documents))
	mux.HandleFunc("GET /positions", s.acting(s.positions))
	// The file name is the rest of the path: it may hold the one slash of
	// <upload>/<name>, which the host hands a module decoded.
	mux.HandleFunc("PUT /positions/{part_id}/{file_name...}", s.acting(s.putPosition))
	mux.HandleFunc("DELETE /positions/{part_id}/{file_name...}", s.acting(s.deletePosition))

	// Everything else is this module's own 404.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		refuse(w, NotFound, "this module serves no route at "+r.URL.Path, map[string]any{"path": r.URL.Path})
	})

	return mux
}

// handler is one route, with the person the host named already read off the
// request.
type handler func(w http.ResponseWriter, r *http.Request, by string) error

// acting refuses a request the host attributed to nobody, logs the route's
// entry, exit and duration, and answers a handler's error as its code.
func (s *server) acting(next handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		route := r.Pattern
		ctx := r.Context()

		by := routesapi.PrincipalOf(r)
		if strings.TrimSpace(by) == "" {
			s.log.WarnContext(ctx, "routes: refused", "route", route, "code", NoPrincipal.Name)
			refuse(w, NoPrincipal, "the host named no person for this request", nil)

			return
		}

		s.log.DebugContext(ctx, "routes: enter", "route", route, "principal", by)

		rec := &recorder{ResponseWriter: w, status: http.StatusOK}

		err := next(rec, r, by)
		if errors.Is(err, context.Canceled) {
			// The caller went away. Nobody reads an answer and it is not a
			// failure of this module: 499, the status for a client that closed
			// the request, with no body.
			s.log.DebugContext(ctx, "routes: caller went away", "route", route, "principal", by,
				"took", time.Since(start))
			w.WriteHeader(statusClientClosed)

			return
		}

		if err != nil {
			code := codeFor(err)

			level := slog.LevelWarn
			if code == StoreFailed {
				level = slog.LevelError
			}

			s.log.Log(ctx, level, "routes: failed", "route", route, "principal", by, "code", code.Name,
				"error", err, "took", time.Since(start))
			refuse(w, code, safeDetail(code, err), nil)

			return
		}

		s.log.DebugContext(ctx, "routes: exit", "route", route, "principal", by, "status", rec.status,
			"took", time.Since(start))
	}
}

// recorder keeps the status a handler wrote, for the exit line.
type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// refuse writes one error as the problem document of its code.
func refuse(w http.ResponseWriter, code Code, detail string, params map[string]any) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(code.Status)

	_ = json.NewEncoder(w).Encode(document(code, detail, params))
}

// answer writes one JSON body.
func answer(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	_ = json.NewEncoder(w).Encode(body)
}

// db is the open store, or the error a request meets before plugin.configure
// has opened one.
func (s *server) db() (*store.Store, error) {
	if s.deps.Store != nil {
		if st := s.deps.Store(); st != nil {
			return st, nil
		}
	}

	return nil, errors.New("the database is not open")
}

// paramError is a request this module will not keep, with a sentence written
// here for the caller. It is the only error text that reaches a caller.
type paramError struct{ msg string }

func (e *paramError) Error() string { return e.msg }

// Is makes a paramError an Invalid, as store.ErrInvalid is.
func (e *paramError) Is(target error) bool { return target == store.ErrInvalid }

func refusedParam(format string, args ...any) error {
	return &paramError{msg: fmt.Sprintf(format, args...)}
}

// intParam reads one integer query parameter within [lo, hi], or def when it is
// absent.
func intParam(r *http.Request, name string, def, lo, hi int) (int, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return def, nil
	}

	n, err := strconv.Atoi(raw)
	if err != nil || n < lo || n > hi {
		return 0, refusedParam("%s must be a whole number from %d to %d", name, lo, hi)
	}

	return n, nil
}

// recent is the person's last sync when it is younger than the reuse window.
func (s *server) recent(by string) ([]int64, bool) {
	if s.ttl < 0 {
		return nil, false
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	last, ok := s.last[by]
	if !ok || s.now().Sub(last.at) >= s.ttl {
		return nil, false
	}

	return last.visible, true
}

// remember keeps a person's sync for the reuse window, and forgets the syncs
// of everyone whose window has passed, so the map holds only recent callers.
func (s *server) remember(by string, visible []int64) {
	if s.ttl < 0 {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()

	for who, last := range s.last {
		if now.Sub(last.at) >= s.ttl {
			delete(s.last, who)
		}
	}

	s.last[by] = synced{visible: visible, at: now}
}

// syncFor brings the index in step with the catalogue as the person sees it and
// answers the part ids they may see. A person's sync is reused for the reuse
// window, so /documents, /positions and the viewer's lookup asked in a burst
// read Parts once. Requests of one person that arrive while a sync of theirs
// is in flight share it. A sync of another person is never shared or reused:
// it reads as that person.
func (s *server) syncFor(ctx context.Context, st *store.Store, by string) ([]int64, error) {
	if visible, ok := s.recent(by); ok {
		s.log.DebugContext(ctx, "routes: sync reused", "principal", by, "visible", len(visible))

		return visible, nil
	}

	var src parts.PartsSource
	if s.deps.Source != nil {
		src = s.deps.Source()
	}

	if src == nil {
		return nil, fmt.Errorf("%w: the module has no way to call Parts", parts.ErrPartsUnavailable)
	}

	done := s.syncs.DoChan(by, func() (any, error) {
		// The one request that runs the sync may go away. The others still want it.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), syncTimeout)
		defer cancel()

		visible, err := parts.Sync(ctx, src, st, by)
		if err == nil {
			s.remember(by, visible)
		}

		return visible, err
	})

	select {
	case res := <-done:
		if res.Err != nil {
			return nil, res.Err
		}

		visible, _ := res.Val.([]int64)

		return visible, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// position is the wire form of a person's place.
type position struct {
	Page      int       `json:"page"`
	PageCount int       `json:"page_count"`
	Zoom      *float64  `json:"zoom,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

func positionOf(p store.Position) position {
	return position{Page: p.Page, PageCount: p.PageCount, Zoom: p.Zoom, UpdatedAt: p.UpdatedAt}
}

// documentView is one PDF of the index, with the person's place in it.
type documentView struct {
	PartID     int64     `json:"part_id"`
	PartName   string    `json:"part_name"`
	FolderPath string    `json:"folder_path"`
	Version    int       `json:"version"`
	FileName   string    `json:"file_name"`
	Storage    string    `json:"storage"`
	Path       string    `json:"path"`
	Size       int64     `json:"size"`
	SHA256     string    `json:"sha256"`
	Cover      *cover    `json:"cover,omitempty"`
	Position   *position `json:"position,omitempty"`
}

// cover is the picture a person chose in Parts to stand for a document's part.
type cover struct {
	Storage string `json:"storage"`
	Path    string `json:"path"`
}

// GET /documents?q=&offset=&limit=
func (s *server) documents(w http.ResponseWriter, r *http.Request, by string) error {
	offset, err := intParam(r, "offset", 0, 0, 1<<30)
	if err != nil {
		return err
	}

	limit, err := intParam(r, "limit", defaultDocuments, 1, maxDocuments)
	if err != nil {
		return err
	}

	st, err := s.db()
	if err != nil {
		return err
	}

	visible, err := s.syncFor(r.Context(), st, by)
	if err != nil {
		return err
	}

	docs, total, err := st.Docs(r.Context(), visible, strings.TrimSpace(r.URL.Query().Get("q")), offset, limit)
	if err != nil {
		return err
	}

	places, err := st.PositionsFor(r.Context(), by, partIDsOf(docs))
	if err != nil {
		return err
	}

	out := struct {
		Documents []documentView `json:"documents"`
		Total     int            `json:"total"`
		Next      *int           `json:"next,omitempty"`
	}{Documents: make([]documentView, 0, len(docs)), Total: total}

	for _, d := range docs {
		view := documentView{
			PartID: d.PartID, PartName: d.PartName, FolderPath: d.FolderPath, Version: d.Version,
			FileName: d.FileName, Storage: d.Storage, Path: d.Path, Size: d.Size, SHA256: d.SHA256,
		}

		if d.CoverPath != "" {
			view.Cover = &cover{Storage: d.CoverStorage, Path: d.CoverPath}
		}

		if p, ok := places[store.DocKey{PartID: d.PartID, FileName: d.FileName}]; ok {
			shown := positionOf(p)
			view.Position = &shown
		}

		out.Documents = append(out.Documents, view)
	}

	if next := offset + len(docs); len(docs) > 0 && next < total {
		out.Next = &next
	}

	answer(w, http.StatusOK, out)

	return nil
}

func partIDsOf(docs []store.Doc) []int64 {
	seen := map[int64]bool{}
	ids := make([]int64, 0, len(docs))

	for _, d := range docs {
		if !seen[d.PartID] {
			seen[d.PartID] = true
			ids = append(ids, d.PartID)
		}
	}

	return ids
}

// GET /positions?limit=
func (s *server) positions(w http.ResponseWriter, r *http.Request, by string) error {
	limit, err := intParam(r, "limit", defaultPositions, 1, maxPositions)
	if err != nil {
		return err
	}

	st, err := s.db()
	if err != nil {
		return err
	}

	// The same sync as the listing, so a place in a part the person can no
	// longer see is not shown with the part's name.
	visible, err := s.syncFor(r.Context(), st, by)
	if err != nil {
		return err
	}

	seen := make(map[int64]bool, len(visible))
	for _, id := range visible {
		seen[id] = true
	}

	all, err := st.Positions(r.Context(), by, positionPool)
	if err != nil {
		return err
	}

	places := all[:0:0]
	ids := make([]int64, 0, len(all))

	for _, p := range all {
		if seen[p.PartID] {
			places = append(places, p)
			ids = append(ids, p.PartID)
		}
	}

	// The documents these places are in. A place whose document has left the
	// index is left out: there is nothing to open.
	docs, _, err := st.Docs(r.Context(), dedupe(ids), "", 0, positionDocs)
	if err != nil {
		return err
	}

	held := make(map[store.DocKey]store.Doc, len(docs))
	for _, d := range docs {
		held[store.DocKey{PartID: d.PartID, FileName: d.FileName}] = d
	}

	type view struct {
		PartID     int64    `json:"part_id"`
		FileName   string   `json:"file_name"`
		Page       int      `json:"page"`
		PageCount  int      `json:"page_count"`
		Zoom       *float64 `json:"zoom,omitempty"`
		UpdatedAt  string   `json:"updated_at"`
		PartName   string   `json:"part_name"`
		FolderPath string   `json:"folder_path"`
	}

	out := struct {
		Positions []view `json:"positions"`
	}{Positions: []view{}}

	for _, p := range places {
		d, ok := held[store.DocKey{PartID: p.PartID, FileName: p.FileName}]
		if !ok {
			continue
		}

		out.Positions = append(out.Positions, view{
			PartID: p.PartID, FileName: p.FileName, Page: p.Page, PageCount: p.PageCount, Zoom: p.Zoom,
			UpdatedAt: p.UpdatedAt.Format(time.RFC3339Nano), PartName: d.PartName, FolderPath: d.FolderPath,
		})

		if len(out.Positions) == limit {
			break
		}
	}

	answer(w, http.StatusOK, out)

	return nil
}

func dedupe(ids []int64) []int64 {
	seen := map[int64]bool{}
	out := ids[:0:0]

	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}

	return out
}

// keyOf reads the part id and the file name off the path.
func keyOf(r *http.Request) (int64, string, error) {
	id, err := strconv.ParseInt(r.PathValue("part_id"), 10, 64)
	if err != nil || id < 1 {
		return 0, "", refusedParam("part_id must be a part's number")
	}

	name := r.PathValue("file_name")
	if strings.TrimSpace(name) == "" {
		return 0, "", refusedParam("file_name is empty")
	}

	return id, name, nil
}

// PUT /positions/{part_id}/{file_name}
func (s *server) putPosition(w http.ResponseWriter, r *http.Request, by string) error {
	id, name, err := keyOf(r)
	if err != nil {
		return err
	}

	var in struct {
		Page      int      `json:"page"`
		PageCount int      `json:"page_count"`
		Zoom      *float64 `json:"zoom"`
	}

	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	decoder.DisallowUnknownFields()

	if err = decoder.Decode(&in); err != nil {
		// The decoder's own words stay in the log; the caller gets a sentence
		// written here.
		s.log.DebugContext(r.Context(), "routes: body refused", "route", r.Pattern, "error", err)

		return refusedParam("the body is not {page, page_count, zoom?}")
	}

	if decoder.More() {
		return refusedParam("the body holds more than one value")
	}

	st, err := s.db()
	if err != nil {
		return err
	}

	// A place is kept only in a document the index holds. Without that, a
	// person could keep one in a part they cannot see.
	docs, _, err := st.Docs(r.Context(), []int64{id}, "", 0, partDocs)
	if err != nil {
		return err
	}

	if !slices.ContainsFunc(docs, func(d store.Doc) bool { return d.FileName == name }) {
		return fmt.Errorf("%w: no such document in the index", store.ErrNotFound)
	}

	kept, err := st.PutPosition(r.Context(), by, store.Position{
		PartID: id, FileName: name, Page: in.Page, PageCount: in.PageCount, Zoom: in.Zoom,
	})
	if err != nil {
		return err
	}

	answer(w, http.StatusOK, positionOf(kept))

	return nil
}

// DELETE /positions/{part_id}/{file_name}
func (s *server) deletePosition(w http.ResponseWriter, r *http.Request, by string) error {
	id, name, err := keyOf(r)
	if err != nil {
		return err
	}

	st, err := s.db()
	if err != nil {
		return err
	}

	if err = st.DeletePosition(r.Context(), by, id, name); err != nil {
		return err
	}

	w.WriteHeader(http.StatusNoContent)

	return nil
}
