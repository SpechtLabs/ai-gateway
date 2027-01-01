// Package kubernetes asks the cluster for identity tokens of the service
// account the gateway's pod runs as. A provider that trusts the cluster
// accepts such a token instead of a stored key.
//
// It asks the TokenRequest API and doesn't read a projected token from a
// file, because the kubelet replaces a file only after most of the token's
// life, and a provider that accepts every token once refuses the same file
// a second time. That would lock a restarted container out for minutes.
//
// https://kubernetes.io/docs/reference/kubernetes-api/authentication-resources/token-request-v1/
package kubernetes

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/static"
)

const (
	// directory is where the kubelet mounts the pod's own token and the
	// cluster's certificate authority.
	// https://kubernetes.io/docs/tasks/run-application/access-api-from-pod/
	directory = "/var/run/secrets/kubernetes.io/serviceaccount"

	// lifetime is the shortest the API issues. The token is traded at once,
	// so it needs no more.
	lifetime = 10 * time.Minute

	// timeout bounds one request to the API server.
	timeout = 20 * time.Second

	// limit is the largest answer that is read.
	limit = 1 << 20

	// subjectPrefix starts the `sub` claim of every service account.
	subjectPrefix = "system:serviceaccount:"

	adviceCluster = "Run the gateway in a pod whose service account token is mounted: `automountServiceAccountToken` must not be `false`."
)

// Account is the service account of the gateway's pod.
type Account struct {
	directory string
	address   string
	lookup    static.Lookup
}

// Option configures an Account.
type Option func(*Account)

// WithDirectory replaces the directory the pod's token is mounted in.
func WithDirectory(path string) Option {
	return func(account *Account) { account.directory = path }
}

// WithAddress replaces the address of the API server, which is otherwise
// read from the environment the kubelet sets.
func WithAddress(address string) Option {
	return func(account *Account) { account.address = strings.TrimSuffix(address, "/") }
}

// New returns the account. Nothing is read before the first token, so a
// gateway outside of a cluster only fails if it asks for one.
func New(lookup static.Lookup, options ...Option) *Account {
	account := &Account{directory: directory, lookup: lookup}
	for _, option := range options {
		option(account)
	}

	return account
}

// IdentityToken asks for a token for the audience that nobody has used
// before.
func (account *Account) IdentityToken(ctx context.Context, audience string) (string, humane.Error) {
	own, namespace, name, ownErr := account.own()
	if ownErr != nil {
		return "", ownErr
	}

	client, clientErr := account.client()
	if clientErr != nil {
		return "", clientErr
	}

	defer client.CloseIdleConnections()

	address, addressErr := account.server()
	if addressErr != nil {
		return "", addressErr
	}

	return ask(ctx, client, tokenRequest{
		url: address + "/api/v1/namespaces/" + url.PathEscape(namespace) + "/serviceaccounts/" + url.PathEscape(name) + "/token",
		own: own, namespace: namespace, name: name, audience: audience,
	})
}

type tokenRequest struct {
	url       string
	own       string
	namespace string
	name      string
	audience  string
}

