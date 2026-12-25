package execute

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/fallback"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// betaHeader is how a client of Anthropic's API asks for features that
	// are in beta: a list with commas, in one header or several.
	betaHeader = "Anthropic-Beta"

	// betaField is where Bedrock's runtime endpoint reads the same list,
	// as strings in the body. Anthropic's page on beta headers says that
	// InvokeModel "reads them from the request body, not from a header",
	// and that the mantle endpoint takes the header.
	// https://platform.claude.com/docs/en/api/beta-headers
	// https://docs.aws.amazon.com/bedrock/latest/userguide/model-parameters-anthropic-claude-messages-request-response.html
	betaField = "anthropic_beta"

	// clientBetaField is where some clients put the list, because their
	// SDK has a parameter of that name. Anthropic's API has no such field
	// in the body: the SDK moves it to the header.
	clientBetaField = "betas"

	// advisorBeta goes with the advisor tool.
	advisorBeta = "advisor-tool-2026-03-01"

	// fallbackField names the models to try after a refusal.
	fallbackField = fallback.Field

	// droppedBetaHeader is what the event says when the betas of a client
	// went nowhere, because the request was translated.
	droppedBetaHeader = "header.anthropic-beta"
)

// fallbackBetas ask for the fallback at the provider, which goes with the
// field `fallbacks` of the body.
// https://platform.claude.com/docs/en/build-with-claude/refusals-and-fallback
func fallbackBetas() []string {
	return []string{"server-side-fallback-2026-07-01", "server-side-fallback-2026-06-01"}
}

// notOnBedrock are the betas for what Bedrock's runtime endpoint doesn't
// have. Agents send their betas with every request, whichever model it is
// for, so these are left out there instead of sent.
//
// Both halves of each entry were read on 2026-12-20. That the feature is
// missing is from the list "Features not supported" on Anthropic's page
// about Bedrock, and the value is from the feature's own page: the Files
// API, code execution, the MCP connector, Agent Skills and the advisor
// tool. Web search, web fetch and programmatic tool calling are on the same
// list, but their pages name no beta. Only these exact values are left out:
// a later date of the same beta is a name nobody has read anywhere, and it
// goes to Bedrock like every other unknown one. Neither AWS nor Anthropic
// documents what Bedrock answers to those.
// https://platform.claude.com/docs/en/build-with-claude/claude-on-amazon-bedrock
// https://platform.claude.com/docs/en/build-with-claude/files
// https://platform.claude.com/docs/en/agents-and-tools/tool-use/code-execution-tool
// https://platform.claude.com/docs/en/agents-and-tools/mcp-connector
// https://platform.claude.com/docs/en/build-with-claude/skills-guide
// https://platform.claude.com/docs/en/agents-and-tools/tool-use/advisor-tool
//
// The last three are on no list. Bedrock's runtime endpoint was seen to
// refuse them, read on 2026-12-21.
// https://github.com/Agenta-AI/agenta/pull/8777
func notOnBedrock() []string {
	return []string{
		"files-api-2025-04-14", "code-execution-2025-05-22",
		"mcp-client-2026-11-21", "mcp-client-2026-09-15", "mcp-client-2025-11-20", "mcp-client-2025-04-04",
		"skills-2025-10-02", advisorBeta,
		"prompt-caching-scope-2026-01-05", "message-threads-2026-08-12", "oauth-2025-04-20",
	}
}

// missing reports whether the upstream is known not to have a beta.
func missing(candidate decide.Candidate, name string) bool {
	return (candidate.Target.BetasInBody && slices.Contains(notOnBedrock(), name)) || (candidate.Target.NoAdvisor && name == advisorBeta)
}

