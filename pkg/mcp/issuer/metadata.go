package issuer

import (
	"net/url"
	"strings"
)

// The paths of the routes. Everything below /auth/ goes to the role that
// has the database.
const (
	PathAuthorize = "/auth/oauth/authorize"
	PathToken     = "/auth/oauth/token" //nolint:gosec,hardcodedcreds // A path, not a credential.
	PathRevoke    = "/auth/oauth/revoke"
	PathRegister  = "/auth/oauth/register"

	// PathServerMetadata is where RFC 8414 puts the description of an
	// authorization server whose issuer has no path.
	PathServerMetadata = "/.well-known/oauth-authorization-server"

	// PathResourceMetadata is where RFC 9728 puts the description of a
	// resource. The path of the resource follows.
	PathResourceMetadata = "/.well-known/oauth-protected-resource"
)

// Origin is an address without path, query and slash at the end. The
// gateway's issuer is its origin: clients are known to look in the wrong
// place for the metadata of an issuer with a path.
func Origin(address string) string {
	parsed, parseErr := url.Parse(address)
	if parseErr != nil || parsed.Host == "" {
		return strings.TrimRight(address, "/")
	}

	return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host)
}

// ResourceOf is the address of an MCP server at the gateway, which is
// what a token is issued for.
func ResourceOf(gateway, server string) string {
	return strings.TrimRight(gateway, "/") + "/mcp/" + server
}

// ResourceMetadataOf is where a client finds the description of an MCP
// server at the gateway.
func ResourceMetadataOf(gateway, server string) string {
	parsed, parseErr := url.Parse(ResourceOf(gateway, server))
	if parseErr != nil {
		return ""
	}

	return Origin(gateway) + PathResourceMetadata + parsed.Path
}

// ResourceMetadata describes an MCP server at the gateway (RFC 9728).
type ResourceMetadata struct {
	// Resource is the address of the MCP server. Clients compare it with
	// the one they called, character by character.
	Resource string `json:"resource"`

	// AuthorizationServers has the gateway as its one entry.
	AuthorizationServers []string `json:"authorization_servers"`

	// BearerMethods says where the token goes.
	BearerMethods []string `json:"bearer_methods_supported"`

	// Scopes are the scopes there are.
	Scopes []string `json:"scopes_supported"`

	// Name is for people.
	Name string `json:"resource_name,omitempty"`
}

// DescribeResource returns the description of one MCP server.
func DescribeResource(gateway, server string) ResourceMetadata {
	return ResourceMetadata{
		Resource: ResourceOf(gateway, server), AuthorizationServers: []string{Origin(gateway)},
		BearerMethods: []string{"header"}, Scopes: []string{Scope},
	}
}

// ServerMetadata describes the gateway as an authorization server
// (RFC 8414).
type ServerMetadata struct {
	// Issuer is the gateway's origin.
	Issuer string `json:"issuer"`

	// AuthorizationEndpoint, TokenEndpoint, RevocationEndpoint and
	// RegistrationEndpoint are the routes.
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	RevocationEndpoint    string `json:"revocation_endpoint"`
	RegistrationEndpoint  string `json:"registration_endpoint,omitempty"`

	// ResponseTypes, GrantTypes, ChallengeMethods and AuthMethods say
	// which parts of OAuth the gateway speaks.
	ResponseTypes    []string `json:"response_types_supported"`
	GrantTypes       []string `json:"grant_types_supported"`
	ChallengeMethods []string `json:"code_challenge_methods_supported"`
	AuthMethods      []string `json:"token_endpoint_auth_methods_supported"`
	RevocationAuth   []string `json:"revocation_endpoint_auth_methods_supported"`

	// Scopes are the scopes there are.
	Scopes []string `json:"scopes_supported"`

	// Documents says that a client may name itself by the address of a
	// metadata document.
	Documents bool `json:"client_id_metadata_document_supported"`

	// IssuerParameter says that every answer names the issuer (RFC 9207).
	IssuerParameter bool `json:"authorization_response_iss_parameter_supported"`
}

// Features is what of the optional parts is on.
type Features struct {
	// Documents lets clients name themselves by a metadata document.
	Documents bool

	// Registration lets clients register themselves.
	Registration bool
}

// DescribeServer returns the gateway's description. `gateway` is the
// address clients use, and `dashboard` the address of the web UI, where
// the routes are.
func DescribeServer(gateway, dashboard string, features Features) ServerMetadata {
	base := strings.TrimRight(dashboard, "/")

	described := ServerMetadata{
		Issuer: Origin(gateway), AuthorizationEndpoint: base + PathAuthorize, TokenEndpoint: base + PathToken, RevocationEndpoint: base + PathRevoke,
		ResponseTypes: []string{responseCode}, GrantTypes: []string{grantCode, grantRefresh}, ChallengeMethods: []string{challengeMethod},
		AuthMethods: []string{methodNone}, RevocationAuth: []string{methodNone}, Scopes: []string{Scope},
		Documents: features.Documents, IssuerParameter: true,
	}

	if features.Registration {
		described.RegistrationEndpoint = base + PathRegister
	}

	return described
}
