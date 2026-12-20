package filter_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/store/filter"
)

// columns are a small query for the tests.
func columns() filter.Columns {
	return filter.Columns{
		"model":        {SQL: "model", Kind: filter.KindText},
		"client":       {SQL: "client", Kind: filter.KindText},
		"groups":       {SQL: "groups", Kind: filter.KindList},
		"status":       {SQL: "status", Kind: filter.KindNumber},
		"error":        {SQL: "(status >= 400)", Kind: filter.KindBool},
		"cost":         {SQL: "(cost_micros / 1000000.0)", Kind: filter.KindNumber},
		"duration":     {SQL: "duration_ms", Kind: filter.KindDuration},
		"started":      {SQL: "started_at", Kind: filter.KindTime},
		"session.cost": {SQL: "(session.cost_micros / 1000000.0)", Kind: filter.KindNumber},
		"user":         {SQL: "user_id", Kind: filter.KindText, Exact: true},
		"request":      {SQL: "request_id::text", Kind: filter.KindText, Exact: true, UUID: "request_id", Moment: "started_at"},
	}
}

func TestSQL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		text     string
		want     string
		wantArgs []any
	}{
		{name: "empty", text: "  ", want: ""},
		// An ID is compared as it is written, so that an index finds it.
		{name: "an ID", text: `user == "entra:Eva"`, want: `((user_id = $1::text))`, wantArgs: []any{"entra:Eva"}},
		{name: "an ID on the right", text: `"entra:Eva" != user`, want: `(NOT (user_id = $1::text))`, wantArgs: []any{"entra:Eva"}},
		{name: "part of an ID ignores case", text: `user contains "EVA"`, want: `(strpos(lower(user_id), lower($1::text)) > 0)`, wantArgs: []any{"EVA"}},
		// The ID of a request names the hours to look in.
		{
			name: "a request", text: `request == "019B76DA-A800-7000-8000-000000000001"`,
			want: `((request_id = $1::uuid AND started_at BETWEEN $2 AND $3))`,
			wantArgs: []any{
				"019b76da-a800-7000-8000-000000000001", time.Date(2025, 12, 31, 23, 0, 0, 0, time.UTC), time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC),
			},
		},
		{name: "a request with an ID that is none", text: `request == "req_1"`, want: `((FALSE))`, wantArgs: []any{}},
		{name: "a request among others", text: `model == "opus" && request == "req_1"`, want: `(((lower(model) = lower($1::text))) AND ((FALSE)))`, wantArgs: []any{"opus"}},
		{name: "text ignores case", text: `model == "Opus"`, want: `((lower(model) = lower($1::text)))`, wantArgs: []any{"Opus"}},
		{name: "not equal", text: `model != "opus"`, want: `(NOT (lower(model) = lower($1::text)))`, wantArgs: []any{"opus"}},
		{name: "contains", text: `model contains "opus"`, want: `(strpos(lower(model), lower($1::text)) > 0)`, wantArgs: []any{"opus"}},
		{name: "contains with case", text: `model contains_cs "Opus"`, want: `(strpos(model, $1::text) > 0)`, wantArgs: []any{"Opus"}},
		{name: "text in text", text: `"opus" in model`, want: `(strpos(lower(model), lower($1::text)) > 0)`, wantArgs: []any{"opus"}},
		{name: "one of a list", text: `client in ["Codex", "zed"]`, want: `(lower(client) = ANY($1::text[]))`, wantArgs: []any{[]string{"codex", "zed"}}},
		{name: "one of numbers", text: `status in [429, 529]`, want: `(status IN (429, 529))`},
		{name: "member of a column", text: `"engineering" in groups`,
			want: `(lower(groups::text)::text[] @> ARRAY[lower($1::text)])`, wantArgs: []any{"engineering"}},
		{name: "column contains", text: `groups contains "sales"`,
			want: `(lower(groups::text)::text[] @> ARRAY[lower($1::text)])`, wantArgs: []any{"sales"}},
		{name: "number", text: `cost > 1.5`, want: `((cost_micros / 1000000.0) > $1::double precision)`, wantArgs: []any{1.5}},
		{name: "duration", text: `duration >= 1m30s`, want: `(duration_ms >= $1::bigint)`, wantArgs: []any{int64(90_000)}},
		{name: "a flag", text: `error`, want: `(status >= 400)`},
		{name: "not a flag", text: `!error`, want: `(NOT (status >= 400))`},
		{name: "and, or", text: `error && (model contains "a" || status == 429)`,
			want:     `((status >= 400) AND ((strpos(lower(model), lower($1::text)) > 0) OR ((status = $2::double precision))))`,
			wantArgs: []any{"a", 429.0}},
		{name: "text as a condition", text: `model && cost`, want: `((model <> '') AND ((cost_micros / 1000000.0) <> 0))`},
		{name: "null is empty text", text: `client == null`, want: `((client = ''))`},
		{name: "not null", text: `null != client`, want: `(NOT (client = ''))`},
		{name: "empty list", text: `groups == null`, want: `((cardinality(groups) = 0))`},
		{name: "starts", text: `model startswith "claude-"`, want: `starts_with(lower(model), lower($1::text))`, wantArgs: []any{"claude-"}},
		{name: "ends", text: `model endswith_cs "-5"`, want: `(right(model, length($1::text)) = $1::text)`, wantArgs: []any{"-5"}},
		{name: "like", text: `model like "claude-*_5?"`, want: `(model ILIKE $1::text)`, wantArgs: []any{`claude-%\_5_`}},
		{name: "like with case", text: `model like_cs "100%"`, want: `(model LIKE $1::text)`, wantArgs: []any{`100\%`}},
		{name: "since", text: `started > ago(1h)`, want: `(started_at > (now() - make_interval(secs => $1::bigint / 1000.0)))`, wantArgs: []any{int64(3_600_000)}},
		{name: "arithmetic", text: `started > now() - 30m`, want: `(started_at > (now() - make_interval(secs => $1::bigint / 1000.0)))`, wantArgs: []any{int64(1_800_000)}},
		{name: "a date", text: `started >= datetime("2026-12-01")`, want: `(started_at >= $1::timestamptz)`,
			wantArgs: []any{time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}},
		{name: "trim", text: `trim(model) == "x"`, want: `((lower(btrim(model)) = lower($1::text)))`, wantArgs: []any{"x"}},
		{name: "sessions", text: `session.cost > 5`, want: `((session.cost_micros / 1000000.0) > $1::double precision)`, wantArgs: []any{5.0}},
		// Nothing people type ends up in the SQL.
		{name: "an attack", text: `model == "'; DROP TABLE usage_events; --"`, want: `((lower(model) = lower($1::text)))`,
			wantArgs: []any{"'; DROP TABLE usage_events; --"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			parsed, parseErr := filter.Parse(tc.text)
			if parseErr != nil {
				t.Fatal(parseErr.Display())
			}

			got, args, sqlErr := parsed.SQL(columns(), nil)
			if sqlErr != nil {
				t.Fatal(sqlErr.Display())
			}

			if got != tc.want {
				t.Errorf("SQL()\n got  %s\n want %s", got, tc.want)
			}

			if !reflect.DeepEqual(args, tc.wantArgs) {
				t.Errorf("arguments = %#v, want %#v", args, tc.wantArgs)
			}
		})
	}
}

