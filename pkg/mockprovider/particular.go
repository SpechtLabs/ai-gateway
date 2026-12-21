package mockprovider

import (
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"
)

// metadataValue is what Bedrock allows in the metadata of a request.
// https://docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_Converse.html
var metadataValue = regexp.MustCompile(`^[a-zA-Z0-9\s:_@$#=/+,-.]{0,256}$`)

// particular refuses what real providers refuse although the API of the
// model's vendor allows it. The words are theirs, seen on 2026-12-21.
//
//   - A provider whose name starts with "bedrock" wants plain text in the
//     metadata of the Messages API, and has no advisor.
//   - GPT knows Codex's collaboration tools and takes no other definition of
//     them, at every provider. Only the marker for encrypted messages is
//     compared here.
func particular(name, format string, body gjson.Result) *problem {
	switch {
	case format == "messages" && strings.HasPrefix(name, "bedrock"):
		return bedrockRefusal(body)
	case format == "responses" && known.IsGPT(body.Get("model").String()):
		return reservedRefusal(body)
	default:
		return nil
	}
}

func refusal(message string) *problem {
	return &problem{status: http.StatusBadRequest, code: "validation_error", message: message}
}

func bedrockRefusal(body gjson.Result) *problem {
	refused := false

	body.Get("metadata").ForEach(func(_, value gjson.Result) bool {
		refused = !metadataValue.MatchString(value.String())

		return !refused
	})

	if refused {
		return refusal("Request metadata contains a value that violates the regular expression. Check the documentation to ensure that they match the given expression.")
	}

	for _, tool := range body.Get("tools").Array() {
		if kind := tool.Get("type").String(); strings.HasPrefix(kind, "advisor_") {
			return refusal("tool type '" + kind + "' is not supported for this model")
		}
	}

	return nil
}

func reservedRefusal(body gjson.Result) *problem {
	for _, space := range body.Get(`tools.#(name=="collaboration")#.tools|@flatten`).Array() {
		tool := space.Get("name").String()
		if slices.Contains([]string{"spawn_agent", "send_message", "followup_task"}, tool) && !space.Get("parameters.properties.message.encrypted").Bool() {
			return refusal("Invalid Value: 'tools'. Function 'collaboration." + tool + "' is reserved for use by this model and must match the configured schema.")
		}
	}

	return nil
}
