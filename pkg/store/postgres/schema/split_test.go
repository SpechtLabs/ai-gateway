package schema_test

import (
	"reflect"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/schema"
)

func TestSplit(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		script string
		want   []string
	}{
		{name: "nothing", script: " \n-- only a comment\n", want: nil},
		{name: "two statements", script: "CREATE TABLE a (id int);\nCREATE TABLE b (id int);\n", want: []string{"CREATE TABLE a (id int)", "CREATE TABLE b (id int)"}},
		{name: "no semicolon at the end", script: "SELECT 1; SELECT 2", want: []string{"SELECT 1", "SELECT 2"}},
		{name: "a semicolon in a text", script: "INSERT INTO a VALUES ('x;y', 'it''s; fine'); SELECT 1", want: []string{"INSERT INTO a VALUES ('x;y', 'it''s; fine')", "SELECT 1"}},
		{name: "a semicolon in a name", script: `SELECT 1 AS "a;b"; SELECT 2`, want: []string{`SELECT 1 AS "a;b"`, "SELECT 2"}},
		{name: "a semicolon in a comment", script: "-- first; really\nSELECT 1; /* second; too */ SELECT 2;", want: []string{"-- first; really\nSELECT 1", "/* second; too */ SELECT 2"}},
		{name: "a body", script: "DO $$ BEGIN PERFORM 1; PERFORM 2; END $$; SELECT 1", want: []string{"DO $$ BEGIN PERFORM 1; PERFORM 2; END $$", "SELECT 1"}},
		{name: "a named body", script: "DO $do$ BEGIN PERFORM '$$;'; END $do$;", want: []string{"DO $do$ BEGIN PERFORM '$$;'; END $do$"}},
		{name: "a parameter is no body", script: "SELECT $1; SELECT $2", want: []string{"SELECT $1", "SELECT $2"}},
		{name: "a text that never ends", script: "SELECT 'a; b", want: []string{"SELECT 'a; b"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := schema.Split(tc.script); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Split(%q)\n got %q\nwant %q", tc.script, got, tc.want)
			}
		})
	}
}