func TestParametersContinue(t *testing.T) {
	t.Parallel()

	parsed, _ := filter.Parse(`status == 500`)

	got, args, sqlErr := parsed.SQL(columns(), []any{"eva"})
	if sqlErr != nil || got != `((status = $2::double precision))` || len(args) != 2 {
		t.Errorf("SQL() = %q, %v, %v", got, args, sqlErr)
	}
}

func TestMistakes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		text string
		want string
	}{
		{name: "syntax", text: `model = "opus"`, want: "="},
		{name: "unknown name", text: `modell == "opus"`, want: "Did you mean `model`?"},
		{name: "bare word", text: `opus`, want: "There is no property `opus`."},
		{name: "kinds", text: `cost > "a lot"`, want: "can't compare a number with text"},
		{name: "duration without a unit", text: `duration > 90`, want: "a duration such as 90s"},
		{name: "regular expression", text: `model matches "^a"`, want: "`matches` isn't available here."},
		{name: "unknown function", text: `started > datetime(model)`, want: "can't be used like this"},
		{name: "not a time", text: `started > datetime("soon")`, want: "is not a time"},
		{name: "mixed list", text: `status in [429, "x"]`, want: "mixes text and numbers"},
		{name: "number against null", text: `status == null`, want: "Only text and lists"},
		{name: "a value alone", text: `now()`, want: "is a value, not a condition"},
		{name: "like on a number", text: `status like "4*"`, want: "`like` needs text"},
		{name: "too long", text: `model == "` + strings.Repeat("a", 2100) + `"`, want: "too long"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, parseErr := filter.Parse(tc.text)
			if parseErr == nil {
				t.Fatal("Parse() accepted the filter")
			}

			if shown := parseErr.Display(); !strings.Contains(shown, tc.want) {
				t.Errorf("the error is\n%s\nwant it to contain %q", shown, tc.want)
			}
		})
	}
}

