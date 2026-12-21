package content_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/telemetry/content"
)

func TestShorten(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("a", 100)

	cases := []struct {
		name  string
		text  string
		limit int
		want  string
		// wantNot means that the text is not one JSON document.
		wantNot bool
	}{
		{name: "a short document stays as it is, in its order", limit: 100,
			text: `{"model":"small","b":[1,2.50,true,null,{"z":"y","a":""}],"a":1e3}`,
			want: `{"model":"small","b":[1,2.50,true,null,{"z":"y","a":""}],"a":1e3}`},
		{name: "a long text is cut and marked", limit: 10, text: `{"content":"` + long + `","n":1}`, want: `{"content":"aaaaaaaaaa[CUT]","n":1}`},
		{name: "what follows the limit is only the mark", limit: 3, text: `{"model":"small","messages":[{"role":"user","content":"hello"}]}`,
			want: `{"model":"sma[CUT]","messages":[{"role":"[CUT]","content":"[CUT]"}]}`},
		{name: "the names of fields stay whole", limit: 0, text: `{"a long name":"x","empty":""}`, want: `{"a long name":"[CUT]","empty":""}`},
		{name: "a cut never splits a character", limit: 3, text: `["zwölf"]`, want: `["zw[CUT]"]`},
		{name: "no HTML escapes and no lost escapes", limit: 100, text: `{"a":"<b> \"q\" \n é"}`, want: `{"a":"<b> \"q\" \n é"}`},
		{name: "a lone text", limit: 2, text: `"hello"`, want: `"he[CUT]"`},
		{name: "half a document is none", limit: 10, text: `{"a":"b`, wantNot: true},
		{name: "an open list is none", limit: 10, text: `[1,2`, wantNot: true},
		{name: "two documents are none", limit: 10, text: `{} {}`, wantNot: true},
		{name: "a stream of events is none", limit: 10, text: "event: a\ndata: {}\n\n", wantNot: true},
		{name: "nothing is none", limit: 10, text: ``, wantNot: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, isJSON := content.Shorten(tc.text, tc.limit)
			if isJSON == tc.wantNot || got != tc.want {
				t.Fatalf("Shorten() = %s, %v, want %s", got, isJSON, tc.want)
			}

			if isJSON && !json.Valid([]byte(got)) {
				t.Errorf("Shorten() = %s, which is not JSON", got)
			}
		})
	}
}
