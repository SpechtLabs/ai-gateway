package adminapi

import (
	"context"
	"net/http"
	"net/url"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// refusals lists the requests the gateway refused before they started: a
// person's own, and for viewers and admins everybody's or one person's.
func (handler *Handler) refusals(ctx context.Context, request call) (reply, humane.Error) {
	parameters := request.URL.Query()
	asked := store.DenialFilter{User: parameters.Get("user"), Page: parameters.Get("page")}

	switch {
	case request.seesAll():
	case asked.User != "" && asked.User != request.principal.ID:
		return nil, refusal(http.StatusForbidden, humane.New("You can only see your own refused requests.", "Leave out `user`, or ask an admin for the viewer role."))
	default:
		asked.User = request.principal.ID
	}

	from, to, timeErr := between(parameters)
	if timeErr != nil {
		return nil, timeErr
	}

	asked.From, asked.To = from, to

	page, readErr := handler.store.Denials(ctx, asked)
	if readErr != nil {
		return nil, readErr
	}

	list := v1alpha1.RefusedRequestList{Items: make([]v1alpha1.RefusedRequest, 0, len(page.Items)), NextPage: page.NextPage, NotListed: page.More}

	for _, denied := range page.Items {
		listed := v1alpha1.RefusedRequest{
			RequestID: denied.RequestID, At: denied.At, User: denied.User, UserName: denied.UserName, Endpoint: denied.Endpoint,
			RequestedModel: denied.RequestedModel, Model: denied.Model, Status: denied.Status, Error: denied.Error, More: denied.More,
		}

		if reason := reasonOf(denied.Trace.Refused); reason != nil {
			listed.Reason = *reason
		}

		list.Items = append(list.Items, listed)
	}

	return list, nil
}

// between reads `from` and `to` of a list. A time that is left out is zero.
func between(parameters url.Values) (time.Time, time.Time, humane.Error) {
	var from, to time.Time

	for name, target := range map[string]*time.Time{"from": &from, "to": &to} {
		text := parameters.Get(name)
		if text == "" {
			continue
		}

		at, parseErr := time.Parse(time.RFC3339, text)
		if parseErr != nil {
			return from, to, badRequest("The time in `"+name+"` isn't valid.", "Write it such as 2026-12-01T00:00:00Z.")
		}

		*target = at
	}

	if !from.IsZero() && !to.IsZero() && !from.Before(to) {
		return from, to, badRequest("The time ends before it starts.", "Choose `to` after `from`.")
	}

	return from, to, nil
}
