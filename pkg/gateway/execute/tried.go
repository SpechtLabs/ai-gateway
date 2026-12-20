package execute

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// maxMessage is how much of a provider's words is kept.
const maxMessage = 200

// note adds a call to a provider to the event.
func (run *run) note(candidate decide.Candidate, result outcome, took time.Duration) {
	if len(run.event.Tried) >= state.MaxTried {
		return
	}

	status := result.status
	if result.response != nil {
		status = result.response.Status
	}

	run.event.Tried = append(run.event.Tried, state.Attempt{
		Upstream: candidate.Target.Upstream, Kind: result.kind, Status: status, Millis: took.Milliseconds(),
	})
}

// retag changes how the last call counts: as broken off when the answer
// failed after it began, and as no failure when the client left during it.
func (run *run) retag(kind state.FailureKind) {
	if last := len(run.event.Tried) - 1; last >= 0 && last == run.event.Attempts-1 {
		run.event.Tried[last].Kind = kind
	}
}

// sideOf says whose a failed request is, from the status the client got and
// the short code of the event. The codes are `budget`, `refused_<status>`
// when the gateway says no itself, `upstream_<status>` when it passes on a
// provider's own error, `upstream_<kind>` when no provider answered, and
// `upstream_stream_<what>` when an answer failed after it began.
func sideOf(status int, code string) state.Side {
	if status < http.StatusBadRequest {
		return ""
	}

	if code == "budget" {
		return state.SideRule
	}

	if rest, passed := strings.CutPrefix(code, upstreamCode); passed {
		return upstreamSide(rest)
	}

	switch {
	case status >= http.StatusInternalServerError:
		return state.SideGateway
	case status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusTooManyRequests:
		return state.SideRule
	default:
		// A request nobody can answer, or a client that hung up.
		return state.SideRequest
	}
}

// upstreamSide reads the rest of a code that starts with `upstream_`.
func upstreamSide(rest string) state.Side {
	if rest == string(state.FailureAuth) {
		// The provider holds the gateway's login, not the person's.
		return state.SideGateway
	}

	passed, parseErr := strconv.Atoi(rest)
	if parseErr != nil {
		return state.SideProvider
	}

	if hidden(passed) {
		return state.SideGateway
	}

	if passed == http.StatusRequestTimeout || passed == http.StatusTooManyRequests || passed >= http.StatusInternalServerError {
		return state.SideProvider
	}

	return state.SideRequest
}

// Long runs of letters and digits are keys, tokens and IDs of accounts.
var (
	secretLike = regexp.MustCompile(`[A-Za-z0-9+/_=.:-]*(?:[A-Za-z0-9+/_=-]{20,}|[0-9]{8,})[A-Za-z0-9+/_=.:-]*`)
	spaces     = regexp.MustCompile(`\s+`)
)

// said returns what a provider said about a failure that is its own or the
// gateway's: too busy, an error inside it, a refused login. It is only used
// for those. The message of a refused request can repeat parts of the
// prompt, and must never get here.
func said(failed outcome) string {
	if !gjson.ValidBytes(failed.body) {
		return ""
	}

	body := gjson.ParseBytes(failed.body)
	for _, path := range []string{"error.message", "message", "Message", "error.type", "error"} {
		if found := body.Get(path); found.Type == gjson.String && found.Str != "" {
			return shorten(found.Str)
		}
	}

	return ""
}

func shorten(text string) string {
	text = strings.TrimSpace(spaces.ReplaceAllString(secretLike.ReplaceAllString(text, "…"), " "))
	if len(text) <= maxMessage {
		return text
	}

	cut := maxMessage
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}

	return strings.TrimSpace(text[:cut]) + "…"
}
