package execute

import (
	"bytes"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// A status alone doesn't say what a provider's error is about. Bedrock
// answers 424 when the model failed, Foundry a 400 when the deployment
// doesn't take the API it was asked through, and both name the error in a
// header or in the body. Classifying by the status only would end such a
// request with the provider's words about the gateway's own setup, where
// another upstream would have answered.

const (
	// awsErrorHeader names the exception on every error of an AWS API. A
	// colon and an address can follow the name.
	// https://docs.aws.amazon.com/bedrock/latest/userguide/troubleshooting-api-error-codes.html
	awsErrorHeader = "X-Amzn-Errortype"

	// maxHint bounds how much of an error is searched for what it is about.
	maxHint = 4 << 10
)

// kinds maps the names providers give their errors, in lower case, to what
// the gateway does about them. Only names are here that a status doesn't
// already settle everywhere.
func kinds() map[string]state.FailureKind {
	return map[string]state.FailureKind{
		// Amazon Bedrock.
		"throttlingexception":           state.FailureRateLimit,
		"toomanyrequestsexception":      state.FailureRateLimit,
		"servicequotaexceededexception": state.FailureRateLimit,
		// The model is being loaded. No quota is used up, so it doesn't
		// count as a rate limit, which would lower the upstream's quota.
		"modelnotreadyexception":              state.FailureServer,
		"modeltimeoutexception":               state.FailureTimeout,
		"modelerrorexception":                 state.FailureServer,
		"modelstreamerrorexception":           state.FailureServer,
		"serviceunavailableexception":         state.FailureServer,
		"internalserverexception":             state.FailureServer,
		"internalfailure":                     state.FailureServer,
		"accessdeniedexception":               state.FailureAuth,
		"resourcenotfoundexception":           state.FailureAuth,
		"unrecognizedclientexception":         state.FailureAuth,
		"expiredtokenexception":               state.FailureAuth,
		"invalidsignatureexception":           state.FailureAuth,
		"missingauthenticationtokenexception": state.FailureAuth,
		"requestexpired":                      state.FailureAuth,
		"incompletesignature":                 state.FailureAuth,
		"notauthorized":                       state.FailureAuth,

		// Anthropic's API, also inside a stream.
		"rate_limit_error":     state.FailureRateLimit,
		"overloaded_error":     state.FailureServer,
		"api_error":            state.FailureServer,
		"timeout_error":        state.FailureTimeout,
		"authentication_error": state.FailureAuth,
		"permission_error":     state.FailureAuth,
		"billing_error":        state.FailureAuth,

		// OpenAI's API and Microsoft Foundry.
		"rate_limit_exceeded": state.FailureRateLimit,
		"ratelimitreached":    state.FailureRateLimit,
		"toomanyrequests":     state.FailureRateLimit,
		"insufficient_quota":  state.FailureRateLimit,
		// Foundry's names inside a stream.
		// https://learn.microsoft.com/en-us/azure/foundry/openai/how-to/responses
		"too_many_requests":     state.FailureRateLimit,
		"no_capacity":           state.FailureRateLimit,
		"forbidden":             state.FailureAuth,
		"server_error":          state.FailureServer,
		"server_is_overloaded":  state.FailureServer,
		"service_unavailable":   state.FailureServer,
		"serviceunavailable":    state.FailureServer,
		"internalservererror":   state.FailureServer,
		"timeout":               state.FailureTimeout,
		"deploymentnotfound":    state.FailureAuth,
		"model_not_found":       state.FailureAuth,
		"operationnotsupported": state.FailureAuth,
		"invalid_api_key":       state.FailureAuth,
		"permissiondenied":      state.FailureAuth,
	}
}

// misconfigured are the ways providers say, with a status that blames the
// request, that the upstream is set up wrongly. All words of an entry have
// to be in the error. The client can do nothing about any of them.
func misconfigured() [][]string {
	return [][]string{
		// Bedrock, for an ID that needs an inference profile.
		{"on-demand throughput", "supported"},
		{"model identifier is invalid"},
		// Bedrock, for a model behind the other prefix of the path.
		// https://docs.aws.amazon.com/bedrock/latest/userguide/inference-responses-api.html
		{"supported on this route"},
		{"inference profile", "not found"},
		// Foundry, for a deployment behind the wrong API.
		{"operation does not work with the specified model"},
		{"deployment", "does not exist"},
		// Foundry, for a deployment without the Responses API.
		// https://learn.microsoft.com/en-us/azure/foundry/foundry-models/concepts/endpoints
		{"model not supported"},
	}
}

// kindOf classifies an answer with an error status. Without a kind the
// request itself is at fault, and other upstreams would refuse it too.
func kindOf(status int, header http.Header, body []byte) state.FailureKind {
	// AWS's name says more than its status: a model that is still being
	// loaded answers 429 like a used-up quota.
	if kind, found := kinds()[awsName(header)]; found {
		return kind
	}

	switch {
	case status == http.StatusTooManyRequests:
		return state.FailureRateLimit
	case status == http.StatusRequestTimeout:
		return state.FailureTimeout
	case status >= http.StatusInternalServerError:
		return state.FailureServer
	case hidden(status):
		return state.FailureAuth
	// The model failed behind the provider, or the provider asks for the
	// same request again. The vendors' own SDKs retry a 409.
	case status == http.StatusFailedDependency, status == http.StatusConflict, status == http.StatusTooEarly:
		return state.FailureServer
	}

	hint := body[:min(len(body), maxHint)]

	for _, path := range []string{"error.type", "error.code", "type", "code", "__type"} {
		if kind, found := kinds()[strings.ToLower(gjson.GetBytes(hint, path).String())]; found {
			return kind
		}
	}

	plain := bytes.ToLower(hint)

	for _, words := range misconfigured() {
		if !slices.ContainsFunc(words, func(word string) bool { return !bytes.Contains(plain, []byte(word)) }) {
			return state.FailureAuth
		}
	}

	return ""
}

// kindInStream classifies an error that a provider reports at the start
// of a stream, by the name the meter read. Without a kind the request is
// at fault, and the stream goes to the client as it is: another upstream
// would say the same.
func kindInStream(name string) state.FailureKind {
	name = strings.ToLower(name)
	if slices.Contains(requestFaults(), name) {
		return ""
	}

	if kind, found := kinds()[name]; found {
		return kind
	}

	return state.FailureServer
}

// requestFaults are the names of errors inside a stream that blame the
// request.
func requestFaults() []string {
	return []string{"user_error", "invalid_request_error", "invalid_prompt", "content_filter", "context_length_exceeded", "request_too_large"}
}

func awsName(header http.Header) string {
	name, _, _ := strings.Cut(header.Get(awsErrorHeader), ":")

	return strings.ToLower(strings.TrimSpace(name))
}

// retryHint returns how long the provider asks to wait. Foundry and OpenAI
// give milliseconds in a header of their own, and the standard header may
// hold seconds, also with a fraction, or a date.
// https://learn.microsoft.com/en-us/azure/foundry/openai/how-to/quota
// https://www.rfc-editor.org/rfc/rfc9110#field.retry-after
func retryHint(header http.Header, now time.Time) time.Duration {
	for _, name := range []string{"Retry-After-Ms", "X-Ms-Retry-After-Ms"} {
		if millis, parseErr := strconv.ParseFloat(strings.TrimSpace(header.Get(name)), 64); parseErr == nil && millis > 0 {
			return bounded(time.Duration(millis * float64(time.Millisecond)))
		}
	}

	value := strings.TrimSpace(header.Get("Retry-After"))
	if value == "" {
		return 0
	}

	if seconds, parseErr := strconv.ParseFloat(value, 64); parseErr == nil {
		return bounded(time.Duration(seconds * float64(time.Second)))
	}

	if when, parseErr := http.ParseTime(value); parseErr == nil {
		return bounded(when.Sub(now))
	}

	return 0
}

// maxHintedWait is the longest wait that is believed. A longer one is a
// mistake or a quota that is used up for the day, and both are passed on
// as this.
const maxHintedWait = 24 * time.Hour

func bounded(wait time.Duration) time.Duration {
	return min(max(wait, 0), maxHintedWait)
}
