package scim

import (
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
)

const (
	// DefaultTokenRequests is how many token requests of one source are
	// answered in a minute. An identity provider asks about once an hour.
	DefaultTokenRequests = 10

	// maxSources bounds what the limit remembers. Beyond it, a source that
	// isn't known yet is refused until the others' spans are over.
	maxSources = 4096

	// The actions of the audit log.
	actionIssue  = "scim.token.issue"
	actionRefuse = "scim.token.refuse"
	actionLimit  = "scim.token.limit"

	// anonymous is the actor of a token request that proved nothing.
	anonymous = "scim:anonymous"
)

// verdict is what the limit says to one request.
type verdict int

const (
	// within means that the request is answered as usual.
	within verdict = iota

	// over means that the source used up its span, and was told before.
	over

	// firstOver is over for the first time in this span.
	firstOver
)

// span counts the requests of one source since start.
type span struct {
	start           time.Time
	refused, issued int
	told            bool
}

// limiter counts token requests by source. A request that proves nothing
// and one that gets a token are counted apart, so that somebody without a
// valid signed token can't use up what the identity provider needs, even
// where a proxy makes both look like one source.
type limiter struct {
	most int
	per  time.Duration

	mutex sync.Mutex
	spans map[string]*span
}

func newLimiter(most int, per time.Duration) *limiter {
	return &limiter{most: max(most, 1), per: max(per, time.Second), spans: map[string]*span{}}
}

// current returns the span of a source, or nil if there is no room to
// remember another one.
func (limit *limiter) current(source string, now time.Time) *span {
	if known, found := limit.spans[source]; found && now.Sub(known.start) < limit.per {
		return known
	}

	if len(limit.spans) >= maxSources {
		for other, known := range limit.spans {
			if now.Sub(known.start) >= limit.per {
				delete(limit.spans, other)
			}
		}
	}

	if _, found := limit.spans[source]; !found && len(limit.spans) >= maxSources {
		return nil
	}

	limit.spans[source] = &span{start: now}

	return limit.spans[source]
}

// count adds a request to what a source did, and says whether that is still
// within the limit. It also returns how long the source has to wait.
func (limit *limiter) count(source string, issued bool, now time.Time) (verdict, time.Duration) {
	limit.mutex.Lock()
	defer limit.mutex.Unlock()

	known := limit.current(source, now)
	if known == nil {
		return over, limit.per
	}

	counter := &known.refused
	if issued {
		counter = &known.issued
	}

	*counter++

	wait := limit.per - now.Sub(known.start)

	switch {
	case *counter <= limit.most:
		return within, 0
	case known.told:
		return over, wait
	default:
		known.told = true

		return firstOver, wait
	}
}

// peer is the address a connection comes from, without the port.
func peer(request *http.Request) string {
	host, _, splitErr := net.SplitHostPort(request.RemoteAddr)
	if splitErr != nil {
		return request.RemoteAddr
	}

	return host
}

// forwardedHeader is where proxies write the addresses they saw.
const forwardedHeader = "X-Forwarded-For"

// Forwarded returns what names the sender of a request behind proxies that
// add this many addresses to the end of X-Forwarded-For: the first address
// they added, which is the one the outermost proxy saw. Everything in front
// of it came from the sender and is never read. With 0 the header is never
// read at all and the sender is the peer. A header with fewer addresses
// than that, or with something that is no address in that place, did not
// come through the proxies, and the sender is the peer then too.
func Forwarded(trusted int) func(request *http.Request) string {
	if trusted <= 0 {
		return peer
	}

	return func(request *http.Request) string {
		// Several lines of the header are one list.
		addresses := strings.Split(strings.Join(request.Header.Values(forwardedHeader), ","), ",")

		if len(addresses) < trusted {
			return peer(request)
		}

		sender, parseErr := netip.ParseAddr(strings.TrimSpace(addresses[len(addresses)-trusted]))
		if parseErr != nil {
			return peer(request)
		}

		return sender.Unmap().String()
	}
}

