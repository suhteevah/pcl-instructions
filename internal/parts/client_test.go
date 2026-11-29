// SPDX-License-Identifier: MIT

package parts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/prusa3d/prusa-connect/sdk/routesapi"
	"github.com/prusa3d/prusa-connect/sdk/wirerpc"
)

// fakeCaller answers routes.call from a table of path to response, and keeps
// the calls it saw.
type fakeCaller struct {
	answer func(p routesapi.CallParams) (routesapi.Response, error)
	seen   []routesapi.CallParams
}

func (f *fakeCaller) Call(_ context.Context, method wirerpc.Method, params any) (json.RawMessage, error) {
	if method != routesapi.MethodCall {
		return nil, fmt.Errorf("unexpected method %s", method)
	}

	p, ok := params.(routesapi.CallParams)
	if !ok {
		return nil, fmt.Errorf("unexpected params %T", params)
	}

	f.seen = append(f.seen, p)

	r, err := f.answer(p)
	if err != nil {
		return nil, err
	}

	return json.Marshal(r)
}

func jsonBody(t *testing.T, v any) routesapi.Response {
	t.Helper()

	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}

	return routesapi.Response{Status: http.StatusOK, Body: b}
}

func TestClientMapsRefusalToPartsUnavailable(t *testing.T) {
	cases := map[string]func(routesapi.CallParams) (routesapi.Response, error){
		"404 not installed": func(routesapi.CallParams) (routesapi.Response, error) {
			return routesapi.Response{Status: http.StatusNotFound}, nil
		},
		"403": func(routesapi.CallParams) (routesapi.Response, error) {
			return routesapi.Response{Status: http.StatusForbidden}, nil
		},
		"503": func(routesapi.CallParams) (routesapi.Response, error) {
			return routesapi.Response{Status: http.StatusServiceUnavailable}, nil
		},
		"host: unavailable": func(routesapi.CallParams) (routesapi.Response, error) {
			return routesapi.Response{}, &wirerpc.Error{Code: routesapi.CodeCallUnavailable, Message: "not running"}
		},
		"host: denied": func(routesapi.CallParams) (routesapi.Response, error) {
			return routesapi.Response{}, &wirerpc.Error{Code: routesapi.CodeCallDenied, Message: "no"}
		},
	}

	for name, answer := range cases {
		t.Run(name, func(t *testing.T) {
			c := NewClient(&fakeCaller{answer: answer}, nil)
			ctx := context.Background()

			if _, _, err := c.Parts(ctx, "alice"); !errors.Is(err, ErrPartsUnavailable) {
				t.Fatalf("Parts: %v", err)
			}

			if _, err := c.FolderPaths(ctx, "alice"); !errors.Is(err, ErrPartsUnavailable) {
				t.Fatalf("FolderPaths: %v", err)
			}
		})
	}
}

func TestClientPartGoneIsNotUnavailable(t *testing.T) {
	c := NewClient(&fakeCaller{answer: func(routesapi.CallParams) (routesapi.Response, error) {
		return routesapi.Response{Status: http.StatusNotFound}, nil
	}}, nil)

	_, err := c.Part(context.Background(), "alice", 9)
	if !errors.Is(err, ErrPartNotFound) || errors.Is(err, ErrPartsUnavailable) {
		t.Fatalf("got %v", err)
	}
}

func TestClientCallsAsThePerson(t *testing.T) {
	f := &fakeCaller{answer: func(p routesapi.CallParams) (routesapi.Response, error) {
		switch p.Path {
		case "/parts":
			return jsonBody(t, map[string]any{"parts": []any{}, "matched": 0}), nil
		case "/overview":
			return jsonBody(t, map[string]any{"folders": []any{}}), nil
		}

		return jsonBody(t, map[string]any{"part": map[string]any{"id": 4}}), nil
	}}
	c := NewClient(f, nil)
	ctx := context.Background()

	if _, _, err := c.Parts(ctx, "alice"); err != nil {
		t.Fatal(err)
	}

	if _, err := c.Part(ctx, "alice", 4); err != nil {
		t.Fatal(err)
	}

	if _, err := c.FolderPaths(ctx, "alice"); err != nil {
		t.Fatal(err)
	}

	if len(f.seen) != 3 {
		t.Fatalf("%d calls", len(f.seen))
	}

	for _, p := range f.seen {
		if p.Principal != "alice" || p.Module != Namespace || p.Method != http.MethodGet {
			t.Fatalf("call %+v", p)
		}
	}

	// An empty principal would run as this module, so it is refused, not sent.
	n := len(f.seen)

	if _, _, err := c.Parts(ctx, ""); err == nil {
		t.Fatal("empty principal was accepted")
	}

	if len(f.seen) != n {
		t.Fatal("a call was made with no principal")
	}
}

func TestClientPagesPartsAndFolderPaths(t *testing.T) {
	const total = 450

	f := &fakeCaller{answer: func(p routesapi.CallParams) (routesapi.Response, error) {
		switch p.Path {
		case "/parts":
			q, _ := url.ParseQuery(p.Query)
			if q.Get("deep") != "true" || q.Get("order") != "changed" || q.Get("limit") != "200" {
				t.Errorf("query %q", p.Query)
			}

			off, _ := strconv.Atoi(q.Get("offset"))
			rows := []map[string]any{}

			for i := off; i < total && i < off+200; i++ {
				rows = append(rows, map[string]any{
					"id": i + 1, "folder": 0, "name": "p", "changed": "2026-11-01T08:00:00Z", "versions": 1,
					"latest": map[string]any{"number": 1},
				})
			}

			return jsonBody(t, map[string]any{"parts": rows, "matched": total, "held": total}), nil
		case "/overview":
			return jsonBody(t, map[string]any{"folders": []map[string]any{
				{"id": 1, "parent": 0, "name": "A"}, {"id": 2, "parent": 1, "name": "B"}, {"id": 3, "parent": 2, "name": "C"},
			}}), nil
		}

		return routesapi.Response{Status: http.StatusNotFound}, nil
	}}
	c := NewClient(f, nil)

	rows, complete, err := c.Parts(context.Background(), "alice")
	if err != nil || !complete || len(rows) != total || rows[total-1].ID != total || rows[0].Newest() != 1 {
		t.Fatalf("%d rows, %v", len(rows), err)
	}

	if len(f.seen) != 3 {
		t.Fatalf("%d calls for %d parts", len(f.seen), total)
	}

	paths, err := c.FolderPaths(context.Background(), "alice")
	if err != nil {
		t.Fatal(err)
	}

	if paths[3] != "A / B / C" || paths[1] != "A" || paths[0] != "" {
		t.Fatalf("paths %v", paths)
	}
}

func TestClientPartsDedupesAndReportsAShortListing(t *testing.T) {
	// Page 1 and page 2 both carry id 2 (a row shifted), and id 3 was skipped.
	pages := map[string][]int{"0": {1, 2}, "2": {2, 4}}

	c := NewClient(&fakeCaller{answer: func(p routesapi.CallParams) (routesapi.Response, error) {
		q, _ := url.ParseQuery(p.Query)
		rows := []map[string]any{}

		for _, id := range pages[q.Get("offset")] {
			rows = append(rows, map[string]any{"id": id, "changed": "2026-11-01T08:00:00Z"})
		}

		return jsonBody(t, map[string]any{"parts": rows, "matched": 4}), nil
	}}, nil)

	rows, complete, err := c.Parts(context.Background(), "alice")
	if err != nil || complete || len(rows) != 3 {
		t.Fatalf("%d rows, complete=%v, %v", len(rows), complete, err)
	}
}
