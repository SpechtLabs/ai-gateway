package bedrock

import (
	"context"
	"encoding/json"
	"fmt"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
)

const (
	// https://docs.aws.amazon.com/bedrock/latest/APIReference/API_GetAccountDataRetention.html
	runtimeRetentionPath = "/data-retention"

	// https://docs.aws.amazon.com/bedrock/latest/userguide/data-retention.html
	mantleRetentionPath = "/v1/data_retention"

	// https://docs.aws.amazon.com/bedrock/latest/APIReference/API_GetModelInvocationLoggingConfiguration.html
	loggingPath = "/logging/modelinvocations"

	// https://docs.aws.amazon.com/bedrock/latest/userguide/openai-zdr.html
	openAIProgramPath = "/trusted-access-programs/openai-zdr"

	// modeNone is the only mode in which nothing is stored. `default` and
	// `inherit` depend on the model, `aws_review` stores flagged data.
	modeNone = "none"

	// programEnabled is the only status in which OpenAI's agreement counts.
	programEnabled = "enabled"

	proverAdvice = "Check that the role may read Bedrock's data retention and logging settings."
)

// Prover asks one account in one region what it keeps. It checks both
// endpoints, because they have separate settings and counting tokens always
// uses mantle. The gateway sends no project, so the account's setting counts.
type Prover struct {
	options *options
	control credential.Login
	mantle  credential.Login
	rest    *rest.Client
}

var _ retention.Prover = (*Prover)(nil)

// NewProver returns a prover for the region.
func NewProver(region string, logins Logins, with ...Option) *Prover {
	return &Prover{options: newOptions(region, with), control: logins(ServiceRuntime), mantle: logins(ServiceMantle), rest: rest.New()}
}

// Prove implements retention.Prover.
func (prover *Prover) Prove(ctx context.Context) (retention.Level, string, humane.Error) {
	endpoints := []struct {
		name, url string
		login     credential.Login
	}{
		{name: "runtime", url: prover.options.controlURL + runtimeRetentionPath, login: prover.control},
		{name: "mantle", url: prover.options.mantleURL + mantleRetentionPath, login: prover.mantle},
	}

	for _, endpoint := range endpoints {
		var answer struct {
			Mode string `json:"mode"`
		}

		if askErr := prover.rest.JSON(ctx, rest.Request{URL: endpoint.url, Login: endpoint.login}, &answer); askErr != nil {
			return "", "", humane.Wrap(askErr, fmt.Sprintf("Bedrock didn't say what the %s endpoint keeps.", endpoint.name), proverAdvice)
		}

		if answer.Mode != modeNone {
			return retention.LevelStandard, fmt.Sprintf("bedrock: data retention of %s is %q", endpoint.name, answer.Mode), nil
		}
	}

	logging, loggingErr := prover.logs(ctx)
	if loggingErr != nil {
		return "", "", loggingErr
	}

	if logging {
		return retention.LevelStandard, "bedrock: invocation logging is on", nil
	}

	if prover.options.openAI {
		return prover.proveOpenAI(ctx)
	}

	return retention.LevelNone, "bedrock: data retention is none, invocation logging is off", nil
}

// logs reports whether Bedrock writes prompts to the account's own logs.
func (prover *Prover) logs(ctx context.Context) (bool, humane.Error) {
	var answer map[string]json.RawMessage
	if askErr := prover.rest.JSON(ctx, rest.Request{URL: prover.options.controlURL + loggingPath, Login: prover.control}, &answer); askErr != nil {
		return false, humane.Wrap(askErr, "Bedrock didn't say whether it logs invocations.", proverAdvice)
	}

	setting, exists := answer["loggingConfig"]

	return exists && string(setting) != "null", nil
}

func (prover *Prover) proveOpenAI(ctx context.Context) (retention.Level, string, humane.Error) {
	var answer struct {
		Status string `json:"status"`
	}

	if askErr := prover.rest.JSON(ctx, rest.Request{URL: prover.options.controlURL + openAIProgramPath, Login: prover.control}, &answer); askErr != nil {
		return "", "", humane.Wrap(askErr, "Bedrock didn't say whether OpenAI's models keep data.", proverAdvice)
	}

	if answer.Status != programEnabled {
		return retention.LevelStandard, fmt.Sprintf("bedrock: the openai-zdr program is %q", answer.Status), nil
	}

	return retention.LevelNone, "bedrock: data retention is none, invocation logging is off, openai-zdr is enabled", nil
}
