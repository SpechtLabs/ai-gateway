package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

// An issuer whose keys are in the file is a machine that signs its own
// tokens. The file holds public keys only, and the gateway alone limits how
// long such a token works.
func TestOwnKeysOfAnIssuer(t *testing.T) {
	t.Parallel()

	const (
		public  = "11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo"
		private = "nWGxne_9WmC6hEr0kuwsxERJxWl7MmkZcDusAxyuf2A"
	)

	key := func(changes map[string]string) map[string]string {
		base := map[string]string{"kty": "OKP", "crv": "Ed25519", "x": public, "kid": "needle-2027"}
		for name, value := range changes {
			if value == "" {
				delete(base, name)

				continue
			}

			base[name] = value
		}

		return base
	}

	entra := config.Issuer{Name: "entra", Issuer: "https://login.example.com", Audiences: []string{"client-id"}, UserClaim: "oid"}
	needle := func(change func(*config.Issuer)) config.Issuer {
		machine := config.Issuer{
			Name: "needle", Issuer: "needle", Audiences: []string{"https://ai.example.com"}, UserClaim: "sub",
			MaxTokenAge: 10 * time.Minute, Keys: []map[string]string{key(nil)},
		}
		if change != nil {
			change(&machine)
		}

		return machine
	}

	cases := []struct {
		name    string
		issuers []config.Issuer
		login   config.Login
		cli     config.ClientLogin
		scim    config.SCIM
		// want is a part of the problem. Empty means that these settings
		// are no problem.
		want string
	}{
		{name: "a machine next to the issuer people sign in at", issuers: []config.Issuer{entra, needle(nil)}},
		{name: "its issuer is any text", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) { machine.Issuer = "urn:needle:nas" })}},
		{name: "a key that says what it is for", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) {
			machine.Keys = []map[string]string{key(map[string]string{"alg": "EdDSA", "use": "sig"})}
		})}},
		{name: "two keys while one is replaced", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) {
			machine.Keys = []map[string]string{key(nil), key(map[string]string{"kid": "needle-2028"})}
		})}},
		{name: "the longest age", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) { machine.MaxTokenAge = time.Hour })}},

		{name: "a private key", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) {
			machine.Keys = []map[string]string{key(map[string]string{"d": private})}
		})}, want: "The private key must never be in this file"},
		{name: "a private RSA key", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) {
			machine.Keys = []map[string]string{{"kty": "RSA", "kid": "r", "n": "AQAB", "e": "AQAB", "p": "AQAB"}}
		})}, want: "It has the field `p`, which is part of a private key"},
		{name: "a shared secret", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) {
			machine.Keys = []map[string]string{{"kty": "oct", "kid": "s"}}
		})}, want: "It is a shared secret"},
		{name: "a shared secret with its value", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) {
			machine.Keys = []map[string]string{{"kty": "oct", "kid": "s", "k": "c2VjcmV0"}}
		})}, want: "The private key must never be in this file"},
		{name: "a key without an ID", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) {
			machine.Keys = []map[string]string{key(map[string]string{"kid": ""})}
		})}, want: "It has no `kid`"},
		{name: "two keys with one ID", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) {
			machine.Keys = []map[string]string{key(nil), key(nil)}
		})}, want: "Two keys of issuer \"needle\" have the `kid` \"needle-2027\""},
		{name: "a key for encryption", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) {
			machine.Keys = []map[string]string{key(map[string]string{"use": "enc"})}
		})}, want: "Its `use` is \"enc\""},
		{name: "a key for HMAC", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) {
			machine.Keys = []map[string]string{key(map[string]string{"alg": "HS256"})}
		})}, want: "no signature a public key can check"},
		{name: "a key for no signature", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) {
			machine.Keys = []map[string]string{key(map[string]string{"alg": "none"})}
		})}, want: "no signature a public key can check"},
		{name: "half a key", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) {
			machine.Keys = []map[string]string{key(map[string]string{"x": ""})}
		})}, want: "Key 1 of issuer \"needle\" can't be used"},
		{name: "an unknown kind of key", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) {
			machine.Keys = []map[string]string{{"kty": "PQC", "kid": "k"}}
		})}, want: "Key 1 of issuer \"needle\" can't be used"},
		{name: "keys and an address for keys", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) { machine.JWKSURL = "https://needle.example.com/keys" })},
			want: "either `keys` or `jwksURL`, not both"},
		{name: "no issuer", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) { machine.Issuer = "" })}, want: "to the exact `iss` claim"},
		{name: "no limit on the age", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) { machine.MaxTokenAge = 0 })}, want: "Set `maxTokenAge` of issuer \"needle\" to at most 1h0m0s"},
		{name: "an age above the limit", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) { machine.MaxTokenAge = 2 * time.Hour })}, want: "Set `maxTokenAge` of issuer \"needle\" to at most 1h0m0s"},
		{name: "no audience", issuers: []config.Issuer{entra, needle(func(machine *config.Issuer) { machine.Audiences = nil })}, want: "Set `audiences` of issuer \"needle\""},
		{name: "the machine is the first issuer, where people sign in", issuers: []config.Issuer{needle(nil), entra}, want: "People can't sign in at issuer \"needle\""},
		{name: "the web UI signs in at the machine", issuers: []config.Issuer{entra, needle(nil)}, login: config.Login{Issuer: "needle"}, want: "People can't sign in at issuer \"needle\""},
		{name: "the command line signs in at the machine", issuers: []config.Issuer{entra, needle(nil)}, cli: config.ClientLogin{Issuer: "needle"}, want: "People can't sign in at issuer \"needle\""},
		{name: "the machine sends people by SCIM", issuers: []config.Issuer{entra, needle(nil)}, scim: config.SCIM{Issuer: "needle", Tokens: []string{"env://A"}}, want: "`scim.issuer` can't be \"needle\""},
		{name: "an issuer without keys still needs https", issuers: []config.Issuer{entra, {Name: "plain", Issuer: "plain", Audiences: []string{"a"}, UserClaim: "sub"}}, want: "Use an https address for issuer \"plain\""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			settings := &config.Config{Auth: config.Auth{Issuers: tc.issuers, Login: tc.login, CLI: tc.cli}, SCIM: tc.scim}

			problems := ""
			if validateErr := settings.Validate(); validateErr != nil {
				problems = validateErr.Display()
			}

			// Other parts of this small configuration are incomplete too.
			about := strings.Contains(problems, "needle") || strings.Contains(problems, "plain")

			switch {
			case tc.want == "" && about:
				t.Errorf("problems = %s", problems)
			case tc.want != "" && !strings.Contains(problems, tc.want):
				t.Errorf("problems = %s\nwant %q", problems, tc.want)
			}

			if strings.Contains(problems, private) {
				t.Errorf("the problem repeats the private key: %s", problems)
			}
		})
	}
}
