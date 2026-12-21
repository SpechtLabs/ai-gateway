package execute

import (
	"context"
	"net/http"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/websearch/intercept"
)

// Codex searches the web in two ways. Most models get OpenAI's hosted tool
// in their request, see search.go. The newer GPT models get a tool that
// Codex runs itself, with a request to `alpha/search` for every use. Such a
// request names the model, and goes through the same checks as one to it:
// who may use it, budgets, secrets and data rules. No provider is called.

// unsearchable says why a search can't be done here, before anything of it
// is counted. It returns nil for every other operation.
func (executor *Executor) unsearchable(job *Job) *protocol.Failure {
	if job.Operation != protocol.OperationSearch {
		return nil
	}

	if executor.search == nil || (job.Decision.ZeroRetention && !executor.search.StoresNothing) {
		return &protocol.Failure{Status: http.StatusBadRequest, Final: true, Code: protocol.CodeUnsupportedRequest, Problem: noSearch(job.Request.Model)}
	}

	if _, problem := intercept.ParseCommands(job.Request.Body); problem != nil {
		return &protocol.Failure{Status: http.StatusBadRequest, Final: true, Code: protocol.CodeInvalidRequest, Problem: problem}
	}

	return nil
}

// startSearch reserves what the searches cost. They take nothing from a
// provider's quota, and don't move the session.
func (executor *Executor) startSearch(run *run, start *state.Start) {
	start.InputTokens, start.Session, start.Origins = 0, "", nil

	for index := range start.Candidates {
		start.Candidates[index].Pool = nil
	}

	start.Budgets = executor.budgetsOf(run.job)

	if commands, problem := intercept.ParseCommands(run.job.Request.Body); problem == nil {
		start.Estimate = executor.search.searchCost(commands.Count(executor.search.MaxUses))
	}
}

// look runs the searches and answers.
func (executor *Executor) look(ctx context.Context, writer http.ResponseWriter, run *run) {
	// No upstream was asked, or passed over.
	run.tracing.trace.Candidates = nil

	broken := func(problem humane.Error) {
		executor.refuse(ctx, writer, run, protocol.Failure{Status: http.StatusBadRequest, Final: true, Code: protocol.CodeInvalidRequest, Problem: problem})
	}

	// The body can be another one than before, without its secrets.
	object, parseErr := scan.Parse(run.body)
	if parseErr != nil {
		broken(parseErr)

		return
	}

	commands, commandsErr := intercept.ParseCommands(object)
	if commandsErr != nil {
		broken(commandsErr)

		return
	}

	found := intercept.New(executor.search.Searcher).Look(ctx, commands, executor.search.MaxUses, executor.clock())
	executor.chargeSearches(ctx, run, found.Searches, found.Failures)

	if found.Searches == 0 && len(found.Failures) > 0 {
		executor.refuse(ctx, writer, run, protocol.Failure{Status: http.StatusBadGateway, Code: protocol.CodeUpstreamFailed, Problem: humane.New(
			"The web search failed.", "Try again, or go on without it.")})

		return
	}

	run.event.Status = http.StatusOK
	run.event.FirstByteMillis = executor.clock().Sub(run.job.ReceivedAt).Milliseconds()

	writer.Header().Set("Content-Type", "application/json")

	_, _ = writer.Write(found.Body())
}

// chargeSearches bills the searches that worked, and tells the operator why
// others failed. The model only hears that they did, and the errors never
// hold what was searched for.
func (executor *Executor) chargeSearches(ctx context.Context, run *run, count int, failures []humane.Error) {
	run.event.Searches = count
	run.bill.total += executor.search.searchCost(count)

	for _, failure := range failures {
		executor.logger.Ctx(ctx).Warn("web search failed", zap.String("request_id", run.job.RequestID), zap.Error(failure), zap.NamedError("cause", rootCause(failure)))
	}
}
