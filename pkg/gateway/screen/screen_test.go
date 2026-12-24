package screen_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/execute"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/screen"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/secret"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/codecs"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

const (
	noRequestRules = "policy gateway.request: GatewayRequest@1\n"
	noSecretRules  = "policy gateway.secrets: SecretFinding@1\n"

	denyContractors = noRequestRules + `
when "contractors" in user.groups {
  deny(reason: model_not_allowed, message: "Contractors can't use this.")
}
`
)

func compile(t *testing.T, request, secrets string) *policy.Set {
	t.Helper()

	set, compileErr := policy.Compile(fstest.MapFS{
		"request/main.sigil": {Data: []byte(request)}, "secrets/main.sigil": {Data: []byte(secrets)},
	})
	if compileErr != nil {
		t.Fatal(compileErr.Display())
	}

	return set
}

func newScreen(t *testing.T, request, secrets string, enforce bool) *screen.Screen {
	t.Helper()

	engine := policy.New()
	engine.Use(compile(t, request, secrets))

	return screen.New(engine, secret.New([]byte("key")), func(string) []string { return nil }, screen.WithEnforcement(enforce))
}

func TestCheck(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		groups     []string
		wantDenied string
	}{
		{name: "no rule applies", groups: []string{"engineering"}},
		{name: "denied", groups: []string{"contractors"}, wantDenied: "Contractors can't use this."},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			findings, denied, failed := newScreen(t, denyContractors, noSecretRules, true).Check(t.Context(), endpoint.Facts{
				Principal: identity.Principal{ID: "test:eva", Groups: tc.groups}, Format: protocol.FormatMessages, Model: "opus", RequestedModel: "opus",
			})
			if failed != nil {
				t.Fatal(failed.Display())
			}

			if tc.wantDenied == "" {
				if denied != nil || len(findings) != 0 {
					t.Errorf("denied = %v, findings = %v", denied, findings)
				}

				return
			}

			if denied == nil || denied.Error() != tc.wantDenied || len(findings) != 1 {
				t.Errorf("denied = %v, findings = %v", denied, findings)
			}
		})
	}
}

const denyUnapproved = `policy gateway.request: GatewayRequest@1

when any server in mcp.unapproved: true {
  deny(reason: mcp_not_approved, message: "Remove the MCP servers that aren't approved.")
}
`

func TestMCPServersOutsideTheGateway(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		servers []scan.MCPServer
		denied  bool
	}{
		{name: "no servers"},
		{name: "servers of the gateway", servers: []scan.MCPServer{{Name: "docs"}, {Name: "wiki"}}},
		{name: "as `aigw setup` names them", servers: []scan.MCPServer{{Name: "aigw-docs"}, {Name: "aigw-wiki"}, {Name: "aigw"}}},
		{name: "a name that only starts like setup's", servers: []scan.MCPServer{{Name: "aigw-github"}}, denied: true},
		{name: "the provider connects to all of them at once", servers: []scan.MCPServer{{Name: "all", URL: "https://aigw.example.com/mcp"}}},
		{name: "one the gateway doesn't have", servers: []scan.MCPServer{{Name: "docs"}, {Name: "github"}}, denied: true},
		{name: "the provider connects through the gateway", servers: []scan.MCPServer{{Name: "anything", URL: "https://aigw.example.com/mcp/docs"}}},
		{name: "the provider connects elsewhere, under an approved name", servers: []scan.MCPServer{{Name: "docs", URL: "https://mcp.example.net/mcp"}}, denied: true},
		{name: "a connector of the provider, under an approved name", servers: []scan.MCPServer{{Name: "docs", Remote: true}}, denied: true},
		{name: "the provider connects through the gateway, and says so", servers: []scan.MCPServer{{Name: "docs", URL: "https://aigw.example.com/mcp/docs", Remote: true}}},
		{name: "the gateway's address for a server it doesn't have", servers: []scan.MCPServer{{Name: "docs", URL: "https://aigw.example.com/mcp/other"}}, denied: true},
		{name: "an address that only starts like the gateway's", servers: []scan.MCPServer{{Name: "docs", URL: "https://aigw.example.com.evil.example/mcp/docs"}}, denied: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			engine := policy.New()
			engine.Use(compile(t, denyUnapproved, noSecretRules))

			screening := screen.New(engine, secret.New([]byte("key")), func(string) []string { return nil },
				screen.WithMCP([]string{"docs", "wiki"}, "https://aigw.example.com/"))

			findings, denied, failed := screening.Check(t.Context(), endpoint.Facts{Model: "opus", Format: protocol.FormatMessages, MCP: tc.servers})
			if failed != nil {
				t.Fatal(failed.Display())
			}

			if (denied != nil) != tc.denied || (tc.denied && findings[0].Reason != "mcp_not_approved") {
				t.Errorf("denied = %v, findings = %v, want denied = %t", denied, findings, tc.denied)
			}
		})
	}
}

