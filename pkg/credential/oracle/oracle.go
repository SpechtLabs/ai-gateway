// Package oracle signs requests for Oracle Cloud with the API key of a user.
//
// https://docs.oracle.com/en-us/iaas/Content/API/Concepts/signingrequests.htm
package oracle

import (
	"context"
	"crypto"
	"crypto/md5" //nolint:gosec // Oracle Cloud defines the fingerprint of a key as its MD5 hash.
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
)

// Identity is who the key belongs to.
type Identity struct {
	// Tenancy is the OCID of the tenancy.
	Tenancy string

	// User is the OCID of the user.
	User string

	// Fingerprint identifies the key.
	Fingerprint string
}

// Login signs requests.
type Login struct {
	identity Identity
	key      credential.Source
	clock    func() time.Time

	mutex  sync.Mutex
	text   string
	parsed *rsa.PrivateKey
}

var _ credential.Login = (*Login)(nil)

// Option configures a Login.
type Option func(*Login)

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(login *Login) { login.clock = clock }
}

// New returns a login. The source returns the private key as PEM.
func New(identity Identity, key credential.Source, options ...Option) *Login {
	login := &Login{identity: identity, key: key, clock: time.Now}
	for _, option := range options {
		option(login)
	}

	return login
}

// Apply implements credential.Login.
func (login *Login) Apply(ctx context.Context, request *http.Request, body []byte) humane.Error {
	key, keyErr := login.privateKey(ctx)
	if keyErr != nil {
		return keyErr
	}

	request.Header.Set("Date", login.clock().UTC().Format(http.TimeFormat))

	names := []string{"date", "(request-target)", "host"}
	values := map[string]string{
		"date": request.Header.Get("Date"), "host": request.URL.Host,
		"(request-target)": strings.ToLower(request.Method) + " " + request.URL.RequestURI(),
	}

	if request.Method == http.MethodPost || request.Method == http.MethodPut {
		hash := sha256.Sum256(body)
		request.Header.Set("X-Content-Sha256", base64.StdEncoding.EncodeToString(hash[:]))

		names = append(names, "content-length", "content-type", "x-content-sha256")
		values["content-length"] = strconv.Itoa(len(body))
		values["content-type"] = request.Header.Get("Content-Type")
		values["x-content-sha256"] = request.Header.Get("X-Content-Sha256")
	}

	lines := make([]string, 0, len(names))
	for _, name := range names {
		lines = append(lines, name+": "+values[name])
	}

	hash := sha256.Sum256([]byte(strings.Join(lines, "\n")))

	signature, signErr := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
	if signErr != nil {
		return humane.Wrap(signErr, "The request to Oracle Cloud could not be signed.", "Use an RSA key with at least 2048 bits.")
	}

	request.Header.Set("Authorization", fmt.Sprintf(`Signature version="1",keyId="%s/%s/%s",algorithm="rsa-sha256",headers="%s",signature="%s"`,
		login.identity.Tenancy, login.identity.User, login.identity.Fingerprint, strings.Join(names, " "), base64.StdEncoding.EncodeToString(signature)))

	return nil
}

// Checked returns a source that fails where signing would fail, so that a
// wrong key shows up at the start. Its token is always empty.
func (login *Login) Checked() credential.Source { return checked{login: login} }

type checked struct{ login *Login }

func (source checked) Token(ctx context.Context) (string, humane.Error) {
	_, keyErr := source.login.privateKey(ctx)

	return "", keyErr
}

// Renew implements credential.Login. The key doesn't expire.
func (login *Login) Renew(*http.Request, int, http.Header) bool { return false }

// privateKey parses the key again only when it changed.
func (login *Login) privateKey(ctx context.Context) (*rsa.PrivateKey, humane.Error) {
	text, textErr := login.key.Token(ctx)
	if textErr != nil {
		return nil, humane.Wrap(textErr, "There is no private key for Oracle Cloud.", "Set the reference to the key file.")
	}

	login.mutex.Lock()
	defer login.mutex.Unlock()

	if login.parsed != nil && login.text == text {
		return login.parsed, nil
	}

	const advice = "Use an RSA key in PEM format without a passphrase, as the console of Oracle Cloud creates it."

	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, humane.New("The private key for Oracle Cloud is not in PEM format.", advice)
	}

	parsed, parseErr := parse(block.Bytes)
	if parseErr != nil {
		return nil, humane.New("The private key for Oracle Cloud can't be read.", advice)
	}

	if actual := Fingerprint(&parsed.PublicKey); !strings.EqualFold(actual, login.identity.Fingerprint) {
		// A fingerprint is public: the console shows it next to the key.
		return nil, humane.New(fmt.Sprintf("The private key for Oracle Cloud has the fingerprint %s, not %s.", actual, login.identity.Fingerprint),
			"Use the key that belongs to the fingerprint, or correct `signing.fingerprint`.")
	}

	login.text, login.parsed = text, parsed

	return parsed, nil
}

func parse(der []byte) (*rsa.PrivateKey, humane.Error) {
	if key, parseErr := x509.ParsePKCS1PrivateKey(der); parseErr == nil {
		return key, nil
	}

	key, parseErr := x509.ParsePKCS8PrivateKey(der)
	if parseErr != nil {
		return nil, humane.Wrap(parseErr, "The key has an unknown format.", "Convert it to PKCS #8.")
	}

	rsaKey, isRSA := key.(*rsa.PrivateKey)
	if !isRSA {
		return nil, humane.New("The key is not an RSA key.", "Create an RSA key.")
	}

	return rsaKey, nil
}

// Fingerprint is what the console of Oracle Cloud shows for a key: the MD5
// hash of the public key, as pairs of hex digits.
//
// https://docs.oracle.com/en-us/iaas/Content/API/Concepts/apisigningkey.htm
func Fingerprint(key *rsa.PublicKey) string {
	public, marshalErr := x509.MarshalPKIXPublicKey(key)
	if marshalErr != nil {
		return ""
	}

	hash := md5.Sum(public) //nolint:gosec // See the import.
	pairs := make([]string, 0, len(hash))

	for _, part := range hash {
		pairs = append(pairs, hex.EncodeToString([]byte{part}))
	}

	return strings.Join(pairs, ":")
}
