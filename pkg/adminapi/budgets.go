package adminapi

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/id"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/metering/budget"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// maxGrant stops a slip of the keyboard: a million dollars.
const maxGrant = 1_000_000 * int64(cost.Dollar)

func (handler *Handler) myBudgets(ctx context.Context, request call) (reply, humane.Error) {
	return handler.budgetsOf(ctx, request.principal)
}

func (handler *Handler) userBudgets(ctx context.Context, request call) (reply, humane.Error) {
	user, userErr := handler.store.User(ctx, request.PathValue("id"), handler.clock())
	if userErr != nil {
		return nil, userErr
	}

	return handler.budgetsOf(ctx, principalOf(user))
}

// principalOf returns a user as their last token described them.
func principalOf(user v1alpha1.User) identity.Principal {
	issuer, _, _ := strings.Cut(user.ID, ":")

	return identity.Principal{ID: user.ID, Name: user.Name, Issuer: issuer, Groups: user.Groups}
}

func (handler *Handler) budgetsOf(ctx context.Context, principal identity.Principal) (reply, humane.Error) {
	now := handler.clock()
	applied := handler.budgets.All(ctx, principal, now)

	asked := make([]state.Budget, len(applied))
	for index, one := range applied {
		asked[index] = stateBudget(one)
	}

	states, stateErr := handler.state.Budgets(ctx, principal.ID, asked, now)
	if stateErr != nil {
		return nil, stateErr
	}

	list := v1alpha1.BudgetList{User: principal.ID, Items: make([]v1alpha1.Budget, 0, len(states))}

	for index, spent := range states {
		item := v1alpha1.Budget{
			Name: spent.Name, Models: applied[index].Models, SpentMicros: int64(spent.Spent), LimitMicros: int64(spent.Limit),
			Unlimited: spent.Unlimited, GrantedMicros: int64(spent.Granted),
		}

		if spent.End > 0 {
			resets := time.Unix(spent.End, 0).UTC()
			item.ResetsAt = &resets

			// A fixed window has its start, and a session window is as
			// long as configured.
			started := applied[index].Period.Start.UTC()
			if applied[index].Duration > 0 {
				started = resets.Add(-applied[index].Duration)
			}

			item.StartedAt = &started
		}

		list.Items = append(list.Items, item)
	}

	return list, nil
}

func stateBudget(applied budget.Applied) state.Budget {
	converted := state.Budget{Name: applied.Name, Limit: applied.Limit, Unlimited: applied.Unlimited, Duration: int64(applied.Duration.Seconds())}
	if applied.Duration == 0 {
		converted.Start, converted.End = applied.Period.Start.Unix(), applied.Period.End.Unix()
	}

	return converted
}

func (handler *Handler) grants(ctx context.Context, _ call) (reply, humane.Error) {
	grants, grantErr := handler.store.Grants(ctx)
	if grantErr != nil {
		return nil, grantErr
	}

	return v1alpha1.GrantList{Items: grants}, nil
}

// grantOrder is the body of a new grant.
type grantOrder struct {
	User         string `json:"user"`
	Budget       string `json:"budget"`
	AmountMicros int64  `json:"amountMicros"`
	Reason       string `json:"reason"`
}

