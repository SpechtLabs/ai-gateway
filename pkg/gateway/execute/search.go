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
	"github.com/spechtlabs/ai-gateway/pkg/translate"
	"github.com/spechtlabs/ai-gateway/pkg/websearch/intercept"
)

// searchesItself reports whether the upstream runs web searches itself. No provider
// has one in Chat Completions.
func searchesItself(candidate decide.Candidate) bool {
	return candidate.Target.WebSearch && candidate.Format != protocol.FormatChat
}

// replaceSearch gives the model an ordinary tool instead of a search that
// the provider doesn't have, and turns the results of earlier searches into
// text. It works in the client's format, before any translation, so it is
// the same for every upstream.
func (executor *Executor) replaceSearch(run *run, candidate decide.Candidate, result *prepared) *outcome {
	request := run.job.Request

	// Text that only mentions it changes nothing, but costs a closer look.
	concerned := (request.Format == protocol.FormatMessages || request.Format == protocol.FormatResponses) && bytes.Contains(result.body, []byte(`"`+searchTool))
	if !concerned {
		return nil
	}

	refused := func(problem humane.Error) *outcome {
		return &outcome{failure: &protocol.Failure{Status: http.StatusBadRequest, Final: true, Code: protocol.CodeUnsupportedRequest, Problem: problem}}
	}

	native := searchesItself(candidate)
	serves := false

	if request.WebSearch && !native {
		serves = executor.search != nil && (executor.search.StoresNothing || !run.job.Decision.ZeroRetention)
		if !serves {
			// The tool goes, and then only earlier searches are left to
			// replace.
			if fitErr := run.withoutSearch(result); fitErr != nil {
				return refused(fitErr)
			}
		}
	}

	body, settings, replaceErr := intercept.Prepare(request.Format, result.body, native)
	if replaceErr != nil {
		return refused(replaceErr)
	}

	generates := run.job.Operation == protocol.OperationGenerate || run.job.Operation == ""
	result.body, result.search, result.searching = body, settings, serves && generates

	return nil
}

// intercept runs the searches the model asks for and hides the extra calls
// from the client. It returns the answer in the client's format then. Other
// answers pass unchanged.
func (executor *Executor) intercept(ctx context.Context, run *run, candidate decide.Candidate, good outcome) (*provider.Response, humane.Error) {
	if !good.prepared.searching {
		return good.response, nil
	}

	first, firstErr := run.watch(candidate, good.prepared, good.response.Body)
	if firstErr != nil {
		return nil, firstErr
	}

	turn := intercept.Turn{
		Format: run.job.Request.Format, Body: good.prepared.body, First: first, Stream: run.job.Request.Stream,
		Settings: good.prepared.search, MaxUses: executor.search.MaxUses,
	}

	// The next request is made like the first one, from the client's format
	// on. Only a conversation in Claude's own format goes on from the
	// finished body, whose cache points have to stay where they are.
	again := good.prepared.translated || turn.Format != protocol.FormatMessages
	if again {
		turn.Body = good.prepared.source
	}

	turn.Call = func(ctx context.Context, body []byte) (io.ReadCloser, humane.Error) {
		following := good.prepared
		following.body = body

		if again {
			if failed := executor.finish(run, candidate, &following); failed != nil {
				return nil, failed.failure.Problem
			}
		}

		response, callErr := executor.providers[candidate.Target.Upstream].Call(ctx, executor.newCall(run, candidate, following.body))
		if callErr != nil {
			return nil, callErr
		}

		if response.Status != http.StatusOK {
			_ = response.Body.Close()

			return nil, humane.New(fmt.Sprintf("The upstream answered with status %d after a search.", response.Status), "Try again.")
		}

		run.event.Attempts++

		return run.watch(candidate, following, response.Body)
	}

	run.answered = intercept.New(executor.search.Searcher).Run(ctx, turn)

	return &provider.Response{Status: good.response.Status, Header: good.response.Header, Body: run.answered}, nil
}

// watch counts the tokens of one call, and translates its answer if the
// client has another format.
func (run *run) watch(candidate decide.Candidate, prepared prepared, body io.ReadCloser) (io.ReadCloser, humane.Error) {
	meter := codecs.For(candidate.Format).NewMeter()
	run.metered = append(run.metered, meter)

	metered := &meteredBody{ReadCloser: body, meter: meter, stream: run.job.Request.Stream}
	if !prepared.translated {
		return metered, nil
	}

	response, translateErr := translate.NewResponse(prepared.direction, prepared.response)
	if translateErr != nil {
		return nil, translateErr
	}

	return &translatedBody{ReadCloser: metered, response: response, stream: run.job.Request.Stream}, nil
}

// translatedBody is an answer in the client's format.
type translatedBody struct {
	io.ReadCloser

	response translate.Response
	stream   bool
	ready    []byte
	ended    bool
}

// Read implements io.Reader. An answer that broke off ends with the event
// for an error in the client's format.
func (body *translatedBody) Read(buffer []byte) (int, error) {
	for len(body.ready) == 0 {
		if body.ended {
			return 0, io.EOF
		}

		if fillErr := body.fill(); fillErr != nil {
			return 0, fillErr
		}
	}

	count := copy(buffer, body.ready)
	body.ready = body.ready[count:]

	return count, nil
}

func (body *translatedBody) fill() error {
	if !body.stream {
		content, readErr := io.ReadAll(io.LimitReader(body.ReadCloser, maxWhole))
		if readErr != nil {
			return readErr //nolint:wrapcheck // The reader of an answer explains it.
		}

		whole, translateErr := body.response.Whole(content)
		body.ready, body.ended = whole, true

		return translateErr //nolint:wrapcheck // It comes from this module, with advice.
	}

	chunk := make([]byte, streamBuffer)
	count, readErr := body.ReadCloser.Read(chunk)
	body.ready = body.response.Feed(chunk[:count])

	if readErr != nil {
		body.ready, body.ended = append(body.ready, body.response.Close()...), true
	}

	return nil
}
