package policy

import (
	"context"
	"fmt"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/sigil/pkg/policy"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// Conversion names a translation between two formats, as a rule writes it
// after `with:`.
type Conversion string

// The translations the gateway has.
const (
	// ConversionMessagesToResponses turns Messages into Responses.
	ConversionMessagesToResponses Conversion = "messages_to_responses"

	// ConversionMessagesToChat turns Messages into Chat Completions.
	ConversionMessagesToChat Conversion = "messages_to_chat"

	// ConversionResponsesToMessages turns Responses into Messages.
	ConversionResponsesToMessages Conversion = "responses_to_messages"

	// ConversionResponsesToChat turns Responses into Chat Completions.
	ConversionResponsesToChat Conversion = "responses_to_chat"

	// ConversionChatToMessages turns Chat Completions into Messages.
	ConversionChatToMessages Conversion = "chat_to_messages"

	// ConversionChatToResponses turns Chat Completions into Responses.
	ConversionChatToResponses Conversion = "chat_to_responses"
)

// ConversionOf returns the name of the translation between two formats.
func ConversionOf(from, to protocol.Format) Conversion {
	return Conversion(string(from) + "_to_" + string(to))
}

// TranslationInput is what a policy about translation sees.
type TranslationInput struct {
	// From is the format the client speaks.
	From protocol.Format `policy:"from"`

	// To is the format the upstream gets.
	To protocol.Format `policy:"to"`

	// Client is the program that is asking.
	Client Client `policy:"client"`

	// Model is the model that answers.
	Model Model `policy:"model"`

	// Upstream is the configured name of the upstream.
	Upstream string `policy:"upstream"`
}

// TranslateData is what comes with a translation.
type TranslateData struct {
	// With names the translation, which has to fit the two formats.
	With Conversion `policy:"with"`
}

// DropData is what comes with parameters to remove.
type DropData struct {
	// Params are names of top-level fields, or paths into them such as
	// `reasoning.effort`.
	Params []string `policy:"params"`
}

var (
	passFormat      = policy.NewDecision[policy.None]("pass", policy.AnyReason)
	translateFormat = policy.NewDecision[TranslateData]("translate", policy.AnyReason)
	dropParams      = policy.NewDecision[DropData]("drop", policy.AnyReason)
)

// GatewayTranslation is the kind of policies about how a client's format
// reaches the format an upstream speaks. A pair of formats that no rule
// names is refused. It never changes after the start.
var GatewayTranslation = policy.NewKind[TranslationInput]("GatewayTranslation",
	policy.WithVersion(1),
	policy.WithEnum(protocol.FormatMessages, protocol.FormatResponses, protocol.FormatChat, protocol.FormatSystemOne),
	policy.WithEnum(ConversionMessagesToResponses, ConversionMessagesToChat, ConversionResponsesToMessages,
		ConversionResponsesToChat, ConversionChatToMessages, ConversionChatToResponses),
	policy.WithCollect(passFormat, translateFormat, dropParams),
	policy.WithRecoverHostPanics(),
)

// Dropped is a set of parameters that a rule removes.
type Dropped struct {
	// Params are the names or paths.
	Params []string

	// Reason is the reason the rule states.
	Reason string

	// Rule is the file and line of the rule.
	Rule string
}

// Translation is what the rules say about one pair of formats.
type Translation struct {
	// Allowed is set when a rule names the pair. Without it the upstream
	// can't take the request.
	Allowed bool

	// Reason is the reason of the rule that names the pair.
	Reason string

	// Rule is the file and line of that rule.
	Rule string

	// Dropped are the parameters to remove, by rule.
	Dropped []Dropped
}

// Params returns all parameters to remove.
func (translation Translation) Params() []string {
	var params []string

	for _, dropped := range translation.Dropped {
		params = append(params, dropped.Params...)
	}

	return params
}

// Translation returns what the rules say about a pair of formats. Without a
// policy of the kind no pair is allowed. With an error the pair is not
// allowed either.
func (set *Set) Translation(ctx context.Context, input TranslationInput) (Translation, humane.Error) {
	if set == nil || set.translations == nil {
		return Translation{}, nil
	}

	result, evalErr := set.translations.Eval(ctx, input)
	if evalErr != nil {
		return Translation{}, humane.Wrap(evalErr, "The policy about translation could not be evaluated.", checkAdvice)
	}

	translation := Translation{}
	for _, entry := range dropParams.MatchAll(result) {
		translation.Dropped = append(translation.Dropped, Dropped{Params: entry.Payload.Params, Reason: entry.Reason, Rule: ruleOf(entry.Position)})
	}

	passes, translates := passFormat.MatchAll(result), translateFormat.MatchAll(result)

	switch {
	case len(passes) > 0 && len(translates) > 0:
		return Translation{}, humane.New(
			fmt.Sprintf("The rules at %s and %s both answer the formats %q to %q, one with `pass` and one with `translate`.",
				ruleOf(passes[0].Position), ruleOf(translates[0].Position), input.From, input.To),
			"Make their conditions exclude each other.")
	case len(passes) > 0:
		return passed(translation, input, passes[0])
	case len(translates) > 0:
		return translated(translation, input, translates)
	default:
		return translation, nil
	}
}

// passed allows a request that needs no translation.
func passed(translation Translation, input TranslationInput, pass policy.Matched[policy.None]) (Translation, humane.Error) {
	if input.From != input.To {
		return Translation{}, humane.New(
			fmt.Sprintf("The rule at %s passes a request from %q to %q, which are different formats.", ruleOf(pass.Position), input.From, input.To),
			fmt.Sprintf("Use `translate(reason: ..., with: %s)` for this pair, or narrow the rule to `from == to`.", ConversionOf(input.From, input.To)))
	}

	translation.Allowed, translation.Reason, translation.Rule = true, pass.Reason, ruleOf(pass.Position)

	return translation, nil
}

// translated allows a request that is translated. Every rule that applies
// has to name the translation that fits the two formats.
func translated(translation Translation, input TranslationInput, translates []policy.Matched[TranslateData]) (Translation, humane.Error) {
	fitting := ConversionOf(input.From, input.To)

	for _, entry := range translates {
		if entry.Payload.With == fitting {
			continue
		}

		advice := fmt.Sprintf("Write `with: %s`, or narrow the rule to the formats it is for.", fitting)
		if input.From == input.To {
			advice = "Use `pass` for a request that already has the upstream's format, or narrow the rule with `from != to`."
		}

		return Translation{}, humane.New(
			fmt.Sprintf("The rule at %s translates %q to %q with %q, which is for other formats.",
				ruleOf(entry.Position), input.From, input.To, strings.ReplaceAll(string(entry.Payload.With), "_", " ")), advice)
	}

	translation.Allowed, translation.Reason, translation.Rule = true, translates[0].Reason, ruleOf(translates[0].Position)

	return translation, nil
}
