package schema_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/schema"
)

func file(script string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte(script)}
}

func TestLoad(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		files   fstest.MapFS
		problem string
	}{
		{name: "in order", files: fstest.MapFS{"m/0001_first.sql": file("SELECT 1"), "m/0002_second.sql": file("-- aigw:no-transaction\nSELECT 2")}},
		{name: "other files are ignored", files: fstest.MapFS{"m/0001_first.sql": file("SELECT 1"), "m/README.md": file("text")}},
		{name: "a gap", files: fstest.MapFS{"m/0001_first.sql": file("SELECT 1"), "m/0003_third.sql": file("SELECT 3")}, problem: "and 2 comes next"},
		{name: "the same number twice", files: fstest.MapFS{"m/0001_first.sql": file("SELECT 1"), "m/0001_other.sql": file("SELECT 1")}, problem: "and 2 comes next"},
		{name: "a name without a number", files: fstest.MapFS{"m/first.sql": file("SELECT 1")}, problem: "no usable name"},
		{name: "none", files: fstest.MapFS{"m/README.md": file("text")}, problem: "contains no migrations"},
		{name: "no directory", files: fstest.MapFS{}, problem: "missing from the binary"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			migrations, loadErr := schema.Load(tc.files, "m")
			if tc.problem != "" {
				if loadErr == nil || !strings.Contains(loadErr.Display(), tc.problem) {
					t.Fatalf("error = %v, want %q", loadErr, tc.problem)
				}

				return
			}

			if loadErr != nil {
				t.Fatal(loadErr.Display())
			}

			for position, migration := range migrations {
				if migration.Version != position+1 || len(migration.Checksum) != 64 {
					t.Errorf("migration %d = %+v", position, migration)
				}
			}

			if len(migrations) == 2 && (!migrations[0].Transaction || migrations[1].Transaction) {
				t.Errorf("transactions = %v, %v, want true, false", migrations[0].Transaction, migrations[1].Transaction)
			}
		})
	}
}

// The mark only counts in the comment at the top, so that a file can talk
// about it further down.
func TestNoTransactionOnlyInTheHeader(t *testing.T) {
	t.Parallel()

	migrations, loadErr := schema.Load(fstest.MapFS{"m/0001_first.sql": file("SELECT 1;\n-- aigw:no-transaction\n")}, "m")
	if loadErr != nil || !migrations[0].Transaction {
		t.Errorf("migrations = %+v, %v", migrations, loadErr)
	}
}
