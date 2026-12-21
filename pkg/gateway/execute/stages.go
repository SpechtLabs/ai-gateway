package execute

import (
	"github.com/spechtlabs/ai-gateway/pkg/envelope/convert"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/chat"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/translate"
)

// stage changes an answer on its way to the client.
type stage interface {
	// Whole changes a complete answer.
	Whole(body []byte) ([]byte, error)

	// Feed changes the next bytes of a stream. It can return nothing and
	// keep them for later.
	Feed(chunk []byte) []byte

	// Close returns what is left at the end of a stream.
	Close() []byte
}

// sealing adapts convert.Answer.
type sealing struct {
	answer *convert.Answer
}

// Whole implements stage.
func (sealing sealing) Whole(body []byte) ([]byte, error) {
	sealed, sealErr := sealing.answer.Whole(body)
	if sealErr != nil {
		return nil, sealErr
	}

	return sealed, nil
}

// Feed implements stage.
func (sealing sealing) Feed(chunk []byte) []byte { return sealing.answer.Feed(chunk) }

// Close implements stage.
func (sealing sealing) Close() []byte { return sealing.answer.Close() }

// stages returns the steps from the provider's bytes to the client's:
// translate, hide what the client didn't ask for, seal.
func (executor *Executor) stages(run *run, candidate decide.Candidate, prepared prepared, summary func() string) ([]stage, error) {
	var found []stage

	if prepared.translated {
		translated, translateErr := translate.NewResponse(prepared.direction, prepared.response)
		if translateErr != nil {
			return nil, translateErr
		}

		found = append(found, translated)
	}

	if prepared.hideUsage {
		found = append(found, &chat.UsageFilter{})
	}

	if executor.converter != nil {
		run.tracing.changed(state.Reason{Code: state.ReasonSealed})

		found = append(found, sealing{answer: executor.converter.Answer(convert.AnswerOptions{
			Origin: candidate.Target.Origin, UserID: run.job.Principal.ID, Summary: summary, PlainTools: prepared.plainTools,
		})})
	}

	return found, nil
}

// feed sends bytes through all stages.
func feed(stages []stage, chunk []byte) []byte {
	for _, current := range stages {
		if len(chunk) == 0 {
			return nil
		}

		chunk = current.Feed(chunk)
	}

	return chunk
}

// finish empties all stages, the first one first.
func finish(stages []stage) []byte {
	var rest []byte //nolint:prealloc // Usually nothing is left.

	for index, current := range stages {
		rest = append(rest, feed(stages[index+1:], current.Close())...)
	}

	return rest
}
