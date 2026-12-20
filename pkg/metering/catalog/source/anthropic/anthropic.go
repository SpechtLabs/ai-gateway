// Package anthropic reads Anthropic's Models API, which has sizes, features
// and dates, but no prices.
//
// https://platform.claude.com/docs/en/api/models/list
package anthropic

import (
	"cmp"
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"
)

const (
	baseURL    = "https://api.anthropic.com"
	modelsPath = "/v1/models?limit=1000"
	version    = "2023-06-01"

	// maxPages bounds the list.
	maxPages = 20
)

type model struct {
	ID           string `json:"id"`
	MaxInput     int64  `json:"max_input_tokens"`
	MaxTokens    int64  `json:"max_tokens"`
	RetiresAt    string `json:"retires_at"`
	Capabilities struct {
		ServerTools struct {
			WebSearch *supported `json:"web_search"`
		} `json:"server_tools"`
		ImageInput *supported `json:"image_input"`
		PDFInput   *supported `json:"pdf_input"`
		Thinking   *supported `json:"thinking"`
		Effort     *supported `json:"effort"`
	} `json:"capabilities"`
}

// supported is a leaf of the capability tree. The list has one for every
// feature of every model, so a missing one means the list doesn't say.
type supported struct {
	Supported bool `json:"supported"`
}

// reasons says whether a model takes a reasoning effort in any form: as
// `thinking` or as `output_config.effort`. Nil means the list doesn't say.
func (found model) reasons() *bool {
	thinking, effort := found.Capabilities.Thinking, found.Capabilities.Effort
	if thinking == nil && effort == nil {
		return nil
	}

	takes := (thinking != nil && thinking.Supported) || (effort != nil && effort.Supported)

	return &takes
}

// Logins returns the login of an upstream by its configured name, or nil if
// there is none.
type Logins func(upstream string) credential.Login

// Source reads the list once per upstream and keeps it.
type Source struct {
	logins Logins
	rest   *rest.Client

	mutex  sync.Mutex
	models map[string]map[string]model
}

var _ catalog.Source = (*Source)(nil)

// New returns a source.
func New(logins Logins) *Source {
	return &Source{logins: logins, rest: rest.New(), models: map[string]map[string]model{}}
}

// Name implements catalog.Source.
func (source *Source) Name() string { return "anthropic" }

// Role implements catalog.Source.
func (source *Source) Role(upstream config.Upstream) catalog.Role {
	if upstream.Type == config.UpstreamAnthropic {
		return catalog.RoleOwn
	}

	return catalog.RoleNone
}

// Lookup implements catalog.Source.
func (source *Source) Lookup(ctx context.Context, question catalog.Question) (catalog.Facts, humane.Error) {
	login := source.logins(question.Name)
	if login == nil {
		return catalog.Facts{Notes: []string{"There is no login for Anthropic, so the model wasn't checked in the account."}}, nil
	}

	models, listErr := source.list(ctx, question, login)
	if listErr != nil {
		return catalog.Facts{}, listErr
	}

	found, exists := models[cmp.Or(question.ID, question.Model)]
	if !exists {
		found, exists = models[known.Key(cmp.Or(question.ID, question.Model))]
	}

	if !exists {
		return catalog.Facts{Notes: []string{"Anthropic doesn't offer this model to the account."}}, nil
	}

	retires, _, _ := strings.Cut(found.RetiresAt, "T")
	facts := catalog.Facts{ID: found.ID, Limits: config.Limits{ContextWindow: found.MaxInput, MaxOutput: found.MaxTokens}, Retires: retires}

	if search := found.Capabilities.ServerTools.WebSearch; search != nil {
		facts.Capabilities.WebSearch = &search.Supported
	}

	if images := found.Capabilities.ImageInput; images != nil {
		facts.Capabilities.Vision = &images.Supported
	}

	if files := found.Capabilities.PDFInput; files != nil {
		facts.Capabilities.PDF = &files.Supported
	}

	facts.Capabilities.Reasoning = found.reasons()

	return facts, nil
}

// list returns the models by ID and by key. The list starts with the newest,
// which wins when several snapshots share a key.
func (source *Source) list(ctx context.Context, question catalog.Question, login credential.Login) (map[string]model, humane.Error) {
	source.mutex.Lock()
	defer source.mutex.Unlock()

	if models, exists := source.models[question.Name]; exists {
		return models, nil
	}

	models, after := map[string]model{}, ""
	address := strings.TrimSuffix(cmp.Or(question.Upstream.BaseURL, baseURL), "/") + modelsPath

	for range maxPages {
		var page struct {
			Data    []model `json:"data"`
			HasMore bool    `json:"has_more"`
			LastID  string  `json:"last_id"`
		}

		askErr := source.rest.JSON(ctx, rest.Request{URL: address + after, Header: http.Header{"Anthropic-Version": {version}}, Login: login}, &page)
		if askErr != nil {
			return nil, humane.Wrap(askErr, "Anthropic's model list can't be read.", "Check the upstream's credentials.")
		}

		for _, entry := range page.Data {
			addNew(models, entry.ID, entry)
			addNew(models, known.Key(entry.ID), entry)
		}

		if !page.HasMore || page.LastID == "" {
			break
		}

		after = "&after_id=" + url.QueryEscape(page.LastID)
	}

	source.models[question.Name] = models

	return models, nil
}

func addNew(models map[string]model, name string, entry model) {
	if _, exists := models[name]; !exists {
		models[name] = entry
	}
}