// addGrant raises the limit in Redis first, since only Redis knows when the
// window ends. If Postgres can't record it, the limit goes back, because a
// grant without a record would disappear with Redis and be in no log.
func (handler *Handler) addGrant(ctx context.Context, request call) (reply, humane.Error) {
	order, applied, orderErr := handler.grantOrder(ctx, request)
	if orderErr != nil {
		return nil, orderErr
	}

	now := handler.clock().UTC()
	raised := stateBudget(applied)

	end, raiseErr := handler.state.Grant(ctx, order.User, raised, order.AmountMicros, now)
	if raiseErr != nil {
		return nil, humane.Wrap(raiseErr, "The grant could not be added.", "The limit should be unchanged. Look at the user's budgets before you try again.")
	}

	start := applied.Period.Start
	if applied.Duration > 0 {
		start = end.Add(-applied.Duration)
	}

	grant := store.Grant{
		ID: id.New(), User: order.User, Budget: order.Budget, AmountMicros: order.AmountMicros, Reason: order.Reason,
		CreatedBy: request.principal.ID, CreatedAt: now, ExpiresAt: end.UTC(), WindowStart: start.UTC(),
	}
	entry := handler.entry(request, "grant.create", order.User, map[string]string{
		"grant": grant.ID, "budget": order.Budget, "amountMicros": strconv.FormatInt(order.AmountMicros, 10), fieldReason: order.Reason,
	})

	recordErr := handler.store.AddGrant(ctx, grant, entry)
	if recordErr == nil {
		return grant.Grant, nil
	}

	if _, undoErr := handler.state.Grant(ctx, order.User, windowOf(grant), -order.AmountMicros, now); undoErr != nil {
		handler.logger.Ctx(ctx).Error("a grant is active without a record", zap.Any("grant", grant.Grant), zap.Error(undoErr))

		return nil, humane.Wrap(recordErr, "The limit is raised, but the grant could not be recorded.",
			"Don't add it again: it counts until the window ends, unless Redis loses its data.", "It is missing from the list and the audit log, and is in the gateway's log.")
	}

	return nil, humane.Wrap(recordErr, "The grant could not be recorded, so it was taken back.", "Try again in a minute.")
}

// windowOf returns the window the money belongs to. Session windows have a
// fixed start once they are open.
func windowOf(grant store.Grant) state.Budget {
	return state.Budget{Name: grant.Budget, Start: grant.WindowStart.Unix(), End: grant.ExpiresAt.Unix()}
}

// grantOrder reads and checks the body, and finds the user's budget.
func (handler *Handler) grantOrder(ctx context.Context, request call) (grantOrder, budget.Applied, humane.Error) {
	var order grantOrder

	if bodyErr := decode(request, &order); bodyErr != nil {
		return order, budget.Applied{}, bodyErr
	}

	for name, field := range map[string]*string{"user": &order.User, "budget": &order.Budget, fieldReason: &order.Reason} {
		text, missingErr := required(name, *field)
		if missingErr != nil {
			return order, budget.Applied{}, missingErr
		}

		*field = text
	}

	if order.AmountMicros <= 0 || order.AmountMicros > maxGrant {
		return order, budget.Applied{}, badRequest("The amount has to be more than zero and at most a million dollars.", "Send amountMicros in millionths of a dollar.")
	}

	user, userErr := handler.store.User(ctx, order.User, handler.clock())
	if userErr != nil {
		return order, budget.Applied{}, userErr
	}

	budgets := handler.budgets.All(ctx, principalOf(user), handler.clock())

	position := slices.IndexFunc(budgets, func(applied budget.Applied) bool { return applied.Name == order.Budget })
	if position < 0 || budgets[position].Unlimited {
		return order, budget.Applied{}, badRequest(fmt.Sprintf("The budget %q doesn't limit this user.", order.Budget), "Choose one of the budgets on the user's page.")
	}

	return order, budgets[position], nil
}

func (handler *Handler) revokeGrant(ctx context.Context, request call) (reply, humane.Error) {
	now, lowered := handler.clock().UTC(), false

	revokeErr := handler.store.RevokeGrant(ctx, request.PathValue("id"), handler.entry(request, "grant.delete", "", nil), func(grant store.Grant) humane.Error {
		if !now.Before(grant.ExpiresAt) {
			return refusal(http.StatusConflict, humane.New("The grant has ended already.", "There is nothing to take back."))
		}

		if _, lowerErr := handler.state.Grant(ctx, grant.User, windowOf(grant), -grant.AmountMicros, now); lowerErr != nil {
			return humane.Wrap(lowerErr, "The grant could not be taken back.", "It still counts. Try again in a few seconds.")
		}

		lowered = true

		return nil
	})
	if revokeErr != nil && lowered {
		return nil, humane.Wrap(revokeErr, "The limit is lowered again, but this could not be recorded.", "The grant may still be in the list. Don't take it back twice: compare the user's budgets first.")
	}

	return nil, revokeErr
}
