package query_test

import (
	"encoding/json"
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/store/query"
)

// parseCase is an entry of web/testdata/query-cases.json, which the web UI's
// parser has to pass too.
type parseCase struct {
	Query   string `json:"query"`
	ErrorAt []int  `json:"errorAt"`
	Terms   []struct {
		Field query.Field    `json:"field"`
		Op    query.Operator `json:"op"`
		Any   []any          `json:"any"`
		Value any            `json:"value"`
	} `json:"terms"`
}

// want converts the terms of a case.
func (tc parseCase) want(t *testing.T) query.Query {
	t.Helper()

	if len(tc.Terms) == 0 {
		return nil
	}

	terms := make(query.Query, 0, len(tc.Terms))

	for _, term := range tc.Terms {
		want := query.Term{Field: term.Field, Operator: term.Op}

		for _, value := range term.Any {
			if number, isNumber := value.(float64); isNumber {
				value = strconv.Itoa(int(number))
			}

			want.Any = append(want.Any, value.(string))
		}

		switch value := term.Value.(type) {
		case float64:
			want.Number = int64(value)
		case string:
			if at, parseErr := time.Parse(time.RFC3339, value); parseErr == nil && term.Field != query.FieldText {
				want.Time = at
			} else {
				want.Any = []string{value}
			}
		}

		terms = append(terms, want)
	}

	return terms
}

func TestParse(t *testing.T) {
	t.Parallel()

	content, readErr := os.ReadFile("../../../web/testdata/query-cases.json")
	if readErr != nil {
		t.Fatal(readErr)
	}

	var shared struct {
		Parse []parseCase `json:"parse"`
	}
	if decodeErr := json.Unmarshal(content, &shared); decodeErr != nil {
		t.Fatal(decodeErr)
	}

	for _, tc := range shared.Parse {
		t.Run(tc.Query, func(t *testing.T) {
			t.Parallel()

			got, parseErr := query.Parse(tc.Query)
			if (parseErr != nil) != (tc.ErrorAt != nil) {
				t.Fatalf("error = %v, want one: %t", parseErr, tc.ErrorAt != nil)
			}

			if want := tc.want(t); !reflect.DeepEqual(got, want) {
				t.Errorf("terms = %+v, want %+v", got, want)
			}
		})
	}
}

func FuzzParse(f *testing.F) {
	for _, seed := range []string{`model:opus cost:>1`, `"a\"b`, `duration:>=1h30m`, `cost:>$1.5 ,`, `:`, `user:"`} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, text string) {
		terms, parseErr := query.Parse(text)
		if parseErr != nil && terms != nil {
			t.Errorf("both terms and an error for %q", text)
		}
	})
}
