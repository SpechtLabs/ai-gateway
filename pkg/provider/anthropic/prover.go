package anthropic

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
)

const (
	// workspacesPath and efsBeta are documented at
	// https://platform.claude.com/docs/en/api/beta/organization/workspaces/retrieve
	workspacesPath = "/v1/organizations/workspaces/"
	efsBeta        = "efs-2026-10-01"

	// storageNone is the only type that proves something. `internal` means
	// that Anthropic stores the data, `external` that a bucket of the
	// organization does.
	storageNone = "none"
)

// Prover asks Anthropic what a workspace keeps. The login needs the scope
// `org:admin`, which the one for prompts doesn't have.
type Prover struct {
	baseURL   string
	workspace string
	login     credential.Login
	rest      *rest.Client
}

var _ retention.Prover = (*Prover)(nil)

// NewProver returns a prover for the workspace. An empty address means
// Anthropic's public one.
func NewProver(baseURL, workspace string, login credential.Login) *Prover {
	if baseURL == "" {
		baseURL = BaseURL
	}

	return &Prover{baseURL: strings.TrimSuffix(baseURL, "/"), workspace: workspace, login: login, rest: rest.New()}
}

// Prove implements retention.Prover. Anthropic returns the field only to
// organizations it was enabled for. Without it nothing is proven.
func (prover *Prover) Prove(ctx context.Context) (retention.Level, string, humane.Error) {
	var answer struct {
		ID      string `json:"id"`
		Privacy struct {
			Storage struct {
				Type string `json:"type"`
			} `json:"safeguards_storage"`
		} `json:"inference_data_privacy"`
	}

	askErr := prover.rest.JSON(ctx, rest.Request{
		URL: prover.baseURL + workspacesPath + url.PathEscape(prover.workspace), Login: prover.login,
		Header: http.Header{"Anthropic-Version": {defaultVersion}, "Anthropic-Beta": {efsBeta}},
	}, &answer)
	if askErr != nil {
		return "", "", humane.Wrap(askErr, "Anthropic didn't say what the workspace keeps.",
			"Check the upstream's `workspace`, and that the login has the scope `org:admin`.")
	}

	if answer.ID != prover.workspace {
		return "", "", humane.New("Anthropic answered for another workspace.", "Set `workspace` to the full ID, `wrkspc_...`.")
	}

	switch storage := answer.Privacy.Storage.Type; storage {
	case storageNone:
		return retention.LevelNone, "anthropic: safeguards_storage is none", nil
	case "":
		return retention.LevelStandard, "anthropic: safeguards_storage isn't reported for this organization", nil
	default:
		return retention.LevelStandard, fmt.Sprintf("anthropic: safeguards_storage is %q", storage), nil
	}
}
