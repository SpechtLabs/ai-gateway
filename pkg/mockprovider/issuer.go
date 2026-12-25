package mockprovider

import (
	"crypto/rand"
	"crypto/rsa"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

const (
	// Audience is in every access token, and in ID tokens for an app without
	// a client ID.
	Audience = "aigw-local"

	// tokenLifetime matches Entra's.
	tokenLifetime = time.Hour
)

// issuer signs tokens for anyone. The user, the name and the groups come from
// the request.
type issuer struct {
	address string
	signer  jose.Signer
	keys    jose.JSONWebKeySet

	mutex sync.Mutex
	// grants maps codes and refresh tokens to the sign-in.
	grants map[string]grant

	// devices maps the codes of sign-ins on another device to their state.
	devices map[string]*device
}

type person struct {
	user, name, groups string
}

func newIssuer(address string) (*issuer, error) {
	key, keyErr := rsa.GenerateKey(rand.Reader, 2048)
	if keyErr != nil {
		return nil, keyErr
	}

	identifier := rand.Text()[:8]

	signer, signerErr := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: identifier}},
		(&jose.SignerOptions{}).WithType("JWT"))
	if signerErr != nil {
		return nil, signerErr
	}

	public := jose.JSONWebKey{Key: key.Public(), KeyID: identifier, Algorithm: string(jose.RS256), Use: "sig"}

	return &issuer{
		address: strings.TrimSuffix(address, "/"), signer: signer,
		keys: jose.JSONWebKeySet{Keys: []jose.JSONWebKey{public}}, grants: map[string]grant{}, devices: map[string]*device{},
	}, nil
}

func (issuer *issuer) register(mux *http.ServeMux) {
	mux.HandleFunc("GET /.well-known/openid-configuration", issuer.discovery)
	mux.HandleFunc("GET /jwks", func(writer http.ResponseWriter, _ *http.Request) { writeJSON(writer, http.StatusOK, issuer.keys) })
	mux.HandleFunc("GET /authorize", issuer.authorize)
	mux.HandleFunc("POST /token", issuer.exchange)
	mux.HandleFunc("GET /token", issuer.direct)
	mux.HandleFunc("POST /device/code", issuer.deviceCode)
	mux.HandleFunc("GET /device", issuer.deviceApprove)
	mux.HandleFunc("GET /computeMetadata/v1/instance/service-accounts/default/identity", issuer.identity)
}

func (issuer *issuer) discovery(writer http.ResponseWriter, _ *http.Request) {
	writeJSON(writer, http.StatusOK, map[string]any{
		"issuer":                                issuer.address,
		"authorization_endpoint":                issuer.address + "/authorize",
		"token_endpoint":                        issuer.address + "/token",
		"device_authorization_endpoint":         issuer.address + "/device/code",
		"jwks_uri":                              issuer.address + "/jwks",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token", deviceGrant},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none", "client_secret_basic", "client_secret_post"},
		"scopes_supported":                      []string{"openid", "profile", "email", "offline_access"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
	})
}

// direct returns a bare token, for scripts:
//
//	curl 'localhost:9000/token?user=eva&name=Eva&groups=engineering'
func (issuer *issuer) direct(writer http.ResponseWriter, request *http.Request) {
	token, signErr := issuer.sign(personFrom(request.URL.Query()), Audience, nil)
	if signErr != nil {
		http.Error(writer, signErr.Error(), http.StatusInternalServerError)

		return
	}

	_, _ = fmt.Fprint(writer, token)
}

// identity plays the metadata server of Google Cloud, which tells a workload
// who it is.
func (issuer *issuer) identity(writer http.ResponseWriter, request *http.Request) {
	if request.Header.Get("Metadata-Flavor") != "Google" {
		http.Error(writer, "the header Metadata-Flavor is missing", http.StatusForbidden)

		return
	}

	token, signErr := issuer.sign(person{user: "gateway", name: "gateway"}, request.URL.Query().Get("audience"), nil)
	if signErr != nil {
		http.Error(writer, signErr.Error(), http.StatusInternalServerError)

		return
	}

	_, _ = fmt.Fprint(writer, token)
}

// sign returns a token. The extra claims are added to the usual ones.
func (issuer *issuer) sign(who person, audience string, extra map[string]any) (string, error) {
	now := time.Now()
	groups := strings.FieldsFunc(who.groups, func(letter rune) bool { return letter == ',' })

	claims := map[string]any{
		"iss": issuer.address, "aud": audience, "sub": who.user, "email": who.user + "@example.com", "name": who.name,
		"roles": groups, "iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(tokenLifetime).Unix(),
	}
	maps.Copy(claims, extra)

	return jwt.Signed(issuer.signer).Claims(claims).Serialize()
}

// subject returns whom a token of this issuer names, and whether it is
// one of its tokens that has not ended.
func (issuer *issuer) subject(token string) (string, bool) {
	parsed, parseErr := jwt.ParseSigned(token, []jose.SignatureAlgorithm{jose.RS256})
	if parseErr != nil {
		return "", false
	}

	var claims jwt.Claims
	if verifyErr := parsed.Claims(issuer.keys.Keys[0], &claims); verifyErr != nil {
		return "", false
	}

	if claims.Expiry == nil || time.Now().After(claims.Expiry.Time()) { //nolint:golint-sl,nolintlint // The issuer's tokens always use the real time.
		return "", false
	}

	return claims.Subject, claims.Subject != ""
}

// personFrom accepts `login_hint` as another name for `user`.
func personFrom(query url.Values) person {
	who := person{user: query.Get("user"), name: query.Get("name"), groups: query.Get("groups")}
	if who.user == "" {
		who.user = query.Get("login_hint")
	}

	if who.user == "" {
		who.user = "local"
	}

	if who.name == "" {
		who.name = who.user
	}

	return who
}
