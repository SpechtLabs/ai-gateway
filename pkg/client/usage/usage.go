// Package usage reads the gateway's usage API from Go programs, for example
// to copy usage into a billing system.
//
//	client := usage.New("https://admin.example.com", token)
//	pollErr := client.Poll(ctx, cursor, time.Minute, func(ctx context.Context, events []v1alpha1.UsageEvent, next int64) humane.Error {
//		return save(ctx, events, next)
//	})
package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
)

const (
	// requestTimeout bounds one request.
	requestTimeout = 90 * time.Second

	// maxAnswer bounds an answer. A page of 1000 events is far smaller.
	maxAnswer = 64 << 20

	// defaultPageSize is the largest the server gives out.
	defaultPageSize = 1000
)

// Token returns a token for a request. It is asked every time, because
// tokens expire.
type Token func(ctx context.Context) (string, humane.Error)

// Handle takes a page of events. Store the next cursor together with the
// events. If that isn't possible, store the events first: an event can come
// again, and its RequestID says that it is the same one.
type Handle func(ctx context.Context, events []v1alpha1.UsageEvent, next int64) humane.Error

// Client reads the usage API.
type Client struct {
	address  string
	token    Token
	http     *http.Client
	pageSize int
}

// Option configures a Client.
type Option func(*Client)

// WithHTTPClient replaces the HTTP client.
func WithHTTPClient(client *http.Client) Option {
	return func(settings *Client) { settings.http = client }
}

// WithPageSize sets how many events a page has, up to 1000.
func WithPageSize(size int) Option {
	return func(settings *Client) { settings.pageSize = size }
}

// New returns a client for the admin role's public address.
func New(address string, token Token, options ...Option) *Client {
	client := &Client{address: strings.TrimSuffix(address, "/"), token: token, http: &http.Client{Timeout: requestTimeout}, pageSize: defaultPageSize}
	for _, option := range options {
		option(client)
	}

	return client
}

// StatusError is an answer other than 200.
type StatusError struct {
	problem

	// Status is the HTTP status.
	Status int
}

// problem is embedded under another name, because a field called Error would
// hide the method.
type problem = humane.Error

// Events returns the events after the cursor, oldest first. 0 starts at the
// beginning. A caller without the viewer role gets their own events.
func (client *Client) Events(ctx context.Context, cursor int64) (v1alpha1.UsageEventList, humane.Error) {
	var list v1alpha1.UsageEventList

	parameters := url.Values{"cursor": {strconv.FormatInt(cursor, 10)}, "limit": {strconv.Itoa(client.pageSize)}}

	request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, client.address+"/api/v1/usage/events?"+parameters.Encode(), nil)
	if requestErr != nil {
		return list, humane.Wrap(requestErr, "The address of the gateway isn't valid.", "Use an address such as https://admin.example.com.")
	}

	token, tokenErr := client.token(ctx)
	if tokenErr != nil {
		return list, humane.Wrap(tokenErr, "There is no token for the gateway.", tokenErr.Advice()...)
	}

	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/json")

	response, sendErr := client.http.Do(request)
	if sendErr != nil {
		return list, humane.Wrap(sendErr, "The gateway can't be reached.", "Check the address and the network.")
	}
	defer func() { _ = response.Body.Close() }()

	body, readErr := io.ReadAll(io.LimitReader(response.Body, maxAnswer))
	if readErr != nil {
		return list, humane.Wrap(readErr, "The gateway's answer broke off.", "Try again.")
	}

	if response.StatusCode != http.StatusOK {
		return list, refused(response.StatusCode, body)
	}

	if decodeErr := json.Unmarshal(body, &list); decodeErr != nil {
		return list, humane.Wrap(decodeErr, "The gateway's answer can't be read.", "Check that the address is the one of the admin role.")
	}

	return list, nil
}

// refused passes on what the gateway said.
func refused(status int, body []byte) humane.Error {
	var answer v1alpha1.Error
	if json.Unmarshal(body, &answer) != nil || answer.Message == "" {
		answer = v1alpha1.Error{Message: fmt.Sprintf("The gateway answered with status %d.", status), Advice: []string{"Check that the address is the one of the admin role."}}
	}

	return &StatusError{problem: humane.New(answer.Message, answer.Advice...), Status: status}
}

// Poll hands over every event after the cursor, and waits for new ones. It
// returns when the context ends, or with the first error. The last cursor
// that was handled is the place to start again.
func (client *Client) Poll(ctx context.Context, cursor int64, interval time.Duration, handle Handle) humane.Error {
	for {
		list, listErr := client.Events(ctx, cursor)
		if ctx.Err() != nil {
			return nil
		}

		if listErr != nil {
			return listErr
		}

		if len(list.Items) > 0 {
			if handleErr := handle(ctx, list.Items, list.NextCursor); handleErr != nil {
				return handleErr
			}

			cursor = list.NextCursor

			continue // There may be more already.
		}

		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval): //nolint:golint-sl,nolintlint // Nothing depends on when the pause ends.
		}
	}
}
