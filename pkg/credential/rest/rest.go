// Package rest sends the small JSON requests that logins, proofs and the
// catalog need. Requests with prompts go through pkg/provider instead.
package rest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
)

const (
	// defaultTimeout bounds one request with its answer.
	defaultTimeout = 20 * time.Second

	// defaultLimit is the largest answer that is read.
	defaultLimit = 8 << 20
)

// Request is one question.
type Request struct {
	// Method is the HTTP method. Empty means GET.
	Method string

	// URL is the full address.
	URL string

	// Header is sent as it is.
	Header http.Header

	// Body is sent as it is. Set its Content-Type in Header.
	Body []byte

	// Login signs the request. Nil sends it without a login.
	Login credential.Login
}

// Client sends requests.
type Client struct {
	client *http.Client
	limit  int64
}

// Option configures a Client.
type Option func(*Client)

// WithTimeout bounds one request with its answer.
func WithTimeout(timeout time.Duration) Option {
	return func(client *Client) { client.client.Timeout = timeout }
}

// WithLimit sets the largest answer in bytes.
func WithLimit(limit int64) Option {
	return func(client *Client) { client.limit = limit }
}

// New returns a client. It follows no redirects, which could carry a login
// elsewhere.
func New(options ...Option) *Client {
	client := &Client{limit: defaultLimit, client: &http.Client{
		Timeout:       defaultTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	for _, option := range options {
		option(client)
	}

	return client
}

// JSON sends the request and decodes the answer into target. Any status but
// 200 is an error. If the login was rejected, it is renewed once.
func (client *Client) JSON(ctx context.Context, request Request, target any) humane.Error {
	content, sendErr := client.Bytes(ctx, request)
	if sendErr != nil {
		return sendErr
	}

	if decodeErr := json.Unmarshal(content, target); decodeErr != nil {
		return humane.Wrap(decodeErr, fmt.Sprintf("The answer of %s can't be read.", host(request.URL)), "Check that the address belongs to the right service.")
	}

	return nil
}

// Bytes is JSON without the decoding.
func (client *Client) Bytes(ctx context.Context, request Request) ([]byte, humane.Error) {
	content, again, sendErr := client.attempt(ctx, request)
	if again {
		content, _, sendErr = client.attempt(ctx, request)
	}

	return content, sendErr
}

func (client *Client) attempt(ctx context.Context, asked Request) ([]byte, bool, humane.Error) {
	method := asked.Method
	if method == "" {
		method = http.MethodGet
	}

	request, requestErr := http.NewRequestWithContext(ctx, method, asked.URL, bytes.NewReader(asked.Body))
	if requestErr != nil {
		return nil, false, humane.New("The address of a request is not valid.", "Check the names and the `baseURL` in the configuration.")
	}

	maps.Copy(request.Header, asked.Header)

	if asked.Login != nil {
		if loginErr := asked.Login.Apply(ctx, request, asked.Body); loginErr != nil {
			return nil, false, humane.Wrap(loginErr, fmt.Sprintf("There is no login for %s.", request.URL.Host), "Check the credentials of the upstream.")
		}
	}

	response, sendErr := client.client.Do(request)
	if sendErr != nil {
		return nil, false, humane.Wrap(withoutURL(sendErr), request.URL.Host+" didn't answer.", "Check the network and the address.")
	}
	defer func() { _ = response.Body.Close() }()

	content, readErr := io.ReadAll(io.LimitReader(response.Body, client.limit+1))
	if readErr != nil {
		return nil, false, humane.Wrap(readErr, fmt.Sprintf("The answer of %s broke off.", request.URL.Host), "Try again.")
	}

	if int64(len(content)) > client.limit {
		return nil, false, humane.New(fmt.Sprintf("The answer of %s is larger than %d bytes.", request.URL.Host, client.limit), "Check that the address belongs to the right service.")
	}

	if response.StatusCode != http.StatusOK {
		again := asked.Login != nil && asked.Login.Renew(request, response.StatusCode, response.Header)

		return nil, again, humane.New(fmt.Sprintf("%s answered with status %d%s.", request.URL.Host, response.StatusCode, reason(content, response.Header)),
			"Check that the identity exists, and that it may use this API.")
	}

	return content, false, nil
}

// withoutURL drops the address from a network error, because the query can
// hold names that don't belong in a log.
func withoutURL(sendErr error) error {
	if wrapped, isURL := sendErr.(*url.Error); isURL { //nolint:errorlint // http.Client returns exactly this type.
		return wrapped.Err
	}

	return sendErr
}

func host(address string) string {
	parsed, parseErr := url.Parse(address)
	if parseErr != nil {
		return "the service"
	}

	return parsed.Host
}

// reason picks the machine-readable error code out of an answer. The text
// next to it stays out, because it can repeat parts of the request.
func reason(content []byte, header http.Header) string {
	code := regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,63}`)

	if name := code.FindString(header.Get("X-Amzn-Errortype")); name != "" {
		return " and " + name
	}

	if !scan.Valid(content) {
		return ""
	}

	for _, path := range []string{"error.status", "error.code", "error.type", "error", "code", "__type"} {
		if value := gjson.GetBytes(content, path); value.Type == gjson.String && code.FindString(value.Str) == value.Str && value.Str != "" {
			return " and " + value.Str
		}
	}

	return ""
}
