// SPDX-License-Identifier: MIT

package routes_test

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/suhteevah/pcl-instructions/internal/routes"
)

type operation struct {
	Description string `json:"description"`
}

// openAPI is the fragment, read as the host reads it.
func openAPI(t *testing.T) (raw string, paths map[string]map[string]operation) {
	t.Helper()

	b, err := os.ReadFile("../../openapi.json")
	if err != nil {
		t.Fatal(err)
	}

	var doc struct {
		Paths map[string]map[string]operation `json:"paths"`
	}

	if err = json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}

	return string(b), doc.Paths
}

// A code added to codes.go without a line in openapi.json fails the build, and
// so does a code the fragment names that codes.go does not define.
func TestOpenAPIDocumentsEveryCode(t *testing.T) {
	raw, _ := openAPI(t)

	known := map[string]bool{}

	for _, code := range routes.Codes() {
		known[code.Name] = true

		if !strings.Contains(raw, code.Name) {
			t.Errorf("openapi.json does not document %s", code.Name)
		}
	}

	for _, word := range regexp.MustCompile(`instructions/[A-Z_]+`).FindAllString(raw, -1) {
		if !known[word] {
			t.Errorf("openapi.json names %s, which codes.go does not define", word)
		}
	}
}

// Every operation says which permission the host takes before the call: view
// for a read, operate for a write.
func TestOpenAPIStatesThePermissionOfEveryOperation(t *testing.T) {
	_, paths := openAPI(t)

	want := map[string]string{"get": "view_resource", "put": "operate_resource", "delete": "operate_resource"}

	var n int

	for path, ops := range paths {
		for method, op := range ops {
			n++

			if !strings.Contains(op.Description, want[method]) {
				t.Errorf("%s %s does not say it takes %s", strings.ToUpper(method), path, want[method])
			}
		}
	}

	if n != 4 {
		t.Errorf("openapi.json declares %d operations, want 4 (the documents and positions routes)", n)
	}
}

func TestCodeStatuses(t *testing.T) {
	want := map[string]struct {
		status int
		retry  bool
	}{
		"instructions/INVALID":           {422, false},
		"instructions/NOT_FOUND":         {404, false},
		"instructions/PARTS_UNAVAILABLE": {503, true},
		"instructions/NO_PRINCIPAL":      {401, false},
		"instructions/STORE_FAILED":      {500, true},
	}

	if len(routes.Codes()) != len(want) {
		t.Fatalf("%d codes, want %d", len(routes.Codes()), len(want))
	}

	for _, c := range routes.Codes() {
		w, ok := want[c.Name]
		if !ok || c.Status != w.status || c.Retryable != w.retry || c.Title == "" {
			t.Errorf("%+v, want %+v", c, w)
		}
	}
}
