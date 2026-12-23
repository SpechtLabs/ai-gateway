package anthropic

import (
	"cmp"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

// tooLong starts the message for a conversation that doesn't fit the model.
// Anthropic asks clients not to rely on it, but there is no error code for
// this case, and clients shorten the conversation only if they learn of it.
const tooLong = "prompt is too long"

// errorKinds are Anthropic's names for errors.
var errorKinds = map[string]ir.FailureKind{
	"invalid_request_error": ir.FailureRequest,
	"authentication_error":  ir.FailureLogin,
	"billing_error":         ir.FailureQuota,
	"permission_error":      ir.FailurePermission,
	"not_found_error":       ir.FailureNotFound,
	"request_too_large":     ir.FailureTooLarge,
	"rate_limit_error":      ir.FailureRate,
	"timeout_error":         ir.FailureTimeout,
	"overloaded_error":      ir.FailureOverloaded,
	"api_error":             ir.FailureServer,
}

// DecodeError reads an error body of Claude. It also understands the bare
// message that Bedrock sends.
func DecodeError(body []byte, status int) ir.Failure {
	parsed := gjson.ParseBytes(body)
	if problem := parsed.Get("error"); problem.IsObject() {
		return failureOf(problem, status)
	}

	return failureOf(parsed, status)
}

func failureOf(problem gjson.Result, status int) ir.Failure {
	kind, known := errorKinds[problem.Get("type").String()]
	if !known {
		kind = ir.KindOfStatus(status)
	}

	// AWS spells the field with a capital in some of its errors.
	message := cmp.Or(problem.Get("message").String(), problem.Get("Message").String())
	if kind == ir.FailureRequest && strings.Contains(strings.ToLower(message), tooLong) {
		kind = ir.FailureContext
	}

	return ir.Failure{Kind: kind, Message: message}
}

// EncodeError writes an error body for a Messages client.
func EncodeError(failure ir.Failure) []byte {
	name := "invalid_request_error"

	for candidate, kind := range errorKinds {
		if kind == failure.Kind {
			name = candidate
		}
	}

	message := failure.Text()
	if failure.Kind == ir.FailureContext && !strings.Contains(strings.ToLower(message), tooLong) {
		message = tooLong + ": " + message
	}

	writer := wire.NewWriter(len(message) + 128)
	writer.Object()
	writer.Text("type", "error")
	writer.Key("error")
	writer.Object()
	writer.Text("type", name)
	writer.Text("message", message)
	writer.EndObject()
	writer.EndObject()

	return writer.Bytes()
}
