package endpoint

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/issuer"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/stop"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
)

// Stops says what administrators switched off. *stop.Board is one.
type Stops interface {
	// Off reports whether MCP is switched off.
	Off() (stop.Stop, bool)

	// Disabled reports whether a server is switched off.
	Disabled(server string) (stop.Stop, bool)

	// Ended reports whether a session was ended.
	Ended(session string) bool

	// Cut reports whether what a person opened at a server at the given
	// time is to be closed.
	Cut(user, server string, opened time.Time) bool
}

// WithStops makes the handler obey what administrators switched off.
func WithStops(stops Stops) Option {
	return func(handler *Handler) { handler.stops = stops }
}

// nothingStopped is what a handler without stops asks.
type nothingStopped struct{}

func (nothingStopped) Off() (stop.Stop, bool)             { return stop.Stop{}, false }
func (nothingStopped) Disabled(string) (stop.Stop, bool)  { return stop.Stop{}, false }
func (nothingStopped) Ended(string) bool                  { return false }
func (nothingStopped) Cut(string, string, time.Time) bool { return false }

// stopped answers a request for something that is switched off. It has
// answered when it reports true. The status is 503: 401 and 403 make
// clients ask the person to sign in again, and 404 makes them start a new
// session, and neither would help.
func (handler *Handler) stopped(writer http.ResponseWriter, key string) bool {
	if off, isOff := handler.stops.Off(); isOff {
		refuse(writer, http.StatusServiceUnavailable, nil, rpc.CodeInvalidRequest, humane.New(
			"An administrator switched the MCP servers of this gateway off."+because(off),
			"Nothing is wrong with your sign-in or your client. Ask an administrator when they come back."))

		return true
	}

	if disabled, isDisabled := handler.stops.Disabled(key); isDisabled {
		refuse(writer, http.StatusServiceUnavailable, nil, rpc.CodeInvalidRequest, humane.New(
			"An administrator switched this MCP server off."+because(disabled),
			"Nothing is wrong with your sign-in or your client. Ask an administrator when it comes back."))

		return true
	}

	return false
}

// because is the reason an administrator gave, as the end of a sentence.
func because(item stop.Stop) string {
	if item.Reason == "" {
		return ""
	}

	reason := strings.TrimSpace(shown(item.Reason))
	if reason == "" {
		return ""
	}

	if !strings.ContainsRune(".!?", rune(reason[len(reason)-1])) {
		reason += "."
	}

	return " The reason they gave: " + reason
}

// longestReason is how much of a reason a client is told.
const longestReason = 300

// shown is a reason as a client may read it: one line of printable text.
func shown(text string) string {
	clean := make([]rune, 0, len(text))

	for _, char := range text {
		if char < ' ' || char == 0x7f {
			char = ' '
		}

		clean = append(clean, char)
	}

	if len(clean) > longestReason {
		clean = append(clean[:longestReason], '.', '.', '.')
	}

	return string(clean)
}

// opening is one request that is under way.
type opening struct {
	user, server, session string
	at                    time.Time
	cancel                context.CancelFunc

	// cut is set when an administrator ended it.
	cut atomic.Bool
}

// endedText is what a client is told whose request an administrator
// ended.
const endedText = "An administrator ended this connection while the request was under way. Nothing is wrong with your client. Ask an administrator before you try again."

// ended reports whether an administrator ended the request.
func (entry *opening) ended() bool {
	return entry != nil && entry.cut.Load()
}

// openings are the requests under way on this replica.
type openings struct {
	mutex sync.Mutex
	next  uint64
	open  map[uint64]*opening
}

// track puts a request among the open ones, so that a sweep can end it.
// Call the function it returns when the request is answered.
func (handler *Handler) track(request *http.Request, from caller, speaking era) (*http.Request, *opening, func()) {
	// A server that is told who calls hears it from here. A token the
	// gateway issued itself is no token of the identity provider.
	token, _ := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")
	if issuer.Issued(token) {
		token = ""
	}

	ctx, cancel := context.WithCancel(upstream.WithPerson(request.Context(), upstream.Person{Name: from.principal.Name, Groups: from.principal.Groups, Token: token}))
	entry := &opening{user: from.principal.ID, server: from.key, session: speaking.session, at: handler.clock(), cancel: cancel}

	return request.WithContext(ctx), entry, handler.enter(entry)
}

// enter puts something that is under way among what a sweep can end.
// Call the function it returns when it is over.
func (handler *Handler) enter(entry *opening) func() {
	table := &handler.under

	table.mutex.Lock()

	if table.open == nil {
		table.open = map[uint64]*opening{}
	}

	table.next++
	number := table.next
	table.open[number] = entry

	table.mutex.Unlock()

	return func() {
		entry.cancel()

		table.mutex.Lock()
		delete(table.open, number)
		table.mutex.Unlock()
	}
}

// Open returns how many requests are under way on this replica.
func (handler *Handler) Open() int {
	handler.under.mutex.Lock()
	defer handler.under.mutex.Unlock()

	return len(handler.under.open)
}

// Sweep ends the requests under way that an administrator stopped since
// they began: everything while MCP is off, those to a server that is off,
// those of an ended session, of a person who was cut off or is blocked.
// It returns how many it ended. A replica calls it whenever it has looked
// for news, so a stop closes open streams within seconds and not when
// their calls happen to end.
func (handler *Handler) Sweep(ctx context.Context) int {
	_, off := handler.stops.Off()
	blocked := handler.blocked()

	handler.under.mutex.Lock()

	var ended []*opening

	for _, entry := range handler.under.open {
		if entry.cut.Load() {
			continue
		}

		_, disabled := handler.stops.Disabled(entry.server)
		_, isBlocked := blocked[entry.user]

		if off || disabled || isBlocked || handler.stops.Ended(entry.session) || handler.stops.Cut(entry.user, entry.server, entry.at) {
			ended = append(ended, entry)
		}
	}

	handler.under.mutex.Unlock()

	for _, entry := range ended {
		entry.cut.Store(true)
		entry.cancel()

		handler.logger.Ctx(ctx).Info("mcp request ended by an administrator", zap.String("user", entry.user), zap.String("server", entry.server),
			zap.Bool("session", entry.session != ""), zap.Duration("open", handler.clock().Sub(entry.at)))
	}

	return len(ended)
}
