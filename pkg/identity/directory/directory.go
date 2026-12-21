// Package directory knows the users and groups an identity provider sent by
// SCIM, on a replica that has no database. The `admin` role and the worker
// publish them as one document. A replica loads it and asks it about every
// token: which provisioned user this is, which groups they are in, and
// whether they may come in at all.
//
//	directory.go  the document and the search in it
//	verifier.go   an identity.Verifier that adds what the directory knows
package directory

import (
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/google/uuid"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

// Document is what replicas load. Its JSON form is the published document
// `directory`, so workers and replicas of one version have to agree on it.
type Document struct {
	// Groups are all groups. Users name them by their place in this list,
	// which keeps the document small.
	Groups []Group `json:"groups"`

	// Users are all provisioned users, the deleted ones included.
	Users []User `json:"users"`
}

// Group is a provisioned group.
type Group struct {
	// ID is the ID the identity provider has for the group, which stays
	// when the group is renamed. Without one, it's the ID the gateway gave.
	ID string `json:"id"`

	// Name is the display name. It can change.
	Name string `json:"name"`
}

// User is a provisioned user.
type User struct {
	// ExternalID is the ID the identity provider chose to send, often the
	// object ID.
	ExternalID string `json:"externalId,omitempty"`

	// Linked is the ID of the person this user was found to be, as in
	// identity.Principal. It is empty until they sent a request. The person
	// is still found by it after their sign-in name changed.
	Linked string `json:"linked,omitempty"`

	// UserName is the SCIM user name, often the sign-in name.
	UserName string `json:"userName"`

	// Email is the work address.
	Email string `json:"email,omitempty"`

	// Inactive is set when the identity provider disabled the user.
	Inactive bool `json:"inactive,omitempty"`

	// Deleted is set when the identity provider deleted the user. The entry
	// stays, so that a token that is still valid doesn't bring them back.
	Deleted bool `json:"deleted,omitempty"`

	// Groups are places in Document.Groups.
	Groups []int `json:"groups,omitempty"`
}

// Parse reads a published document.
func Parse(content []byte) (Document, humane.Error) {
	var document Document

	if parseErr := json.Unmarshal(content, &document); parseErr != nil {
		return Document{}, humane.Wrap(parseErr, "The published directory can't be read.", "Update the workers and the replicas to the same version.")
	}

	for _, user := range document.Users {
		for _, group := range user.Groups {
			if group < 0 || group >= len(document.Groups) {
				return Document{}, humane.New("The published directory names a group it doesn't contain.", "Report this as a bug.")
			}
		}
	}

	return document, nil
}

// Encode writes the document for publishing. The same content gives the
// same bytes, so an unchanged directory keeps its version.
func (document Document) Encode() ([]byte, humane.Error) {
	if document.Groups == nil {
		document.Groups = []Group{}
	}

	if document.Users == nil {
		document.Users = []User{}
	}

	content, encodeErr := json.Marshal(document)
	if encodeErr != nil {
		return nil, humane.Wrap(encodeErr, "The directory can't be written.", "Report this as a bug.")
	}

	return content, nil
}

// Entry is what the directory knows about one caller.
type Entry struct {
	// Inactive and Deleted are as in User.
	Inactive, Deleted bool

	// Groups are the names and the IDs of the caller's groups, sorted. A
	// name that looks like an object ID is left out.
	Groups []string

	// Named are those of the Groups that are only the name of a group, and
	// not the ID of one.
	Named []string
}

// index is a document prepared for searching. It never changes.
type index struct {
	groups []Group
	users  []User

	// byLink finds users by the person they are linked to. Several can be
	// linked to one, see closest.
	byLink map[string][]int

	// byID finds users by external ID and by user name, byName by user name
	// and byEmail by email. All keys are in lower case. Where two users
	// share a key, the one that isn't deleted wins, then the first.
	byID, byName, byEmail map[string]int
}

func newIndex(document Document) *index {
	built := &index{
		groups: document.Groups, users: document.Users,
		byLink: map[string][]int{}, byID: map[string]int{}, byName: map[string]int{}, byEmail: map[string]int{},
	}

	keep := func(found map[string]int, key string, place int) {
		key = strings.ToLower(key)
		if key == "" {
			return
		}

		if before, taken := found[key]; taken && (!built.users[before].Deleted || built.users[place].Deleted) {
			return
		}

		found[key] = place
	}

	for place, user := range built.users {
		if linked := strings.ToLower(user.Linked); linked != "" {
			built.byLink[linked] = append(built.byLink[linked], place)
		}

		keep(built.byID, user.ExternalID, place)
		keep(built.byName, user.UserName, place)
		keep(built.byEmail, user.Email, place)
	}

	// An external ID is the stronger claim to an ID than a user name, so
	// all external IDs went in first.
	for place, user := range built.users {
		keep(built.byID, user.UserName, place)
	}

	return built
}

// Book is the directory of a replica. It starts empty and is safe for
// concurrent use.
type Book struct {
	current atomic.Pointer[index]
}

// NewBook returns an empty directory.
func NewBook() *Book {
	return &Book{}
}

// Load takes in a published document. It has the shape of a snapshot.Load.
func (book *Book) Load(content []byte) humane.Error {
	document, parseErr := Parse(content)
	if parseErr != nil {
		return parseErr
	}

	book.current.Store(newIndex(document))

	return nil
}

// Loaded reports whether a document was loaded.
func (book *Book) Loaded() bool {
	return book.current.Load() != nil
}

// Find returns the provisioned user a caller is, if any. The one linked to
// the caller's ID decides first, and then the one whose external ID or user
// name is that ID. Only then the sign-in name counts, against the user name
// and after that the email. Case never matters. So one person is one user,
// whichever attribute the identity provider was told to send.
func (book *Book) Find(principal identity.Principal) (Entry, bool) {
	current := book.current.Load()
	if current == nil {
		return Entry{}, false
	}

	place, found := current.find(principal)
	if !found {
		return Entry{}, false
	}

	user := current.users[place]
	entry := Entry{Inactive: user.Inactive, Deleted: user.Deleted, Groups: make([]string, 0, 2*len(user.Groups))}

	for _, group := range user.Groups {
		entry.Groups = append(entry.Groups, current.groups[group].ID)
	}

	for _, group := range user.Groups {
		if name := current.groups[group].Name; !IsObjectID(name) && !slices.Contains(entry.Groups, name) {
			entry.Groups, entry.Named = append(entry.Groups, name), append(entry.Named, name)
		}
	}

	slices.Sort(entry.Groups)
	slices.Sort(entry.Named)
	entry.Groups = slices.Compact(entry.Groups)

	return entry, true
}

// find returns the place of the user a caller is.
func (current *index) find(principal identity.Principal) (int, bool) {
	_, own, _ := strings.Cut(principal.ID, ":")

	if linked := current.byLink[strings.ToLower(principal.ID)]; len(linked) > 0 {
		return current.closest(linked, own, principal.Name), true
	}

	if place, found := current.byID[strings.ToLower(own)]; found {
		return place, true
	}

	if principal.Name == "" {
		return 0, false
	}

	for _, names := range []map[string]int{current.byName, current.byEmail} {
		if place, found := names[strings.ToLower(principal.Name)]; found && !current.users[place].isSomebodyElse(own) {
			return place, true
		}
	}

	return 0, false
}

// closest chooses between the users that are linked to one caller. That
// happens when an identity provider deletes a user and sends another one for
// the same person, or when the email of one is the sign-in name of the other.
func (current *index) closest(places []int, own, name string) int {
	distance := func(place int) int {
		user := current.users[place]

		switch {
		case strings.EqualFold(user.ExternalID, own) || strings.EqualFold(user.UserName, own):
			return 0
		case !user.Deleted && strings.EqualFold(user.UserName, name):
			return 1
		case !user.Deleted:
			return 2 //nolint:mnd // The third of four places.
		default:
			return 3 //nolint:mnd // The last of four places.
		}
	}

	return slices.MinFunc(places, func(left, right int) int { return distance(left) - distance(right) })
}

// isSomebodyElse reports whether a user has an object ID, and it isn't the
// one of the caller. An equal name says nothing then: the identity provider
// gave a name that became free to someone new.
func (user User) isSomebodyElse(own string) bool {
	if !IsObjectID(own) {
		return false
	}

	return slices.ContainsFunc([]string{user.ExternalID, user.UserName}, func(sent string) bool {
		return IsObjectID(sent) && !strings.EqualFold(sent, own)
	})
}

// IsObjectID reports whether a text has the form of an object ID, a UUID
// with dashes. A group may not claim one as its display name, because rules
// name groups by their ID as well.
func IsObjectID(text string) bool {
	const length = 36

	return len(text) == length && uuid.Validate(text) == nil
}

// Disguised returns the IDs of the groups whose display name looks like an
// object ID. Rules can name them by their ID only.
func (document Document) Disguised() []string {
	var disguised []string

	for _, group := range document.Groups {
		if IsObjectID(group.Name) {
			disguised = append(disguised, group.ID)
		}
	}

	return disguised
}

// Known reports whether a name from the configuration is a group of the
// directory, by name or by ID.
func (book *Book) Known(group string) bool {
	byID, byName := book.known(group)

	return byID || byName
}

// OnlyNamed reports whether a name from the configuration is the display
// name of a group of the directory and not the ID of one. Such a name gives
// nobody a role in the gateway.
func (book *Book) OnlyNamed(group string) bool {
	byID, byName := book.known(group)

	return byName && !byID
}

func (book *Book) known(group string) (byID, byName bool) {
	current := book.current.Load()
	if current == nil {
		return false, false
	}

	for _, known := range current.groups {
		byID = byID || known.ID == group
		byName = byName || known.Name == group && !IsObjectID(group)
	}

	return byID, byName
}
