package foundry

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
)

const (
	// managementURL is documented at
	// https://learn.microsoft.com/en-us/rest/api/aiservices/accountmanagement/accounts/get
	managementURL = "https://management.azure.com"
	apiVersion    = "2024-10-01"

	// contentLogging is the name of the capability that says whether prompts
	// are stored for abuse monitoring. It appears with the value "false" only
	// when that is off.
	// https://learn.microsoft.com/en-us/azure/foundry/responsible-ai/openai/data-privacy
	contentLogging = "ContentLogging"

	// formatOpenAI is the only publisher the capability covers.
	formatOpenAI = "OpenAI"

	// maxPages bounds the list of deployments.
	maxPages = 50

	proverAdvice = "Check `subscription`, `resourceGroup` and `resource`, and that the gateway has the role Cognitive Services Data Reader or Reader on the resource."
)

// Prover asks Azure what one resource keeps.
//
// The answer is about OpenAI's models only. Anthropic stores the data of
// Claude on Foundry by its own rules, and there is no way to ask. A proof is
// for the whole upstream, so a resource with any other deployment never
// counts as keeping nothing.
type Prover struct {
	address string
	login   credential.Login
	rest    *rest.Client
}

var _ retention.Prover = (*Prover)(nil)

// Account locates a resource on Azure.
type Account struct {
	// ManagementURL replaces the public address of Azure's management API.
	ManagementURL string

	// Subscription is the ID of the subscription.
	Subscription string

	// ResourceGroup is the name of the resource group.
	ResourceGroup string

	// Resource is the name of the resource.
	Resource string
}

// NewProver returns a prover. The login needs the scope of Azure's management
// API.
func NewProver(account Account, login credential.Login) *Prover {
	address := account.ManagementURL
	if address == "" {
		address = managementURL
	}

	return &Prover{login: login, rest: rest.New(), address: fmt.Sprintf("%s/subscriptions/%s/resourceGroups/%s/providers/Microsoft.CognitiveServices/accounts/%s",
		strings.TrimSuffix(address, "/"), url.PathEscape(account.Subscription), url.PathEscape(account.ResourceGroup), url.PathEscape(account.Resource))}
}

// Prove implements retention.Prover.
func (prover *Prover) Prove(ctx context.Context) (retention.Level, string, humane.Error) {
	var account struct {
		Properties struct {
			Capabilities []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"capabilities"`
		} `json:"properties"`
	}

	if askErr := prover.rest.JSON(ctx, rest.Request{URL: prover.address + "?api-version=" + apiVersion, Login: prover.login}, &account); askErr != nil {
		return "", "", humane.Wrap(askErr, "Azure didn't say what the resource keeps.", proverAdvice)
	}

	off := false

	for _, capability := range account.Properties.Capabilities {
		if capability.Name == contentLogging {
			off = strings.EqualFold(capability.Value, "false")
		}
	}

	if !off {
		return retention.LevelStandard, "foundry: ContentLogging is on", nil
	}

	other, found, listErr := prover.otherPublisher(ctx)
	if listErr != nil {
		return "", "", listErr
	}

	if found {
		return retention.LevelStandard, fmt.Sprintf("foundry: the resource has deployments by %q, which ContentLogging doesn't cover", other), nil
	}

	return retention.LevelNone, "foundry: ContentLogging is off", nil
}

// otherPublisher returns the publisher of a deployment that isn't OpenAI's.
func (prover *Prover) otherPublisher(ctx context.Context) (string, bool, humane.Error) {
	address := prover.address + "/deployments?api-version=" + apiVersion

	for range maxPages {
		var page struct {
			NextLink string `json:"nextLink"`
			Value    []struct {
				Properties struct {
					Model struct {
						Format string `json:"format"`
					} `json:"model"`
				} `json:"properties"`
			} `json:"value"`
		}

		if askErr := prover.rest.JSON(ctx, rest.Request{URL: address, Login: prover.login}, &page); askErr != nil {
			return "", false, humane.Wrap(askErr, "Azure didn't list the deployments of the resource.", proverAdvice)
		}

		for _, deployment := range page.Value {
			if format := deployment.Properties.Model.Format; format != formatOpenAI {
				return format, true, nil
			}
		}

		if page.NextLink == "" {
			return "", false, nil
		}

		// The login must not follow a link to another host.
		if !strings.HasPrefix(page.NextLink, prover.address) {
			return "", false, humane.New("Azure's list of deployments continues at an unexpected address.", "Report this as a bug.")
		}

		address = page.NextLink
	}

	return "", false, humane.New("The resource has too many deployments to check.", "Use a resource of its own for models without retention.")
}
