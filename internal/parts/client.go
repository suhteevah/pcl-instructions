// SPDX-License-Identifier: MIT

// Package parts reads the Parts module's catalogue through routes.call, as the
// person who is asking, and keeps the module's document index in step with it.
//
// Only the fields this module uses are decoded. Every call logs its method,
// path, status and duration at debug, and a failure at warn or error. The
// answer's body is never logged: it can hold a person's part names and notes.
package parts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/prusa3d/prusa-connect/sdk/routesapi"
)

// Namespace is where the host mounts the Parts module.
const Namespace = "com.github.aux.prusa3d.parts"

// pageSize is the most Parts answers in one page.
const pageSize = 200

var (
	// ErrPartsUnavailable is Parts not installed, the person refused, or Parts
	// failing (5xx). The module answers PARTS_UNAVAILABLE for it.
	ErrPartsUnavailable = errors.New("parts: the Parts module is not available")
	// ErrPartNotFound is a part that is gone by the time it was asked for.
	ErrPartNotFound = errors.New("parts: no such part")
)

// PartRow is one row of GET /parts.
type PartRow struct {
	ID      int64     `json:"id"`
	Folder  int64     `json:"folder"`
	Name    string    `json:"name"`
	Changed time.Time `json:"changed"`
	// Versions is how many versions the part has.
	Versions int     `json:"versions"`
	Latest   *Latest `json:"latest,omitempty"`
}

// Latest is what a row shows of the newest version.
type Latest struct {
	Number int `json:"number"`
}

// Newest is the number of the part's newest version, 0 for none.
func (r PartRow) Newest() int {
	if r.Latest != nil {
		return r.Latest.Number
	}

	return 0
}

// File is one file of a version.
type File struct {
	Name    string `json:"name"`
	Storage string `json:"storage"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256,omitempty"`
}

// Version is one state of a part.
type Version struct {
	Number int    `json:"number"`
	Files  []File `json:"files"`
}

// PartDetail is GET /parts/{id}.
type PartDetail struct {
	ID       int64     `json:"id"`
	Folder   int64     `json:"folder"`
	Name     string    `json:"name"`
	Changed  time.Time `json:"changed"`
	Dir      string    `json:"dir"`
	Storage  string    `json:"storage"`
	Versions []Version `json:"versions"`
	// Cover is the path of the file a person chose to stand for the part, and
	// empty when nobody chose one (Parts then picks a picture itself, which
	// this module ignores).
	Cover string `json:"cover,omitempty"`
}

// Newest is the version with the highest number, and false for a part with none.
func (d PartDetail) Newest() (Version, bool) {
	var (
		best  Version
		found bool
	)

	for _, v := range d.Versions {
		if !found || v.Number > best.Number {
			best, found = v, true
		}
	}

	return best, found
}

// Client calls Parts.
type Client struct {
	calls *routesapi.Client
	ns    string
	log   *slog.Logger
}

// NewClient returns a client that calls Parts through conn, the session the
// host gave this module.
func NewClient(conn routesapi.Caller, log *slog.Logger) *Client {
	if log == nil {
		log = slog.Default()
	}

	return &Client{calls: routesapi.NewClient(conn), ns: Namespace, log: log}
}

// get makes one GET as the person and answers the body of a 200.
func (c *Client) get(ctx context.Context, principal, path, query string) (_ []byte, err error) {
	if principal == "" {
		// An empty principal would run the call as this module itself.
		return nil, fmt.Errorf("parts: GET %s: no principal", path)
	}

	start := time.Now()
	status := 0

	defer func() {
		took := time.Since(start)

		switch {
		case err == nil:
			c.log.DebugContext(ctx, "parts: call exit", "method", http.MethodGet, "path", path, "query", query,
				"status", status, "took", took)
		case errors.Is(err, ErrPartsUnavailable) || errors.Is(err, ErrPartNotFound):
			c.log.WarnContext(ctx, "parts: call refused", "method", http.MethodGet, "path", path, "query", query,
				"status", status, "took", took, "error", err)
		default:
			c.log.ErrorContext(ctx, "parts: call failed", "method", http.MethodGet, "path", path, "query", query,
				"status", status, "took", took, "error", err)
		}
	}()

	c.log.DebugContext(ctx, "parts: call enter", "method", http.MethodGet, "path", path, "query", query)

	answered, err := c.calls.Call(ctx, routesapi.CallParams{
		Module: c.ns, Principal: principal, Method: http.MethodGet, Path: path, Query: query,
	})
	if err != nil {
		if errors.Is(err, routesapi.ErrCallNotDeclared) || errors.Is(err, routesapi.ErrCallUnavailable) ||
			errors.Is(err, routesapi.ErrCallDenied) {
			return nil, fmt.Errorf("%w: %w", ErrPartsUnavailable, err)
		}

		return nil, err
	}

	status = answered.Status

	switch {
	case status == http.StatusOK:
		return answered.Body, nil
	case status == http.StatusNotFound && strings.HasPrefix(path, "/parts/"):
		return nil, fmt.Errorf("%w: %s", ErrPartNotFound, path)
	case status == http.StatusForbidden || status == http.StatusNotFound || status >= http.StatusInternalServerError:
		return nil, fmt.Errorf("%w: %s answered %d", ErrPartsUnavailable, path, status)
	}

	return nil, fmt.Errorf("parts: GET %s answered %d", path, status)
}

