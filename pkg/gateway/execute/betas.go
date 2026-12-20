package execute

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

const (
	// betaHeader is how a client of Anthropic's API asks for features that
	// are in beta: a list with commas, in one header or several.
	betaHeader = "Anthropic-Beta"

	// betaField is where Bedrock's runtime endpoint reads the same list,
	// as strings in the body.
	// https://docs.aws.amazon.com/bedrock/latest/userguide/model-parameters-anthropic-claude-messages-request-response.html
	betaField = "anthropic_beta"

	// clientBetaField is where some clients put the list, because their
	// SDK has a parameter of that name. Anthropic's API has no such field
	// in the body: the SDK moves it to the header.
	clientBetaField = "betas"

	// droppedBetaHeader is what the event says when the betas of a client
	// went nowhere, because the request was translated.
	droppedBetaHeader = "header.anthropic-beta"
)

// notOnBedrock are the starts of the betas for what Bedrock doesn't have:
// files, tools that run at Anthropic, skills, the MCP connector and the
// fallback at the provider. Agents send their betas with every request,
// whichever model it is for, so these are left out there instead of sent.
// The features are from Anthropic's page on Bedrock, which was read. The
// names of their betas were written from memory.
// https://platform.claude.com/docs/en/build-with-claude/claude-on-amazon-bedrock
func notOnBedrock() []string {
	return []string{"files-api-", "code-execution-", "web-fetch-", "web-search-", "mcp-client-", "skills-", "server-side-fallback-"}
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
	run.betas, run.setsBetas = nil, false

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
	case len(asked) > 0:
		// Another format has other features, and none of these names.
		run.event.Dropped = append(run.event.Dropped, droppedBetaHeader)
		run.setsBetas = true
	}

	if candidate.Format != protocol.FormatMessages {
		return nil
	}

	if run.dropsBound {
		wanted = append(wanted, bindingBeta)
	}

	wanted = unique(wanted)

	if !candidate.Target.BetasInBody {
		// The provider reads the header. It only has to be written anew
		// when it differs from what the client sent.
		if !slices.Equal(wanted, asked) {
			run.betas, run.setsBetas = wanted, true
		}

		return changes
	}

	run.setsBetas = len(asked) > 0

	kept := unique(append(texts(object.Get(betaField)), run.available(wanted)...))
	if len(kept) == 0 || slices.Equal(kept, texts(object.Get(betaField))) {
		return changes
	}

	// Names of betas are plain words, and anything else is still JSON.
	raw, _ := json.Marshal(kept) //nolint:errchkjson // Strings always encode.

	return append(changes, scan.Change{Name: betaField, Raw: string(raw)})
}

// available leaves out the betas of what Bedrock doesn't have, and says
// so in the event.
func (run *run) available(wanted []string) []string {
	kept := make([]string, 0, len(wanted))

	for _, name := range wanted {
		if slices.ContainsFunc(notOnBedrock(), func(start string) bool { return strings.HasPrefix(name, start) }) {
			run.event.Dropped = append(run.event.Dropped, "anthropic-beta."+name)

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
