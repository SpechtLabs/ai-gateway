// Package gateway is a client for what the gateway tells programs about
// itself: how to sign in, and which models the person may use.
package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
)

const (
	discoveryPath  = "/.well-known/ai-gateway"
	requestTimeout = 15 * time.Second
	maxAnswer      = 4 << 20
)

// Model is a model the person may use.
type Model struct {
	// ID is what to send as `model`.
	ID string `json:"id"`

	// DisplayName is what people see.
	DisplayName string `json:"display_name"`

	// Description is one sentence about the model.
	Description string `json:"description"`

	// ContextWindow is how many tokens a conversation may hold. Zero means
	// the gateway doesn't say.
	ContextWindow int64 `json:"context_window,omitempty"`

	// MaxOutput is how many tokens one answer may have. Zero means the
	// gateway doesn't say.
	MaxOutput int64 `json:"max_output_tokens,omitempty"`

	// Formats are the APIs that suit the model, the best first, such as
	// `messages`, `responses` and `chat`. A gateway that doesn't say sends
	// none.
	Formats []string `json:"formats,omitempty"`

	// Capabilities are what the model can do, by the names `vision`, `pdf`,
	// `tools` and `reasoning`. A name is missing when the gateway doesn't
	// know.
	Capabilities map[string]bool `json:"capabilities,omitempty"`
}

// Client talks to one gateway.
type Client struct {
	address string
	http    *http.Client
}

// New returns a client for the gateway at address. An address without a
// scheme means HTTPS.
func New(address string) (*Client, humane.Error) {
	address = strings.TrimSuffix(strings.TrimSpace(address), "/")
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}

	parsed, parseErr := url.Parse(address)
	if parseErr != nil || parsed.Host == "" || parsed.Scheme != "https" && parsed.Scheme != "http" {
		return nil, humane.New(fmt.Sprintf("%q is not the address of a gateway.", address), "Use the form `https://ai.example.com`.")
	}

	return &Client{address: address, http: &http.Client{Timeout: requestTimeout}}, nil
}

// Address returns the gateway's address without a trailing slash.
func (client *Client) Address() string {
	return client.address
}

// Discover asks the gateway how to use it. It needs no sign-in.
func (client *Client) Discover(ctx context.Context) (v1alpha1.Discovery, humane.Error) {
	var document v1alpha1.Discovery

	if askErr := client.get(ctx, discoveryPath, "", &document); askErr != nil {
		return document, askErr
	}

	if document.Gateway == "" {
		document.Gateway = client.address
	}

	return document, nil
}

// Models lists the models the owner of the token may use.
func (client *Client) Models(ctx context.Context, token string) ([]Model, humane.Error) {
	var list struct {
		Data []Model `json:"data"`
	}

	return list.Data, client.get(ctx, "/v1/models", token, &list)
}

func (client *Client) get(ctx context.Context, path, token string, target any) humane.Error {
	request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, client.address+path, http.NoBody)
	if requestErr != nil {
		return humane.Wrap(requestErr, "The request for the gateway couldn't be built.", "Check the gateway's address.")
	}

	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	response, sendErr := client.http.Do(request)
	if sendErr != nil {
		return humane.Wrap(sendErr, fmt.Sprintf("The gateway at %s didn't answer.", client.address), "Check the address and your network, such as the VPN.")
	}

	defer func() { _ = response.Body.Close() }()

	body, readErr := io.ReadAll(io.LimitReader(response.Body, maxAnswer))
	if readErr != nil {
		return humane.Wrap(readErr, "The gateway's answer broke off.", "Try again.")
	}

	if response.StatusCode == http.StatusNotFound && path == discoveryPath {
		return humane.New(fmt.Sprintf("%s doesn't say how to sign in.", client.address),
			"Check that this is the address of an AI gateway.", "Or pass `--issuer` and `--client-id` yourself.")
	}

	if response.StatusCode != http.StatusOK {
		return humane.New(fmt.Sprintf("The gateway answered %s with status %d.", path, response.StatusCode), "Run `aigw login` again if your session ended.")
	}

	if decodeErr := json.Unmarshal(body, target); decodeErr != nil {
		return humane.Wrap(decodeErr, fmt.Sprintf("The answer of %s%s isn't what a gateway sends.", client.address, path), "Check that this is the address of an AI gateway.")
	}

	return nil
}
