package anthropic

import (
	"encoding/json"
	"net/http"
)

// modelCreated fills a required field the gateway has no value for.
const modelCreated = "2026-01-01T00:00:00Z"

// ListedModel is one entry of the model list.
type ListedModel struct {
	// ID is the name to send as `model`.
	ID string

	// DisplayName is what people see.
	DisplayName string
}

type modelEntry struct {
	Type        string `json:"type"`
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	CreatedAt   string `json:"created_at"`
}

type modelPage struct {
	Data    []modelEntry `json:"data"`
	HasMore bool         `json:"has_more"`
	FirstID string       `json:"first_id,omitempty"`
	LastID  string       `json:"last_id,omitempty"`
}

// WriteModels sends the model list in Anthropic's format.
func WriteModels(writer http.ResponseWriter, models []ListedModel) {
	page := modelPage{Data: make([]modelEntry, 0, len(models))}

	for _, model := range models {
		name := model.DisplayName
		if name == "" {
			name = model.ID
		}

		page.Data = append(page.Data, modelEntry{Type: "model", ID: model.ID, DisplayName: name, CreatedAt: modelCreated})
	}

	if len(models) > 0 {
		page.FirstID = models[0].ID
		page.LastID = models[len(models)-1].ID
	}

	writer.Header().Set("Content-Type", "application/json")

	_ = json.NewEncoder(writer).Encode(page) //nolint:errchkjson // Strings and booleans only.
}
