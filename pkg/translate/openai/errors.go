// Package openai converts error bodies between the form that Responses and
// Chat Completions share and the internal representation.
package openai

import (
	"cmp"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

// label is how OpenAI names an error.
type label struct {
	kind string
	code string
}

const (
	invalidRequest = "invalid_request_error"
	serverError    = "server_error"
)

// labels have the codes that Codex reacts to: it shortens the conversation
// after context_length_exceeded, waits after rate_limit_exceeded and
// server_is_overloaded, and gives up after insufficient_quota.
var labels = map[ir.FailureKind]label{
	ir.FailureRequest:    {kind: invalidRequest},
	ir.FailureContext:    {kind: invalidRequest, code: "context_length_exceeded"},
	ir.FailureRate:       {kind: "rate_limit_error", code: "rate_limit_exceeded"},
	ir.FailureQuota:      {kind: "insufficient_quota", code: "insufficient_quota"},
	ir.FailureOverloaded: {kind: serverError, code: "server_is_overloaded"},
	ir.FailureLogin:      {kind: "authentication_error", code: "invalid_api_key"},
	ir.FailurePermission: {kind: "permission_error"},
	ir.FailureNotFound:   {kind: invalidRequest, code: "model_not_found"},
	ir.FailureTooLarge:   {kind: invalidRequest, code: "request_too_large"},
	ir.FailureTimeout:    {kind: serverError, code: "timeout"},
	ir.FailureServer:     {kind: serverError, code: serverError},
}

// codes are the codes and types of OpenAI that say more than the status.
var codes = map[string]ir.FailureKind{
	"context_length_exceeded":   ir.FailureContext,
	"rate_limit_exceeded":       ir.FailureRate,
	"rate_limit_error":          ir.FailureRate,
	"slow_down":                 ir.FailureRate,
	"insufficient_quota":        ir.FailureQuota,
	"credit_balance_exhausted":  ir.FailureQuota,
	"server_is_overloaded":      ir.FailureOverloaded,
	"invalid_api_key":           ir.FailureLogin,
	"authentication_error":      ir.FailureLogin,
	"permission_error":          ir.FailurePermission,
	"model_not_found":           ir.FailureNotFound,
	"invalid_prompt":            ir.FailureRequest,
	"invalid_encrypted_content": ir.FailureRequest,
	invalidRequest:              ir.FailureRequest,
}

// DecodeError reads an error body. It also understands a bare message.
func DecodeError(body []byte, status int) ir.Failure {
	parsed := gjson.ParseBytes(body)
	if problem := parsed.Get("error"); problem.IsObject() {
		return FailureOf(problem, status)
	}

	return FailureOf(parsed, status)
}

// FailureOf reads the error inside a body or an event.
func FailureOf(problem gjson.Result, status int) ir.Failure {
	// AWS spells the field with a capital in some of its errors.
	failure := ir.Failure{Kind: ir.KindOfStatus(status), Message: cmp.Or(problem.Get("message").String(), problem.Get("Message").String())}

	// The type `invalid_request_error` also comes with a 404 and a 413, where
	// the status says more.
	for _, field := range []string{"type", "code"} {
		kind, known := codes[problem.Get(field).String()]
		if known && (kind != ir.FailureRequest || failure.Kind == ir.FailureServer) {
			failure.Kind = kind
		}
	}

	return failure
}

// EncodeError writes an error body.
func EncodeError(failure ir.Failure) []byte {
	name := labels[failure.Kind]
	message := failure.Text()

	writer := wire.NewWriter(len(message) + 128)
	writer.Object()
	writer.Key("error")
	writer.Object()
	writer.Text("message", message)
	writer.Text("type", name.kind)
	writer.RawField("param", "null")

	if name.code != "" {
		writer.Text("code", name.code)
	} else {
		writer.RawField("code", "null")
	}

	writer.EndObject()
	writer.EndObject()

	return writer.Bytes()
}

// Code returns the code for the error of a failed response, which always has
// one.
func Code(failure ir.Failure) string {
	if code := labels[failure.Kind].code; code != "" {
		return code
	}

	if failure.Kind == ir.FailureRequest {
		return "invalid_prompt"
	}

	return serverError
}
