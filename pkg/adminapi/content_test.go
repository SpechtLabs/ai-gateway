package adminapi

import (
	"bytes"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/locker"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

func TestStoredContent(t *testing.T) {
	t.Parallel()

	kept := state.Content{
		RequestID: "kept", User: "entra:user-1",
		Sent:      state.Body{Format: "messages", Text: `{"prompt":"the marker"}`, Headers: map[string][]string{"User-Agent": {"a-program/1.0"}}},
		Forwarded: &state.Body{Format: "responses", Text: `{"input":[]}`, Truncated: true, Bytes: 9000},
		Answer:    &state.Body{Format: "messages", Text: `{"content":[]}`},
	}

	ring := func(fill byte) *locker.Locker {
		return locker.New(keyring.New("one", []keyring.Key{{ID: "one", Secret: bytes.Repeat([]byte{fill}, keyring.KeySize)}}))
	}

	sealed, sealErr := ring(1).Seal(kept)
	if sealErr != nil {
		t.Fatal(sealErr)
	}

	on := ContentStore{On: true, Keep: 72 * time.Hour, Readers: []string{"admin"}}
	opening := ContentStore{On: true, Keep: 72 * time.Hour, Readers: []string{"admin"}, Opener: ring(1)}
	foreign := ContentStore{On: true, Keep: 72 * time.Hour, Readers: []string{"admin"}, Opener: ring(2)}

	cases := []struct {
		name, caller, id string
		content          ContentStore
		wantStatus       int
		wantAudited      bool
		// sealed stores the content as a replica hands it over.
		sealed bool
	}{
		{name: "a reader reads sealed content", caller: "admin-1", id: "kept", content: opening, sealed: true, wantStatus: http.StatusOK, wantAudited: true},
		{name: "content from before sealing still opens", caller: "admin-1", id: "kept", content: opening, wantStatus: http.StatusOK, wantAudited: true},
		// The attempt is in the log all the same.
		{name: "a gateway without keys can't open it", caller: "admin-1", id: "kept", content: on, sealed: true, wantStatus: http.StatusInternalServerError, wantAudited: true},
		{name: "a gateway with other keys can't open it", caller: "admin-1", id: "kept", content: foreign, sealed: true, wantStatus: http.StatusInternalServerError, wantAudited: true},
		{name: "a reader reads it, and the log says so", caller: "admin-1", id: "kept", content: on, wantStatus: http.StatusOK, wantAudited: true},
		{name: "nothing is stored for the request", caller: "admin-1", id: "other", content: on, wantStatus: http.StatusNotFound},
		{name: "an admin outside the reader groups", caller: "admin-1", id: "kept", content: ContentStore{On: true, Readers: []string{"auditors"}}, wantStatus: http.StatusForbidden},
		{name: "nobody reads without reader groups", caller: "admin-1", id: "kept", content: ContentStore{On: true}, wantStatus: http.StatusForbidden},
		// A reader group gives nothing to somebody who is no admin.
		{name: "a viewer in a reader group", caller: "viewer-1", id: "kept", content: ContentStore{On: true, Readers: []string{"viewer"}}, wantStatus: http.StatusForbidden},
		{name: "the owner of the request", caller: "user-1", id: "kept", content: ContentStore{On: true, Readers: []string{"user"}}, wantStatus: http.StatusForbidden},
		{name: "a gateway that keeps nothing", caller: "admin-1", id: "kept", content: ContentStore{Readers: []string{"admin"}}, wantStatus: http.StatusNotFound},
		{name: "nobody signed in", id: "kept", content: on, wantStatus: http.StatusUnauthorized},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			test := newWorld(WithContentStore(tc.content))
			test.stored.Contents = map[string]state.Content{"kept": kept}
			if tc.sealed {
				test.stored.Contents["kept"] = sealed
			}

			status, body := send(t, test.handler, tc.caller, http.MethodGet, "/api/v1/usage/events/"+tc.id+"/content", "", nil)
			if status != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", status, tc.wantStatus, body)
			}

			if status != http.StatusOK && strings.Contains(body, "the marker") {
				t.Errorf("a refusal carries the prompt: %s", body)
			}

			recorded := test.stored.Recorded()
			if !tc.wantAudited {
				if len(recorded) != 0 {
					t.Errorf("the log got %+v, want nothing: nothing was read", recorded)
				}

				return
			}

			if len(recorded) != 1 || recorded[0].Action != "content.read" || recorded[0].Actor != "entra:admin-1" || recorded[0].Target != "kept" {
				t.Errorf("the log got %+v, want the read by the admin of the request", recorded)
			}

			if status != http.StatusOK {
				return
			}

			var content v1alpha1.StoredContent

			decodeInto(t, body, &content)

			if content.Sent.Body != kept.Sent.Text || content.Sent.Headers["User-Agent"] == nil || content.Forwarded == nil || !content.Forwarded.Truncated || content.Forwarded.Bytes != 9000 || content.Answer == nil || content.Answer.Format != "messages" {
				t.Errorf("content = %+v", content)
			}
		})
	}
}

