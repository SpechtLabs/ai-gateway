package intercept

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/websearch"
)

func TestFilter(t *testing.T) {
	t.Parallel()

	cases := []struct {
		entry, url string
		covered    bool
	}{
		{entry: "example.com", url: "https://example.com/", covered: true},
		{entry: "example.com", url: "http://docs.EXAMPLE.com.:8443/x?y", covered: true},
		{entry: "example.com", url: "https://notexample.com/"},
		{entry: "example.com", url: "https://example.com.evil.test/"},
		{entry: "example.com", url: "https://example.com@evil.test/"},
		{entry: "docs.example.com", url: "https://example.com/"},
		{entry: "example.com/blog", url: "https://example.com/blog/post-1", covered: true},
		{entry: "example.com/blog", url: "https://example.com/blogger"},
		{entry: "example.com/*", url: "https://example.com/any", covered: true},
		{entry: "example.com/*/articles", url: "https://example.com/en/articles/1", covered: true},
		{entry: "example.com/*/articles", url: "https://example.com/articles"},
	}

	for _, tc := range cases {
		t.Run(tc.entry+" "+tc.url, func(t *testing.T) {
			t.Parallel()

			pages := []websearch.Result{{URL: tc.url}, {URL: "://broken"}}

			if got := len(filter(pages, Settings{AllowedDomains: []string{tc.entry}}, 5)) == 1; got != tc.covered {
				t.Errorf("allowed = %v", got)
			}

			if got := len(filter(pages, Settings{BlockedDomains: []string{tc.entry}}, 5)) == 0; got != tc.covered {
				t.Errorf("blocked = %v", got)
			}
		})
	}
}
