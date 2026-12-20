package endpoint_test

import (
	"net/http"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// A token that is fine and an account that isn't: signing in again doesn't
// help, so the answer is no 401, and it says not to try again.
func TestAccountRefused(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		problem  humane.Error
		wantCode protocol.Code
	}{
		{name: "disabled by the identity provider", problem: identity.ErrDeactivated, wantCode: protocol.CodeDeactivated},
		{name: "never provisioned", problem: identity.ErrNotProvisioned, wantCode: protocol.CodeNotProvisioned},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			gateway := newGateway(t, nil)
			gateway.verifier.Problem = humane.Wrap(tc.problem, "Your account can't use this gateway.", "Ask an administrator.")

			got := gateway.post(t, "other", prompt("opus", ""))
			if got.Code != http.StatusForbidden || got.Header().Get("X-Should-Retry") != "false" || gjson.Get(got.Body.String(), "error.aigw_code").String() != string(tc.wantCode) {
				t.Errorf("answer = %d %s, retry %q", got.Code, got.Body.String(), got.Header().Get("X-Should-Retry"))
			}

			if len(gateway.upstream.Calls()) != 0 {
				t.Error("the request reached a provider")
			}
		})
	}
}
