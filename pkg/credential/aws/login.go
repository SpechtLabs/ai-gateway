package aws

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"

	sdk "github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
)

// Login signs requests for one service in one region with Signature Version 4.
type Login struct {
	keys    *Keys
	signer  *v4.Signer
	service string
	region  string
}

var _ credential.Login = (*Login)(nil)

// Login returns a signer for the service, such as `bedrock`.
func (keys *Keys) Login(service, region string) *Login {
	return &Login{keys: keys, signer: v4.NewSigner(), service: service, region: region}
}

// Apply implements credential.Login.
func (login *Login) Apply(ctx context.Context, request *http.Request, body []byte) humane.Error {
	token, tokenErr := login.keys.cache.Get(ctx, login.keys.key)
	if tokenErr != nil {
		return humane.Wrap(tokenErr, "There is no login for AWS.", "Run `aws sso login` locally, or check the upstream's `role`.")
	}

	hash := sha256.Sum256(body)
	keys := sdk.Credentials{AccessKeyID: token.KeyID, SecretAccessKey: token.Value, SessionToken: token.Session}

	if signErr := login.signer.SignHTTP(ctx, keys, request, hex.EncodeToString(hash[:]), login.service, login.region, login.keys.clock()); signErr != nil {
		return humane.Wrap(signErr, "The request to AWS could not be signed.", "Report this as a bug.")
	}

	return nil
}

// Renew implements credential.Login. AWS answers an expired session with 403
// and names the reason in a header. The routes that answer in a vendor's
// format aren't documented to send that header, so a 403 without a reason
// is taken for an expired session too: the one more call that costs is
// cheaper than a model that pauses because its session ran out.
func (login *Login) Renew(request *http.Request, status int, header http.Header) bool {
	reason := header.Get("X-Amzn-Errortype")
	expired := reason == "" || strings.HasPrefix(reason, "ExpiredToken") || strings.HasPrefix(reason, "UnrecognizedClient") ||
		strings.HasPrefix(reason, "RequestExpired") || strings.HasPrefix(reason, "InvalidSignature")

	if status != http.StatusUnauthorized && (status != http.StatusForbidden || !expired) {
		return false
	}

	// The secret isn't in the request, but the ID of its key is.
	login.keys.cache.InvalidateKeyID(login.keys.key, keyID(request.Header.Get("Authorization")))

	return true
}

// keyID reads the access key ID out of `Credential=<id>/<date>/...`.
func keyID(authorization string) string {
	_, after, _ := strings.Cut(authorization, "Credential=")
	id, _, _ := strings.Cut(after, "/")

	return id
}
