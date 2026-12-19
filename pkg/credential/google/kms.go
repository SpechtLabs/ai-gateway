package google

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
)

// kmsURL is documented at
// https://cloud.google.com/kms/docs/reference/rest/v1/projects.locations.keyRings.cryptoKeys/decrypt
const kmsURL = "https://cloudkms.googleapis.com"

// KMS decrypts with one key of Cloud KMS.
type KMS struct {
	login credential.Login
	url   string
	key   string
	rest  *rest.Client
}

// KMSOption configures a KMS.
type KMSOption func(*KMS)

// WithKMSURL replaces the public address.
func WithKMSURL(address string) KMSOption {
	return func(kms *KMS) { kms.url = strings.TrimSuffix(address, "/") }
}

// NewKMS returns a client for the key, which is written as
// `projects/p/locations/l/keyRings/r/cryptoKeys/k`.
func NewKMS(accessTokens credential.Source, key string, options ...KMSOption) *KMS {
	kms := &KMS{login: credential.NewBearer(accessTokens), url: kmsURL, key: strings.Trim(key, "/"), rest: rest.New()}
	for _, option := range options {
		option(kms)
	}

	return kms
}

// Decrypt returns the plaintext. The additional data has to be the same as
// when it was encrypted.
func (kms *KMS) Decrypt(ctx context.Context, ciphertext, additional []byte) ([]byte, humane.Error) {
	// Byte slices become base64 in JSON, which is what the API wants.
	body, encodeErr := json.Marshal(map[string][]byte{"ciphertext": ciphertext, "additionalAuthenticatedData": additional})
	if encodeErr != nil {
		return nil, humane.Wrap(encodeErr, "The request to Cloud KMS could not be encoded.", "Report this as a bug.")
	}

	var answer struct {
		Plaintext []byte `json:"plaintext"`
		Checksum  string `json:"plaintextCrc32c"`
	}

	askErr := kms.rest.JSON(ctx, rest.Request{
		Method: http.MethodPost, URL: fmt.Sprintf("%s/v1/%s:decrypt", kms.url, kms.key),
		Header: http.Header{"Content-Type": {"application/json"}}, Body: body, Login: kms.login,
	}, &answer)
	if askErr != nil {
		return nil, humane.Wrap(askErr, "Cloud KMS didn't decrypt the data.",
			"Check the name of the key, and that the gateway's service account has the role Cloud KMS CryptoKey Decrypter.")
	}

	if !intact(answer.Plaintext, answer.Checksum) {
		return nil, humane.New("The answer of Cloud KMS arrived damaged.", "Try again.")
	}

	return answer.Plaintext, nil
}
