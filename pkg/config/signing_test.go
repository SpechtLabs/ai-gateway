package config_test

import (
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

// An Oracle upstream logs in one way: with a signature or with a key.
func TestOracleLogin(t *testing.T) {
	t.Parallel()

	whole := config.Signing{Tenancy: "ocid1.tenancy.oc1..a", User: "ocid1.user.oc1..b", Fingerprint: "12:34", PrivateKey: "env://OCI_KEY"}
	partly := whole
	partly.PrivateKey = ""

	cases := []struct {
		name    string
		apiKey  string
		signing config.Signing
		want    string
	}{
		{name: "signature", signing: whole},
		{name: "key", apiKey: "env://OCI_API_KEY"},
		{name: "neither", want: "Set `signing` of upstream \"oracle\""},
		{name: "both", apiKey: "env://OCI_API_KEY", signing: whole, want: "Remove `apiKey` or `signing`"},
		{name: "incomplete", signing: partly, want: "Set `signing.privateKey` of upstream \"oracle\""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			settings := &config.Config{Upstreams: map[string]config.Upstream{"oracle": {
				Type: config.UpstreamOracle, Region: "us-chicago-1", Compartment: "ocid1.compartment.oc1..c", APIKey: tc.apiKey, Signing: tc.signing,
			}}}

			problems := ""
			if validateErr := settings.Validate(); validateErr != nil {
				problems = validateErr.Display()
			}

			// Other parts of this small configuration are incomplete too.
			if mentions := strings.Contains(problems, "signing") || strings.Contains(problems, "`apiKey`"); mentions != (tc.want != "") || !strings.Contains(problems, tc.want) {
				t.Errorf("problems = %s\nwant %q", problems, tc.want)
			}
		})
	}
}
