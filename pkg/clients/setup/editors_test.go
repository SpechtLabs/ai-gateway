package setup_test

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/clients/setup"
)

func TestJSONFile(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		existing string
		edit     func(file *setup.JSONFile)
		want     string
	}{
		{name: "an empty file becomes an object", existing: "", edit: func(file *setup.JSONFile) { file.Set("b", "a") }, want: "{\n  \"a\": \"b\"\n}\n"},
		{name: "a missing object on the way is made", existing: "{}", edit: func(file *setup.JSONFile) { file.Set("c", "a", "b") },
			want: "{\n  \"a\": {\n    \"b\": \"c\"\n  }\n}"},
		{name: "an empty object in a line is filled in the file's style", existing: "{\n\t\"env\": {},\n\t\"z\": 1\n}\n", edit: func(file *setup.JSONFile) { file.Set("1", "env", "A") },
			want: "{\n\t\"env\": {\n\t\t\"A\": \"1\"\n\t},\n\t\"z\": 1\n}\n"},
		{name: "a value that is no object is replaced on the way", existing: "{\n  \"env\": null\n}\n", edit: func(file *setup.JSONFile) { file.Set("1", "env", "A") },
			want: "{\n  \"env\": {\n    \"A\": \"1\"\n  }\n}\n"},
		{name: "the same string written another way stays", existing: `{"a": "b"}`, edit: func(file *setup.JSONFile) { file.Set("b", "a") }, want: `{"a": "b"}`},
		{name: "the last of two equal keys counts, as it does for the program", existing: `{"a": 1, "a": 2}`, edit: func(file *setup.JSONFile) { file.Set(3, "a") }, want: `{"a": 1, "a": 3}`},
		{name: "a key with a quote and a brace", existing: "{\n  \"a\\\"}\": {\"x\": 1}\n}", edit: func(file *setup.JSONFile) { file.Set(2, `a"}`, "x") }, want: "{\n  \"a\\\"}\": {\"x\": 2}\n}"},
		{name: "signs that HTML escapes stay as typed", existing: "{}", edit: func(file *setup.JSONFile) { file.Set("a && b > c", "run") }, want: "{\n  \"run\": \"a && b > c\"\n}"},
		{name: "the first member leaves", existing: "{\n  \"a\": 1,\n  \"b\": 2\n}", edit: func(file *setup.JSONFile) { file.Remove("a") }, want: "{\n  \"b\": 2\n}"},
		{name: "the last member leaves", existing: "{\n  \"a\": 1,\n  \"b\": 2\n}", edit: func(file *setup.JSONFile) { file.Remove("b") }, want: "{\n  \"a\": 1\n}"},
		{name: "the only member leaves", existing: "{\n  \"a\": {\n    \"b\": 2\n  }\n}", edit: func(file *setup.JSONFile) { file.Remove("a", "b") }, want: "{\n  \"a\": {}\n}"},
		{name: "a member that isn't there", existing: `{"a": 1}`, edit: func(file *setup.JSONFile) { file.Remove("b"); file.Remove("a", "b") }, want: `{"a": 1}`},
		{name: "a row of an array leaves and another comes", existing: "{\n  \"rows\": [\n    1,\n    2\n  ]\n}", edit: func(file *setup.JSONFile) { file.Remove("rows", "0"); file.Append(3, "rows") },
			want: "{\n  \"rows\": [\n    2,\n    3\n  ]\n}"},
		{name: "an array that is missing is made", existing: "{}", edit: func(file *setup.JSONFile) { file.Append("x", "rows") }, want: "{\n  \"rows\": [\n    \"x\"\n  ]\n}"},
		{name: "a value comes back as it was written", existing: `{"a": 1}`, edit: func(file *setup.JSONFile) { file.SetRaw(`{"kept":  1e3}`, "a") }, want: `{"a": {"kept":  1e3}}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			file, openErr := setup.OpenJSON([]byte(tc.existing), "The file")
			if openErr != nil {
				t.Fatal(openErr.Display())
			}

			tc.edit(file)

			if got := string(file.Bytes()); got != tc.want {
				t.Errorf("got\n%s\nwant\n%s", got, tc.want)
			}

			if _, againErr := setup.OpenJSON(file.Bytes(), "The file"); againErr != nil {
				t.Errorf("the edit broke the file: %s", againErr.Display())
			}
		})
	}
}

func TestTOMLFile(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		existing string
		edit     func(file *setup.TOMLFile)
		want     string
	}{
		{name: "a pair in an empty file", existing: "", edit: func(file *setup.TOMLFile) { file.Set("", "a", "1") }, want: "a = 1\n"},
		{name: "a pair keeps its spelling when the value is the same", existing: "a=1 # one\n", edit: func(file *setup.TOMLFile) { file.Set("", "a", "1") }, want: "a=1 # one\n"},
		{name: "a new value keeps the comment", existing: "a=1 # one\n", edit: func(file *setup.TOMLFile) { file.Set("", "a", "2") }, want: "a = 2 # one\n"},
		{name: "a value of several lines is replaced whole", existing: "a = [\n  1, # one\n  2,\n] # all\nb = 2\n", edit: func(file *setup.TOMLFile) { file.Set("", "a", "[]") }, want: "a = [] # all\nb = 2\n"},
		{name: "a hash in a string is no comment", existing: "a = \"#1\" # one\n", edit: func(file *setup.TOMLFile) { file.Set("", "a", `"#2"`) }, want: "a = \"#2\" # one\n"},
		{name: "a pair goes to the end of its table, above the gap", existing: "[t]\na = 1\n\n[u]\nb = 2\n", edit: func(file *setup.TOMLFile) { file.Set("t", "c", "3") }, want: "[t]\na = 1\nc = 3\n\n[u]\nb = 2\n"},
		{name: "a table written with spaces and quotes is the same table", existing: "[ \"t\" . u ]\na = 1\n", edit: func(file *setup.TOMLFile) { file.Set("t.u", "a", "2") }, want: "[ \"t\" . u ]\na = 2\n"},
		{name: "a new table goes to the end", existing: "a = 1\n", edit: func(file *setup.TOMLFile) { file.Set("t", "b", "2") }, want: "a = 1\n\n[t]\nb = 2\n"},
		{name: "a line in a string of several lines is no pair", existing: "a = '''\nb = 1\n[t]\n'''\n", edit: func(file *setup.TOMLFile) { file.Set("", "b", "2"); file.RemoveTable("t") }, want: "a = '''\nb = 1\n[t]\n'''\nb = 2\n"},
		{name: "a pair leaves", existing: "a = 1\nb = [\n  2,\n]\nc = 3\n", edit: func(file *setup.TOMLFile) { file.Remove("", "b"); file.Remove("", "z") }, want: "a = 1\nc = 3\n"},
		{name: "a table leaves with the tables below it, and one gap stays", existing: "a = 1\n\n[t]\nb = 2\n\n[t.u]\nc = 3\n\n[[t.rows]]\nd = 4\n\n[tu]\ne = 5\n", edit: func(file *setup.TOMLFile) { file.RemoveTable("t") },
			want: "a = 1\n\n[tu]\ne = 5\n"},
		{name: "the last table leaves and no blank line stays", existing: "a = 1\n\n[t]\nb = 2\n", edit: func(file *setup.TOMLFile) { file.RemoveTable("t") }, want: "a = 1\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			file, openErr := setup.OpenTOML([]byte(tc.existing), "The file")
			if openErr != nil {
				t.Fatal(openErr.Display())
			}

			tc.edit(file)

			if got := string(file.Bytes()); got != tc.want {
				t.Errorf("got\n%s\nwant\n%s", got, tc.want)
			}

			if checkErr := file.Check(); checkErr != nil {
				t.Errorf("the edit broke the file: %s", checkErr.Display())
			}
		})
	}
}

// TestJSONCFile holds the cases of files with comments and with a comma
// after the last member.
func TestJSONCFile(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		existing string
		edit     func(file *setup.JSONFile)
		want     string
	}{
		{name: "a comment before the object and one with a brace in it", existing: "// {\n{\n  \"a\": 1 /* } */\n}\n", edit: func(file *setup.JSONFile) { file.Set(2, "b") },
			want: "// {\n{\n  \"a\": 1, /* } */\n  \"b\": 2\n}\n"},
		{name: "a new member goes below the comment behind the last one, and the last comma stays last", existing: "{\n  \"a\": 1, // one\n}\n", edit: func(file *setup.JSONFile) { file.Set(2, "b") },
			want: "{\n  \"a\": 1, // one\n  \"b\": 2,\n}\n"},
		{name: "a slash in a string is no comment", existing: "{\n  \"a\": \"https://x // y\"\n}\n", edit: func(file *setup.JSONFile) { file.Set("z", "a") }, want: "{\n  \"a\": \"z\"\n}\n"},
		{name: "a member leaves with the comment behind it, and the one above keeps its own", existing: "{\n  \"a\": 1, // one\n  \"b\": 2 // two\n}\n", edit: func(file *setup.JSONFile) { file.Remove("b") },
			want: "{\n  \"a\": 1 // one\n}\n"},
		{name: "a member in the middle leaves, and the comment above the next stays", existing: "{\n  \"a\": 1,\n  \"b\": 2,\n  // about c\n  \"c\": 3,\n}\n", edit: func(file *setup.JSONFile) { file.Remove("b") },
			want: "{\n  \"a\": 1,\n  // about c\n  \"c\": 3,\n}\n"},
		{name: "a row is added to an array in one line that ends with a comma", existing: `{"rows": [1, 2,]}`, edit: func(file *setup.JSONFile) { file.Append(3, "rows") }, want: `{"rows": [1, 2, 3,]}`},
		{name: "a value behind a comment is read", existing: "{\n  \"a\": /* why */ \"b\"\n}\n", edit: func(file *setup.JSONFile) {
			if value, _ := file.String("a"); value == "b" {
				file.Set("c", "a")
			}
		}, want: "{\n  \"a\": /* why */ \"c\"\n}\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			file, openErr := setup.OpenJSONC([]byte(tc.existing), "The file")
			if openErr != nil {
				t.Fatal(openErr.Display())
			}

			tc.edit(file)

			if got := string(file.Bytes()); got != tc.want {
				t.Errorf("got\n%s\nwant\n%s", got, tc.want)
			}

			if _, againErr := setup.OpenJSONC(file.Bytes(), "The file"); againErr != nil {
				t.Errorf("the edit broke the file: %s", againErr.Display())
			}
		})
	}

	for _, broken := range []string{"{\n  \"a\": 1 // one\n  \"b\": 2\n}", "{\"a\": /* open", "{,}x"} {
		if _, openErr := setup.OpenJSONC([]byte(broken), "The file"); openErr == nil {
			t.Errorf("OpenJSONC(%q) took a broken file", broken)
		}
	}

	if _, openErr := setup.OpenJSON([]byte("{\n  // a comment\n}"), "The file"); openErr == nil {
		t.Error("OpenJSON took a comment, which strict JSON has none of")
	}
}
