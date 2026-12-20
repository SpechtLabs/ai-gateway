package adminapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

const (
	// maxBody bounds the body of a change.
	maxBody = 64 << 10

	// maxPolicyBody has room for 8 MiB of policies in base64.
	maxPolicyBody = 12 << 20

	// maxReason bounds texts admins write.
	maxReason = 1000

	// linesType is one JSON object per line.
	linesType = "application/x-ndjson"
)

// problem is embedded under another name, because a field called Error would
// hide the method.
type problem = humane.Error

// statusError is an error with the status to answer with.
type statusError struct {
	problem

	status int

	// code names the problem for programs, where there is a name for it.
	code string
}

// Unwrap returns the error behind the status.
func (known *statusError) Unwrap() error { //nolint:golint-sl,nolintlint // The errors package needs this signature.
	return known.problem
}

func refusal(status int, cause humane.Error) humane.Error {
	return &statusError{problem: cause, status: status}
}

func badRequest(message string, advice ...string) humane.Error {
	return refusal(http.StatusBadRequest, humane.New(message, advice...))
}

// statusOf returns the status of an error. What isn't the caller's fault is
// a part of the gateway that is away.
func statusOf(cause humane.Error) int {
	if known, isKnown := errors.AsType[*statusError](cause); isKnown {
		return known.status
	}

	if _, isMissing := errors.AsType[*store.NotFoundError](cause); isMissing {
		return http.StatusNotFound
	}

	if _, isInvalid := errors.AsType[*store.InvalidError](cause); isInvalid {
		return http.StatusBadRequest
	}

	return http.StatusServiceUnavailable
}

func setHeaders(header http.Header) {
	header.Set("Cache-Control", "no-store")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "same-origin")
	header.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
}

// refuse writes an error. The caller reads the message and the advice, and
// only the log has the cause.
func (handler *Handler) refuse(writer http.ResponseWriter, request *http.Request, cause humane.Error) {
	status := statusOf(cause)
	if status >= http.StatusInternalServerError {
		handler.logger.Ctx(request.Context()).Error("the admin API failed", zap.String("method", request.Method), zap.String("route", request.Pattern),
			zap.Int("status", status), zap.String("problem", cause.Error()), zap.NamedError("cause", rootOf(cause)))
	}

	answer := v1alpha1.Error{Message: cause.Error(), Advice: append([]string{}, cause.Advice()...)}
	if known, isKnown := errors.AsType[*statusError](cause); isKnown {
		answer.Code = known.code
	}

	handler.write(writer, request, status, answer)
}

// rootOf returns the innermost cause, which says what really happened.
func rootOf(cause error) error {
	for {
		next := errors.Unwrap(cause)
		if next == nil {
			return cause
		}

		cause = next
	}
}

// answer writes what a route returned. Lists of usage can be sent as one
// line per item.
func (handler *Handler) answer(writer http.ResponseWriter, request *http.Request, answer any) {
	if answer == nil {
		setHeaders(writer.Header())
		writer.WriteHeader(http.StatusNoContent)

		return
	}

	if strings.Contains(request.Header.Get("Accept"), linesType) {
		switch list := answer.(type) {
		case v1alpha1.UsageEventList:
			writeLines(writer, len(list.Items), func(index int) any { return list.Items[index] })

			return
		case v1alpha1.UsageSummary:
			writeLines(writer, len(list.Items), func(index int) any { return list.Items[index] })

			return
		}
	}

	handler.write(writer, request, http.StatusOK, answer)
}

func (handler *Handler) write(writer http.ResponseWriter, request *http.Request, status int, answer any) {
	encoded, encodeErr := json.Marshal(answer)
	if encodeErr != nil {
		handler.logger.Ctx(request.Context()).Error("an answer can't be encoded", zap.Error(encodeErr))

		status, encoded = http.StatusInternalServerError, []byte(`{"message":"The answer can't be encoded.","advice":["This is a bug. Please report it."]}`)
	}

	setHeaders(writer.Header())
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)

	_, _ = writer.Write(encoded) // The caller may be gone.
}

func writeLines(writer http.ResponseWriter, count int, item func(index int) any) {
	setHeaders(writer.Header())
	writer.Header().Set("Content-Type", linesType)
	writer.Header().Set("Vary", "Accept")
	writer.WriteHeader(http.StatusOK)

	encoder := json.NewEncoder(writer)
	for index := range count {
		if encodeErr := encoder.Encode(item(index)); encodeErr != nil {
			return // The caller is gone.
		}
	}
}

// decode reads the body of a change.
func decode(request call, into any) humane.Error {
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()

	if decodeErr := decoder.Decode(into); decodeErr != nil {
		if tooLarge, isTooLarge := errors.AsType[*http.MaxBytesError](decodeErr); isTooLarge {
			return badRequest("The body is too large.", fmt.Sprintf("Send at most %d KiB.", tooLarge.Limit>>10))
		}

		return refusal(http.StatusBadRequest, humane.Wrap(decodeErr, "The body isn't what this endpoint expects.", "Compare it with the OpenAPI document."))
	}

	if _, extraErr := decoder.Token(); !errors.Is(extraErr, io.EOF) {
		return badRequest("The body holds more than one JSON value.", "Send one object.")
	}

	return nil
}

// required checks a text somebody wrote.
func required(name, value string) (string, humane.Error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", badRequest(fmt.Sprintf("The field %q is missing.", name), "Fill it in and send the request again.")
	}

	if len(value) > maxReason || strings.Contains(value, "\x00") {
		return "", badRequest(fmt.Sprintf("The field %q isn't valid.", name), fmt.Sprintf("Use at most %d characters.", maxReason))
	}

	return value, nil
}
