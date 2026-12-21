package adminapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/filter"
)

const (
	// defaultEvents and maxEvents bound a page of events.
	defaultEvents = 50

	maxEvents = 1000

	// defaultDays is what a summary covers when the caller doesn't say.
	defaultDays = 30

	day = 24 * time.Hour
)

// scope reads what a question is about. It is the one place that decides
// whose usage the caller gets.
func scope(request call) (store.Scope, humane.Error) {
	parameters := request.URL.Query()
	asked := store.Scope{User: parameters.Get("user")}

	if !request.seesAll() && asked.User != "" && asked.User != request.principal.ID {
		return store.Scope{}, refusal(http.StatusForbidden, humane.New("You can only see your own usage.", "Leave out `user`, or ask an admin for the viewer role."))
	}

	switch wanted := parameters.Get("scope"); {
	case wanted != "" && wanted != "me" && wanted != "all":
		return store.Scope{}, badRequest("The scope isn't valid.", "Use `me`, or leave it out.")
	case wanted == "me", !request.seesAll():
		asked.User = request.principal.ID
	}

	for name, target := range map[string]*time.Time{"from": &asked.From, "to": &asked.To} {
		if text := parameters.Get(name); text != "" {
			at, parseErr := time.Parse(time.RFC3339, text)
			if parseErr != nil {
				return store.Scope{}, badRequest("The time in `"+name+"` isn't valid.", "Write it such as 2026-12-01T00:00:00Z.")
			}

			*target = at
		}
	}

	if !asked.From.IsZero() && !asked.To.IsZero() && !asked.From.Before(asked.To) {
		return store.Scope{}, badRequest("The time ends before it starts.", "Choose `to` after `from`.")
	}

	typed, filterErr := filter.Parse(parameters.Get("q"))
	if filterErr != nil {
		return store.Scope{}, refusal(http.StatusBadRequest, filterErr)
	}

	asked.Filter = typed

	return asked, nil
}

func (handler *Handler) usageEvents(ctx context.Context, request call) (reply, humane.Error) {
	asked, scopeErr := scope(request)
	if scopeErr != nil {
		return nil, scopeErr
	}

	parameters := request.URL.Query()

	limit, limitErr := number(parameters.Get("limit"), defaultEvents)
	if limitErr != nil || limit == 0 {
		return nil, badRequest("The limit isn't valid.", "Use a number from 1 to 1000.")
	}

	cursor, cursorErr := number(parameters.Get("cursor"), 0)
	if cursorErr != nil {
		return nil, badRequest("The cursor isn't valid.", "Use `nextCursor` of the previous answer, or start without one.")
	}

	order := parameters.Get("order")
	if order != "" && order != "asc" && order != "desc" {
		return nil, badRequest("The order isn't valid.", "Use `asc` or `desc`.")
	}

	events, eventErr := handler.store.Events(ctx, store.EventFilter{Scope: asked, Cursor: cursor, Descending: order == "desc", Limit: int(min(limit, maxEvents))})
	if eventErr != nil {
		return nil, eventErr
	}

	if len(events) > 0 {
		cursor = events[len(events)-1].Cursor
	}

	if markErr := handler.markContent(ctx, request, events); markErr != nil {
		return nil, markErr
	}

	return v1alpha1.UsageEventList{Items: events, NextCursor: cursor}, nil
}

// number reads a parameter that can't be negative.
func number(text string, fallback int64) (int64, humane.Error) {
	if text == "" {
		return fallback, nil
	}

	value, parseErr := strconv.ParseInt(text, 10, 64)
	if parseErr != nil || value < 0 {
		return 0, badRequest("A number isn't valid.", "Use digits only.")
	}

	return value, nil
}

func (handler *Handler) usageSummary(ctx context.Context, request call) (reply, humane.Error) {
	asked, scopeErr := scope(request)
	if scopeErr != nil {
		return nil, scopeErr
	}

	// Whole days, so that the hourly totals can answer.
	if asked.To.IsZero() {
		asked.To = handler.clock().UTC().Truncate(day).Add(day)
	}

	if asked.From.IsZero() {
		asked.From = asked.To.Add(-defaultDays * day)
	}

	names := strings.Split(request.URL.Query().Get("groupBy"), ",")
	if names[0] == "" {
		names = []string{string(store.DimensionModel)}
	}

	dimensions := make([]store.Dimension, len(names))
	for index, name := range names {
		dimensions[index] = store.Dimension(name)
	}

	top, topErr := number(request.URL.Query().Get("top"), 0)
	if topErr != nil || top > maxTop || (top == 0 && request.URL.Query().Get("top") != "") {
		return nil, badRequest("The number in `top` isn't valid.", "Use a number from 1 to 1000, or leave it out for every row.")
	}

	rows, summaryErr := handler.store.Summary(ctx, store.SummaryFilter{Scope: asked, GroupBy: dimensions})
	if summaryErr != nil {
		return nil, summaryErr
	}

	summary := v1alpha1.UsageSummary{From: asked.From, To: asked.To, GroupBy: names, Items: rows}
	if top > 0 {
		summary.Items, summary.Others = keepTop(rows, names, int(top))
	}

	return summary, nil
}

func (handler *Handler) sessions(ctx context.Context, request call) (reply, humane.Error) {
	asked, scopeErr := scope(request)
	if scopeErr != nil {
		return nil, scopeErr
	}

	sorted := request.URL.Query().Get("sort")
	if sorted != "" && sorted != "recent" && sorted != "cost" {
		return nil, badRequest("The order isn't valid.", "Use `recent` or `cost` for `sort`.")
	}

	return handler.store.Sessions(ctx, store.SessionFilter{Scope: asked, ByCost: sorted == "cost", Page: request.URL.Query().Get("page")})
}

// session shows one session. Clients choose the IDs, so `user` tells apart
// two people with the same one.
func (handler *Handler) session(ctx context.Context, request call) (reply, humane.Error) {
	user := request.URL.Query().Get("user")
	if !request.seesAll() {
		user = request.principal.ID
	}

	found, readErr := handler.store.Session(ctx, user, request.PathValue("id"))
	if readErr != nil {
		return nil, readErr
	}

	// The requests of a session say the same about their content as the
	// list of events does.
	if markErr := handler.markContent(ctx, request, found.Events); markErr != nil {
		return nil, markErr
	}

	return found, nil
}

// filterProperties lists what a filter can name, for the completion in the
// web UI.
func filterProperties(_ context.Context, _ call) (reply, humane.Error) { //nolint:golint-sl,nolintlint // The list is fixed.
	properties := filter.Properties()
	listed := make([]v1alpha1.FilterProperty, 0, len(properties))

	for _, property := range properties {
		listed = append(listed, v1alpha1.FilterProperty{
			Name: property.Name, Kind: string(property.Kind), Description: property.Description, Example: property.Example,
		})
	}

	return v1alpha1.FilterPropertyList{Items: listed}, nil
}
