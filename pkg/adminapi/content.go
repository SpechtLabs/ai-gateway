package adminapi

import (
	"context"
	"net/http"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// The words an event says about its stored content.
const (
	contentReadable   = "readable"
	contentRestricted = "restricted"
)

// ContentStore says whether the gateway keeps prompts and answers, and for
// whom.
type ContentStore struct {
	// On is set while `store.content` isn't `none`.
	On bool

	// Keep is how long content is kept.
	Keep time.Duration

	// Readers are the groups whose admins may read it. Nobody may while it
	// is empty.
	Readers []string

	// Opener opens content that was sealed before it was stored. Without
	// one, sealed content can't be read.
	Opener ContentOpener
}

// ContentOpener opens sealed content. locker.Locker is one.
type ContentOpener interface {
	// Open returns the content with its bodies readable.
	Open(content state.Content) (state.Content, humane.Error)
}

// WithContentStore tells the API about stored content. Without it, the API
// says that nothing is kept and reads nothing.
func WithContentStore(content ContentStore) Option {
	return func(handler *Handler) { handler.content, handler.readers = content, &readerCount{} }
}

// readersFor is how long the number of readers is remembered. Every page of
// the web UI asks for `/me`, and counting asks the database once for each
// reader.
const readersFor = time.Minute

// readerCount remembers how many people can read content.
type readerCount struct {
	mutex sync.Mutex
	count int
	until time.Time
}

// readsContent reports whether the caller may read stored content: an admin
// who is in one of the reader groups as well.
func (handler *Handler) readsContent(request call) bool {
	return handler.content.On && request.role == roleAdmin && len(handler.content.Readers) > 0 && request.principal.HasRole(handler.content.Readers)
}

// storedContent answers what a request carried. The store writes the read
// to the audit log in the same step.
func (handler *Handler) storedContent(ctx context.Context, request call) (reply, humane.Error) {
	if !handler.content.On {
		return nil, store.NotFound("This gateway keeps no prompts and no answers.", "An operator can turn it on with `store.content`.")
	}

	if !handler.readsContent(request) {
		return nil, refusal(http.StatusForbidden, humane.New("You may not read what requests carried.", "Ask an operator to add one of your groups to `auth.contentReaders`."))
	}

	id := request.PathValue("id")

	found, readErr := handler.store.ReadContent(ctx, id, handler.clock(), handler.entry(request, "content.read", id, nil))
	if readErr != nil {
		return nil, readErr
	}

	// The read is in the audit log by now, also where the content can't be
	// opened: somebody tried.
	if found.Sealed != "" {
		if handler.content.Opener == nil {
			return nil, refusal(http.StatusInternalServerError, humane.New("The stored content of this request is sealed, and this gateway has no key for it.",
				"Give the admin role the same `sealing.keys` as the replicas."))
		}

		opened, openErr := handler.content.Opener.Open(found)
		if openErr != nil {
			return nil, refusal(http.StatusInternalServerError, openErr)
		}

		found = opened
	}

	content := v1alpha1.StoredContent{Sent: bodyOf(found.Sent)}

	if found.Forwarded != nil {
		forwarded := bodyOf(*found.Forwarded)
		content.Forwarded = &forwarded
	}

	if found.Answer != nil {
		answer := bodyOf(*found.Answer)
		content.Answer = &answer
	}

	return content, nil
}

func bodyOf(body state.Body) v1alpha1.StoredBody {
	return v1alpha1.StoredBody{Format: body.Format, Body: body.Text, Truncated: body.Truncated, Bytes: body.Bytes, Headers: body.Headers}
}

// pendingFor is how long after its start a request's content may still be
// on its way: the request has to end, and a worker copies content every
// few seconds. A stream can run longer than this; its event only exists
// once it has ended, and then the content follows within seconds.
const pendingFor = 2 * time.Minute

// markContent says on each event whether its content is kept, and whether
// the caller may open it, and where none is kept, why not. It asks nothing
// while nothing is kept, and then says nothing either.
func (handler *Handler) markContent(ctx context.Context, request call, events []v1alpha1.UsageEvent) humane.Error {
	if !handler.content.On || len(events) == 0 {
		for index := range events {
			events[index].ContentNotKept = ""
		}

		return nil
	}

	identifiers := make([]string, 0, len(events))
	for _, event := range events {
		identifiers = append(identifiers, event.RequestID)
	}

	stored, storedErr := handler.store.StoredContent(ctx, identifiers, handler.clock())
	if storedErr != nil {
		return storedErr
	}

	word := contentRestricted
	if handler.readsContent(request) {
		word = contentReadable
	}

	now := handler.clock()

	for index := range events {
		event := &events[index]

		switch age := now.Sub(event.StartedAt); {
		case stored[event.RequestID]:
			event.Content, event.ContentNotKept = word, ""
		case event.ContentNotKept == v1alpha1.NotKeptPolicy:
		case age >= handler.content.Keep:
			event.ContentNotKept = v1alpha1.NotKeptExpired
		case age < pendingFor:
			event.ContentNotKept = v1alpha1.NotKeptPending
		}
	}

	return nil
}

// contentStorage is what everybody is told while content is kept: for how
// long, and how many people the gateway knows who may read it.
func (handler *Handler) contentStorage(ctx context.Context) *v1alpha1.ContentStorage {
	if !handler.content.On {
		return nil
	}

	hours := int(handler.content.Keep.Round(time.Hour) / time.Hour)
	now := handler.clock()

	// Two callers at once wait for one count instead of both counting.
	handler.readers.mutex.Lock()
	defer handler.readers.mutex.Unlock()

	if now.Before(handler.readers.until) {
		return &v1alpha1.ContentStorage{RetentionHours: hours, Readers: handler.readers.count}
	}

	handler.readers.count, handler.readers.until = handler.countReaders(ctx), now.Add(readersFor)

	return &v1alpha1.ContentStorage{RetentionHours: hours, Readers: handler.readers.count}
}

// countReaders asks the database who can read content: the people of the
// reader groups who are admins too.
func (handler *Handler) countReaders(ctx context.Context) int {
	readers := map[string]bool{}

	for _, group := range handler.content.Readers {
		// A group nobody has signed in with has no people yet.
		detail, groupErr := handler.store.Group(ctx, group)
		if groupErr != nil || !givesRole(detail.Group, group) {
			continue
		}

		for _, person := range detail.People {
			// Only an admin can read, whatever the group says.
			if handler.isAdmin(ctx, person) {
				readers[person.ID] = true
			}
		}
	}

	return len(readers)
}

// isAdmin reports whether a person of a group is in an admin group too.
func (handler *Handler) isAdmin(ctx context.Context, person v1alpha1.GroupMember) bool {
	user, userErr := handler.store.User(ctx, person.ID, handler.clock())
	if userErr != nil {
		return false
	}

	// The groups of the last token hold the display names of provisioned
	// groups, which give no role. Whether the token had a role of the same
	// name as well isn't known here, so such a person isn't counted.
	principal := identity.Principal{ID: user.ID, Groups: user.Groups}
	for _, group := range user.ProvisionedGroups {
		principal.Named = append(principal.Named, group.Name)
	}

	return principal.HasRole(handler.adminGroups)
}