// token answers TokenPath. Every answer leaves an entry in the audit log,
// which names the source and the client and never the signed token. A
// source that keeps being refused gets one entry for the rest of its span,
// so that nobody can fill the log.
func (server *Server) token(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "no-store")

	if server.access.federation == nil {
		refuseToken(writer, denied(http.StatusNotFound, "invalid_request", "This gateway hands out no tokens. Set up `scim.federation` first."))

		return
	}

	source, now := printable(server.source(request)), server.clock()
	answer := server.access.exchange(writer, request)

	state, wait := server.attempts.count(source, answer.client != "", now)
	if state != within {
		server.limited(writer, request, source, answer, state == firstOver, wait)

		return
	}

	if answer.client == "" {
		server.record(request, v1alpha1.AuditEntry{At: now.UTC(), Actor: anonymous, Action: actionRefuse, Target: answer.clientID,
			Details: map[string]string{"source": source, "reason": answer.code, "problem": printable(answer.description)}})
		refuseToken(writer, answer)

		return
	}

	server.hand(writer, request, source, answer, now)
}

// hand gives a client its token. Without the entry in the audit log there
// is no token.
func (server *Server) hand(writer http.ResponseWriter, request *http.Request, source string, answer grant, now time.Time) {
	ctx := request.Context()

	token, issueErr := server.access.issue(ctx, answer.client)
	if issueErr != nil {
		server.logger.Ctx(ctx).Error("scim token not stored", zap.String("source", source), zap.Error(issueErr))
		refuseToken(writer, denied(http.StatusServiceUnavailable, "temporarily_unavailable", "The token could not be stored. Try again."))

		return
	}

	lifetime := server.access.federation.Lifetime

	recordErr := server.directory.RecordDirectoryAccess(ctx, v1alpha1.AuditEntry{At: now.UTC(), Actor: "scim:" + answer.client, Action: actionIssue, Target: answer.clientID,
		Details: map[string]string{"source": source, "lifetime": lifetime.String()}})
	if recordErr != nil {
		server.access.revoke(ctx, token)
		server.logger.Ctx(ctx).Error("scim token not recorded", zap.String("source", source), zap.Error(recordErr))
		refuseToken(writer, denied(http.StatusServiceUnavailable, "temporarily_unavailable", "The token could not be recorded. Try again."))

		return
	}

	writer.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(writer).Encode(map[string]any{ //nolint:golint-sl,nolintlint // The answer of RFC 6749 has a number among texts.
		"access_token": token, "token_type": "Bearer", "expires_in": int(lifetime.Seconds()),
	})
}

// limited answers a source that used up its span.
func (server *Server) limited(writer http.ResponseWriter, request *http.Request, source string, answer grant, first bool, wait time.Duration) {
	if first {
		actor := anonymous
		if answer.client != "" {
			actor = "scim:" + answer.client
		}

		server.record(request, v1alpha1.AuditEntry{At: server.clock().UTC(), Actor: actor, Action: actionLimit, Target: answer.clientID,
			Details: map[string]string{"source": source, "retryAfter": wait.Round(time.Second).String()}})
	}

	server.logger.Ctx(request.Context()).Warn("scim token request over the limit", zap.String("source", source), zap.Bool("valid", answer.client != ""))

	writer.Header().Set("Retry-After", strconv.Itoa(max(int(wait.Round(time.Second).Seconds()), 1)))
	refuseToken(writer, denied(http.StatusTooManyRequests, "temporarily_unavailable", "Too many token requests. Wait before the next one."))
}

// record stores an entry about a request that got no token. The answer is
// the same without it, so a failure only reaches the log.
func (server *Server) record(request *http.Request, entry v1alpha1.AuditEntry) {
	if recordErr := server.directory.RecordDirectoryAccess(request.Context(), entry); recordErr != nil {
		server.logger.Ctx(request.Context()).Error("scim token request not recorded", zap.String("action", entry.Action), zap.Error(recordErr))
	}
}

func refuseToken(writer http.ResponseWriter, answer grant) {
	writer.WriteHeader(answer.status)
	_ = json.NewEncoder(writer).Encode(map[string]string{"error": answer.code, "error_description": answer.description})
}
