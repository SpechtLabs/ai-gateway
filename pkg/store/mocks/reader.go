// Package mocks holds hand-written stores for tests, one per interface.
package mocks

import (
	"context"
	"maps"
	"slices"
	"sync/atomic"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// Reader answers with its fields.
type Reader struct {
	// Problem fails every method, if set.
	Problem humane.Error

	// EventsFunc replaces the answer to Events, which is empty otherwise.
	EventsFunc func(filter store.EventFilter) ([]v1alpha1.UsageEvent, humane.Error)

	// HealthFunc replaces the answer to Health, which is empty otherwise.
	HealthFunc func(filter store.HealthFilter) (v1alpha1.HealthReport, humane.Error)

	// SummaryFunc replaces the answer to Summary, which is empty otherwise.
	SummaryFunc func(filter store.SummaryFilter) ([]v1alpha1.UsageSummaryRow, humane.Error)

	// SessionsFunc replaces the answer to Sessions, which is empty otherwise.
	SessionsFunc func(filter store.SessionFilter) (v1alpha1.SessionList, humane.Error)

	// Details are the sessions Session knows.
	Details []v1alpha1.SessionDetail

	// People are the known users.
	People []v1alpha1.User

	// Circles are the known groups, with the people in them.
	Circles []v1alpha1.GroupDetail

	// Decisions are the traces of requests, by request ID.
	Decisions map[string]store.Decision

	// Refused are the refused requests, by request ID, and AskedDenials
	// is the filter of the last call of Denials.
	Refused      map[string]state.Denial
	AskedDenials store.DenialFilter

	// ToolCalls are the calls of MCP tools, the newest first, and
	// AskedCalls is the filter of the last call of Calls.
	ToolCalls  []state.ToolCall
	AskedCalls store.CallFilter

	// SignedIn are the sign-ins people have at MCP servers.
	SignedIn []store.Connected

	// Stored names the requests whose content is stored.
	Stored map[string]bool

	asked atomic.Int64

	// Given are the grants.
	Given []v1alpha1.Grant

	// Entries are the audit log.
	Entries []v1alpha1.AuditEntry

	// Reports are the shadow runs.
	Reports []v1alpha1.ShadowReport
}

var _ store.Reader = (*Reader)(nil)

// Events implements store.Reader.
func (reader *Reader) Events(_ context.Context, filter store.EventFilter) ([]v1alpha1.UsageEvent, humane.Error) {
	if reader.EventsFunc != nil && reader.Problem == nil {
		return reader.EventsFunc(filter)
	}

	return []v1alpha1.UsageEvent{}, reader.Problem
}

// Summary implements store.Reader.
func (reader *Reader) Summary(_ context.Context, filter store.SummaryFilter) ([]v1alpha1.UsageSummaryRow, humane.Error) {
	if reader.SummaryFunc != nil && reader.Problem == nil {
		return reader.SummaryFunc(filter)
	}

	return []v1alpha1.UsageSummaryRow{}, reader.Problem
}

// Health implements store.Reader.
func (reader *Reader) Health(_ context.Context, filter store.HealthFilter) (v1alpha1.HealthReport, humane.Error) {
	if reader.HealthFunc != nil && reader.Problem == nil {
		return reader.HealthFunc(filter)
	}

	return v1alpha1.HealthReport{Buckets: []v1alpha1.HealthBucket{}, Failovers: []v1alpha1.Failover{}, Breaks: []v1alpha1.Break{}}, reader.Problem
}

// Sessions implements store.Reader.
func (reader *Reader) Sessions(_ context.Context, filter store.SessionFilter) (v1alpha1.SessionList, humane.Error) {
	if reader.SessionsFunc != nil && reader.Problem == nil {
		return reader.SessionsFunc(filter)
	}

	return v1alpha1.SessionList{Items: []v1alpha1.Session{}}, reader.Problem
}

// Session implements store.Reader.
func (reader *Reader) Session(_ context.Context, user, identifier string) (v1alpha1.SessionDetail, humane.Error) {
	if reader.Problem != nil {
		return v1alpha1.SessionDetail{}, reader.Problem
	}

	for _, detail := range reader.Details {
		if detail.ID == identifier && (user == "" || detail.User == user) {
			return detail, nil
		}
	}

	return v1alpha1.SessionDetail{}, store.NotFound("There is no such session.", "Use one the test knows.")
}

// Users implements store.Reader.
func (reader *Reader) Users(context.Context, store.UserFilter) (v1alpha1.UserList, humane.Error) {
	return v1alpha1.UserList{Items: reader.People}, reader.Problem
}

// User implements store.Reader.
func (reader *Reader) User(_ context.Context, identifier string, _ time.Time) (v1alpha1.User, humane.Error) {
	if reader.Problem != nil {
		return v1alpha1.User{}, reader.Problem
	}

	for _, user := range reader.People {
		if user.ID == identifier {
			return user, nil
		}
	}

	return v1alpha1.User{}, store.NotFound("There is no such user.", "Use one the test knows.")
}

// Strangers implements store.Reader. Everyone is a stranger.
func (reader *Reader) Strangers(_ context.Context, names []string) ([]string, humane.Error) {
	return names, reader.Problem
}

// Groups implements store.Reader.
func (reader *Reader) Groups(context.Context) ([]v1alpha1.Group, humane.Error) {
	groups := make([]v1alpha1.Group, 0, len(reader.Circles))

	for _, circle := range reader.Circles {
		groups = append(groups, circle.Group)
	}

	return groups, reader.Problem
}

// AskedStored counts the calls of StoredContent.
func (reader *Reader) AskedStored() int {
	return int(reader.asked.Load())
}

// Denial implements store.Reader.
func (reader *Reader) Denial(_ context.Context, requestID string) (state.Denial, humane.Error) {
	if reader.Problem != nil {
		return state.Denial{}, reader.Problem
	}

	found, known := reader.Refused[requestID]
	if !known {
		return state.Denial{}, store.NotFound("There is no such request.", "Use one the test knows.")
	}

	return found, nil
}

// Connected implements store.Reader.
func (reader *Reader) Connected(_ context.Context, server string) ([]store.Connected, humane.Error) {
	if reader.Problem != nil {
		return nil, reader.Problem
	}

	found := []store.Connected{}

	for _, connected := range reader.SignedIn {
		if server == "" || connected.Server == server {
			found = append(found, connected)
		}
	}

	return found, nil
}

// CallSessions implements store.Reader: one session for every session ID
// among the calls, in the order of their first call in ToolCalls.
func (reader *Reader) CallSessions(_ context.Context, since time.Time) ([]store.CallSession, humane.Error) {
	if reader.Problem != nil {
		return nil, reader.Problem
	}

	found := []store.CallSession{}

	for _, call := range reader.ToolCalls {
		if call.Session == "" || call.At.Before(since) {
			continue
		}

		at := slices.IndexFunc(found, func(session store.CallSession) bool { return session.Session == call.Session })
		if at < 0 {
			found = append(found, store.CallSession{Session: call.Session, User: call.User, Server: call.Server, Client: call.Client, First: call.At, Last: call.At})
			at = len(found) - 1
		}

		session := &found[at]
		session.Calls++

		if call.Decision == state.CallDenied {
			session.Denied++
		}

		if call.At.Before(session.First) {
			session.First = call.At
		}

		if call.At.After(session.Last) {
			session.Last = call.At
		}
	}

	return found, nil
}

// Calls implements store.Reader: the calls the filter's user, server, tool
// and decision match, in the order they were given.
func (reader *Reader) Calls(_ context.Context, filter store.CallFilter) (store.CallPage, humane.Error) {
	if reader.Problem != nil {
		return store.CallPage{}, reader.Problem
	}

	reader.AskedCalls = filter

	page := store.CallPage{}

	for _, call := range reader.ToolCalls {
		matches := (filter.User == "" || call.User == filter.User) && (filter.Server == "" || call.Server == filter.Server) &&
			(filter.Tool == "" || call.Tool == filter.Tool) && (filter.Decision == "" || call.Decision == filter.Decision) &&
			(filter.Session == "" || call.Session == filter.Session)
		if matches {
			page.Items = append(page.Items, store.ListedCall{ToolCall: call})
		}
	}

	return page, nil
}

// Denials implements store.Reader: the refused requests of the filter's
// user, or all, in no order of their own, and every More added up.
func (reader *Reader) Denials(_ context.Context, filter store.DenialFilter) (store.DenialPage, humane.Error) {
	if reader.Problem != nil {
		return store.DenialPage{}, reader.Problem
	}

	reader.AskedDenials = filter

	page := store.DenialPage{}

	for _, id := range slices.Sorted(maps.Keys(reader.Refused)) {
		if denial := reader.Refused[id]; filter.User == "" || denial.User == filter.User {
			page.Items = append(page.Items, store.ListedDenial{Denial: denial})
			page.More += int64(denial.More)
		}
	}

	return page, nil
}

// StoredContent implements store.Reader.
func (reader *Reader) StoredContent(_ context.Context, requestIDs []string, _ time.Time) (map[string]bool, humane.Error) {
	stored := map[string]bool{}

	reader.asked.Add(1)

	for _, id := range requestIDs {
		if reader.Stored[id] {
			stored[id] = true
		}
	}

	return stored, reader.Problem
}

// Decision implements store.Reader.
func (reader *Reader) Decision(_ context.Context, requestID string) (store.Decision, humane.Error) {
	if reader.Problem != nil {
		return store.Decision{}, reader.Problem
	}

	found, known := reader.Decisions[requestID]
	if !known {
		return store.Decision{}, store.NotFound("There is no such request.", "Use one the test knows.")
	}

	return found, nil
}

// Group implements store.Reader.
func (reader *Reader) Group(_ context.Context, identifier string) (v1alpha1.GroupDetail, humane.Error) {
	if reader.Problem != nil {
		return v1alpha1.GroupDetail{}, reader.Problem
	}

	for _, circle := range reader.Circles {
		if circle.ID == identifier || circle.Name == identifier || (circle.ExternalID != "" && circle.ExternalID == identifier) {
			return circle, nil
		}
	}

	return v1alpha1.GroupDetail{}, store.NotFound("There is no such group.", "Use one the test knows.")
}

// UnusedGroups implements store.Reader. A name is used if it is the name or
// the external ID of a known group.
func (reader *Reader) UnusedGroups(_ context.Context, names []string) ([]string, humane.Error) {
	unused := []string{}

	for _, name := range names {
		if _, groupErr := reader.Group(context.Background(), name); groupErr != nil {
			unused = append(unused, name)
		}
	}

	return unused, reader.Problem
}

// Grants implements store.Reader.
func (reader *Reader) Grants(context.Context) ([]v1alpha1.Grant, humane.Error) {
	return reader.Given, reader.Problem
}

// Audit implements store.Reader.
func (reader *Reader) Audit(context.Context, string) (v1alpha1.AuditList, humane.Error) {
	return v1alpha1.AuditList{Items: reader.Entries}, reader.Problem
}

// ShadowReports implements store.Reader.
func (reader *Reader) ShadowReports(context.Context) ([]v1alpha1.ShadowReport, humane.Error) {
	return reader.Reports, reader.Problem
}
