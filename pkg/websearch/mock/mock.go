// Package mock searches with the fake service of cmd/aigw-mock, so that the
// web search can be tried out without an AWS account.
package mock

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
	"github.com/spechtlabs/ai-gateway/pkg/websearch"
)

// timeout bounds one search.
const timeout = 5 * time.Second

// Client calls one fake service.
type Client struct {
	address string
	client  *rest.Client
}

var _ websearch.Searcher = (*Client)(nil)

type question struct {
	Query      string `json:"query"`
	MaxResults int    `json:"maxResults"`
}

type answer struct {
	Results []struct {
		URL       string `json:"url"`
		Title     string `json:"title"`
		Text      string `json:"text"`
		Published string `json:"published"`
	} `json:"results"`
}

// New returns a client for the fake service at the address.
func New(gateway string) *Client {
	return &Client{address: strings.TrimSuffix(gateway, "/") + "/search", client: rest.New(rest.WithTimeout(timeout))}
}

// Search implements websearch.Searcher.
func (client *Client) Search(ctx context.Context, query websearch.Query) ([]websearch.Result, humane.Error) {
	body, encodeErr := json.Marshal(question{Query: query.Text, MaxResults: query.MaxResults})
	if encodeErr != nil {
		return nil, humane.Wrap(encodeErr, "The search can't be written as JSON.", "Report this as a bug.")
	}

	var found answer

	request := rest.Request{Method: http.MethodPost, URL: client.address, Header: http.Header{"Content-Type": {"application/json"}}, Body: body}
	if searchErr := client.client.JSON(ctx, request, &found); searchErr != nil {
		return nil, humane.Wrap(searchErr, "The fake search service failed.", "Check that `aigw-mock` is running and that `webSearch.gateway` is its address.")
	}

	results := make([]websearch.Result, 0, len(found.Results))
	for _, result := range found.Results {
		results = append(results, websearch.Result{URL: result.URL, Title: result.Title, Text: result.Text, Published: result.Published})
	}

	return results, nil
}
