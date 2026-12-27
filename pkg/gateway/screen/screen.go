// Package screen applies the Sigil policies to requests: first the one about
// who may send what, then the one about secrets in the prompt.
package screen

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/execute"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/secret"
	"github.com/spechtlabs/ai-gateway/pkg/identity/client"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/telemetry/metric"
)

// Screen asks the policies.
type Screen struct {
	engine  *policy.Engine
	scanner *secret.Scanner
	enforce bool
	groups  func(model string) []string
	metrics *metric.Request
	logger  *otelzap.Logger

	// servers are the keys of the MCP servers at the gateway, and address
	// is where the gateway serves them, ending in `/mcp/`.
	servers []string
	address string

	candidate atomic.Pointer[policy.Set]
	comparing func() bool
	report    func(requestID, summary string)
}

var (
	_ endpoint.Rules    = (*Screen)(nil)
	_ execute.Inspector = (*Screen)(nil)
)

// Option configures a Screen.
type Option func(*Screen)

// WithEnforcement carries out what the policy about secrets decides. Without
// it, the policy only reports.
func WithEnforcement(enforce bool) Option {
	return func(screen *Screen) { screen.enforce = enforce }
}

// WithMCP tells the request policy which MCP servers go through the
// gateway: those with these keys, at the gateway's address.
func WithMCP(keys []string, gateway string) Option {
	return func(screen *Screen) {
		screen.servers = keys

		if gateway != "" {
			screen.address = strings.TrimSuffix(gateway, "/") + "/mcp/"
		}
	}
}

// WithMetrics counts findings.
func WithMetrics(metrics *metric.Request) Option {
	return func(screen *Screen) { screen.metrics = metrics }
}

// WithLogger logs problems with policies.
func WithLogger(logger *otelzap.Logger) Option {
	return func(screen *Screen) { screen.logger = logger }
}

// New returns a screen. The function returns the groups of a model.
func New(engine *policy.Engine, scanner *secret.Scanner, groups func(model string) []string, options ...Option) *Screen {
	screen := &Screen{engine: engine, scanner: scanner, groups: groups, metrics: metric.Discard(), logger: otelzap.New(zap.NewNop())}
	for _, option := range options {
		option(screen)
	}

	return screen
}

// Report sends differences between the policies and a candidate for them to
// the function, as long as comparing returns true. The summary is empty if
// both agree.
func (screen *Screen) Report(comparing func() bool, report func(requestID, summary string)) {
	screen.comparing, screen.report = comparing, report
}

// Try evaluates other policies as well, without carrying out what they
// decide. Nil ends it.
func (screen *Screen) Try(candidate *policy.Set) {
	screen.candidate.Store(candidate)
}

// policies returns the policies of a request, or the current ones when
// the request brings none.
func (screen *Screen) policies(decided *policy.Set) *policy.Set {
	if decided != nil {
		return decided
	}

	return screen.engine.Current()
}

// Check implements endpoint.Rules.
func (screen *Screen) Check(ctx context.Context, facts endpoint.Facts) ([]state.Finding, humane.Error, humane.Error) {
	input := policy.RequestInput{
		User: policy.UserOf(facts.Principal), Client: clientOf(facts.Client), Setup: policy.Setup{Tool: facts.Client.SetupTool, Version: facts.Client.SetupVersion},
		Model:   policy.Model{Name: facts.Model, Requested: facts.RequestedModel, Groups: facts.ModelGroups},
		Request: policy.Request{Format: facts.Format, Models: facts.Models, Headers: policy.Headers(facts.Header)},
		MCP:     screen.mcpOf(facts.MCP),
	}
	verdict, evaluateErr := screen.policies(facts.Policies).Request(ctx, input)

	if candidate := screen.candidate.Load(); candidate != nil && screen.report != nil && screen.comparing() {
		screen.report(facts.RequestID, compare(ctx, candidate, input, verdict, evaluateErr))
	}

	switch {
	case evaluateErr != nil:
		return nil, nil, evaluateErr
	case verdict.Decision == policy.DecisionAllow:
		return nil, nil, nil
	}

	findings := []state.Finding{{Decision: string(verdict.Decision), Reason: verdict.Reason, Rule: verdict.Rule}}
	if !verdict.Refuses() {
		return findings, nil, nil
	}

	message := verdict.Message
	if message == "" {
		message = "A rule of your organization doesn't allow this request."
	}

	return findings, humane.New(message, fmt.Sprintf("The rule's reason is %q.", verdict.Reason)), nil
}

// compare describes what the candidate would do differently.
func compare(ctx context.Context, candidate *policy.Set, input policy.RequestInput, live policy.Verdict, liveErr humane.Error) string {
	describe := func(verdict policy.Verdict, evaluateErr humane.Error) string {
		if evaluateErr != nil {
			return "error"
		}

		return strings.TrimSpace(string(verdict.Decision) + " " + verdict.Reason)
	}

	verdict, evaluateErr := candidate.Request(ctx, input)
	before, after := describe(live, liveErr), describe(verdict, evaluateErr)

	if before == after {
		return ""
	}

	return strings.TrimSpace(before + " -> " + after + " " + verdict.Rule)
}

