package aws_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/aws/aws-sdk-go-v2/aws"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/aws"
)

// provider hands out the keys of AWS's published test vectors.
type provider struct{ calls atomic.Int64 }

func (provider *provider) Retrieve(context.Context) (sdk.Credentials, error) {
	provider.calls.Add(1)

	return sdk.Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"}, nil
}

type identity string

func (token identity) Token(context.Context) (string, humane.Error) { return string(token), nil }

func vectorTime() time.Time { return time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC) }

// The requests and signatures are from the Signature Version 4 test suite:
// https://docs.aws.amazon.com/general/latest/gr/signature-v4-test-suite.html
func TestPublishedVectors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, method, url, want string
	}{
		{name: "get-vanilla", method: http.MethodGet, url: "https://example.amazonaws.com/", want: "5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31"},
		{name: "post-vanilla", method: http.MethodPost, url: "https://example.amazonaws.com/", want: "5da7c1a2acd57cee7505fc6676e4e544621c30862966e37dddb68e92efbe5d6b"},
		{
			name: "get-vanilla-query-order-key-case", method: http.MethodGet, url: "https://example.amazonaws.com/?Param2=value2&Param1=value1",
			want: "b97d918cfa904a5beff61c982a1b6f458b799221646efd99d3219ec94cdf2500",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			request, requestErr := http.NewRequestWithContext(t.Context(), tc.method, tc.url, http.NoBody)
			if requestErr != nil {
				t.Fatal(requestErr)
			}

			login := aws.NewLocal("us-east-1", "", aws.WithClock(vectorTime), aws.WithProvider(&provider{})).Login("service", "us-east-1")
			if applyErr := login.Apply(t.Context(), request, nil); applyErr != nil {
				t.Fatal(applyErr.Display())
			}

			want := "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=host;x-amz-date, Signature=" + tc.want
			if got := request.Header.Get("Authorization"); got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

func TestRenew(t *testing.T) {
	t.Parallel()

	keys := &provider{}
	login := aws.NewLocal("us-east-1", "", aws.WithProvider(keys)).Login("bedrock", "us-east-1")

	request, requestErr := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://example.com/", http.NoBody)
	if requestErr != nil {
		t.Fatal(requestErr)
	}

	if applyErr := login.Apply(t.Context(), request, []byte("{}")); applyErr != nil {
		t.Fatal(applyErr.Display())
	}

	if login.Renew(request, http.StatusForbidden, http.Header{"X-Amzn-Errortype": {"AccessDeniedException"}}) {
		t.Error("a missing permission was taken for an expired login")
	}

	if !login.Renew(request, http.StatusForbidden, http.Header{"X-Amzn-Errortype": {"ExpiredTokenException:http://internal.amazon.com/"}}) {
		t.Error("an expired login wasn't renewed")
	}

	if applyErr := login.Apply(t.Context(), request, nil); applyErr != nil || keys.calls.Load() != 2 {
		t.Errorf("keys were read %d times, want 2, error %v", keys.calls.Load(), applyErr)
	}
}

func TestRole(t *testing.T) {
	t.Parallel()

	const role = "arn:aws:iam::123456789012:role/example"

	var calls atomic.Int64

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)

		if request.Header.Get("Authorization") != "" || request.FormValue("Action") != "AssumeRoleWithWebIdentity" ||
			request.FormValue("RoleArn") != role || request.FormValue("WebIdentityToken") != "google-token" {
			writer.WriteHeader(http.StatusBadRequest)

			return
		}

		writer.Header().Set("Content-Type", "text/xml")
		_, _ = fmt.Fprintf(writer, `<AssumeRoleWithWebIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><AssumeRoleWithWebIdentityResult>
<Credentials><SessionToken>session</SessionToken><SecretAccessKey>secret</SecretAccessKey><Expiration>%s</Expiration><AccessKeyId>ASIAEXAMPLE</AccessKeyId></Credentials>
</AssumeRoleWithWebIdentityResult></AssumeRoleWithWebIdentityResponse>`, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	}))
	t.Cleanup(server.Close)

	keys := aws.NewRole("us-east-1", role, identity("google-token"), aws.WithSTSURL(server.URL))

	for _, service := range []string{"bedrock", "bedrock-mantle"} {
		request, requestErr := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://example.com/", http.NoBody)
		if requestErr != nil {
			t.Fatal(requestErr)
		}

		if applyErr := keys.Login(service, "us-east-1").Apply(t.Context(), request, []byte("{}")); applyErr != nil {
			t.Fatal(applyErr.Display())
		}

		if got := request.Header.Get("Authorization"); !strings.Contains(got, "Credential=ASIAEXAMPLE/") || !strings.Contains(got, "/us-east-1/"+service+"/aws4_request") {
			t.Errorf("authorization = %s", got)
		}

		if request.Header.Get("X-Amz-Security-Token") != "session" {
			t.Error("the session token is missing")
		}
	}

	if calls.Load() != 1 {
		t.Errorf("the role was taken on %d times, want once for both services", calls.Load())
	}
}
