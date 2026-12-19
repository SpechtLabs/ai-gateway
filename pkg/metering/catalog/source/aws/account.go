package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"
)

const (
	// https://docs.aws.amazon.com/bedrock/latest/APIReference/API_ListInferenceProfiles.html
	controlURL     = "https://bedrock.%s.amazonaws.com"
	serviceBedrock = "bedrock"

	// https://docs.aws.amazon.com/servicequotas/2019-06-24/apireference/API_ListServiceQuotas.html
	quotaURL       = "https://servicequotas.%s.amazonaws.com"
	serviceQuotas  = "servicequotas"
	quotaTarget    = "ServiceQuotasV20190624."
	targetApplied  = "ListServiceQuotas"
	targetDefaults = "ListAWSDefaultServiceQuotas"

	// maxPages bounds every list.
	maxPages = 100

	accountAdvice = "Check that the upstream's role may list Bedrock's models and profiles, and read Service Quotas."
)

// quotaNames are how Service Quotas calls the tokens per minute of the
// runtime endpoint, by the scope of the profile. The model's name follows.
// https://docs.aws.amazon.com/general/latest/gr/bedrock.html
var quotaNames = map[string]string{
	"":       "On-demand model inference tokens per minute for ",
	"global": "Global cross-region model inference tokens per minute for ",
}

// quotaCrossRegion is for every other scope.
const quotaCrossRegion = "Cross-region model inference tokens per minute for "

// profile is an inference profile.
type profile struct {
	regions []string
}

// account is what was read from one account and region.
type account struct {
	profiles map[string]profile
	retires  map[string]string
	models   []string

	// quotas hold the values by the name of the quota. They are read when
	// the first upstream needs them.
	quotas map[string]quota
}

type quota struct {
	value  int64
	origin string
}

type summary struct {
	ID     string `json:"inferenceProfileId"`
	Status string `json:"status"`
	Models []struct {
		ARN string `json:"modelArn"`
	} `json:"models"`
}

// profile reads the destinations from the models' ARNs:
// `arn:aws:bedrock:<region>::foundation-model/<id>`. A global profile has one
// without a region.
func (summary summary) profile() profile {
	var regions []string

	for _, model := range summary.Models {
		region := catalog.RegionGlobal
		if parts := strings.Split(model.ARN, ":"); len(parts) > 3 && parts[3] != "" {
			region = parts[3]
		}

		if !slices.Contains(regions, region) {
			regions = append(regions, region)
		}
	}

	slices.Sort(regions)

	return profile{regions: regions}
}

// find returns the ID of a model the gateway has no card for.
func (account *account) find(model, scope string) string {
	key := known.Key(model)

	for _, id := range account.models {
		// The vendor may be one the gateway doesn't know.
		_, name, _ := strings.Cut(id, ".")
		if known.Key(id) == key || known.Key(name) == key {
			if scope == "" {
				return id
			}

			return scope + "." + id
		}
	}

	return ""
}

// read lists the profiles and models of an upstream's account.
func (source *Source) read(ctx context.Context, question catalog.Question) (*account, humane.Error) {
	source.mutex.Lock()
	defer source.mutex.Unlock()

	if found, exists := source.accounts[question.Name]; exists {
		return found, nil
	}

	found := &account{profiles: map[string]profile{}, retires: map[string]string{}}
	base := fmt.Sprintf(source.controlURL, question.Upstream.Region)
	login := source.logins(question.Name, serviceBedrock)
	next := ""

	for range maxPages {
		var page struct {
			Summaries []summary `json:"inferenceProfileSummaries"`
			NextToken string    `json:"nextToken"`
		}

		query := url.Values{"type": {"SYSTEM_DEFINED"}, "maxResults": {"1000"}}
		if next != "" {
			query.Set("nextToken", next)
		}

		if askErr := source.rest.JSON(ctx, rest.Request{URL: base + "/inference-profiles?" + query.Encode(), Login: login}, &page); askErr != nil {
			return nil, humane.Wrap(askErr, "The inference profiles can't be listed.", accountAdvice)
		}

		for _, entry := range page.Summaries {
			if entry.Status == "ACTIVE" {
				found.profiles[entry.ID] = entry.profile()
			}
		}

		if next = page.NextToken; next == "" {
			break
		}
	}

	var models struct {
		Summaries []struct {
			ID        string `json:"modelId"`
			Lifecycle struct {
				EndOfLife string `json:"endOfLifeTime"`
			} `json:"modelLifecycle"`
		} `json:"modelSummaries"`
	}

	if askErr := source.rest.JSON(ctx, rest.Request{URL: base + "/foundation-models", Login: login}, &models); askErr != nil {
		return nil, humane.Wrap(askErr, "The models can't be listed.", accountAdvice)
	}

	for _, model := range models.Summaries {
		date, _, _ := strings.Cut(model.Lifecycle.EndOfLife, "T")
		found.models = append(found.models, model.ID)
		found.retires[model.ID] = date
	}

	source.accounts[question.Name] = found

	return found, nil
}