// A configuration without `policies` allows everything. With them, a replica
// isn't ready before it has them.
func TestCheckWithoutPolicies(t *testing.T) {
	t.Parallel()

	empty := screen.New(policy.New(), secret.New([]byte("key")), func(string) []string { return nil })
	if findings, denied, failed := empty.Check(t.Context(), endpoint.Facts{Model: "opus"}); len(findings) != 0 || denied != nil || failed != nil {
		t.Errorf("findings = %v, denied = %v, failed = %v", findings, denied, failed)
	}
}

// A candidate only reports. The live policy still decides.
func TestTry(t *testing.T) {
	t.Parallel()

	screening := newScreen(t, noRequestRules, noSecretRules, true)
	reported := map[string]string{}

	comparing := true
	screening.Report(func() bool { return comparing }, func(requestID, summary string) { reported[requestID] = summary })

	check := func(requestID, group string) {
		_, denied, failed := screening.Check(t.Context(), endpoint.Facts{RequestID: requestID, Principal: identity.Principal{ID: "test:eva", Groups: []string{group}}, Model: "opus"})
		if denied != nil || failed != nil {
			t.Errorf("%s: denied = %v, failed = %v", requestID, denied, failed)
		}
	}

	check("before", "contractors")
	screening.Try(compile(t, denyContractors, noSecretRules))
	check("different", "contractors")
	check("same", "engineering")

	comparing = false

	check("ended", "contractors")

	comparing = true

	screening.Try(nil)
	check("after", "contractors")

	if len(reported) != 2 || reported["same"] != "" || !strings.HasPrefix(reported["different"], "allow no_rule_matched -> deny model_not_allowed") {
		t.Errorf("reported = %v", reported)
	}
}

func TestInspect(t *testing.T) {
	t.Parallel()

	key := "AKIA" + "QWERTYUIOP234567"
	rule := func(action string) string {
		return noSecretRules + "\nwhen finding.detector == \"aws-key\" {\n  " + action + "\n}\n"
	}

	cases := []struct {
		name        string
		secrets     string
		enforce     bool
		text        string
		wantBlocked bool
		wantBody    bool
		wantFound   string
	}{
		{name: "nothing found", secrets: rule("block(reason: high_risk, message: \"No keys.\")"), enforce: true, text: "hello"},
		{name: "no rule", secrets: noSecretRules, enforce: true, text: key, wantFound: "flag"},
		{name: "blocked", secrets: rule("block(reason: high_risk, message: \"No keys.\")"), enforce: true, text: key, wantBlocked: true, wantFound: "block"},
		{name: "redacted", secrets: rule("redact(reason: secret_found)"), enforce: true, text: key, wantBody: true, wantFound: "redact"},
		{name: "only reported", secrets: rule("block(reason: high_risk, message: \"No keys.\")"), text: key, wantFound: "block"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			parsed, parseErr := codecs.For(protocol.FormatMessages).Parse([]byte(`{"model":"opus","messages":[{"role":"user","content":"` + tc.text + `"}]}`))
			if parseErr != nil {
				t.Fatal(parseErr.Display())
			}

			got := newScreen(t, noRequestRules, tc.secrets, tc.enforce).Inspect(t.Context(), &execute.Job{Request: parsed})

			if (got.Blocked != nil) != tc.wantBlocked || (got.Body != nil) != tc.wantBody {
				t.Errorf("blocked = %v, body = %s", got.Blocked, got.Body)
			}

			if strings.Contains(string(got.Body), key) {
				t.Errorf("the secret is still in the body: %s", got.Body)
			}

			if decision := strings.Join(decisions(got), " "); decision != tc.wantFound {
				t.Errorf("findings = %q, want %q", decision, tc.wantFound)
			}
		})
	}
}

func decisions(inspection execute.Inspection) []string {
	found := make([]string, 0, len(inspection.Findings))
	for _, finding := range inspection.Findings {
		found = append(found, finding.Decision)
	}

	return found
}
