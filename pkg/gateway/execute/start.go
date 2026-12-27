package execute

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"slices"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/metering/budget"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/routing/route"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// assumedMaxOutput is reserved when neither the client nor the model has a
// limit for the output.
const assumedMaxOutput = 32_000

func (executor *Executor) newStart(run *run) state.Start {
	job := run.job
	input := cost.TokensOf(int64(len(run.body)))

	start := state.Start{
		Replica: executor.replica, MaxConcurrent: executor.maxConcurrent, InputTokens: input,
		Session: SessionKey(job), Origins: executor.origins(job), Event: run.event,
	}

	for _, candidate := range job.Decision.Candidates {
		start.Candidates = append(start.Candidates, newCandidate(job.Request.MaxOutput, candidate.Target))
	}

	if job.Operation == protocol.OperationSearch {
		executor.startSearch(run, &start)

		return start
	}

	if job.billable() {
		start.Estimate = job.Decision.Candidates[0].Target.Price.Estimate(len(run.body))
		start.Budgets = executor.budgetsOf(job)
	}

	return start
}

// SessionKey names the conversation in the shared state. It includes the
// user, so nobody can get into another person's session, and the agent,
// because subagents run on their own. It is empty for requests that stand
// alone.
func SessionKey(job *Job) string {
	session := sessionOf(job)
	if session == "" {
		return ""
	}

	sum := sha256.Sum256(fmt.Appendf(nil, "%q %q %q", job.Principal.ID, session, job.Client.Agent))

	return hex.EncodeToString(sum[:16])
}

func sessionOf(job *Job) string {
	if job.Client.Session != "" {
		return job.Client.Session
	}

	return job.Request.Opening
}

func newCandidate(maxOutput int64, target route.Target) state.Candidate {
	candidate := state.Candidate{Upstream: target.Upstream, ModelID: target.ModelID}
	if target.Quota == nil {
		return candidate
	}

	candidate.Pool = &state.Pool{
		Limit: target.Quota.TokensPerMinute, CountsCache: target.Quota.CountsCacheReads,
		NewUntil: target.Quota.NewUntil, RunningUntil: target.Quota.RunningUntil,
	}

	if target.Quota.Reserves {
		candidate.Pool.Output = maxOutput

		if maxOutput == 0 {
			candidate.Pool.Output = assumedMaxOutput
			if target.MaxOutput > 0 {
				candidate.Pool.Output = target.MaxOutput
			}
		}
	}

	return candidate
}

// budgetsOf returns the budgets of every model the request names.
func (executor *Executor) budgetsOf(job *Job) []state.Budget {
	var found []state.Budget

	for _, model := range append([]string{job.Decision.Model}, job.Decision.Others...) {
		for _, applied := range executor.budgets.For(job.Principal, job.Decision.Limits, model, job.ReceivedAt) {
			if !slices.ContainsFunc(found, func(other state.Budget) bool { return other.Name == applied.Name }) {
				found = append(found, NewBudget(applied))
			}
		}
	}

	return found
}

// NewBudget returns a budget as the shared state knows it.
func NewBudget(applied budget.Applied) state.Budget {
	converted := state.Budget{Name: applied.Name, Limit: applied.Limit, Unlimited: applied.Unlimited, Duration: int64(applied.Duration / time.Second)}
	if applied.Duration == 0 {
		converted.Start, converted.End = applied.Period.Start.Unix(), applied.Period.End.Unix()
	}

	return converted
}

