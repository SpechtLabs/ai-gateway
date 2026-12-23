package adminapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// scimPrefix starts the ID of someone an identity provider sent who never
// sent a request.
const scimPrefix = "scim:"

func (handler *Handler) users(ctx context.Context, request call) (reply, humane.Error) {
	parameters := request.URL.Query()

	handler.link(ctx)

	return handler.store.Users(ctx, store.UserFilter{Text: parameters.Get("q"), Page: parameters.Get("page"), Now: handler.clock()})
}

func (handler *Handler) user(ctx context.Context, request call) (reply, humane.Error) {
	handler.link(ctx)

	return handler.store.User(ctx, request.PathValue("id"), handler.clock())
}

// known finds the user to change. When Postgres is away, the change goes on:
// blocking someone must not depend on it.
func (handler *Handler) known(ctx context.Context, identifier string) (v1alpha1.User, humane.Error) {
	user, userErr := handler.store.User(ctx, identifier, handler.clock())
	if _, isMissing := errors.AsType[*store.NotFoundError](userErr); isMissing {
		return user, userErr
	}

	if userErr != nil {
		handler.logger.Ctx(ctx).Warn("a user is changed without looking them up", zap.String("user", identifier), zap.Error(userErr))

		user = v1alpha1.User{ID: identifier, Groups: []string{}}
	}

	return user, nil
}

// block stops the user's next request. Redis does that, and Postgres makes
// it last. Either helps without the other, so both are always tried, and the
// answer says exactly what is missing.
func (handler *Handler) block(ctx context.Context, request call) (reply, humane.Error) {
	var order struct {
		Reason string `json:"reason"`
	}
	if bodyErr := decode(request, &order); bodyErr != nil {
		return nil, bodyErr
	}

	reason, reasonErr := required(fieldReason, order.Reason)
	if reasonErr != nil {
		return nil, reasonErr
	}

	identifier := request.PathValue("id")
	if strings.HasPrefix(identifier, scimPrefix) {
		handler.link(ctx)
	}

	user, userErr := handler.known(ctx, identifier)
	if userErr != nil {
		return nil, userErr
	}

	// Nobody knows which ID their token will have, so there is nothing to
	// block. An answer that says they are blocked would be wrong.
	if strings.HasPrefix(user.ID, scimPrefix) {
		return nil, refusal(http.StatusConflict, humane.New("The gateway can't block someone it knows only from the identity provider.",
			"To keep them out, disable them in the identity provider. Once they sent a request, they have an ID that can be blocked."))
	}

	entry := handler.entry(request, "user.block", user.ID, map[string]string{fieldReason: reason})
	effectErr := handler.state.Block(ctx, user.ID, reason)
	recordErr := handler.store.Block(ctx, user.ID, reason, entry)

	switch {
	case effectErr != nil && recordErr != nil:
		return nil, humane.Wrap(errors.Join(effectErr, recordErr), "The user is not blocked. Neither Redis nor Postgres took it.", "Try again. Until then, disable the account at the sign-in service.")
	case effectErr != nil:
		return nil, humane.Wrap(effectErr, "The block is recorded, but not in effect.", "Try again. Until it works, the user can still send requests.")
	case recordErr != nil:
		handler.logger.Ctx(ctx).Error("a block is in effect without a record", zap.Any("entry", entry))

		return nil, humane.Wrap(recordErr, "The user is blocked, but this could not be recorded.", "Try again once Postgres is back. Until then, the block is lost if Redis loses its data.")
	}

	handler.cutOff(ctx, user.ID)

	user.Blocked, user.BlockReason = true, reason

	return user, nil
}

// unblock changes the record first. If that fails, nothing happened. The
// other way around, restoring Redis would block the user again later.
func (handler *Handler) unblock(ctx context.Context, request call) (reply, humane.Error) {
	user, userErr := handler.store.User(ctx, request.PathValue("id"), handler.clock())
	if userErr != nil {
		return nil, userErr
	}

	if recordErr := handler.store.Unblock(ctx, user.ID, handler.entry(request, "user.unblock", user.ID, nil)); recordErr != nil {
		return nil, humane.Wrap(recordErr, "The user is still blocked, because the change could not be recorded.", "Try again in a minute.")
	}

	if effectErr := handler.state.Unblock(ctx, user.ID); effectErr != nil {
		return nil, humane.Wrap(effectErr, "The end of the block is recorded, but the user is still blocked.", "Try again in a few seconds.")
	}

	user.Blocked, user.BlockReason = false, ""

	return user, nil
}
