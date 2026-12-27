package decide

import (
	"context"
	"fmt"
	"slices"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/routing/route"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// fit is how a request reaches one upstream, or why it can't.
type fit struct {
	format      protocol.Format
	translation policy.Translation
	reason      string
	why         state.Reason
}

// fit picks the format for an upstream: the first of the formats the
// gateway would choose that a rule of the policy about translation allows.
func (view *View) fit(ctx context.Context, target route.Target, request Request, model policy.Model) (fit, humane.Error) {
	var formats [maxFormats]protocol.Format

	choices := formatsFor(formats[:0], target, request)
	if len(choices) == 0 {
		return fit{
			reason: fmt.Sprintf("it can't take a request in the format %q", request.Format),
			why:    state.Reason{Code: state.ReasonFormat, Name: string(request.Format)},
		}, nil
	}

	input := policy.TranslationInput{
		From: request.Format, Model: model, Upstream: target.Upstream,
		Client: policy.Client{Name: request.Client.Name, Version: request.Client.Version, Entrypoint: request.Client.Entrypoint},
	}

	for _, format := range choices {
		input.To = format

		translation, translationErr := view.set.Translation(ctx, input)
		if translationErr != nil {
			return fit{}, translationErr
		}

		if translation.Allowed {
			return fit{format: format, translation: translation}, nil
		}
	}

	return fit{
		reason: fmt.Sprintf("no rule lets a request in the format %q reach it", request.Format),
		why:    state.Reason{Code: state.ReasonTranslation, Name: string(request.Format), Detail: string(choices[0])},
	}, nil
}

// maxFormats is how many formats an upstream can be asked in: every
// format once.
const maxFormats = 4

// formatsFor lists the formats a request could have at an upstream, the
// best first: the client's own if the upstream speaks it, otherwise the
// upstream's formats in its order.
func formatsFor(formats []protocol.Format, target route.Target, request Request) []protocol.Format {
	// GPT that reasons takes no tools in Chat Completions: "Function tools
	// with reasoning_effort are not supported ... use /v1/responses". The
	// request says the same in both formats.
	better := target.GPT && !target.NoReasoning && request.Tools && request.Format == protocol.FormatChat && slices.Contains(target.Formats, protocol.FormatResponses)
	if better {
		formats = append(formats, protocol.FormatResponses)
	}

	if slices.Contains(target.Formats, request.Format) && !slices.Contains(formats, request.Format) {
		formats = append(formats, request.Format)
	}

	// Decisions, compactions and token counts can't be translated.
	// A search calls no provider at all.
	translatable := request.Operation == "" || request.Operation == protocol.OperationGenerate || request.Operation == protocol.OperationSearch
	if request.Format == protocol.FormatSystemOne || !translatable {
		return formats
	}

	for _, format := range target.Formats {
		if format != protocol.FormatSystemOne && len(formats) < maxFormats && !slices.Contains(formats, format) {
			formats = append(formats, format)
		}
	}

	return formats
}