// TestContentNotKept checks what an event says when nothing is kept of it.
func TestContentNotKept(t *testing.T) {
	t.Parallel()

	on := ContentStore{On: true, Keep: 72 * time.Hour, Readers: []string{"admin"}}
	events := []v1alpha1.UsageEvent{
		{RequestID: "kept", StartedAt: noon.Add(-time.Hour)},
		{RequestID: "under a rule", StartedAt: noon.Add(-time.Hour), ContentNotKept: v1alpha1.NotKeptPolicy},
		{RequestID: "old", StartedAt: noon.Add(-73 * time.Hour)},
		{RequestID: "old and under a rule", StartedAt: noon.Add(-73 * time.Hour), ContentNotKept: v1alpha1.NotKeptPolicy},
		{RequestID: "new", StartedAt: noon.Add(-10 * time.Second)},
		{RequestID: "lost or from before", StartedAt: noon.Add(-time.Hour)},
		// Stored content wins over what the store said about the rule.
		{RequestID: "kept all the same", StartedAt: noon.Add(-time.Hour), ContentNotKept: v1alpha1.NotKeptPolicy},
	}

	cases := []struct {
		name    string
		content ContentStore
		path    string
		want    []string
	}{
		{name: "a gateway that keeps content says why not", content: on, path: "/api/v1/usage/events", want: []string{"", "policy", "expired", "policy", "pending", "", ""}},
		{name: "the requests of a session say the same", content: on, path: "/api/v1/sessions/one", want: []string{"", "policy", "expired", "policy", "pending", "", ""}},
		{name: "a gateway that keeps nothing says nothing", content: ContentStore{Keep: 72 * time.Hour}, path: "/api/v1/usage/events", want: []string{"", "", "", "", "", "", ""}},
		{name: "nor about the requests of a session", content: ContentStore{}, path: "/api/v1/sessions/one", want: []string{"", "", "", "", "", "", ""}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			test := newWorld(WithContentStore(tc.content))
			reader := test.stored.Reader
			reader.Stored = map[string]bool{"kept": true, "kept all the same": true}
			reader.EventsFunc = func(store.EventFilter) ([]v1alpha1.UsageEvent, humane.Error) { return slices.Clone(events), nil }
			reader.Details = []v1alpha1.SessionDetail{{Events: slices.Clone(events)}}
			reader.Details[0].ID = "one"

			status, body := send(t, test.handler, "admin-1", http.MethodGet, tc.path, "", nil)
			if status != http.StatusOK {
				t.Fatalf("status = %d: %s", status, body)
			}

			var list struct {
				Items  []v1alpha1.UsageEvent `json:"items"`
				Events []v1alpha1.UsageEvent `json:"events"`
			}

			decodeInto(t, body, &list)

			got := make([]string, 0, len(events))
			for _, event := range slices.Concat(list.Items, list.Events) {
				got = append(got, event.ContentNotKept)
			}

			if !slices.Equal(got, tc.want) {
				t.Errorf("the events say %q, want %q", got, tc.want)
			}
		})
	}
}