// Inspect implements execute.Inspector. It never fails open when the policy
// is enforced: without an answer about a secret, the secret stays here.
func (screen *Screen) Inspect(ctx context.Context, job *execute.Job) execute.Inspection {
	body := job.Request.Body.Source()
	result := screen.scanner.Scan(body)
	inspection := execute.Inspection{}

	if result.Incomplete {
		inspection.Findings = append(inspection.Findings, state.Finding{Decision: "flag", Reason: "scan_incomplete"})
	}

	var redact []secret.Finding

	decided := map[string]policy.Verdict{}

	for _, found := range result.Findings {
		verdict, known := decided[found.Fingerprint+found.Location.Field]
		if !known {
			verdict = screen.decide(ctx, job, found)
			decided[found.Fingerprint+found.Location.Field] = verdict
			inspection.Findings = append(inspection.Findings, state.Finding{
				Decision: string(verdict.Decision), Reason: verdict.Reason, Rule: verdict.Rule, Detector: found.Detector,
			})
		}

		if !screen.enforce {
			continue
		}

		if verdict.Refuses() {
			inspection.Blocked = blocked(found, verdict)

			return inspection
		}

		if verdict.Decision == policy.DecisionRedact {
			redact = append(redact, found)
		}
	}

	if len(redact) > 0 {
		inspection.Body = screen.scanner.Redact(body, redact)
	}

	return inspection
}

func (screen *Screen) decide(ctx context.Context, job *execute.Job, found secret.Finding) policy.Verdict {
	verdict, evaluateErr := screen.policies(job.Policies).Secret(ctx, policy.SecretInput{
		User: policy.UserOf(job.Principal), Client: clientOf(job.Client),
		Model:   policy.Model{Name: job.Decision.Model, Requested: job.Request.Model, Groups: screen.groups(job.Decision.Model)},
		Finding: policy.Finding{Detector: found.Detector, Fingerprint: found.Fingerprint, Field: found.Location.Field},
	})
	if evaluateErr != nil {
		screen.metrics.PolicyError(ctx)
		screen.logger.Ctx(ctx).Error("the policy about secrets failed", zap.String("request_id", job.RequestID), zap.Error(evaluateErr))

		return policy.Verdict{Decision: policy.DecisionBlock, Reason: policy.ReasonFailed, Message: "The gateway could not check a secret in your prompt."}
	}

	return verdict
}

func blocked(found secret.Finding, verdict policy.Verdict) humane.Error {
	message := verdict.Message
	if message == "" {
		message = "Your prompt contains a secret."
	}

	return humane.New(message, fmt.Sprintf("The gateway found something that looks like %q in `%s`. Your prompt was not sent.", found.Detector, found.Location.Field))
}

const (
	// setupName is the entry for all servers of the gateway at once, and
	// setupPrefix is in front of the entry for one of them.
	setupName   = "aigw"
	setupPrefix = setupName + "-"
)

// mcpOf sorts the MCP servers of a request into those that go through
// the gateway and those that don't.
func (screen *Screen) mcpOf(found []scan.MCPServer) policy.MCP {
	if len(found) == 0 {
		return policy.MCP{}
	}

	result := policy.MCP{Servers: make([]string, 0, len(found))}

	for _, server := range found {
		name := server.Name
		if name == "" {
			name = server.URL
		}

		if !slices.Contains(result.Servers, name) {
			result.Servers = append(result.Servers, name)
		}

		if !screen.approved(server) && !slices.Contains(result.Unapproved, name) {
			result.Unapproved = append(result.Unapproved, name)
		}
	}

	return result
}

// approved reports whether a server goes through the gateway. One the
// provider connects to does if its address is the gateway's for a server
// that exists. Its name doesn't count then: the address is where the
// calls go.
func (screen *Screen) approved(server scan.MCPServer) bool {
	if server.Remote && server.URL == "" {
		// A connector of the provider's own: the calls don't go
		// through the gateway, whatever the request calls it.
		return false
	}

	if server.URL == "" {
		// `aigw setup` names a server's entry `aigw-<key>`, and the
		// entry for all servers at once is `aigw`.
		key := strings.TrimPrefix(server.Name, setupPrefix)

		return server.Name == setupName || slices.Contains(screen.servers, key)
	}

	// All servers at once, at the combined address.
	if screen.address != "" && strings.TrimSuffix(server.URL, "/")+"/" == screen.address {
		return true
	}

	key, atGateway := strings.CutPrefix(strings.TrimSuffix(server.URL, "/"), screen.address)

	return atGateway && screen.address != "" && slices.Contains(screen.servers, key)
}

func clientOf(info client.Info) policy.Client {
	return policy.Client{Name: info.Name, Version: info.Version, Entrypoint: info.Entrypoint}
}