// A view that can't answer a property says so.
func TestOutOfPlace(t *testing.T) {
	t.Parallel()

	parsed, parseErr := filter.Parse(`session.cost > 5 && model == "a"`)
	if parseErr != nil {
		t.Fatal(parseErr.Display())
	}

	if !parsed.UsesSessions() || parsed.Only(filter.RequestColumns("")) || parsed.Only(filter.SessionColumns()) || !parsed.Only(columns()) {
		t.Errorf("Uses() = %v", parsed.Uses())
	}

	requests := filter.Columns{"model": {SQL: "model", Kind: filter.KindText}}
	if _, _, sqlErr := parsed.SQL(requests, nil); sqlErr == nil || !strings.Contains(sqlErr.Display(), "only works in the list of sessions") {
		t.Errorf("SQL() = %v", sqlErr)
	}
}

// Every property has a kind the compiler knows, and an example that parses.
func TestProperties(t *testing.T) {
	t.Parallel()

	for _, property := range filter.Properties() {
		if _, parseErr := filter.Parse(property.Example); parseErr != nil {
			t.Errorf("the example of %s: %s", property.Name, parseErr.Display())
		}

		if !strings.Contains(property.Example, property.Name) || property.Description == "" {
			t.Errorf("%s needs a description and an example that uses it", property.Name)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, seed := range []string{`model contains "opus" && cost > 1`, `"a" in groups`, `!(error || status in [1,2])`, `started > ago(1h) - 5m`, `((((`, `"`} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, text string) {
		parsed, parseErr := filter.Parse(text)
		if parseErr != nil {
			return
		}

		condition, args, sqlErr := parsed.SQL(columns(), nil)
		if sqlErr != nil {
			return
		}

		// Whatever was typed is in the parameters, never in the condition.
		for _, arg := range args {
			if typed, isText := arg.(string); isText && len(typed) > 8 && strings.Contains(condition, typed) {
				t.Errorf("the condition %q contains the typed text %q", condition, typed)
			}
		}
	})
}

// The messages of filt-rs reach people without what is meant for programs.
func TestSyntaxMessages(t *testing.T) {
	t.Parallel()

	_, parseErr := filter.Parse(`model = "opus"`)
	if parseErr == nil {
		t.Fatal("Parse() accepted the filter")
	}

	if got := parseErr.Error(); got != "Filter included an orphaned '=' at line 1, column 7 which is not a valid operator." {
		t.Errorf("message = %q", got)
	}

	if advice := parseErr.Advice(); len(advice) != 1 || !strings.Contains(advice[0], "'=='") {
		t.Errorf("advice = %q", advice)
	}

	_, callErr := filter.Parse(`foo(1) == 2`)
	if callErr == nil || strings.Contains(callErr.Display(), "Filter::") {
		t.Errorf("the advice still talks about Rust: %v", callErr)
	}
}