// TestContentIsMarked checks what the list of events and `/me` say about
// stored content. The list never carries a body.
func TestContentIsMarked(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, caller string
		content      ContentStore
		wantMark     string
		wantAsked    bool
		wantNotice   *v1alpha1.ContentStorage
	}{
		{name: "a gateway that keeps nothing says nothing and asks nothing", caller: "admin-1", content: ContentStore{Readers: []string{"admin"}}},
		{name: "a reader may open it", caller: "admin-1", content: ContentStore{On: true, Keep: 72 * time.Hour, Readers: []string{"admin"}}, wantMark: "readable", wantAsked: true,
			wantNotice: &v1alpha1.ContentStorage{RetentionHours: 72, Readers: 1}},
		{name: "its owner is told that it is kept", caller: "user-1", content: ContentStore{On: true, Keep: 36 * time.Hour, Readers: []string{"admin"}}, wantMark: "restricted", wantAsked: true,
			wantNotice: &v1alpha1.ContentStorage{RetentionHours: 36, Readers: 1}},
		// People of a reader group who are no admins can't read, and don't count.
		{name: "a reader group without admins has no readers", caller: "admin-1", content: ContentStore{On: true, Keep: time.Hour, Readers: []string{"auditors"}}, wantMark: "restricted", wantAsked: true,
			wantNotice: &v1alpha1.ContentStorage{RetentionHours: 1}},
		// The names of provisioned groups give no role, see
		// TestNamedGroupsGiveNoRole, so nobody is counted for them.
		{name: "the display name of a provisioned group", caller: "user-1", content: ContentStore{On: true, Keep: time.Hour, Readers: []string{"Operations"}}, wantMark: "restricted", wantAsked: true,
			wantNotice: &v1alpha1.ContentStorage{RetentionHours: 1}},
		{name: "its ID, for one admin and one who is in a group of the same name", caller: "user-1", content: ContentStore{On: true, Keep: time.Hour, Readers: []string{"operations-id"}}, wantMark: "restricted", wantAsked: true,
			wantNotice: &v1alpha1.ContentStorage{RetentionHours: 1, Readers: 1}},
		{name: "no reader groups", caller: "admin-1", content: ContentStore{On: true, Keep: time.Hour}, wantMark: "restricted", wantAsked: true, wantNotice: &v1alpha1.ContentStorage{RetentionHours: 1}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			test := newWorld(WithContentStore(tc.content))
			reader := test.stored.Reader
			reader.People = append(reader.People, v1alpha1.User{ID: "entra:admin-1", Name: "Ada", Groups: []string{"admin"}}, v1alpha1.User{ID: "entra:auditor-1", Name: "Ben", Groups: []string{"auditors"}},
				v1alpha1.User{ID: "entra:named-1", Name: "Cy", Groups: []string{"admin"}, ProvisionedGroups: []v1alpha1.GroupReference{{ID: "0190", Name: "admin"}}})
			reader.Circles = []v1alpha1.GroupDetail{
				{ID: "admin", Name: "admin", People: []v1alpha1.GroupMember{{ID: "entra:admin-1", Name: "Ada", Active: true}}},
				{ID: "0191", ExternalID: "operations-id", Name: "Operations", Source: v1alpha1.GroupSourceSCIM, People: []v1alpha1.GroupMember{{ID: "entra:admin-1", Name: "Ada", Active: true}, {ID: "entra:named-1", Name: "Cy", Active: true}}},
				{ID: "auditors", Name: "auditors", People: []v1alpha1.GroupMember{{ID: "entra:auditor-1", Name: "Ben", Active: true}}},
			}
			reader.Stored = map[string]bool{"kept": true}
			reader.EventsFunc = func(store.EventFilter) ([]v1alpha1.UsageEvent, humane.Error) {
				return []v1alpha1.UsageEvent{{RequestID: "kept"}, {RequestID: "ended"}}, nil
			}

			status, body := send(t, test.handler, tc.caller, http.MethodGet, "/api/v1/usage/events", "", nil)
			if status != http.StatusOK {
				t.Fatalf("status = %d: %s", status, body)
			}

			var list v1alpha1.UsageEventList

			decodeInto(t, body, &list)

			if len(list.Items) != 2 || list.Items[0].Content != tc.wantMark || list.Items[1].Content != "" {
				t.Errorf("the events say %q and %q, want %q and nothing", list.Items[0].Content, list.Items[1].Content, tc.wantMark)
			}

			if asked := reader.AskedStored() > 0; asked != tc.wantAsked {
				t.Errorf("the store was asked for content: %v, want %v", asked, tc.wantAsked)
			}

			status, body = send(t, test.handler, tc.caller, http.MethodGet, "/api/v1/me", "", nil)
			if status != http.StatusOK {
				t.Fatalf("status = %d: %s", status, body)
			}

			var me v1alpha1.Me

			decodeInto(t, body, &me)

			if (me.ContentStorage == nil) != (tc.wantNotice == nil) || (tc.wantNotice != nil && *me.ContentStorage != *tc.wantNotice) {
				t.Errorf("contentStorage = %+v, want %+v", me.ContentStorage, tc.wantNotice)
			}
		})
	}
}