func ask(ctx context.Context, client *http.Client, asked tokenRequest) (string, humane.Error) {
	type spec struct {
		Audiences         []string `json:"audiences"`
		ExpirationSeconds int64    `json:"expirationSeconds"`
	}

	body, encodeErr := json.Marshal(struct {
		APIVersion string `json:"apiVersion"`
		Kind       string `json:"kind"`
		Spec       spec   `json:"spec"`
	}{"authentication.k8s.io/v1", "TokenRequest", spec{[]string{asked.audience}, int64(lifetime / time.Second)}})
	if encodeErr != nil {
		return "", humane.Wrap(encodeErr, "The request for an identity token could not be encoded.", "Report this as a bug.")
	}

	request, requestErr := http.NewRequestWithContext(ctx, http.MethodPost, asked.url, bytes.NewReader(body))
	if requestErr != nil {
		return "", humane.Wrap(requestErr, "The address of the Kubernetes API server is not valid.", adviceCluster)
	}

	request.Header.Set("Authorization", "Bearer "+asked.own)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")

	response, sendErr := client.Do(request)
	if sendErr != nil {
		return "", humane.Wrap(sendErr, "The Kubernetes API server can't be reached.",
			"Check that a network policy lets the gateway's pod reach the API server.")
	}

	defer func() { _ = response.Body.Close() }()

	content, readErr := io.ReadAll(io.LimitReader(response.Body, limit))
	if readErr != nil {
		return "", humane.Wrap(readErr, "The answer of the Kubernetes API server broke off.", "Try again.")
	}

	if response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusUnauthorized {
		return "", humane.New(fmt.Sprintf("The cluster refused an identity token for the service account %q in the namespace %q, with status %d.", asked.name, asked.namespace, response.StatusCode),
			fmt.Sprintf("Give the service account a Role with the verb `create` on the resource `serviceaccounts/token`, limited to the resource name %q, and bind it.", asked.name))
	}

	if response.StatusCode != http.StatusCreated && response.StatusCode != http.StatusOK {
		return "", humane.New(fmt.Sprintf("The cluster answered the request for an identity token with status %d.", response.StatusCode),
			"Check the API server's log for the request to `serviceaccounts/token`.")
	}

	var answer struct {
		Status struct {
			Token string `json:"token"`
		} `json:"status"`
	}
	if decodeErr := json.Unmarshal(content, &answer); decodeErr != nil || answer.Status.Token == "" {
		return "", humane.New("The cluster's answer holds no identity token.", "Check that the address belongs to the Kubernetes API server.")
	}

	return answer.Status.Token, nil
}

// own reads the pod's token, and whose it is. The kubelet replaces the
// file, so it is read for every request.
func (account *Account) own() (token, namespace, name string, ownErr humane.Error) {
	content, readErr := os.ReadFile(filepath.Join(account.directory, "token"))
	if readErr != nil {
		return "", "", "", humane.Wrap(readErr, "The pod's service account token can't be read.", adviceCluster)
	}

	token = strings.TrimSpace(string(content))

	namespace, name, known := subject(token)
	if !known {
		return "", "", "", humane.New("The pod's token doesn't name a service account.", adviceCluster)
	}

	return token, namespace, name, nil
}

// subject reads the namespace and the name out of the `sub` claim. The
// token is ours and the API server verifies it, so the signature doesn't
// matter here.
func subject(token string) (namespace, name string, known bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", "", false
	}

	payload, decodeErr := base64.RawURLEncoding.DecodeString(parts[1])
	if decodeErr != nil {
		return "", "", false
	}

	var claims struct {
		Subject string `json:"sub"`
	}
	if jsonErr := json.Unmarshal(payload, &claims); jsonErr != nil {
		return "", "", false
	}

	rest, isAccount := strings.CutPrefix(claims.Subject, subjectPrefix)
	namespace, name, split := strings.Cut(rest, ":")

	return namespace, name, isAccount && split && namespace != "" && name != ""
}

// client trusts the cluster's own certificate authority, which is read for
// every request because clusters rotate it.
func (account *Account) client() (*http.Client, humane.Error) {
	authorities, readErr := os.ReadFile(filepath.Join(account.directory, "ca.crt"))
	if readErr != nil {
		return nil, humane.Wrap(readErr, "The cluster's certificate authority can't be read.", adviceCluster)
	}

	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(authorities) {
		return nil, humane.New("The cluster's certificate authority holds no certificate.", adviceCluster)
	}

	return &http.Client{
		Timeout:       timeout,
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}, Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

// server returns the address of the API server.
func (account *Account) server() (string, humane.Error) {
	if account.address != "" {
		return account.address, nil
	}

	host, _ := account.lookup("KUBERNETES_SERVICE_HOST")
	port, _ := account.lookup("KUBERNETES_SERVICE_PORT_HTTPS")

	if port == "" {
		port, _ = account.lookup("KUBERNETES_SERVICE_PORT")
	}

	if host == "" || port == "" {
		return "", humane.New("The gateway doesn't run in a Kubernetes pod.",
			"Use another identity for the upstream, such as `google` or a token file, or run the gateway in a cluster.")
	}

	return "https://" + net.JoinHostPort(host, port), nil
}
