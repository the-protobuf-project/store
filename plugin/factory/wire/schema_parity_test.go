// Copyright 2026 The Protobuf Project authors.
// SPDX-License-Identifier: Apache-2.0

package wire_test

import (
	"os"
	"path/filepath"
	"testing"
)

// TestAIPOptionsKeepSchema holds the store.v1 options added in v1.12.0 to their
// promise: a model rewritten the AIP way with them -- parent patterns
// ((store.v1.column).parent, skip_paging_index), NOT NULL without REQUIRED
// (nullable: false), a reference with no foreign key (CONSTRAINT_NONE), an enum
// stored as text, and a oneof that keeps its columns -- generates the same
// database as the flat model it replaces. testdata/cases/cms_flat is three
// tables as a CMS models them today; cms_aip is the same tables written with
// the options. Their goldens are checked against the generator by TestGolden,
// so comparing the goldens compares what the generator writes.
func TestAIPOptionsKeepSchema(t *testing.T) {
	for _, f := range []string{"cms_example_com.postgres.sql", "migrate.sql"} {
		flat, err := os.ReadFile(filepath.Join("testdata", "cases", "cms_flat", "golden", "sql", "v1", f))
		if err != nil {
			t.Fatal(err)
		}
		aip, err := os.ReadFile(filepath.Join("testdata", "cases", "cms_aip", "golden", "sql", "v1", f))
		if err != nil {
			t.Fatal(err)
		}
		if string(flat) != string(aip) {
			t.Errorf("%s: the AIP model's DDL differs from the flat model's; the options must not change the database", f)
		}
	}
}
