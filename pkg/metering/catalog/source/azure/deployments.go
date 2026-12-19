package azure

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/meters"
)

const (
	// https://learn.microsoft.com/en-us/rest/api/aiservices/accountmanagement/deployments/list
	managementURL = "https://management.azure.com"
	apiVersion    = "2024-10-01"
)

// resource is what was read about one Foundry resource.
type resource struct {
	location    string
	deployments []deployment
}

type deployment struct {
	Name string `json:"name"`
	SKU  struct {
		Name string `json:"name"`
	} `json:"sku"`
	Properties struct {
		Model struct {
			Name string `json:"name"`
		} `json:"model"`
		RateLimits []struct {
			Key    string  `json:"key"`
			Count  float64 `json:"count"`
			Period float64 `json:"renewalPeriod"`
		} `json:"rateLimits"`
	} `json:"properties"`
}

// deployment finds the deployment a question is about. Both results can be
// nil, with the reason in the notes.
func (source *Source) deployment(ctx context.Context, facts *catalog.Facts, question catalog.Question) (*resource, *deployment) {
	note := func(format string, arguments ...any) {
		facts.Notes = append(facts.Notes, fmt.Sprintf(format, arguments...))
	}

	login := source.logins(question.Name)
	if login == nil || question.Upstream.Subscription == "" || question.Upstream.ResourceGroup == "" {
		note("The deployments can't be listed without a login, `subscription` and `resourceGroup`. The global price is used.")

		return nil, nil
	}

	found, readErr := source.read(ctx, question, login)
	if readErr != nil {
		note("The deployments can't be listed, so the global price is used: %s", readErr.Error())

		return nil, nil
	}

	var matching []deployment

	for _, candidate := range found.deployments {
		if candidate.Name == question.ID || (question.ID == "" && known.Key(candidate.Properties.Model.Name) == known.Key(question.Model)) {
			matching = append(matching, candidate)
		}
	}

	// Among several, the one with the model's own name is meant.
	if named := slices.IndexFunc(matching, func(candidate deployment) bool { return candidate.Name == question.Model }); named >= 0 {
		return found, &matching[named]
	}

	switch len(matching) {
	case 0:
		note("The resource has no deployment of this model.")

		return found, nil
	case 1:
		return found, &matching[0]
	default:
		note("The resource has %d deployments of this model. Set the `id` of the one to use.", len(matching))

		return found, nil
	}
}

// describe adds what the deployment says, and returns the scope of its price.
func (deployment *deployment) describe(facts *catalog.Facts, location string) meters.Scope {
	facts.ID = deployment.Name

	for _, field := range []string{catalog.FieldID, catalog.FieldTokens, catalog.FieldRegions} {
		facts.Origins[field] = originDeployment
	}

	for _, limit := range deployment.Properties.RateLimits {
		if strings.EqualFold(limit.Key, "token") && limit.Period > 0 {
			facts.Quota.TokensPerMinute = int64(limit.Count * 60 / limit.Period)
		}
	}

	// https://learn.microsoft.com/en-us/azure/foundry/foundry-models/concepts/deployment-types
	switch kind := deployment.SKU.Name; {
	case strings.Contains(kind, "Provisioned"):
		facts.Notes = append(facts.Notes, "The deployment has provisioned throughput, which isn't billed by token. Set the price in the configuration.")

		return meters.ScopeGlobal
	case strings.HasPrefix(kind, "DataZone"):
		facts.Regions = []string{"us"}
		if len(catalog.OutsideEU([]string{location})) == 0 {
			facts.Regions = []string{"eu"}
		}

		return meters.ScopeZone
	case strings.HasPrefix(kind, "Global"):
		facts.Regions = []string{catalog.RegionGlobal}

		return meters.ScopeGlobal
	default:
		facts.Regions = []string{location}

		return meters.ScopeRegion
	}
}

func (source *Source) read(ctx context.Context, question catalog.Question, login credential.Login) (*resource, humane.Error) {
	source.mutex.Lock()
	defer source.mutex.Unlock()

	if found, exists := source.resources[question.Name]; exists {
		return found, nil
	}

	const advice = "Check `subscription`, `resourceGroup` and `resource`, and that the gateway has the role Reader on the resource."

	base := fmt.Sprintf("%s/subscriptions/%s/resourceGroups/%s/providers/Microsoft.CognitiveServices/accounts/%s", source.managementURL,
		url.PathEscape(question.Upstream.Subscription), url.PathEscape(question.Upstream.ResourceGroup), url.PathEscape(question.Upstream.Resource))

	var account struct {
		Location string `json:"location"`
	}
	if askErr := source.rest.JSON(ctx, rest.Request{URL: base + "?api-version=" + apiVersion, Login: login}, &account); askErr != nil {
		return nil, humane.Wrap(askErr, "The resource can't be read.", advice)
	}

	// The location can be written as `East US 2`.
	found := &resource{location: strings.ToLower(strings.ReplaceAll(account.Location, " ", ""))}
	address := base + "/deployments?api-version=" + apiVersion

	for range maxPages {
		var page struct {
			Value    []deployment `json:"value"`
			NextLink string       `json:"nextLink"`
		}

		if askErr := source.rest.JSON(ctx, rest.Request{URL: address, Login: login}, &page); askErr != nil {
			return nil, humane.Wrap(askErr, "The deployments can't be listed.", advice)
		}

		found.deployments = append(found.deployments, page.Value...)

		if page.NextLink == "" {
			source.resources[question.Name] = found

			return found, nil
		}

		// The login must not follow a link to another host.
		if !strings.HasPrefix(page.NextLink, base) {
			return nil, humane.New("Azure's list of deployments continues at an unexpected address.", "Report this as a bug.")
		}

		address = page.NextLink
	}

	return nil, humane.New("Azure's list of deployments doesn't end.", "Report this as a bug.")
}
