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

	// Groups are the names and the IDs of the caller's groups, sorted.
	Groups []string
}

// index is a document prepared for searching. It never changes.
type index struct {
	groups []Group
	users  []User

	// byID finds users by external ID and by user name, byName by user
	// name and by email. All keys are in lower case. Where two users share
	// a key, the one that isn't deleted wins, then the first.
	byID, byName map[string]int
}

func newIndex(document Document) *index {
	built := &index{groups: document.Groups, users: document.Users, byID: map[string]int{}, byName: map[string]int{}}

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

	// A user name is the stronger claim to a name than an email, so all
	// user names go in first.
	for place, user := range built.users {
		keep(built.byID, user.ExternalID, place)
		keep(built.byName, user.UserName, place)
	}

	for place, user := range built.users {
		keep(built.byID, user.UserName, place)
		keep(built.byName, user.Email, place)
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

// Find returns the provisioned user a caller is, if any. The caller's own
// ID decides first: it has to equal the external ID or the user name. Only
// then the sign-in name counts, against the user name and the email. Case
// never matters. So one person is one user, whichever attribute the identity
// provider was told to send.
func (book *Book) Find(principal identity.Principal) (Entry, bool) {
	current := book.current.Load()
	if current == nil {
		return Entry{}, false
	}

	_, own, _ := strings.Cut(principal.ID, ":")

	place, found := current.byID[strings.ToLower(own)]
	if !found && principal.Name != "" {
		place, found = current.byName[strings.ToLower(principal.Name)]
	}

	if !found {
		return Entry{}, false
	}

	user := current.users[place]
	entry := Entry{Inactive: user.Inactive, Deleted: user.Deleted, Groups: make([]string, 0, 2*len(user.Groups))}

	for _, group := range user.Groups {
		entry.Groups = append(entry.Groups, current.groups[group].Name, current.groups[group].ID)
	}

	slices.Sort(entry.Groups)
	entry.Groups = slices.Compact(entry.Groups)

	return entry, true
}

// Known reports whether a name from the configuration is a group of the
// directory, by name or by ID.
func (book *Book) Known(group string) bool {
	current := book.current.Load()
	if current == nil {
		return false
	}

	return slices.ContainsFunc(current.groups, func(known Group) bool { return known.Name == group || known.ID == group })
}
