package budget

import (
	"context"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

// Ruled lists a person's budgets with the limits the current policies give
// them. It is for whoever shows budgets; a request asks its own policies
// and the Book.
type Ruled struct {
	book   *Book
	engine *policy.Engine
}

// NewRuled joins a book with the policies. A nil engine has no rules.
func NewRuled(book *Book, engine *policy.Engine) *Ruled {
	if engine == nil {
		engine = policy.New()
	}

	return &Ruled{book: book, engine: engine}
}

// All returns every budget of the user in the configured order. Rules that
// can't be evaluated give no limit, so the file and the defaults decide.
func (ruled *Ruled) All(ctx context.Context, principal identity.Principal, now time.Time) []Applied {
	limits, _ := ruled.engine.Current().Budgets(ctx, policy.BudgetInput{User: policy.UserOf(principal)})

	return ruled.book.All(principal, limits, now)
}
