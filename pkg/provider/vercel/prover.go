package vercel

import (
	"context"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"
)

// alwaysRetained are the families that need 30 days of retention at every
// provider behind Vercel.
// https://vercel.com/docs/ai-gateway/security-and-compliance/zdr
var alwaysRetained = []string{"claude-fable-", "claude-mythos-"}

// AlwaysRetained reports whether the model can't be used without retention
// here, whatever the proof of the upstream says. A proof is per upstream, so
// whoever builds the retention gate has to ask this for every model. Call
// refuses such a request as well.
func AlwaysRetained(model string) bool {
	key := known.Key(model)

	for _, family := range alwaysRetained {
		if strings.HasPrefix(key, family) {
			return true
		}
	}

	return false
}

// Prover reports that nothing is kept, because Call demands it in every
// request that needs it, and Vercel refuses if no provider qualifies. There
// is nothing to ask. It holds only together with Call.ZeroRetention and
// AlwaysRetained.
type Prover struct{}

var _ retention.Prover = Prover{}

// NewProver returns a prover.
func NewProver() Prover { return Prover{} }

// Prove implements retention.Prover.
func (Prover) Prove(ctx context.Context) (retention.Level, string, humane.Error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", "", humane.Wrap(ctxErr, "The check ended early.", "Try again.")
	}

	return retention.LevelNone, "vercel: zeroDataRetention is demanded in every request", nil
}
