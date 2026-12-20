package execute

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/codecs"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/websearch/intercept"
)

// searches reports whether the gateway has to take care of web searches,
// because the upstream doesn't know the tool or its earlier results.
func (run *run) searches(candidate decide.Candidate) bool {
	if candidate.Target.WebSearch || candidate.Format != protocol.FormatMessages || run.job.Request.Format != protocol.FormatMessages {
		return false
	}

	// A search without a result stays behind when a stream broke off, so look
	// for the call too. Text that only mentions it changes nothing.
	return run.job.Request.WebSearch || bytes.Contains(run.body, []byte(`"web_search`))
}

// replaceSearch gives the model an ordinary tool instead of the provider's.
func (executor *Executor) replaceSearch(run *run, candidate decide.Candidate, result *prepared) *outcome {
	if !run.searches(candidate) {
		return nil
	}

	if run.job.Request.WebSearch {
		available := executor.search != nil && (executor.search.StoresNothing || !run.job.Decision.ZeroRetention)
		if !available {
			return &outcome{failure: &protocol.Failure{Status: http.StatusBadRequest, Final: true, Code: protocol.CodeUnsupportedRequest, Problem: humane.New(
				fmt.Sprintf("Web search isn't available for %q here.", run.job.Request.Model), "Turn web search off or use another model.")}}
		}
	}

	body, settings, replaceErr := intercept.Request(result.body)
	if replaceErr != nil {
		return &outcome{failure: &protocol.Failure{Status: http.StatusBadRequest, Final: true, Code: protocol.CodeUnsupportedRequest, Problem: replaceErr}}
	}

	result.body, result.search, result.searching = body, settings, run.job.Request.WebSearch

	return nil
}

// intercept runs the searches the model asks for and hides the extra calls
// from the client. Other answers pass unchanged.
func (executor *Executor) intercept(ctx context.Context, run *run, candidate decide.Candidate, good outcome) *provider.Response {
	if !good.prepared.searching {
		return good.response
	}

	watch := func(body io.ReadCloser) io.ReadCloser {
		meter := codecs.For(candidate.Format).NewMeter()
		run.metered = append(run.metered, meter)

		return &meteredBody{ReadCloser: body, meter: meter, stream: run.job.Request.Stream}
	}

	answer := intercept.New(executor.search.Searcher).Run(ctx, intercept.Turn{
		Body: good.prepared.body, First: watch(good.response.Body), Stream: run.job.Request.Stream,
		Settings: good.prepared.search, MaxUses: executor.search.MaxUses,
		Call: func(ctx context.Context, body []byte) (io.ReadCloser, humane.Error) {
			response, callErr := executor.providers[candidate.Target.Upstream].Call(ctx, executor.newCall(run, candidate, body))
			if callErr != nil {
				return nil, callErr
			}

			if response.Status != http.StatusOK {
				_ = response.Body.Close()

				return nil, humane.New(fmt.Sprintf("The upstream answered with status %d after a search.", response.Status), "Try again.")
			}

			run.event.Attempts++

			return watch(response.Body), nil
		},
	})
	run.answered = answer

	return &provider.Response{Status: good.response.Status, Header: good.response.Header, Body: answer}
}
