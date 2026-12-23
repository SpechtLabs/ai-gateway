package oauth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/vault"
)

const (
	wellKnownResource = "/.well-known/oauth-protected-resource"
	wellKnownOAuth    = "/.well-known/oauth-authorization-server" //nolint:golint-sl,nolintlint // A path of RFC 8414, no credential.
	wellKnownOpenID   = "/.well-known/openid-configuration"
)

// probe is what the gateway sends without a token to hear where to sign
// in. A server answers 401 and names its metadata.
const probe = `{"jsonrpc":"2.0","id":"aigw-probe","method":"ping"}`

var (
	challengeMetadata = regexp.MustCompile(`resource_metadata="([^"]+)"`)
	challengeScope    = regexp.MustCompile(`scope="([^"]*)"`)
)

// resourceDocument is RFC 9728.
type resourceDocument struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
	ScopesSupported      []string `json:"scopes_supported"`
}

// serverDocument is RFC 8414, or the same fields of OpenID Connect.
type serverDocument struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	RegistrationEndpoint  string   `json:"registration_endpoint"`
	RevocationEndpoint    string   `json:"revocation_endpoint"`
	Methods               []string `json:"token_endpoint_auth_methods_supported"`
	Challenges            []string `json:"code_challenge_methods_supported"`
	SaysIssuer            bool     `json:"authorization_response_iss_parameter_supported"`
	Documents             bool     `json:"client_id_metadata_document_supported"`
}

// Discover finds the authorization server of an MCP server. With the
// address of a metadata document it reads that and asks the server nothing.
func (client *Client) Discover(ctx context.Context, server, document string) (Metadata, humane.Error) {
	if document != "" {
		found, _, readErr := client.document(ctx, document, "")
		if readErr != nil {
			return Metadata{}, humane.Wrap(readErr, "The metadata document of the authorization server can't be used.", "Check the server's `oauth.metadataUrl`.")
		}

		found.Resource = server

		return found, nil
	}

	resource, scopes, issuer := client.resource(ctx, server)

	// A server of the first revision with OAuth names no authorization
	// server: it is one itself.
	if issuer == "" {
		parsed, parseErr := url.Parse(server)
		if parseErr != nil {
			return Metadata{}, humane.Wrap(parseErr, "The address of the MCP server can't be read.", "Check its `url`.")
		}

		issuer = parsed.Scheme + "://" + parsed.Host
	}

	found, findErr := client.server(ctx, issuer)
	if findErr != nil {
		return Metadata{}, findErr
	}

	found.Resource, found.Scopes = resource, scopes

	return found, nil
}

// resource asks the MCP server where to sign in. It returns what the
// server calls itself, the scopes it asks for and its authorization
// server, each empty if the server doesn't say.
func (client *Client) resource(ctx context.Context, server string) (string, []string, string) {
	candidates := make([]string, 0, 3)

	var asked []string

	status, header, _, probeErr := client.call(ctx, http.MethodPost, server,
		http.Header{"Content-Type": {"application/json"}}, []byte(probe))
	if probeErr == nil && status == http.StatusUnauthorized {
		challenge := strings.Join(header.Values("WWW-Authenticate"), ", ")

		if named := challengeMetadata.FindStringSubmatch(challenge); named != nil {
			candidates = append(candidates, named[1])
		}

		if named := challengeScope.FindStringSubmatch(challenge); named != nil {
			asked = strings.Fields(named[1])
		}
	}

	parsed, parseErr := url.Parse(server)
	if parseErr != nil {
		return server, asked, ""
	}

	origin := parsed.Scheme + "://" + parsed.Host
	if path := strings.TrimRight(parsed.Path, "/"); path != "" {
		candidates = append(candidates, origin+wellKnownResource+path)
	}

	candidates = append(candidates, origin+wellKnownResource)

	for _, candidate := range candidates {
		var found resourceDocument
		if !client.read(ctx, candidate, &found) || len(found.AuthorizationServers) == 0 || !covers(found.Resource, server) {
			continue
		}

		if len(asked) == 0 {
			asked = found.ScopesSupported
		}

		return found.Resource, asked, found.AuthorizationServers[0]
	}

	return server, asked, ""
}

// covers reports whether a resource a document names is the server or a
// parent of it at the same origin. A document that names something else
// was written for another server, and a token for it would be one for
// somebody else's resource.
func covers(resource, server string) bool {
	named, namedErr := url.Parse(resource)
	asked, askedErr := url.Parse(server)

	if namedErr != nil || askedErr != nil || named.Fragment != "" || !strings.EqualFold(named.Scheme, asked.Scheme) || !strings.EqualFold(named.Host, asked.Host) {
		return false
	}

	parent, child := strings.TrimRight(named.Path, "/"), strings.TrimRight(asked.Path, "/")

	return child == parent || strings.HasPrefix(child, parent+"/")
}

// server reads the metadata of an issuer from the places the
// specifications name, in their order.
func (client *Client) server(ctx context.Context, issuer string) (Metadata, humane.Error) {
	parsed, parseErr := url.Parse(issuer)
	if parseErr != nil || parsed.Host == "" {
		return Metadata{}, humane.New(fmt.Sprintf("The MCP server names the authorization server %q, which is no address.", clean(issuer)),
			"Set the server's `oauth.metadataUrl` to the authorization server's metadata document.")
	}

	origin, path := parsed.Scheme+"://"+parsed.Host, strings.TrimRight(parsed.Path, "/")
	candidates := []string{origin + wellKnownOAuth + path, origin + wellKnownOpenID + path}

	if path != "" {
		candidates = append(candidates, origin+path+wellKnownOpenID)
	}

	for _, candidate := range candidates {
		found, exists, readErr := client.document(ctx, candidate, issuer)
		if readErr == nil {
			return found, nil
		}

		// A document that is there and can't be used says more than the
		// places where there is none.
		if exists {
			return Metadata{}, readErr
		}
	}

	return Metadata{}, humane.New(fmt.Sprintf("The authorization server %s has no usable metadata document.", hostOf(issuer)),
		"Set the server's `oauth.metadataUrl` to the document, and `oauth.clientId` to a client registered for the gateway.")
}