// TestReadersAreCounted checks that the number of readers on `/me` is
// counted once a minute and no more often.
func TestReadersAreCounted(t *testing.T) {
	t.Parallel()

	now := noon
	test := newWorld(WithContentStore(ContentStore{On: true, Keep: 72 * time.Hour, Readers: []string{"admin"}}), WithClock(func() time.Time { return now }))

	ada, ben := v1alpha1.GroupMember{ID: "entra:admin-1", Name: "Ada"}, v1alpha1.GroupMember{ID: "entra:admin-2", Name: "Ben"}
	reader := test.stored.Reader
	reader.People = append(reader.People, v1alpha1.User{ID: ada.ID, Groups: []string{"admin"}}, v1alpha1.User{ID: ben.ID, Groups: []string{"admin"}})
	reader.Circles = []v1alpha1.GroupDetail{{ID: "admin", Name: "admin", People: []v1alpha1.GroupMember{ada}}}

	steps := []struct {
		name   string
		after  time.Duration
		people []v1alpha1.GroupMember
		want   int
	}{
		{name: "the first call counts", people: []v1alpha1.GroupMember{ada}, want: 1},
		{name: "a new reader isn't seen within the minute", after: 59 * time.Second, people: []v1alpha1.GroupMember{ada, ben}, want: 1},
		{name: "and is after it", after: 2 * time.Second, people: []v1alpha1.GroupMember{ada, ben}, want: 2},
		{name: "a reader who left is still counted for a minute", after: 30 * time.Second, people: nil, want: 2},
		{name: "and then nobody is", after: 31 * time.Second, people: nil, want: 0},
	}

	for _, step := range steps {
		now = now.Add(step.after)
		reader.Circles[0].People = step.people

		status, body := send(t, test.handler, "user-1", http.MethodGet, "/api/v1/me", "", nil)
		if status != http.StatusOK {
			t.Fatalf("%s: status = %d: %s", step.name, status, body)
		}

		var me v1alpha1.Me

		decodeInto(t, body, &me)

		if me.ContentStorage == nil || me.ContentStorage.Readers != step.want || me.ContentStorage.RetentionHours != 72 {
			t.Errorf("%s: contentStorage = %+v, want %d readers", step.name, me.ContentStorage, step.want)
		}
	}
}
