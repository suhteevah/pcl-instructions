// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/prusa3d/prusa-connect/sdk/routesapi"
)

// TestTheRouteAnswers is the permit half: the path openapi.json declares
// answers 200 and the line the settings hold.
func TestTheRouteAnswers(t *testing.T) {
	recorder := httptest.NewRecorder()
	routes().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/instructions", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /instructions answered %d, want %d", recorder.Code, http.StatusOK)
	}

	var body struct {
		Message string `json:"message"`
	}

	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("the answer is not JSON: %v", err)
	}

	if body.Message != defaultMessage {
		t.Fatalf("the answer reads %q, want %q", body.Message, defaultMessage)
	}
}

// TestAPathThisModuleDoesNotServeIsRefusedByCode is the refusal half. A client
// branches on the code, so the test reads the code and not the sentence: a
// reworded sentence must not break a caller, and a changed code must.
func TestAPathThisModuleDoesNotServeIsRefusedByCode(t *testing.T) {
	recorder := httptest.NewRecorder()
	routes().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/nothing-here", nil))

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("an unserved path answered %d, want %d", recorder.Code, http.StatusNotFound)
	}

	if got := recorder.Header().Get("Content-Type"); got != "application/problem+json" {
		t.Fatalf("the refusal is %s, want application/problem+json", got)
	}

	var problem struct {
		Code   string            `json:"code"`
		Title  string            `json:"title"`
		Detail string            `json:"detail"`
		Params map[string]string `json:"params"`
	}

	if err := json.Unmarshal(recorder.Body.Bytes(), &problem); err != nil {
		t.Fatalf("the refusal is not JSON: %v", err)
	}

	if want := RouteNotFound.Code().String(); problem.Code != want {
		t.Fatalf("the refusal carries %q, want %q", problem.Code, want)
	}

	// The English is kept beside the code, so a log line and an untranslated
	// screen still read.
	if problem.Title == "" || problem.Detail == "" {
		t.Fatalf("the refusal lost its English: title %q, detail %q", problem.Title, problem.Detail)
	}

	if problem.Params["path"] != "/nothing-here" {
		t.Fatalf("the refusal names the path %q, want /nothing-here", problem.Params["path"])
	}
}

// TestTheManifestPublishesTheCodesDefault holds module.yaml and this code to
// one default. An operator reads the manifest to learn what a setting does when
// they write nothing, so a manifest that publishes a different number than the
// code uses is documentation that lies.
func TestTheManifestPublishesTheCodesDefault(t *testing.T) {
	manifest, err := os.ReadFile("module.yaml")
	if err != nil {
		t.Fatalf("read module.yaml: %v", err)
	}

	declared := `default: "` + defaultMessage + `"`
	if !strings.Contains(string(manifest), declared) {
		t.Fatalf("module.yaml does not declare %s for the message setting", declared)
	}
}

// TestNoSettingIsReadFromTheEnvironment keeps every setting in the manifest. A
// setting read from the environment is one an operator cannot find in the
// manifest, cannot see on the settings pane, and cannot set through the API.
func TestNoSettingIsReadFromTheEnvironment(t *testing.T) {
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}

	if strings.Contains(string(source), "os.Getenv") {
		t.Fatal("main.go reads an environment variable. Declare the setting in module.yaml instead")
	}
}

// TestTheDocumentsRoutesAreMountedAndNeedAPerson holds the wiring: the routes
// package is reached from the module's mux, before plugin.configure has opened
// the store it refuses by code and never panics, and a path nobody serves is
// still this module's ROUTE_NOT_FOUND.
func TestTheDocumentsRoutesAreMountedAndNeedAPerson(t *testing.T) {
	for _, c := range [][2]string{
		{http.MethodGet, "/documents"}, {http.MethodGet, "/positions"}, {http.MethodPut, "/positions/1/Manual.pdf"},
	} {
		method, path := c[0], c[1]
		recorder := httptest.NewRecorder()
		routes().ServeHTTP(recorder, httptest.NewRequest(method, path, nil))

		if recorder.Code != http.StatusUnauthorized || !strings.Contains(recorder.Body.String(), "instructions/NO_PRINCIPAL") {
			t.Fatalf("%s %s with no person answered %d: %s", method, path, recorder.Code, recorder.Body)
		}
	}

	request, err := routesapi.Request{Method: http.MethodGet, Path: "/documents", Principal: "user:alice"}.
		HTTP(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	routes().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusInternalServerError || !strings.Contains(recorder.Body.String(), "instructions/STORE_FAILED") {
		t.Fatalf("GET /documents before configure answered %d: %s", recorder.Code, recorder.Body)
	}
}

// TestTheDebugSettingRaisesTheLogLevel holds the module's dev toggle: the
// manifest's `debug` setting arrives as text or as a bool, a decoder that
// refuses unknown keys (the one plugin.configure uses) reads it, and "true"
// puts the process's slog level at debug while "false" puts it back at info.
func TestTheDebugSettingRaisesTheLogLevel(t *testing.T) {
	t.Cleanup(func() { slog.SetLogLoggerLevel(slog.LevelInfo) })

	for _, tc := range []struct {
		sent string
		want bool
	}{
		{`{"message":"m","debug":"true"}`, true},
		{`{"message":"m","debug":true}`, true},
		{`{"message":"m","debug":"false"}`, false},
		{`{"message":"m"}`, false},
	} {
		decoder := json.NewDecoder(strings.NewReader(tc.sent))
		decoder.DisallowUnknownFields()

		var sent Settings
		if err := decoder.Decode(&sent); err != nil {
			t.Fatalf("decode %s: %v", tc.sent, err)
		}

		if bool(sent.Debug) != tc.want {
			t.Fatalf("%s read debug %v, want %v", tc.sent, sent.Debug, tc.want)
		}

		applyLogLevel(sent)

		if got := slog.Default().Enabled(context.Background(), slog.LevelDebug); got != tc.want {
			t.Fatalf("after %s debug lines are enabled=%v, want %v", tc.sent, got, tc.want)
		}
	}
}
