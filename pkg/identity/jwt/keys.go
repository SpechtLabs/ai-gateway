package jwt

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	humane "github.com/sierrasoftworks/humane-errors-go"
)

const (
	// refetchPause is the shortest time between two requests for the keys
	// of an issuer. A signature that doesn't fit makes the library ask for
	// them again, and anybody can send one that doesn't.
	refetchPause = 10 * time.Second

	// refreshInterval is how long keys are trusted without asking again. A
	// key the issuer withdrew would work for good otherwise.
	refreshInterval = time.Hour

	// refreshRetry is the pause after keys that are due could not be
	// loaded. The old ones are used until then.
	refreshRetry = time.Minute

	// maxKeys bounds what is read of an issuer's keys.
	maxKeys = 1 << 20
)

// keySet checks signatures with the keys of one issuer. The library loads
// them and finds the right one. What is added here is that it asks neither
// too often nor too seldom.
type keySet struct {
	address string
	clock   Clock
	client  *http.Client

	mutex   sync.Mutex
	current *oidc.RemoteKeySet
	due     time.Time
}

var _ oidc.KeySet = (*keySet)(nil)

// newKeySet returns the keys at an address. They are loaded on first use.
func newKeySet(address string, client *http.Client, clock Clock) *keySet {
	// Whoever waits for the request of somebody else waits a bit longer.
	paced := &http.Client{Timeout: 2 * client.Timeout, Transport: &pacer{client: client, clock: clock}}
	keys := &keySet{address: address, clock: clock, client: paced, due: clock().Add(refreshInterval)}
	keys.current = keys.open()

	return keys
}

// open returns a set that has loaded nothing yet. It outlives the request
// that needs it first, so it gets no context of its own.
func (keys *keySet) open() *oidc.RemoteKeySet {
	return oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), keys.client), keys.address)
}

// VerifySignature implements oidc.KeySet.
func (keys *keySet) VerifySignature(ctx context.Context, token string) ([]byte, error) { //nolint:golint-sl,nolintlint // The signature of oidc.KeySet.
	current, isDue := keys.take()
	if !isDue {
		return current.VerifySignature(ctx, token)
	}

	// This one request waits for the new keys. The others go on with the
	// old ones meanwhile.
	fresh := keys.open()

	payload, verifyErr := fresh.VerifySignature(ctx, token)
	if isFetchFailure(verifyErr) {
		return current.VerifySignature(ctx, token)
	}

	keys.mutex.Lock()
	defer keys.mutex.Unlock()

	keys.current, keys.due = fresh, keys.clock().Add(refreshInterval)

	return payload, verifyErr //nolint:golint-sl,nolintlint // The library adds its own words, and describe reads them.
}

// take returns the current keys, and says to one caller that they are due.
func (keys *keySet) take() (*oidc.RemoteKeySet, bool) {
	keys.mutex.Lock()
	defer keys.mutex.Unlock()

	now := keys.clock()
	if now.Before(keys.due) {
		return keys.current, false
	}

	keys.due = now.Add(refreshRetry)

	return keys.current, true
}

// isFetchFailure reports whether a signature could not be checked because
// the keys could not be loaded. go-oidc keeps this cause only as text. A
// test notices if it changes.
func isFetchFailure(verifyErr error) bool {
	return verifyErr != nil && strings.Contains(verifyErr.Error(), "fetching keys")
}

// pacer asks an issuer for its keys at most once in refetchPause, and gives
// the last answer again in between.
type pacer struct {
	client *http.Client
	clock  Clock

	mutex   sync.Mutex
	asked   time.Time
	keys    []byte
	failure error
}

// RoundTrip implements http.RoundTripper.
func (pace *pacer) RoundTrip(request *http.Request) (*http.Response, error) { //nolint:golint-sl,nolintlint // The signature of http.RoundTripper.
	// Whoever comes while a request is on its way waits for its answer.
	pace.mutex.Lock()
	defer pace.mutex.Unlock()

	// Without any keys nobody can come in, so the first ones are tried for
	// more often.
	pause := refetchPause
	if pace.keys == nil {
		pause = retryDelay
	}

	if now := pace.clock(); pace.asked.IsZero() || now.Sub(pace.asked) >= pause {
		pace.asked = now
		pace.load(request)
	}

	if pace.failure != nil {
		return nil, pace.failure
	}

	return &http.Response{
		Status: http.StatusText(http.StatusOK), StatusCode: http.StatusOK, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(pace.keys)),
		ContentLength: int64(len(pace.keys)), Request: request,
	}, nil
}

// load asks the issuer and remembers what it said.
func (pace *pacer) load(request *http.Request) {
	response, sendErr := pace.client.Do(request) //nolint:gosec // The address is from the configuration, or from the issuer it names.
	if sendErr != nil {
		pace.failure = sendErr

		return
	}

	defer func() { _ = response.Body.Close() }()

	content, readErr := io.ReadAll(io.LimitReader(response.Body, maxKeys))

	switch {
	case readErr != nil:
		pace.failure = readErr
	case response.StatusCode != http.StatusOK:
		pace.failure = humane.New(fmt.Sprintf("The issuer answered %q in place of its keys.", response.Status), "Check `jwksURL`, and the status page of the issuer.")
	default:
		pace.keys, pace.failure = content, nil
	}
}
