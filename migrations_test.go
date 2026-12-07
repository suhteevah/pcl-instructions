// SPDX-License-Identifier: MIT

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"testing"
)

// appliedMigrations are the checksums of migrations a released version has
// applied. The host records each one's sha256 and refuses to start a module
// whose copy changed, even by a comment, a licence line or a line ending: put
// the change in a new migration instead and add its sum here once released.
var appliedMigrations = map[string]string{
	"migrations/sqlite/20261129T120000_instructions.sql":          "6f59d310b2f6e4374c8d26c7d2cfd4f0c2a6fe4d8cf344d4a9fb09578d75311f",
	"migrations/sqlite/20261129T150000_indexed_folder_path.sql":   "0d394e0974e06abff114c11c07504492e62b6d4a531f0106d9bed792b0963012",
	"migrations/postgres/20261129T120000_instructions.sql":        "5f368b6ba23d4d5b4e3ac42eddbc5036c1c45bbe1eec14216dc16e6d12a02646",
	"migrations/postgres/20261129T150000_indexed_folder_path.sql": "0d394e0974e06abff114c11c07504492e62b6d4a531f0106d9bed792b0963012",
	"migrations/sqlite/20261207T120000_doc_cover.sql":             "7bd102c97b41207c4ff0dee5d6f883c812b47060af0a3530cb9f887b19865018",
	"migrations/postgres/20261207T120000_doc_cover.sql":           "7bd102c97b41207c4ff0dee5d6f883c812b47060af0a3530cb9f887b19865018",
}

func TestAppliedMigrationsAreUnchanged(t *testing.T) {
	for name, want := range appliedMigrations {
		body, err := fs.ReadFile(migrations, name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		sum := sha256.Sum256(body)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s changed after it was applied (sha256 %s, want %s): restore it and put the change in a new migration", name, got, want)
		}
	}
}
