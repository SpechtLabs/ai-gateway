// Package transport sends calls to providers. It is shared by all of them, so
// that the rules about credentials, timeouts and headers exist once:
//
//   - Nothing of the client's request reaches the provider except the body
//     and the headers a provider package picks.
//   - Nothing of the provider's headers reaches the client except an
//     allowlist.
//   - Redirects are not followed. One could carry the login and the prompt
//     elsewhere.
//   - The wait for the first byte and every pause are bounded, but not the
//     whole call, because streams last for minutes.
//   - A rejected login is renewed once.
//
// Files:
//
//	transport.go  the Client
//	watchdog.go   the timeouts
package transport

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"slices"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
)

const (
	// defaultFirstByteTimeout is long, because a response that isn't
	// streamed only starts when it is complete.
	defaultFirstByteTimeout = 10 * time.Minute

	// defaultIdleTimeout is above the pauses between Anthropic's pings.
	defaultIdleTimeout = 2 * time.Minute

	// drainLimit is how much of a rejected answer is read to keep its
	// connection open.
	drainLimit = 64 << 10
)

// Settings are what operators can change for any provider.
type Settings struct {
	// FirstByteTimeout bounds the wait for the headers. Zero uses the
	// default.
	FirstByteTimeout time.Duration

	// IdleTimeout bounds the silence within a response. Zero uses the
	// default.
	IdleTimeout time.Duration
}

// Request is one request with everything the provider package decided.
type Request struct {
	// URL is the full address.
	URL string

	// Header holds only what the provider may see.
	Header http.Header

	// Body is sent as it is.
	Body []byte

	// Login adds the credentials.
	Login credential.Login
}

// Client keeps the connections to one upstream.
type Client struct {
	client           *http.Client
	firstByteTimeout time.Duration
	idleTimeout      time.Duration
	passOn           []string
}

// New returns a client. Besides Content-Type and the hints when to try
// again, it passes on the named response headers. Rate limits must not be among them: they belong
// to the whole organization and would mislead one person's client.
func New(settings Settings, passOn ...string) *Client {
	client := &Client{
		client: &http.Client{
			Transport:     newTransport(),
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		firstByteTimeout: settings.FirstByteTimeout, idleTimeout: settings.IdleTimeout,
		passOn: append([]string{"Content-Type", "Retry-After", "Retry-After-Ms", "X-Ms-Retry-After-Ms"}, passOn...),
	}

	if client.firstByteTimeout <= 0 {
		client.firstByteTimeout = defaultFirstByteTimeout
	}

	if client.idleTimeout <= 0 {
		client.idleTimeout = defaultIdleTimeout
	}

	return client
}

func newTransport() *http.Transport {
	return &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		ForceAttemptHTTP2:   true,
		MaxIdleConnsPerHost: 100,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
		// The gateway reads the usage out of the response.
		DisableCompression: true,
	}
}

// Send posts the request and returns as soon as the headers arrive. If the
// provider rejects the login and it can be renewed, it tries once more.
func (client *Client) Send(ctx context.Context, request Request) (*provider.Response, humane.Error) {
	response, again, sendErr := client.attempt(ctx, request)
	if sendErr != nil || !again {
		return response, sendErr
	}

	_, _ = io.CopyN(io.Discard, response.Body, drainLimit)
	_ = response.Body.Close()

	response, _, sendErr = client.attempt(ctx, request)

	return response, sendErr
}

func (client *Client) attempt(ctx context.Context, asked Request) (*provider.Response, bool, humane.Error) {
	callCtx, cancel := context.WithCancel(ctx)

	request, requestErr := http.NewRequestWithContext(callCtx, http.MethodPost, asked.URL, bytes.NewReader(asked.Body))
	if requestErr != nil {
		cancel()

		return nil, false, humane.Wrap(requestErr, "The upstream's address is not valid.", "Check its `baseURL`.")
	}

	request.Header = asked.Header.Clone()
	if request.Header == nil {
		request.Header = http.Header{}
	}

	request.Header.Set("Content-Type", "application/json")

	if loginErr := asked.Login.Apply(ctx, request, asked.Body); loginErr != nil {
		cancel()

		return nil, false, humane.Wrap(loginErr, "The gateway can't log in to the upstream.", "Check the upstream's credentials.")
	}

	// Waiting for a login doesn't count as waiting for the provider.
	watchdog := newWatchdog(client.firstByteTimeout, cancel)

	response, sendErr := client.client.Do(request) //nolint:bodyclose // The caller closes it.
	if sendErr != nil {
		watchdog.stop()

		return nil, false, humane.Wrap(sendErr, "The upstream didn't answer.", "Check the network and the provider's status page.")
	}

	watchdog.reset(client.idleTimeout)

	return &provider.Response{
		Status: response.StatusCode,
		Header: Pick(response.Header, client.passOn...),
		Body:   &watchedBody{body: response.Body, watchdog: watchdog, idle: client.idleTimeout},
	}, asked.Login.Renew(request, response.StatusCode, response.Header), nil
}

// Pick copies the named headers with all their values.
func Pick(from http.Header, names ...string) http.Header {
	picked := http.Header{}

	for _, name := range names {
		if values := from.Values(name); len(values) > 0 {
			picked[http.CanonicalHeaderKey(name)] = slices.Clone(values)
		}
	}

	return picked
}

// Unsupported is the error for a format or operation a provider doesn't have.
// The router normally prevents it.
func Unsupported(call provider.Call) humane.Error {
	return humane.New("The upstream has no API for the format "+string(call.Format)+" and the operation "+string(call.Operation)+".",
		"Remove the format from the model's `formats`, or route the model to another upstream.")
}