// document reads one metadata document. With an issuer it has to be that
// issuer's: a document that names another one could be anybody's.
func (client *Client) document(ctx context.Context, address, issuer string) (Metadata, bool, humane.Error) {
	var found serverDocument
	if !client.read(ctx, address, &found) {
		return Metadata{}, false, humane.New(fmt.Sprintf("There is no metadata document at %s.", clean(address)), "Check the address.")
	}

	switch {
	case found.Issuer == "" || found.AuthorizationEndpoint == "" || found.TokenEndpoint == "":
		return Metadata{}, true, humane.New("The metadata document names no issuer, no authorization endpoint or no token endpoint.",
			"Ask the server's owner: without them nobody can sign in.")
	case issuer != "" && strings.TrimRight(found.Issuer, "/") != strings.TrimRight(issuer, "/"):
		return Metadata{}, true, humane.New(fmt.Sprintf("The metadata document at %s is the one of the issuer %q, and not of %q.", hostOf(address), clean(found.Issuer), clean(issuer)),
			"Ask the server's owner. A document that names another issuer is not trusted.")
	case len(found.Challenges) > 0 && !slices.Contains(found.Challenges, "S256"):
		return Metadata{}, true, humane.New("The authorization server doesn't support PKCE with S256.", "The gateway doesn't sign in without it. Ask the server's owner.")
	}

	for _, endpoint := range []string{found.AuthorizationEndpoint, found.TokenEndpoint} {
		if checkErr := client.usable(endpoint); checkErr != nil {
			return Metadata{}, true, checkErr
		}
	}

	return Metadata{
		Issuer: found.Issuer, AuthorizationEndpoint: found.AuthorizationEndpoint, TokenEndpoint: found.TokenEndpoint,
		RegistrationEndpoint: found.RegistrationEndpoint, RevocationEndpoint: found.RevocationEndpoint,
		SaysIssuer: found.SaysIssuer, Methods: found.Methods, Documents: found.Documents,
	}, true, nil
}

// read gets a JSON document, and reports whether there was one.
func (client *Client) read(ctx context.Context, address string, target any) bool {
	status, _, body, callErr := client.call(ctx, http.MethodGet, address, nil, nil)

	return callErr == nil && status == http.StatusOK && json.Unmarshal(body, target) == nil
}

// registered is the answer to a registration (RFC 7591).
type registered struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	Method       string `json:"token_endpoint_auth_method"`
}

// Registration returns how the gateway acts at the authorization server.
// It uses, in this order, the client an administrator configured, the
// gateway's own metadata document if the server takes one, and a
// registration it makes itself. The document is the address of the
// gateway's client metadata, or empty if the server can't reach it.
func (client *Client) Registration(ctx context.Context, found Metadata, configured vault.Registration, redirect, document string) (vault.Registration, humane.Error) {
	registration := vault.Registration{
		ClientID: configured.ClientID, ClientSecret: configured.ClientSecret, Resource: configured.Resource, Scopes: found.Scopes,
		AuthorizationEndpoint: found.AuthorizationEndpoint, TokenEndpoint: found.TokenEndpoint, RevocationEndpoint: found.RevocationEndpoint,
		SaysIssuer:  found.SaysIssuer,
		PostsSecret: len(found.Methods) > 0 && !slices.Contains(found.Methods, methodBasic) && slices.Contains(found.Methods, methodPost),
	}

	switch {
	case registration.ClientID != "":
		return registration, nil
	case found.Documents && document != "" && slices.Contains(found.Methods, methodNone):
		registration.ClientID = document

		return registration, nil
	case found.RegistrationEndpoint == "":
		return vault.Registration{}, humane.New(fmt.Sprintf("The authorization server %s doesn't let the gateway register itself.", hostOf(found.Issuer)),
			"Register a client for the gateway there, with the redirect address "+redirect+", and set the server's `oauth.clientId` and `oauth.clientSecret`.")
	}

	method := methodBasic

	switch {
	case len(found.Methods) == 0 || slices.Contains(found.Methods, methodBasic):
	case slices.Contains(found.Methods, methodPost):
		method = methodPost
	default:
		method = methodNone
	}

	request, _ := json.Marshal(map[string]any{
		"client_name": "AI Gateway", "redirect_uris": []string{redirect}, "grant_types": []string{"authorization_code", "refresh_token"},
		"response_types": []string{"code"}, "token_endpoint_auth_method": method,
	})

	status, _, body, callErr := client.call(ctx, http.MethodPost, found.RegistrationEndpoint, http.Header{"Content-Type": {"application/json"}}, request)
	if callErr != nil {
		return vault.Registration{}, callErr
	}

	var answer registered
	if parseErr := json.Unmarshal(body, &answer); parseErr != nil || status/100 != 2 || answer.ClientID == "" {
		return vault.Registration{}, humane.New(fmt.Sprintf("The authorization server %s answered %d to the gateway's registration.", hostOf(found.Issuer), status),
			"Register a client for the gateway there, with the redirect address "+redirect+", and set the server's `oauth.clientId` and `oauth.clientSecret`.")
	}

	registration.ClientID, registration.ClientSecret, registration.Registered = answer.ClientID, answer.ClientSecret, true
	registration.PostsSecret = answer.Method == methodPost || answer.Method == "" && method == methodPost

	return registration, nil
}
