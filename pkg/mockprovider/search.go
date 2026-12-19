package mockprovider

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

const (
	defaultResults = 5
	maxResults     = 25
)

// page is one result of the fake web search.
type page struct {
	URL       string `json:"url"`
	Title     string `json:"title"`
	Text      string `json:"text"`
	Published string `json:"published"`
}

// findPages invents pages. The same query always finds the same ones.
func findPages(query string, count int) []page {
	hash := sha256.Sum256([]byte(query))
	name := hex.EncodeToString(hash[:4])
	day := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, int(hash[0]))

	pages := make([]page, count)
	for index := range pages {
		pages[index] = page{
			URL:       fmt.Sprintf("https://example.com/%s/%d", name, index+1),
			Title:     fmt.Sprintf("Result %d for %s", index+1, query),
			Text:      fmt.Sprintf("Page %s-%d is about %s.", name, index+1, query),
			Published: day.AddDate(0, 0, -index).Format(time.RFC3339),
		}
	}

	return pages
}

// searches remembers the queries.
type searches struct {
	mutex   sync.Mutex
	queries []string
}

func (searches *searches) search(writer http.ResponseWriter, request *http.Request) {
	wanted := struct {
		Query      string `json:"query"`
		MaxResults int    `json:"maxResults"`
	}{MaxResults: defaultResults}

	if decodeErr := json.NewDecoder(request.Body).Decode(&wanted); decodeErr != nil || wanted.Query == "" {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"message": "query is required"})

		return
	}

	searches.mutex.Lock()
	searches.queries = append(searches.queries, wanted.Query)
	searches.mutex.Unlock()

	writeJSON(writer, http.StatusOK, map[string]any{"results": findPages(wanted.Query, min(max(wanted.MaxResults, 1), maxResults))})
}

func (searches *searches) list(writer http.ResponseWriter, _ *http.Request) {
	searches.mutex.Lock()
	defer searches.mutex.Unlock()

	writeJSON(writer, http.StatusOK, map[string]any{"count": len(searches.queries), "queries": append([]string{}, searches.queries...)})
}

func (searches *searches) reset() {
	searches.mutex.Lock()
	defer searches.mutex.Unlock()

	searches.queries = nil
}