// begin starts the request in the shared state. A failure means that it
// can't go on.
func (executor *Executor) begin(ctx context.Context, writer http.ResponseWriter, run *run) (state.Started, *protocol.Failure) {
	started, startErr := executor.store.Start(ctx, run.start)
	if startErr != nil {
		executor.logger.Ctx(ctx).Error("request could not be started", zap.Error(startErr), zap.NamedError("cause", rootCause(startErr)))
	}

	if started.Degraded {
		executor.metrics.Degraded(ctx)
	}

	tellBudgets(writer.Header(), started.Budgets)

	switch started.Verdict {
	case state.VerdictOK:
		return started, nil
	case state.VerdictBlocked:
		return started, &protocol.Failure{Status: http.StatusForbidden, Final: true, Code: protocol.CodeBlocked, Problem: humane.New("Your account is blocked.", "Contact an administrator.")}
	case state.VerdictBudget:
		return started, budgetFailure(run, started, executor.clock(), executor.budgets)
	case state.VerdictBusy:
		return started, &protocol.Failure{Status: http.StatusTooManyRequests, RetryAfter: 2 * time.Second, Code: protocol.CodeConcurrency,
			Problem: humane.New("You have too many requests running at once.", "Wait until one of them has finished.")}
	case state.VerdictFull:
		return started, fullFailure(run, started)
	default:
		return started, &protocol.Failure{Status: http.StatusServiceUnavailable, RetryAfter: 5 * time.Second, Code: protocol.CodeStateUnavailable,
			Problem: humane.New("The gateway can't check your budget right now.", "Try again in a few seconds.")}
	}
}

func fullFailure(run *run, started state.Started) *protocol.Failure {
	wait := time.Duration(started.RetryAfter) * time.Second

	return &protocol.Failure{Status: http.StatusTooManyRequests, RetryAfter: wait, Code: protocol.CodeQuotaFull, Problem: humane.New(
		fmt.Sprintf("Everyone together has used up the quota of %q for the moment.", run.job.Request.Model), fmt.Sprintf("Try again in %s.", wait))}
}

// budgetFailure says which budget is used up and when it starts over.
func budgetFailure(run *run, started state.Started, now time.Time, budgets *budget.Book) *protocol.Failure {
	used := started.Budgets[started.Exhausted]
	advice := "Ask an administrator for more."

	if used.End > 0 {
		advice = fmt.Sprintf("It starts over in %s, on %s.", wait(time.Unix(used.End, 0).Sub(now)), time.Unix(used.End, 0).In(budgets.Location(used.Name)).Format("Monday at 15:04 MST"))
	}

	problem, code := humane.New(fmt.Sprintf("Your budget %q is used up (%s of %s).", used.Name, money(used.Spent), money(used.Limit)), advice), protocol.CodeBudget
	if run.start.Budgets[started.Exhausted].Limit == 0 && used.Granted == 0 {
		code = protocol.CodeBudgetModel
		problem = humane.New(fmt.Sprintf("Your budget %q doesn't allow %q.", used.Name, run.job.Request.Model), "Use another model or ask an administrator.")
	}

	return &protocol.Failure{Status: http.StatusTooManyRequests, Final: true, Budget: true, Code: code, Problem: problem}
}

// money writes an amount for people. Below a cent it shows more digits,
// because "$0.01 of $0.00" explains nothing.
func money(amount cost.Micros) string {
	if amount > 0 && amount < cost.Dollar/100 {
		return fmt.Sprintf("$%.4f", amount.Dollars())
	}

	return fmt.Sprintf("$%.2f", amount.Dollars())
}

func wait(left time.Duration) string {
	switch {
	case left >= 48*time.Hour:
		return fmt.Sprintf("%d days", int(left.Hours()/24))
	case left >= 2*time.Hour:
		return fmt.Sprintf("%d hours", int(left.Hours()))
	default:
		return fmt.Sprintf("%d minutes", max(1, int(left.Minutes())))
	}
}

// tellBudgets adds what is left to the response.
func tellBudgets(header http.Header, budgets []state.BudgetState) {
	for _, known := range budgets {
		if known.Unlimited {
			continue
		}

		value := fmt.Sprintf("%s; remaining=%.2f; limit=%.2f", known.Name, max(0, known.Limit-known.Spent).Dollars(), known.Limit.Dollars())
		if known.End > 0 {
			value += "; resets=" + time.Unix(known.End, 0).UTC().Format(time.RFC3339)
		}

		header.Add("X-Aigw-Budget", value)
	}
}
