// SPDX-License-Identifier: MIT

package routes

import (
	"context"
	"errors"
	"net/http"
	"sort"

	"github.com/suhteevah/pcl-instructions/internal/parts"
	"github.com/suhteevah/pcl-instructions/internal/store"
)

// Every error this module can answer with, in one place.
//
// A code is a string outside the core's registry, so each starts with this
// module's short name to stay readable in a log beside the core's. A client
// branches on the code and shows the title. The title is one phrase that never
// varies and the detail is what went wrong this time. openapi.json documents
// each code on the operations that raise it, and TestOpenAPIDocumentsEveryCode
// fails when a code here has no line there.

// Code is one error this module answers with. A program that calls the module
// branches on Name. A person reads Title.
type Code struct {
	// Name is the identifier, such as instructions/NOT_FOUND.
	Name string
	// Status is the HTTP status this refusal answers with.
	Status int
	// Title is the English phrase for this code. It never varies.
	Title string
	// Retryable says whether sending the same request again could work.
	Retryable bool
}

// The codes this module answers with.
//
//nolint:gochecknoglobals // the code table; a const cannot hold a struct.
var (
	// Invalid reports a query parameter, a path segment or a body this module
	// will not keep: a page past the page count, a zoom out of range, a limit
	// that is not a number. Fix the request. Sending it again fails again.
	Invalid = Code{
		Name:   "instructions/INVALID",
		Status: http.StatusUnprocessableEntity,
		Title:  "the request was not accepted",
	}

	// NotFound reports a position that is not kept (a delete of a place never
	// saved, or already forgotten) and a path this module does not serve.
	NotFound = Code{
		Name:   "instructions/NOT_FOUND",
		Status: http.StatusNotFound,
		Title:  "there is nothing here",
	}

	// PartsUnavailable reports the Parts module out of reach: not installed,
	// not running, refusing this person, or failing. The list of instructions
	// cannot be made until it answers, and the same request can work later.
	PartsUnavailable = Code{
		Name:      "instructions/PARTS_UNAVAILABLE",
		Status:    http.StatusServiceUnavailable,
		Title:     "the Parts module is not available",
		Retryable: true,
	}

	// NoPrincipal reports a request the host attributed to nobody. Every route
	// here acts as the person the host named, so there is nobody to act as.
	NoPrincipal = Code{
		Name:   "instructions/NO_PRINCIPAL",
		Status: http.StatusUnauthorized,
		Title:  "the request carries no signed-in person",
	}

	// StoreFailed reports a database that could not answer. Nothing the
	// caller sent is at fault and the same request can work a moment later.
	StoreFailed = Code{
		Name:      "instructions/STORE_FAILED",
		Status:    http.StatusInternalServerError,
		Title:     "the database could not be read or written",
		Retryable: true,
	}
)

// Codes answers every code this module can return, sorted by name. The test
// that holds openapi.json to this list reads it, so a code added here without
// a line there fails the build.
func Codes() []Code {
	held := []Code{Invalid, NotFound, PartsUnavailable, NoPrincipal, StoreFailed}

	sort.Slice(held, func(a, b int) bool { return held[a].Name < held[b].Name })

	return held
}

// codeFor is the code behind one error from the store or from Parts. An error
// with no mapping is a failure of this module's own, so it answers StoreFailed
// and the detail the caller reads names no statement.
func codeFor(err error) Code {
	switch {
	case errors.Is(err, store.ErrInvalid):
		return Invalid
	case errors.Is(err, store.ErrNotFound):
		return NotFound
	case errors.Is(err, parts.ErrPartsUnavailable), errors.Is(err, context.DeadlineExceeded):
		// A sync that ran out of time is Parts being slow, and works later.
		return PartsUnavailable
	}

	return StoreFailed
}

// problem is one error, in the body shape RFC 9457 defines for a failed HTTP
// request. The client SDK reads it: code reaches ApiError.code and detail
// reaches ApiError.message.
type problem struct {
	Type      string         `json:"type"`
	Status    int            `json:"status"`
	Code      string         `json:"code"`
	Title     string         `json:"title"`
	Detail    string         `json:"detail"`
	Params    map[string]any `json:"params"`
	Retryable bool           `json:"retryable"`
}

// document renders one error, with the values the code fills in.
func document(code Code, detail string, params map[string]any) problem {
	if params == nil {
		params = map[string]any{}
	}

	return problem{
		Type:      "about:blank",
		Status:    code.Status,
		Code:      code.Name,
		Title:     code.Title,
		Detail:    detail,
		Params:    params,
		Retryable: code.Retryable,
	}
}

// safeDetail is the sentence a caller reads for one error. It is never an
// error's own text: a store error names the engine and the statement, and an
// error from Parts names a path and a status of another module. The route logs
// the error. The one text that reaches a caller is a paramError's, which this
// package wrote for that caller.
func safeDetail(code Code, err error) string {
	var refused *paramError
	if errors.As(err, &refused) {
		return refused.msg
	}

	switch code {
	case Invalid:
		return code.Title + ". A page is from 1 to the page count and a zoom from 0.25 to 8."
	case NotFound:
		return code.Title + ". There is no such place or document kept for you."
	case NoPrincipal:
		return code.Title + "."
	}

	return code.Title + ". Try the same request again in a moment."
}