// Parts lists every part the person may see, newest change first, a page at a
// time. Paging by offset over a list that changes can repeat a row or skip one,
// so rows are deduplicated by id, and complete is false when fewer distinct
// rows came than the listing said matched.
func (c *Client) Parts(ctx context.Context, principal string) (out []PartRow, complete bool, err error) {
	seen := map[int64]bool{}
	matched := 0

	for offset := 0; ; {
		q := url.Values{
			"deep": {"true"}, "order": {"changed"}, "limit": {strconv.Itoa(pageSize)}, "offset": {strconv.Itoa(offset)},
		}

		body, err := c.get(ctx, principal, "/parts", q.Encode())
		if err != nil {
			return nil, false, err
		}

		var page struct {
			Parts   []PartRow `json:"parts"`
			Matched int       `json:"matched"`
		}

		if err = json.Unmarshal(body, &page); err != nil {
			return nil, false, fmt.Errorf("parts: read /parts: %w", err)
		}

		for _, r := range page.Parts {
			if !seen[r.ID] {
				seen[r.ID] = true
				out = append(out, r)
			}
		}

		matched = page.Matched
		offset += len(page.Parts)

		if len(page.Parts) == 0 || offset >= page.Matched {
			complete = len(out) >= matched
			if !complete {
				c.log.WarnContext(ctx, "parts: listing is short", "distinct", len(out), "matched", matched)
			}

			return out, complete, nil
		}
	}
}

// Part reads one part with its versions and their files.
func (c *Client) Part(ctx context.Context, principal string, id int64) (PartDetail, error) {
	body, err := c.get(ctx, principal, "/parts/"+strconv.FormatInt(id, 10), "")
	if err != nil {
		return PartDetail{}, err
	}

	var answer struct {
		Part PartDetail `json:"part"`
	}

	if err = json.Unmarshal(body, &answer); err != nil {
		return PartDetail{}, fmt.Errorf("parts: read part %d: %w", id, err)
	}

	return answer.Part, nil
}

// FolderPaths maps each folder id to its path from the top, "A / B / C". The
// top (0) is the empty path.
func (c *Client) FolderPaths(ctx context.Context, principal string) (map[int64]string, error) {
	body, err := c.get(ctx, principal, "/overview", "")
	if err != nil {
		return nil, err
	}

	var overview struct {
		Folders []struct {
			ID     int64  `json:"id"`
			Parent int64  `json:"parent"`
			Name   string `json:"name"`
		} `json:"folders"`
	}

	if err = json.Unmarshal(body, &overview); err != nil {
		return nil, fmt.Errorf("parts: read /overview: %w", err)
	}

	type node struct {
		parent int64
		name   string
	}

	nodes := make(map[int64]node, len(overview.Folders))
	for _, f := range overview.Folders {
		nodes[f.ID] = node{parent: f.Parent, name: f.Name}
	}

	out := make(map[int64]string, len(nodes)+1)
	out[0] = ""

	for id := range nodes {
		var names []string

		// The hop count stops a loop in a malformed tree.
		for at, hops := id, 0; at != 0 && hops <= len(nodes); hops++ {
			n, ok := nodes[at]
			if !ok {
				break
			}

			names = append([]string{n.name}, names...)
			at = n.parent
		}

		out[id] = strings.Join(names, " / ")
	}

	return out, nil
}