// betas sends the betas a client asked for the way the upstream reads
// them. It returns the changes to the body, and notes in the run what the
// header has to say.
//
// In the body of a request to Bedrock this is the one place where a request
// in its own format gets a field it didn't have. The field is added at the
// end, the same list gives the same bytes, and a client that sends no beta
// gets no field.
func betas(run *run, candidate decide.Candidate, object scan.Object, translated bool) []scan.Change {
	run.betas, run.setsBetas, run.job.FallbackLeft = nil, false, false

	asked := listed(run.job.Header.Values(betaHeader))
	native := candidate.Format == protocol.FormatMessages && !translated

	var (
		wanted  []string
		changes []scan.Change
	)

	switch {
	case native:
		wanted = asked

		if inBody := object.Get(clientBetaField); inBody.Exists() {
			wanted = append(wanted, texts(inBody)...)
			changes = append(changes, scan.Change{Name: clientBetaField})
		}

		// An upstream without the fallback doesn't know the field, and
		// Bedrock refuses its beta. The list isn't lost: whoever runs the
		// job asks the models on it.
		if _, planned := fallback.Read(object); planned && candidate.Target.NoFallback {
			changes = append(changes, scan.Change{Name: fallbackField})
			run.job.FallbackLeft = true
		}
	case len(asked) > 0:
		// Another format has other features, and none of these names.
		run.drop(droppedBetaHeader)
		run.setsBetas = true
	}

	if candidate.Format != protocol.FormatMessages {
		return nil
	}

	if run.dropsBound {
		wanted = append(wanted, bindingBeta)
	}

	wanted = unique(wanted)

	wanted = run.available(candidate, wanted)

	if !candidate.Target.BetasInBody {
		// The provider reads the header. It only has to be written anew
		// when it differs from what the client sent.
		if !slices.Equal(wanted, asked) {
			run.betas, run.setsBetas = wanted, true
		}

		return changes
	}

	run.setsBetas = len(asked) > 0

	kept := unique(append(texts(object.Get(betaField)), wanted...))
	if len(kept) == 0 || slices.Equal(kept, texts(object.Get(betaField))) {
		return changes
	}

	// Names of betas are plain words, and anything else is still JSON.
	raw, _ := json.Marshal(kept) //nolint:errchkjson // Strings always encode.

	run.tracing.changed(state.Reason{Code: state.ReasonBetasMoved, Name: strings.Join(kept, ", ")})

	return append(changes, scan.Change{Name: betaField, Raw: string(raw)})
}

// available leaves out the betas of what the upstream doesn't have, and says
// so in the event. After a refusal only the proven ones stay.
//
// The fallback at the provider is one of those features: only Anthropic's
// own API has it, and agents send its beta by default.
func (run *run) available(candidate decide.Candidate, wanted []string) []string {
	kept := make([]string, 0, len(wanted))

	for _, name := range wanted {
		unused := candidate.Target.NoFallback && slices.Contains(fallbackBetas(), name)

		if unused || missing(candidate, name) || (run.plain && !slices.Contains(provenBetas(), name)) {
			run.drop(betaPrefix + name)

			continue
		}

		kept = append(kept, name)
	}

	return kept
}

// header returns the client's headers for the provider.
func (run *run) header() http.Header {
	if !run.setsBetas {
		return run.job.Header
	}

	header := run.job.Header.Clone()
	header.Del(betaHeader)

	if len(run.betas) > 0 {
		header.Set(betaHeader, strings.Join(run.betas, ","))
	}

	return header
}

// maxBeta bounds the name of a beta, which goes into the event when it is
// left out.
const maxBeta = 64

// listed splits the values of a header into the names in them.
func listed(values []string) []string {
	var names []string

	for _, value := range values {
		for name := range strings.SplitSeq(value, ",") {
			if name = strings.TrimSpace(name); name != "" && len(name) <= maxBeta {
				names = append(names, name)
			}
		}
	}

	return unique(names)
}

// texts returns the strings of a JSON list.
func texts(list gjson.Result) []string {
	var found []string

	for _, entry := range list.Array() {
		if entry.Type == gjson.String && entry.Str != "" && len(entry.Str) <= maxBeta {
			found = append(found, entry.Str)
		}
	}

	return found
}

// unique returns the names without repeats, in their order.
func unique(names []string) []string {
	var kept []string

	for _, name := range names {
		if !slices.Contains(kept, name) {
			kept = append(kept, name)
		}
	}

	return kept
}