// profile reads one profile by its ARN, which can be one the account made.
// https://docs.aws.amazon.com/bedrock/latest/APIReference/API_GetInferenceProfile.html
func (source *Source) profile(ctx context.Context, question catalog.Question, id string) (profile, humane.Error) {
	var found summary

	address := fmt.Sprintf(source.controlURL, question.Upstream.Region) + "/inference-profiles/" + url.PathEscape(id)
	if askErr := source.rest.JSON(ctx, rest.Request{URL: address, Login: source.logins(question.Name, serviceBedrock)}, &found); askErr != nil {
		return profile{}, humane.Wrap(askErr, fmt.Sprintf("The inference profile %q can't be read.", id), accountAdvice)
	}

	return found.profile(), nil
}

// quota adds the tokens per minute of the runtime endpoint. Mantle has
// separate quotas for input and output, which one pool can't describe.
func (source *Source) quota(ctx context.Context, facts *catalog.Facts, question catalog.Question, found *account) humane.Error {
	if endpoint(question) == known.EndpointMantle {
		facts.Notes = append(facts.Notes, "Bedrock's mantle endpoint has separate quotas for input and output. Set `quota.tokensPerMinute` yourself.")

		return nil
	}

	if listErr := source.readQuotas(ctx, question, found); listErr != nil {
		return listErr
	}

	scope := known.Scope(usedID(question, *facts))
	if slices.Contains(facts.Regions, catalog.RegionGlobal) {
		scope = catalog.RegionGlobal
	}

	prefix, exists := quotaNames[scope]
	if !exists {
		prefix = quotaCrossRegion
	}

	if value, exists := found.quotas[prefix+known.Key(question.Model)]; exists {
		facts.Quota.TokensPerMinute = value.value
		facts.Origins[catalog.FieldTokens] = value.origin
	}

	return nil
}

func endpoint(question catalog.Question) string {
	for _, entry := range question.Upstream.Models {
		if entry.Model == question.Model {
			return entry.Endpoint
		}
	}

	return ""
}

// readQuotas reads the account's own values, and AWS's defaults for quotas
// that nobody changed.
func (source *Source) readQuotas(ctx context.Context, question catalog.Question, found *account) humane.Error {
	source.mutex.Lock()
	defer source.mutex.Unlock()

	if found.quotas != nil {
		return nil
	}

	quotas := map[string]quota{}

	for _, list := range []struct{ target, origin string }{{targetApplied, originQuotas}, {targetDefaults, originDefaults}} {
		if listErr := source.listQuotas(ctx, question, list.target, func(name string, value int64) {
			if _, exists := quotas[name]; !exists {
				quotas[name] = quota{value: value, origin: list.origin}
			}
		}); listErr != nil {
			return listErr
		}
	}

	found.quotas = quotas

	return nil
}

func (source *Source) listQuotas(ctx context.Context, question catalog.Question, target string, add func(string, int64)) humane.Error {
	asked := map[string]any{"ServiceCode": serviceBedrock, "MaxResults": 100}

	for range maxPages {
		body, encodeErr := json.Marshal(asked)
		if encodeErr != nil {
			return humane.Wrap(encodeErr, "The question for Service Quotas could not be encoded.", "Report this as a bug.")
		}

		var page struct {
			NextToken string `json:"NextToken"`
			Quotas    []struct {
				Name  string  `json:"QuotaName"`
				Value float64 `json:"Value"`
			} `json:"Quotas"`
		}

		askErr := source.rest.JSON(ctx, rest.Request{
			Method: http.MethodPost, URL: fmt.Sprintf(source.quotaURL, question.Upstream.Region) + "/", Body: body, Login: source.logins(question.Name, serviceQuotas),
			Header: http.Header{"Content-Type": {"application/x-amz-json-1.1"}, "X-Amz-Target": {quotaTarget + target}},
		}, &page)
		if askErr != nil {
			return humane.Wrap(askErr, "The quotas can't be read.", accountAdvice)
		}

		for _, entry := range page.Quotas {
			if prefix, model, found := strings.Cut(entry.Name, " tokens per minute for "); found {
				add(prefix+" tokens per minute for "+known.Key(model), int64(entry.Value))
			}
		}

		if page.NextToken == "" {
			return nil
		}

		asked["NextToken"] = page.NextToken
	}

	return humane.New("AWS's list of quotas doesn't end.", "Report this as a bug.")
}
