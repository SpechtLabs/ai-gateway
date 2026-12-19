package credential

import (
	"context"
	"net/http"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Header is a login that consists of one header.
type Header struct {
	source Source
	name   string
	prefix string
}

var _ Login = (*Header)(nil)

// NewHeader sends the secret as it is, for example as `X-Api-Key`.
func NewHeader(source Source, name string) *Header {
	return &Header{source: source, name: name}
}

// NewBearer sends the secret as `Authorization: Bearer`.
func NewBearer(source Source) *Header {
	return &Header{source: source, name: "Authorization", prefix: "Bearer "}
}

// Apply implements Login.
func (header *Header) Apply(ctx context.Context, request *http.Request, _ []byte) humane.Error {
	token, tokenErr := header.source.Token(ctx)
	if tokenErr != nil {
		return humane.Wrap(tokenErr, "The upstream has no credential.", "Set the secret its `apiKey` refers to.")
	}

	request.Header.Set(header.name, header.prefix+token)

	return nil
}

// Renew implements Login. A source that can't refresh gets no second attempt,
// because it would send the same secret again.
func (header *Header) Renew(request *http.Request, status int, _ http.Header) bool {
	invalidator, canRefresh := header.source.(Invalidator)
	if status != http.StatusUnauthorized || !canRefresh {
		return false
	}

	return invalidator.Invalidate(strings.TrimPrefix(request.Header.Get(header.name), header.prefix))
}
